import { useRef, useState, type ReactNode } from 'react'
import { CheckIcon, EyeIcon, EyeOffIcon, PlusIcon, XIcon, type LucideIcon } from 'lucide-react'
import { cn } from 'cn'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { CardAction, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'

const importModes = [
  { value: 'hardlink', label: 'Hardlink' },
  { value: 'copy', label: 'Copy' },
  { value: 'move', label: 'Move' },
]

// A saved value the list does not know about stays selectable instead of silently changing.
export function ChoiceSelect({ id, value, options, onChange }: {
  id: string
  value: string
  options: { value: string; label: string }[]
  onChange: (value: string) => void
}) {
  const shown = !value || options.some((option) => option.value === value) ? options : [...options, { value, label: value }]
  return (
    <Select id={id} className="w-full" value={value} onChange={(event) => onChange(event.target.value)}>
      {shown.map((option) => (
        <option key={option.value} value={option.value}>{option.label}</option>
      ))}
    </Select>
  )
}

export function ImportModeSelect(props: { id: string; value: string; onChange: (value: string) => void }) {
  return <ChoiceSelect {...props} options={importModes} />
}

const tileTones = {
  section: 'bg-section/10 text-section ring-section/25',
  movies: 'bg-hue-movies/10 text-hue-movies ring-hue-movies/25',
  tv: 'bg-hue-tv/10 text-hue-tv ring-hue-tv/25',
  downloads: 'bg-hue-downloads/10 text-hue-downloads ring-hue-downloads/25',
}

export function IconTile({ icon: Icon, tone = 'section', className }: { icon: LucideIcon; tone?: keyof typeof tileTones; className?: string }) {
  return (
    <span className={cn('grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset', tileTones[tone], className)}>
      <Icon aria-hidden="true" className="size-[18px]" />
    </span>
  )
}

// Card header with a title, one-line description, and an optional status. icon and tone are accepted for older callers but not drawn.
export function CardHeading({ title, description, action }: {
  icon?: LucideIcon
  tone?: keyof typeof tileTones
  title: ReactNode
  description?: ReactNode
  action?: ReactNode
}) {
  return (
    <CardHeader>
      <div className="min-w-0">
        <CardTitle>{title}</CardTitle>
        {description && <CardDescription className="mt-0.5">{description}</CardDescription>}
      </div>
      {action && <CardAction>{action}</CardAction>}
    </CardHeader>
  )
}

// Optional services show a neutral badge instead of a warning while they are unset.
export function ConfiguredBadge({ configured, optional = false }: { configured: boolean; optional?: boolean }) {
  if (configured) return <Badge variant="success">Configured</Badge>
  return optional ? <Badge variant="neutral">Not configured</Badge> : <Badge variant="warning">Setup needed</Badge>
}

export function TestResult({ result }: { result?: { ok: boolean; error?: string } }) {
  if (!result) return null
  return result.ok
    ? <Callout tone="success">Connection verified.</Callout>
    : <Callout tone="danger">{result.error || 'Connection failed. Check your configuration.'}</Callout>
}

// Credentials are never returned by the server, so a blank value keeps the saved one.
export function SecretField({ id, label, configured, value, onChange, hint, className }: {
  id: string
  label: string
  configured: boolean
  value: string
  onChange: (value: string) => void
  hint?: string
  className?: string
}) {
  const [visible, setVisible] = useState(false)
  return (
    <Field label={label} htmlFor={id} hint={hint ?? (configured ? 'Saved. Type a new value to replace it.' : undefined)} className={className}>
      <div className="relative">
        <Input
          id={id}
          type={visible ? 'text' : 'password'}
          value={value}
          autoComplete="new-password"
          spellCheck={false}
          placeholder={configured ? '••••••••••••' : undefined}
          className="pr-10"
          onChange={(event) => onChange(event.target.value)}
        />
        <button
          type="button"
          className="absolute inset-y-0 right-0 grid w-10 place-items-center rounded-r-lg text-faint-foreground transition-colors outline-none hover:text-foreground focus-visible:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none"
          aria-label={`${visible ? 'Hide' : 'Show'} ${label.toLowerCase()}`}
          aria-pressed={visible}
          onClick={() => setVisible((current) => !current)}
        >
          {visible ? <EyeOffIcon aria-hidden="true" className="size-4" /> : <EyeIcon aria-hidden="true" className="size-4" />}
        </button>
      </div>
    </Field>
  )
}

type Root = { id: string; path: string }

// Editable folder paths as hairline rows; a new row takes focus. newId lets callers that need client IDs supply one.
// With an id, rows are "<id>-<index>" and the add button "<id>-add", so a save error can point at them; empty rows show the error.
export function RootFolders({ id, error, title, label, folders, placeholder, addLabel = 'Add folder', empty, newId = () => '', onChange }: {
  id?: string
  error?: string
  title?: string
  label: string
  folders: Root[]
  placeholder: string
  addLabel?: string
  empty: string
  newId?: () => string
  onChange: (next: Root[]) => void
}) {
  const added = useRef(false)
  return (
    <fieldset className="min-w-0 space-y-2">
      {title && <legend className="mb-1.5 text-[13px] font-medium text-foreground/90">{title}</legend>}
      {folders.length === 0 ? (
        <p className="text-[13px] text-muted-foreground">{empty}</p>
      ) : (
        <ul className="divide-y divide-border overflow-hidden rounded-lg border border-border">
          {folders.map((root, index) => (
            <li key={root.id || `new-${index}`} className="group/root flex items-center focus-within:bg-foreground/[0.02]">
              <Input
                id={id && `${id}-${index}`}
                aria-invalid={error && !root.path.trim() ? true : undefined}
                ref={index === folders.length - 1 ? (element) => { if (element && added.current) { added.current = false; element.focus() } } : undefined}
                value={root.path}
                title={root.path}
                aria-label={`${label} ${index + 1}`}
                placeholder={placeholder}
                spellCheck={false}
                className="h-10 truncate rounded-none border-0 bg-transparent font-mono text-[12.5px] focus-visible:ring-0 aria-invalid:bg-destructive/[0.06] aria-invalid:ring-0"
                onChange={(event) => onChange(folders.map((item, itemIndex) => (itemIndex === index ? { ...item, path: event.target.value } : item)))}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="mr-1 text-faint-foreground"
                aria-label={`Remove ${root.path || `${label.toLowerCase()} ${index + 1}`}`}
                onClick={() => onChange(folders.filter((_, itemIndex) => itemIndex !== index))}
              >
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
      {error && <p role="alert" className="text-xs font-medium text-destructive">{error}</p>}
      <Button
        id={id && `${id}-add`}
        type="button"
        variant="ghost"
        size="sm"
        className="-ml-2.5"
        onClick={() => {
          added.current = true
          onChange([...folders, { id: newId(), path: '' }])
        }}
      >
        <PlusIcon data-icon="inline-start" />
        {addLabel}
      </Button>
    </fieldset>
  )
}

export function NamingTokens({ tokens }: { tokens: { token: string; label: string }[] }) {
  return (
    <Disclosure title="Naming tokens">
      <dl className="grid gap-x-6 gap-y-1.5 text-[13px] sm:grid-cols-2">
        {tokens.map((token) => (
          <div key={token.token} className="flex min-w-0 items-baseline gap-2">
            <dt><code className="font-mono text-[12.5px] text-foreground">{token.token}</code></dt>
            <dd className="min-w-0 truncate text-muted-foreground">{token.label}</dd>
          </div>
        ))}
      </dl>
    </Disclosure>
  )
}

const stepTones = {
  done: 'bg-success/12 text-success ring-success/30',
  current: 'bg-section/12 text-section ring-section/30',
  todo: 'bg-white/[0.04] text-faint-foreground ring-border-strong',
}

// Numbered circle for step-by-step flows; completed steps show a check.
export function StepMarker({ step, state }: { step: number; state: keyof typeof stepTones }) {
  return (
    <span className={cn('grid size-8 shrink-0 place-items-center rounded-full text-[13px] font-bold tabular-nums ring-1 ring-inset', stepTones[state])}>
      {state === 'done' ? <CheckIcon aria-label="Done" className="size-4" /> : step}
    </span>
  )
}
