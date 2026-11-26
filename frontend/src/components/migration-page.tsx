import { useEffect, useRef, useState, type ComponentProps, type FormEvent } from 'react'
import { CheckIcon, ChevronRightIcon, EyeIcon, EyeOffIcon } from 'lucide-react'
import { MigrationImport } from '@/components/migration-import'
import { MigrationReview } from '@/components/migration-review'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { CheckboxInput } from '@/components/ui/checkbox'
import { Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { cn } from 'cn'
import { migrationAppCredentials, migrationAppLabels, migrationApps, type MigrationApp } from '@/lib/migration-api'
import { changeDraft, draftErrors, hydrate, preview, setStep, testAll, testApp, useWizard, type Step } from '@/lib/migration-wizard'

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

const steps: [Step, string][] = [
  ['connect', 'Connect'],
  ['review', 'Review'],
  ['import', 'Import'],
]

export function MigrationPage() {
  const wizard = useWizard()
  const current = steps.findIndex(([id]) => id === wizard.step)

  useEffect(() => {
    void hydrate()
  }, [])

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Migration" description="Bring your Radarr, Sonarr and the rest of your stack into Constellarr. Your apps are only read, never changed." />
      <nav aria-label="Migration steps" className="-mt-1">
        <ol className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13.5px]">
          {steps.map(([id, label], index) => {
            const done = index < current
            const reachable = !wizard.running && (id === 'connect' || wizard.plan !== null)
            return (
              <li key={id} className="flex items-center gap-2">
                <button
                  type="button"
                  aria-current={index === current ? 'step' : undefined}
                  disabled={!reachable || index === current}
                  onClick={() => setStep(id)}
                  className={cn(
                    'flex h-8 items-center gap-2 rounded-md px-1.5 font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-11',
                    index === current ? 'text-foreground' : 'text-muted-foreground enabled:hover:text-foreground disabled:text-faint-foreground',
                  )}
                >
                  <span
                    aria-hidden="true"
                    className={cn(
                      'figures grid size-5 place-items-center rounded-full text-[11px] font-semibold',
                      index === current ? 'bg-foreground text-background' : 'border border-border-strong',
                    )}
                  >
                    {done ? <CheckIcon className="size-3" /> : index + 1}
                  </span>
                  {label}
                </button>
                {index < steps.length - 1 && <ChevronRightIcon aria-hidden="true" className="size-4 text-faint-foreground" />}
              </li>
            )
          })}
        </ol>
      </nav>
      {wizard.step === 'connect' || !wizard.plan ? <ConnectStep /> : wizard.step === 'review' ? <MigrationReview /> : <MigrationImport />}
    </div>
  )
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
    <form ref={form} onSubmit={(event) => void submit(event)} noValidate className="space-y-3">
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
        <p role="status" className={cn('min-w-0 flex-1 basis-56 text-[13px]', wizard.previewError ? 'text-destructive' : 'text-muted-foreground')}>
          {wizard.previewError ||
            (selected.length === 0
              ? 'Choose the apps you use today.'
              : `${selected.map((app) => migrationAppLabels[app]).join(', ')}`)}
        </p>
        <div className="ml-auto flex items-center gap-2">
          <Button type="button" variant="ghost" disabled={selected.length === 0 || testing || wizard.previewing} onClick={() => void testAll()}>
            {testing && <Spinner className="text-current" />}
            Test all
          </Button>
          <Button type="submit" disabled={selected.length === 0 || wizard.previewing}>
            Preview
            {wizard.previewing ? <Spinner className="text-current" /> : <ChevronRightIcon data-icon="inline-end" />}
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
