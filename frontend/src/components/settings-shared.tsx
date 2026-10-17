import { useState, type ReactNode } from 'react'
import { CheckIcon, EyeIcon, EyeOffIcon, FolderIcon, InfoIcon, PlusIcon, Trash2Icon, type LucideIcon } from 'lucide-react'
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
  { value: 'copy', label: 'Copy' },
  { value: 'hardlink', label: 'Hardlink' },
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

// Card header with an icon tile, title, one-line description, and an optional status on the right.
export function CardHeading({ icon, tone, title, description, action }: {
  icon: LucideIcon
  tone?: keyof typeof tileTones
  title: ReactNode
  description?: ReactNode
  action?: ReactNode
}) {
  return (
    <CardHeader>
      <div className="flex min-w-0 items-start gap-3">
        <IconTile icon={icon} tone={tone} />
        <div className="min-w-0">
          <CardTitle>{title}</CardTitle>
          {description && <CardDescription className="mt-0.5">{description}</CardDescription>}
        </div>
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
export function SecretField({ id, label, configured, value, onChange }: {
  id: string
  label: string
  configured: boolean
  value: string
  onChange: (value: string) => void
}) {
  const [visible, setVisible] = useState(false)
  return (
    <Field
      label={label}
      htmlFor={id}
      hint={configured ? 'A credential is saved. Enter a new value only to replace it.' : 'Stored on your server and never returned to the browser.'}
    >
      <div className="relative">
        <Input
          id={id}
          type={visible ? 'text' : 'password'}
          value={value}
          autoComplete="new-password"
          placeholder={configured ? 'Saved credential (leave blank to keep)' : `Enter ${label}`}
          className="pr-11"
          onChange={(event) => onChange(event.target.value)}
        />
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="absolute top-0.5 right-1"
          aria-label={`${visible ? 'Hide' : 'Show'} ${label.toLowerCase()}`}
          aria-pressed={visible}
          onClick={() => setVisible((current) => !current)}
        >
          {visible ? <EyeOffIcon /> : <EyeIcon />}
        </Button>
      </div>
    </Field>
  )
}

type Root = { id: string; path: string }

// Root folders as rows with a mono path that stays on one line; the full path is in the tooltip.
export function RootFolders({ label, folders, placeholder, addLabel = 'Add folder', empty, onChange }: {
  label: string
  folders: Root[]
  placeholder: string
  addLabel?: string
  empty: string
  onChange: (next: Root[]) => void
}) {
  return (
    <div className="space-y-3">
      {folders.length === 0 ? (
        <p className="rounded-lg border border-dashed border-border-strong px-3 py-4 text-center text-[13px] text-muted-foreground">{empty}</p>
      ) : (
        <ul className="well divide-y divide-border">
          {folders.map((root, index) => (
            <li key={`${root.id || 'new'}-${index}`} className="flex items-center gap-2 py-1 pr-1 pl-3">
              <FolderIcon aria-hidden="true" className="size-4 shrink-0 text-faint-foreground" />
              <Input
                value={root.path}
                title={root.path}
                aria-label={`${label} ${index + 1} path`}
                placeholder={placeholder}
                className="h-8 truncate border-transparent bg-transparent font-mono text-xs shadow-none"
                onChange={(event) => onChange(folders.map((item, itemIndex) => (itemIndex === index ? { ...item, path: event.target.value } : item)))}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={`Remove ${label.toLowerCase()} ${root.path || index + 1}`}
                onClick={() => onChange(folders.filter((_, itemIndex) => itemIndex !== index))}
              >
                <Trash2Icon />
              </Button>
            </li>
          ))}
        </ul>
      )}
      <Button type="button" variant="outline" size="sm" onClick={() => onChange([...folders, { id: '', path: '' }])}>
        <PlusIcon data-icon="inline-start" />
        {addLabel}
      </Button>
    </div>
  )
}

export function NamingTokens({ tokens }: { tokens: { token: string; label: string }[] }) {
  return (
    <Disclosure title="Naming tokens" description="Placeholders you can use in the templates above." icon={InfoIcon}>
      <ul className="grid gap-x-6 gap-y-1.5 text-[13px] text-muted-foreground sm:grid-cols-2">
        {tokens.map((token) => (
          <li key={token.token} className="flex items-baseline gap-2">
            <code className="shrink-0 text-foreground">{token.token}</code>
            <span className="min-w-0 truncate">{token.label}</span>
          </li>
        ))}
      </ul>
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
