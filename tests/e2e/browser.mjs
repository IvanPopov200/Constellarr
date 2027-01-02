import assert from 'node:assert/strict'
import { createHash, randomBytes } from 'node:crypto'
import { chmod, copyFile, mkdir, readFile, stat, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { chromium, expect } from '@playwright/test'

const [scenario, origin, dir, phase] = process.argv.slice(2)
const fixture = 'http://127.0.0.1:41900'
const session = path.join(dir, 'browser-session.json')
const movies = JSON.parse(await readFile(path.join(dir, 'fixtures/movies.json')))
const releases = scenario === 'fresh' ? movies.slice(0, 2) : movies.slice(2)
const browser = await chromium.launch()
const context = await browser.newContext({
  baseURL: origin,
  storageState: phase === 'restart' ? session : undefined,
  viewport: { width: 1440, height: 900 },
})
const page = await context.newPage()
page.setDefaultTimeout(15000)
await context.tracing.start({ screenshots: true, snapshots: true })
const button = (label, scope = page) => scope.getByRole('button', { name: label, exact: true })
const dialog = page.getByRole('dialog')
const confirm = page.getByRole('alertdialog')
// The movie list has a Library tab too, which shows until the movie opens.
const libraryTab = movie => page.getByRole('tablist', { name: `${movie.metadata.title} sections` }).getByRole('tab', { name: 'Library' })

async function createAdmin() {
  const password = randomBytes(18).toString('hex')
  await writeFile(path.join(dir, 'admin.txt'), `Username: admin\nPassword: ${password}\n`, { mode: 0o600 })
  await page.getByLabel('Name', { exact: true }).fill('admin')
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByLabel('Confirm password').fill(password)
  await button('Create account').click()
}

async function chooseCloud() {
  const enable = button('Enable Constellarr Cloud')
  await expect(enable).toBeDisabled()
  for (const box of await page.getByRole('checkbox').all()) await expect(box).not.toBeChecked()
  if (scenario === 'fresh') {
    await page.getByRole('checkbox', { name: 'Cloud AI' }).check()
    await page.getByRole('checkbox', { name: 'Usage statistics' }).check()
    await page.getByRole('checkbox', { name: /^I agree to the Cloud terms/ }).check()
    await enable.click()
  } else {
    await button('Continue without Cloud').click()
  }
}

async function startFresh() {
  await page.getByRole('button', { name: /^Start fresh/ }).click()
  await page.getByRole('checkbox', { name: 'Torrents' }).check()
  await page.getByRole('checkbox', { name: 'Usenet (NZBs)' }).check()
  await button('Continue').click()
  await button('Add custom Torznab feed').click()
  await dialog.getByLabel('Name', { exact: true }).fill('Proof Torznab')
  await dialog.getByLabel('Torznab URL').fill(fixture + '/torznab/api')
  await dialog.getByLabel('API key', { exact: true }).fill('proof-api-key-2026')
  await button('Add source', dialog).click()
  await button('Test').click()
  await expect(page.getByText(/^Responding/)).toBeVisible()
  await button('Continue').click()
  await button('Add indexer').click()
  await dialog.getByLabel('Name', { exact: true }).fill('Proof Newznab')
  await dialog.getByLabel('API URL').fill(fixture + '/newznab/api')
  await dialog.getByLabel('API key', { exact: true }).fill('proof-api-key-2026')
  await button('Test', dialog).click()
  await expect(dialog.getByText('Connection verified.')).toBeVisible()
  await button('Add indexer', dialog).click()
  await button('Continue').click()
  await button('Add server').click()
  await dialog.getByLabel('Name', { exact: true }).fill('Proof NNTP')
  await dialog.getByLabel('Host', { exact: true }).fill('127.0.0.1')
  await dialog.getByRole('switch', { name: /^TLS/ }).uncheck()
  await dialog.getByLabel('Port', { exact: true }).fill('41902')
  await dialog.getByLabel('Username').fill('proof')
  await dialog.getByLabel('Password', { exact: true }).fill('proof')
  await button('Test', dialog).click()
  await expect(dialog.getByText('Connection verified.')).toBeVisible()
  await button('Add server', dialog).click()
  await button('Continue').click()
  await expect(page.getByRole('heading', { name: 'Library folders' })).toBeVisible()
  await button('Continue').click()
  await button('Finish setup').click()
}

async function legacyFiles(prepare) {
  const snapshot = []
  for (const movie of movies.slice(0, 2)) {
    const folder = path.join(dir, 'data/legacy/movies', movie.Folder)
    const file = path.join(folder, movie.FileName)
    if (prepare) {
      await mkdir(folder, { recursive: true })
      await copyFile(path.join(dir, 'fixtures', movie.FileName), file)
    }
    const { ino, mtimeNs } = await stat(file, { bigint: true })
    const hash = createHash('sha256').update(await readFile(file)).digest('hex')
    assert.equal(hash, movie.SHA256)
    snapshot.push([String(ino), String(mtimeNs)])
  }
  return snapshot
}

async function importApps() {
  await page.getByRole('button', { name: /^Import from existing apps/ }).click()
  for (const [app, key] of Object.entries({ radarr: 'radarr', prowlarr: 'prowlarr', sabnzbd: 'sab', jellyfin: 'jellyfin' })) {
    await page.locator(`#migration-${app}-enabled`).check()
    await page.locator(`#migration-${app}-url`).fill(`${fixture}/${app}`)
    await page.locator(`#migration-${app}-key`).fill(`proof-${key}-key`)
  }
  await button('Test all').click()
  await expect(page.getByRole('status').filter({ hasText: /Connected/ })).toHaveCount(4)
  await button('Preview').click()
  await button('Mappings').click()
  await page.getByLabel('Local folder for /media/movies', { exact: true }).fill('/data/legacy/movies')
  await page.getByRole('combobox').selectOption({ label: 'HD' })
  await page.getByLabel('API key for Proof Newznab', { exact: true }).fill('proof-api-key-2026')
  await page.getByLabel('Password for Proof NNTP', { exact: true }).fill('proof')
  await page.getByRole('checkbox', { name: /Proof Torznab/ }).check()
  await button('Apply').click()
  await button('Start import').click()
  await button('Start import', confirm).click()
  await expect(page.getByText(/11 imported · 0 skipped · 0 failed/)).toBeVisible({ timeout: 60000 })
  await button('Verify').click()
  await expect(page.getByText('No duplicates', { exact: true }).first()).toBeVisible()
  await button('Finish').click()
  for (const item of await page.getByRole('checkbox').all()) await item.check()
  await button('Finish migration').click()
  await button('Finish migration', confirm).click()
}

async function setupJellyfinAccounts() {
  const users = await (await get('/users')).json()
  const alice = users.find(user => user.name === 'Alice')
  assert.equal(alice?.active, true, 'Alice automatically imported from Jellyfin')
  assert.equal(alice?.jellyfinId, 'a1000000000000000000000000000001', 'Alice linked to Jellyfin')
  await page.goto('/#users')
  await button('New account').click()
  await dialog.getByLabel('Name', { exact: true }).fill('Sam')
  await dialog.getByLabel('Password', { exact: true }).fill(randomBytes(12).toString('hex'))
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/api/v1/users')),
    button('Create account', dialog).click(),
  ])
  assert.ok(response.ok(), `Create Sam: HTTP ${response.status()} ${await response.text()}`)
  const sam = await response.json()
  assert.ok(sam.jellyfinId, 'Sam automatically created in Jellyfin')
  await expect(dialog).toBeHidden()
}

async function grab(movie, protocol) {
  await page.goto('/#movies')
  await button('Add movie').first().click()
  await dialog.getByPlaceholder('Title or IMDb ID').fill(movie.IMDbID)
  await button('Add ' + movie.IMDbID, dialog).click()
  await dialog.getByRole('button', { name: 'Added: open ' + movie.Title }).click()
  await button('Choose a release').click()
  await page.getByRole('radio', { name: protocol, exact: true }).click()
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/grab')),
    button('Download ' + movie.Folder).click(),
  ])
  assert.ok(response.ok(), `Grab ${movie.Title}: HTTP ${response.status()} ${await response.text()}`)
}

async function get(route) {
  const response = await context.request.get('/api/v1' + route)
  assert.equal(response.status(), 200, route)
  return response
}

function subtitles(text, delay = 0) {
  const timestamp = ms => new Date(ms).toISOString().slice(11, 23).replace('.', ',')
  let start = delay
  return Array.from({ length: 50 }, (_, i) => {
    start += 4000 + (i * 1700) % 5000
    const end = start + 1200 + (i * 700) % 1900
    return `${i + 1}\n${timestamp(start)} --> ${timestamp(end)}\n${text} ${i + 1}.\n\n`
  }).join('')
}

async function verifyAdvancedTiming(movie) {
  const file = movie.files[0]
  const { rootFolders } = await (await get('/movie-config')).json()
  const root = rootFolders.find(folder => folder.id === file.rootId)
  const base = path.join(dir, root.path, file.path).replace(/\.mkv$/, '')
  const bulgarian = 'Чакаме влака на перон'
  const original = subtitles(bulgarian, 3000)
  const reference = subtitles('We are waiting for the train on platform')
  await writeFile(base + '.bg.srt', original)
  await writeFile(base + '.en.srt', reference)

  await expect.poll(async () => {
    await context.request.post('/api/v1/subtitles/scan', { data: {} })
    return (await (await get(`/subtitles/movie/${movie.id}`)).json()).sidecars.length
  }, { timeout: 30000, message: 'Scanned subtitle files' }).toBe(2)

  const title = `/#movies?open=${encodeURIComponent(movie.id)}`
  await page.goto(title)
  await libraryTab(movie).click()
  await expect(page.getByText('Bulgarian', { exact: true })).toBeVisible()
  await button('Manage subtitles').click()
  await button('Adjust timing of Bulgarian', dialog).click()
  await dialog.getByRole('radio', { name: 'Reference' }).click()
  await dialog.getByRole('switch', { name: 'Advanced timing' }).check()
  await button('Preview timing', dialog).click()
  const timing = dialog.getByRole('tabpanel', { name: 'Timing' })
  await expect(timing.getByRole('button', { name: /Advanced timing/ })).toBeVisible({ timeout: 60000 })
  await expect(timing.getByText('50 cues · every cue −3.000 s')).toBeVisible()
  assert.equal(await readFile(base + '.bg.srt', 'utf8'), original)
  await button('Save', timing).click()
  await expect(button('Save', timing)).toHaveCount(0)
  assert.equal(await readFile(base + '.bg.srt', 'utf8'), subtitles(bulgarian))
  assert.equal(await readFile(base + '.en.srt', 'utf8'), reference)
  await button('Close', dialog).click()
  await expect(button('Manage subtitles')).toBeFocused()
  assert.ok(page.url().endsWith(title), page.url())

  // Links to the retired Subtitles page open the title's subtitle sheet and Movies › Wanted › Subtitles.
  await page.goto(`/#subtitles?kind=movie&id=${encodeURIComponent(movie.id)}`)
  await expect(dialog.getByText('Bulgarian').first()).toBeVisible()
  await expect(page).toHaveURL(/#movies\?open=.+&subtitles=1$/)
  await button('Close', dialog).click()
  await page.goto('/#subtitles')
  await expect(page.getByRole('radio', { name: /^Subtitles/ })).toHaveAttribute('aria-checked', 'true')
  await expect(page.getByRole('tab', { name: /^Wanted/ })).toHaveAttribute('aria-selected', 'true')
}

async function verify() {
  assert.equal((await (await get('/auth/status')).json()).authenticated, true)
  assert.equal((await (await get('/onboarding')).json()).step, 'complete')
  const cloud = await (await get('/cloud')).json()
  assert.equal(cloud.decided, true)
  assert.equal(cloud.enabled, scenario === 'fresh')
  assert.equal(cloud.ai, scenario === 'fresh')
  assert.equal(cloud.analytics, scenario === 'fresh')
  assert.equal(cloud.pendingSync || cloud.diagnostics, false)
  assert.equal((await (await get('/cloud/personalization')).json()).enabled, false)
  await expect.poll(async () => {
    const downloads = await (await get('/downloads')).json()
    const { jobs } = await (await get('/torrents')).json()
    const health = await (await get('/torrents/health')).json()
    return {
      activeTorrents: health.activeJobs,
      nzb: downloads.filter(job => job.protocol === 'usenet').map(job => [job.title, job.status]),
      torrent: jobs.map(job => [job.title, job.status]),
    }
  }, { timeout: 90000, message: 'NZB completion and torrent seeding' }).toEqual({
    activeTorrents: 1, nzb: [[releases[0].Folder, 'completed']], torrent: [[releases[1].Folder, 'seeding']],
  })
  const expected = scenario === 'import' ? movies : releases
  await expect.poll(async () => {
    const catalog = await (await get('/movies')).json()
    return catalog.map(m => [m.metadata.imdbId, m.files?.length ?? 0]).sort()
  }, { timeout: 60000, message: 'Exact library contents and file counts' }).toEqual(expected.map(m => [m.IMDbID, 1]).sort())
  const catalog = await (await get('/movies')).json()
  for (const movie of expected) {
    const record = catalog.find(m => m.metadata.imdbId === movie.IMDbID)
    const file = await get(`/movies/${record.id}/file?path=${encodeURIComponent(record.files[0].path)}`)
    assert.equal(createHash('sha256').update(await file.body()).digest('hex'), movie.SHA256, movie.Title)
  }
  if (scenario === 'fresh' && phase === 'setup') await verifyAdvancedTiming(catalog[0])
  if (scenario === 'import') {
    assert.deepEqual(await legacyFiles(false), JSON.parse(await readFile(path.join(dir, 'legacy.json'))))
    const movieConfig = await (await get('/movie-config')).json()
    assert.deepEqual(movieConfig.rootFolders.map(r => r.path), ['/data/legacy/movies'])
    for (const record of catalog) {
      assert.equal(record.rootId, movieConfig.rootFolders[0].id, record.metadata.title)
      assert.equal(record.files[0].rootId, movieConfig.rootFolders[0].id, record.metadata.title)
    }
    const users = await (await get('/users')).json()
    const jfUsers = JSON.parse(await readFile(path.join(dir, 'fixtures/jellyfin-users.json')))
    for (const name of ['Alice', 'Sam']) {
      const account = users.find(u => u.name === name)
      assert.equal(account?.active, true, `${name} stays active`)
      assert.ok(account?.jellyfinId, `${name} stays linked to Jellyfin`)
      assert.ok(jfUsers.some(u => u.Name === name && u.Id === account.jellyfinId), `${name} exists in Jellyfin fixture`)
    }
  }
}

async function deleteMedia() {
  const catalog = await (await get('/movies')).json()
  const { rootFolders } = await (await get('/movie-config')).json()
  const [first, second] = releases.map(release => {
    const movie = catalog.find(m => m.metadata.imdbId === release.IMDbID)
    const file = movie.files[0]
    return { ...movie, disk: path.join(dir, rootFolders.find(r => r.id === file.rootId).path, file.path) }
  })
  const open = async movie => {
    await page.goto('/#overview')
    await page.goto(`/#movies?open=${encodeURIComponent(movie.id)}`)
    await libraryTab(movie).click()
  }
  await open(first)
  await button('Delete file').click()
  await expect(confirm).toContainText('This cannot be undone.')
  // Cancelling must disarm the dialog at once, not when its closing animation ends.
  await confirm.evaluate(async element => {
    const [cancel, remove] = element.querySelectorAll('button')
    cancel.click()
    await new Promise(requestAnimationFrame)
    remove.click()
  })
  await expect(confirm).toHaveCount(0)
  await stat(first.disk)
  await button('Delete file').click()
  await chmod(path.dirname(first.disk), 0o555)
  await button('Delete file', confirm).click()
  await expect(confirm.getByRole('alert')).toContainText('write access to that folder')
  await chmod(path.dirname(first.disk), 0o755)
  await stat(first.disk)
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 })
    assert.ok(await confirm.evaluate(element => {
      const long = 'A.Long.Release.Name.2025.2160p.UHD.BluRay.REMUX.HDR.TrueHD.Atmos-PROOF'.replaceAll('.', '_')
      const texts = [...element.querySelectorAll('p')]
      const before = texts.map(text => text.textContent)
      for (const text of texts) text.firstChild.data = long + long
      const fits = element.scrollWidth <= element.clientWidth
      texts.forEach((text, index) => { text.firstChild.data = before[index] })
      return fits && texts.length === 2
    }), `A long file name overflows the dialog at ${width}px`)
  }
  await page.setViewportSize({ width: 1440, height: 900 })
  await button('Delete file', confirm).click()
  await expect(confirm).toHaveCount(0)
  await assert.rejects(stat(first.disk), { code: 'ENOENT' })
  const kept = await (await get(`/movies/${first.id}`)).json()
  assert.deepEqual([kept.files?.length ?? 0, kept.monitored], [0, false])

  await open(second)
  await button('Remove from catalog').click()
  await confirm.getByRole('checkbox', { name: 'Also delete its files from disk' }).check()
  await expect(confirm).toContainText('This cannot be undone.')
  await button('Remove and delete', confirm).click()
  await expect(confirm).toHaveCount(0)
  await assert.rejects(stat(second.disk), { code: 'ENOENT' })
  assert.equal((await context.request.get(`/api/v1/movies/${second.id}`)).status(), 404)
}

try {
  await page.goto('/')
  if (phase === 'setup') {
    await createAdmin()
    await chooseCloud()
    if (scenario === 'fresh') await startFresh()
    else {
      await writeFile(path.join(dir, 'legacy.json'), JSON.stringify(await legacyFiles(true)))
      await importApps()
    }
    await expect(page).toHaveURL(/#overview$/)
    if (scenario === 'import') await setupJellyfinAccounts()
    await grab(releases[0], 'Usenet')
    await grab(releases[1], 'Torrent')
    await context.storageState({ path: session })
  }
  await verify()
  if (phase === 'restart') await deleteMedia()
  console.log(`${scenario} ${phase}: verified session, catalog, both transfers and library hashes`)
} catch (error) {
  await page.screenshot({ path: path.join(dir, 'failure.png') })
  await writeFile(path.join(dir, 'page.txt'), await page.locator('body').ariaSnapshot())
  await context.tracing.stop({ path: path.join(dir, 'trace.zip') })
  throw error
} finally {
  await browser.close()
}
