import { useEffect, useRef, useState, type ComponentProps, type FormEvent } from 'react'
import { ChevronLeftIcon, ChevronRightIcon, EyeIcon, EyeOffIcon, LoaderCircleIcon } from 'lucide-react'
import { MigrationFinish, MigrationPreview, MigrationVerify } from '@/components/migration-cutover'
import { MigrationImport } from '@/components/migration-import'
import { MigrationReview } from '@/components/migration-review'
import { SetupContext, SetupHeading, SetupRail, SetupWorkspace, type SetupStop } from '@/components/setup-layout'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox, CheckboxInput } from '@/components/ui/checkbox'
import { Callout, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { cn } from 'cn'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { migrationPorts, sharedAddress } from '@/lib/migration-address'
import { saveOnboarding } from '@/lib/onboarding'
import { migrationAppCredentials, migrationAppLabels, migrationApps, type MigrationApp } from '@/lib/migration-api'
import { changeDraft, draftErrors, hydrate, preview, setSharedHost, setStep, steps, testAll, testApp, useWizard, type Step } from '@/lib/migration-wizard'

const appDetails: Record<MigrationApp, string> = {
  radarr: 'Movies, quality profiles, folders and naming',
  sonarr: 'Series, quality profiles, folders and naming',
  lidarr: 'Artists, albums and quality profiles',
  prowlarr: 'Usenet and torrent indexers',
  bazarr: 'Subtitle languages, profiles and providers',
  sabnzbd: 'News server accounts',
  nzbget: 'News server accounts',
  transmission: 'Torrents, speed limits and seeding rules',
  jellyfin: 'Library locations and linked user accounts',
}

const stepViews = { preview: MigrationPreview, mappings: MigrationReview, apply: MigrationImport, verify: MigrationVerify, finish: MigrationFinish }

const stepNotes: Partial<Record<Step, string>> = {
  connect: 'Your apps are only read. Credentials stay in server memory for this migration and are never saved in the plan.',
  preview: 'A preview changes nothing. It lists what would come across and what cannot, before you choose anything.',
  mappings: 'Map each source folder to the same folder on this server. Files are registered where they are; nothing is renamed, copied or moved.',
  apply: 'The import can be stopped and continued. Imported items are held from automatic search until you finish.',
  verify: 'Check the import report and any folders that need a look. Nothing is released to automatic search yet.',
  finish: 'Pause the old apps first. Finishing releases imported items to automatic search and starts subtitle searches.',
}

export function MigrationPage({ onboarding = false }: { onboarding?: boolean }) {
  const wizard = useWizard()
  const { held, importing } = wizard
  // The hold outlives the plan, so verify and finish stay reachable after a preview expires.
  const step = wizard.step === 'connect' || (!wizard.plan && wizard.step !== 'verify' && wizard.step !== 'finish') ? 'connect' : wizard.step
  const current = Math.max(0, steps.findIndex(([id]) => id === step))
  const StepView = step === 'connect' ? ConnectStep : stepViews[step]
  const pending = wizard.running || wizard.previewing || wizard.finishing

  useEffect(() => {
    void hydrate()
  }, [])

  const banners = importing && step !== 'apply' && wizard.plan ? (
    <Callout tone="warning" action={<Button size="sm" variant="outline" onClick={() => setStep('apply')}>Continue import</Button>}>
      An import still has items left. Continue it before you finish the migration.
    </Callout>
  ) : held > 0 && !importing && step !== 'verify' && step !== 'finish' ? (
    <Callout tone="warning" action={<Button size="sm" variant="outline" onClick={() => setStep('verify')}>Verify and finish</Button>}>
      {held} migrated {held === 1 ? 'item is' : 'items are'} held from automatic search, and subtitle searches are paused, until you finish the migration.
    </Callout>
  ) : null
  const content = <>{banners}<StepView onboarding={onboarding} /></>

  if (onboarding) {
    const stops: SetupStop[] = steps.map(([id, label], index) => ({
      key: id,
      label,
      state: index < current ? 'done' : index === current ? 'current' : 'upcoming',
      onSelect: id !== step && !pending && (id === 'connect' || wizard.plan !== null || ((id === 'verify' || id === 'finish') && held > 0)) ? () => setStep(id) : undefined,
    }))
    return (
      <SetupWorkspace rail={<SetupRail stops={stops} heading="Migration" label="Migration steps" note="Your progress is kept after each step. Leaving the page does not cancel a running import." />}>
        <div className="flex min-w-0 flex-col gap-6">
          <SetupHeading title="Import from existing apps" description="Move from Radarr, Sonarr and the rest of your stack. Your current apps are only read, and existing files stay exactly where they are." />
          <SetupContext title="Before this step">{stepNotes[step]}</SetupContext>
          {content}
        </div>
      </SetupWorkspace>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Migration" description="Move from Radarr, Sonarr and the rest of your stack. Your current apps are only read, and existing files stay exactly where they are." />
      <nav aria-label="Migration steps" className="-mt-2">
        <ol className="flex items-center gap-5 border-b border-border">
          {steps.map(([id, label], index) => {
            const active = index === current
            const reachable = !pending && (id === 'connect' || wizard.plan !== null || ((id === 'verify' || id === 'finish') && held > 0))
            return (
              <li key={id}>
                <button
                  type="button"
                  aria-current={active ? 'step' : undefined}
                  disabled={!reachable || active}
                  onClick={() => setStep(id)}
                  className={cn(
                    'relative -mb-px flex h-11 items-center gap-1.5 text-[13.5px] font-medium transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background',
                    active ? 'text-foreground' : 'text-muted-foreground enabled:hover:text-foreground disabled:text-faint-foreground',
                  )}
                >
                  <span className="figures text-faint-foreground">{index + 1}</span>
                  <span className={cn(!active && 'max-sm:sr-only')}>{label}</span>
                  <span aria-hidden="true" className={cn('absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-foreground transition-opacity duration-200', active ? 'opacity-100' : 'opacity-0')} />
                </button>
              </li>
            )
          })}
        </ol>
      </nav>
      {content}
    </div>
  )
}

function connectionSummary(selected: MigrationApp[], tests: ReturnType<typeof useWizard>['tests']) {
  if (selected.length === 0) return 'Choose the apps you use today.'
  if (selected.some((app) => tests[app]?.pending)) return 'Testing connections…'
  const tested = selected.filter((app) => tests[app])
  if (tested.length === 0) return `${selected.length} ${selected.length === 1 ? 'app' : 'apps'} selected`
  const connected = tested.filter((app) => tests[app]?.pending === false && tests[app].ok).length
  const failed = tested.filter((app) => tests[app]?.pending === false && !tests[app].ok).map((app) => migrationAppLabels[app])
  return [`${connected} of ${selected.length} connected`, failed.length > 0 && `${failed.join(', ')} failed`].filter(Boolean).join(' · ')
}

function ConnectStep({ onboarding }: { onboarding?: boolean }) {
  const wizard = useWizard()
  const form = useRef<HTMLFormElement>(null)
  const [leaving, setLeaving] = useState(false)
  const [leaveError, setLeaveError] = useState('')
  const selected = migrationApps.filter((app) => wizard.drafts[app].enabled)
  const testing = selected.some((app) => wizard.tests[app]?.pending)

  async function backToSetup() {
    setLeaving(true)
    try {
      await saveOnboarding('', [])
      window.location.hash = 'setup'
    } catch (cause) {
      setLeaveError(errorMessage(cause))
    } finally {
      setLeaving(false)
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if ((await preview()) !== 'invalid') return
    requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
  }

  return (
    <form ref={form} onSubmit={(event) => void submit(event)} noValidate className="space-y-3 [&_input]:scroll-mb-44">
      {onboarding && <Button type="button" variant="ghost" size="sm" className="-ml-2" onClick={() => void backToSetup()} busy={leaving}><ChevronLeftIcon data-icon="inline-start" />Back to setup</Button>}
      {leaveError && <p role="alert" className="text-sm text-destructive">{leaveError}</p>}
      <fieldset disabled={wizard.previewing || leaving} className="space-y-3">
        <legend className="mb-2 text-base font-semibold">Choose the apps to import</legend>
        <div className="space-y-3 rounded-xl border border-border bg-card px-4 py-3">
          <Checkbox id="migration-one-host" checked={wizard.useSharedHost} onChange={(on) => setSharedHost(on)} label="All apps are on the same host" description="Fill in one server address and use each app’s usual port. You can edit individual addresses below." />
          {wizard.useSharedHost && (
            <Field label="Shared host" htmlFor="migration-shared-host" className="max-w-md pl-7"
              hint="Use a hostname or IP reachable from Constellarr. Include https:// for TLS."
              error={wizard.sharedHost.trim() && !sharedAddress(wizard.sharedHost, 'radarr') ? 'Enter a hostname or IP. Set custom ports and paths on each app.' : undefined}>
              <Input id="migration-shared-host" value={wizard.sharedHost} placeholder="media-server.local" autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={(event) => setSharedHost(true, event.target.value)} />
            </Field>
          )}
        </div>
        <ul aria-label="Source applications" className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
          {migrationApps.map((app) => <SourceRow key={app} app={app} />)}
        </ul>
      </fieldset>
      <p className="text-xs leading-relaxed text-faint-foreground">
        Credentials stay in server memory for this migration only. They are never written to the plan or sent back to the browser.
      </p>
      <div
        className={cn(
          'z-20 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border px-4 py-2.5 transition-[background-color,border-color] duration-200',
          selected.length > 0 ? 'sticky bottom-[calc(76px+env(safe-area-inset-bottom))] border-border-strong bg-popover shadow-overlay lg:bottom-4' : 'border-transparent',
        )}
      >
        <p role="status" className={cn('figures min-w-0 flex-1 basis-56 text-[13px]', wizard.previewError ? 'text-destructive' : 'text-muted-foreground')}>
          {wizard.previewError || connectionSummary(selected, wizard.tests)}
        </p>
        <div className="ml-auto flex items-center gap-2">
          <Button type="button" variant="ghost" disabled={selected.length === 0 || testing || wizard.previewing} onClick={() => void testAll()} busy={testing}>
            Test all
          </Button>
          <Button type="submit" disabled={selected.length === 0 || wizard.previewing}>
            Preview
            {wizard.previewing ? <LoaderCircleIcon data-icon="inline-end" className="animate-spin motion-reduce:animate-none" /> : <ChevronRightIcon data-icon="inline-end" />}
          </Button>
        </div>
      </div>
    </form>
  )
}

function SourceRow({ app }: { app: MigrationApp }) {
  const { can } = useAuth()
  const restricted = app === 'jellyfin' && !can(accessPermissions.usersManage)
  const wizard = useWizard()
  const draft = wizard.drafts[app]
  const test = wizard.tests[app]
  const credentials = migrationAppCredentials[app]
  const suggested = wizard.useSharedHost ? sharedAddress(wizard.sharedHost, app) : ''
  const errors = wizard.attempted && draft.enabled ? draftErrors(app, draft) : {}
  const id = `migration-${app}`

  return (
    <li className={cn('px-4 transition-colors duration-200', draft.enabled ? 'bg-foreground/[0.02] py-4' : 'py-3')}>
      <div className="flex min-h-8 items-center gap-3">
        <CheckboxInput id={`${id}-enabled`} disabled={restricted && !draft.enabled} checked={draft.enabled} onChange={(event) => changeDraft(app, { enabled: event.target.checked })} aria-describedby={`${id}-brings`} />
        <label htmlFor={`${id}-enabled`} className="min-w-0 flex-1 cursor-pointer">
          <span className="block text-[13.5px] font-medium">{migrationAppLabels[app]}</span>
          <span id={`${id}-brings`} className="block text-[12.5px] text-muted-foreground">{restricted ? 'Requires account management access.' : appDetails[app]}</span>
        </label>
        {draft.enabled && test && (
          <span role="status" className="shrink-0 text-xs">
            {test.pending ? (
              <span className="inline-flex items-center gap-1.5 text-muted-foreground"><Spinner className="size-3.5" />Testing</span>
            ) : test.ok ? (
              <StatusDot tone="success" className="text-muted-foreground">Connected{test.version && <span className="figures max-sm:hidden"> · {test.version}</span>}</StatusDot>
            ) : (
              <StatusDot tone="destructive" className="text-destructive">Failed</StatusDot>
            )}
          </span>
        )}
      </div>
      {draft.enabled && (
        <div className="mt-3 grid gap-3 pl-7 sm:grid-cols-[minmax(0,3fr)_minmax(0,2fr)_auto] sm:items-start">
          <Field label="Address" htmlFor={`${id}-url`} error={errors.url}
            aside={draft.customUrl && suggested && <button type="button" className="text-xs text-muted-foreground underline underline-offset-2 hover:text-foreground" onClick={() => changeDraft(app, { url: suggested, customUrl: false })}>Use shared address</button>}>
            <Input
              id={`${id}-url`}
              value={draft.url}
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              placeholder={`http://media-server:${migrationPorts[app]}`}
              onChange={(event) => changeDraft(app, { url: event.target.value, customUrl: true })}
            />
          </Field>
          {credentials.apiKey && (
            <Field label="API key" htmlFor={`${id}-key`} error={errors.apiKey}>
              <SecretInput id={`${id}-key`} value={draft.apiKey} onChange={(apiKey) => changeDraft(app, { apiKey })} />
            </Field>
          )}
          {credentials.login && (
            <div className="grid grid-cols-2 gap-3">
              <Field label="Username" htmlFor={`${id}-user`} error={errors.login}>
                <Input id={`${id}-user`} autoComplete="off" spellCheck={false} placeholder={app === 'transmission' ? 'Optional' : undefined} value={draft.username} onChange={(event) => changeDraft(app, { username: event.target.value })} />
              </Field>
              <Field label="Password" htmlFor={`${id}-password`}>
                <SecretInput id={`${id}-password`} value={draft.password} placeholder={app === 'transmission' ? 'Optional' : undefined} onChange={(password) => changeDraft(app, { password })} />
              </Field>
            </div>
          )}
          <Button type="button" variant="outline" className="sm:mt-[22px]" disabled={test?.pending} onClick={() => void testApp(app)}>
            Test
          </Button>
          {test && !test.pending && !test.ok && (
            <p role="alert" className="text-[13px] text-destructive sm:col-span-3">{test.error || 'Could not connect.'}</p>
          )}
        </div>
      )}
    </li>
  )
}

// Field passes aria-describedby and aria-invalid through to the input.
export function SecretInput({ onChange, ...props }: Omit<ComponentProps<'input'>, 'onChange'> & { onChange: (value: string) => void }) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="relative">
      <Input
        {...props}
        type={visible ? 'text' : 'password'}
        autoComplete="off"
        spellCheck={false}
        className="pr-10 font-mono text-[13px]"
        onChange={(event) => onChange(event.target.value)}
      />
      <Button type="button" variant="ghost" size="icon-sm" className="absolute top-0.5 right-0.5" aria-label={visible ? 'Hide' : 'Show'} aria-pressed={visible} onClick={() => setVisible(!visible)}>
        {visible ? <EyeOffIcon /> : <EyeIcon />}
      </Button>
    </div>
  )
}
