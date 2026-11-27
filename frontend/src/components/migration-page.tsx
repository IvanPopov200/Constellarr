import { useEffect, useRef, useState, type ComponentProps, type FormEvent } from 'react'
import { ChevronRightIcon, EyeIcon, EyeOffIcon, LoaderCircleIcon } from 'lucide-react'
import { MigrationFinish, MigrationPreview, MigrationVerify } from '@/components/migration-cutover'
import { MigrationImport } from '@/components/migration-import'
import { MigrationReview } from '@/components/migration-review'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { Callout, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { cn } from 'cn'
import { migrationAppCredentials, migrationAppLabels, migrationApps, type MigrationApp } from '@/lib/migration-api'
import { changeDraft, draftErrors, hydrate, preview, setStep, steps, testAll, testApp, useWizard } from '@/lib/migration-wizard'

const appDetails: Record<MigrationApp, { brings: string; port: number }> = {
  radarr: { brings: 'Movies, quality profiles, folders and naming', port: 7878 },
  sonarr: { brings: 'Series, quality profiles, folders and naming', port: 8989 },
  lidarr: { brings: 'Artists, albums and quality profiles', port: 8686 },
  prowlarr: { brings: 'Usenet and torrent indexers', port: 9696 },
  bazarr: { brings: 'Subtitle languages, profiles and providers', port: 6767 },
  sabnzbd: { brings: 'News server accounts', port: 8080 },
  nzbget: { brings: 'News server accounts', port: 6789 },
  transmission: { brings: 'Torrents, speed limits and seeding rules', port: 9091 },
  jellyfin: { brings: 'Library locations, used to suggest folders', port: 8096 },
}

const stepViews = { preview: MigrationPreview, mappings: MigrationReview, apply: MigrationImport, verify: MigrationVerify, finish: MigrationFinish }

export function MigrationPage() {
  const wizard = useWizard()
  const current = steps.findIndex(([id]) => id === wizard.step)
  const { held, importing } = wizard
  // The hold outlives the plan, so verify and finish stay reachable after a preview expires.
  const step = wizard.step === 'connect' || (!wizard.plan && wizard.step !== 'verify' && wizard.step !== 'finish') ? 'connect' : wizard.step
  const StepView = step === 'connect' ? ConnectStep : stepViews[step]

  useEffect(() => {
    void hydrate()
  }, [])

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Migration" description="Move from Radarr, Sonarr and the rest of your stack. Your current apps are only read, and existing files stay exactly where they are." />
      <nav aria-label="Migration steps" className="-mt-2">
        <ol className="flex items-center gap-5 border-b border-border">
          {steps.map(([id, label], index) => {
            const active = index === current
            const reachable = !wizard.running && (id === 'connect' || wizard.plan !== null || ((id === 'verify' || id === 'finish') && held > 0))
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
      {importing && step !== 'apply' && wizard.plan ? (
        <Callout tone="warning" action={<Button size="sm" variant="outline" onClick={() => setStep('apply')}>Continue import</Button>}>
          An import still has items left. Continue it before you finish the migration.
        </Callout>
      ) : held > 0 && !importing && step !== 'verify' && step !== 'finish' && (
        <Callout tone="warning" action={<Button size="sm" variant="outline" onClick={() => setStep('verify')}>Verify and finish</Button>}>
          {held} migrated {held === 1 ? 'item is' : 'items are'} held from automatic search, and subtitle searches are paused, until you finish the migration.
        </Callout>
      )}
      <StepView />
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

function ConnectStep() {
  const wizard = useWizard()
  const form = useRef<HTMLFormElement>(null)
  const selected = migrationApps.filter((app) => wizard.drafts[app].enabled)
  const testing = selected.some((app) => wizard.tests[app]?.pending)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if ((await preview()) !== 'invalid') return
    requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
  }

  return (
    <form ref={form} onSubmit={(event) => void submit(event)} noValidate className="space-y-3 [&_input]:scroll-mb-44">
      <ul aria-label="Source applications" className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
        {migrationApps.map((app) => <SourceRow key={app} app={app} />)}
      </ul>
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
  const wizard = useWizard()
  const draft = wizard.drafts[app]
  const test = wizard.tests[app]
  const credentials = migrationAppCredentials[app]
  const errors = wizard.attempted && draft.enabled ? draftErrors(app, draft) : {}
  const id = `migration-${app}`

  return (
    <li className={cn('px-4 transition-colors duration-200', draft.enabled ? 'bg-foreground/[0.02] py-4' : 'py-3')}>
      <div className="flex min-h-8 items-center gap-3">
        <CheckboxInput id={`${id}-enabled`} checked={draft.enabled} onChange={(event) => changeDraft(app, { enabled: event.target.checked })} aria-describedby={`${id}-brings`} />
        <label htmlFor={`${id}-enabled`} className="min-w-0 flex-1 cursor-pointer">
          <span className="block text-[13.5px] font-medium">{migrationAppLabels[app]}</span>
          <span id={`${id}-brings`} className="block truncate text-[12.5px] text-muted-foreground">{appDetails[app].brings}</span>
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
          <Field label="Address" htmlFor={`${id}-url`} error={errors.url}>
            <Input
              id={`${id}-url`}
              value={draft.url}
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              placeholder={`http://localhost:${appDetails[app].port}`}
              onChange={(event) => changeDraft(app, { url: event.target.value })}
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
function SecretInput({ onChange, ...props }: Omit<ComponentProps<'input'>, 'onChange'> & { onChange: (value: string) => void }) {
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
