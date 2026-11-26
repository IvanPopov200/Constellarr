import type * as React from 'react'
import { cn } from 'cn'
import { Spinner } from '@/components/ui/feedback'
import { mediaStyles } from '@/components/requests-media'
import { mediaTypeLabel, type DisplayState, type MediaType, type Tone } from '@/lib/discovery-api'

const tones: Record<Tone, string> = {
  neutral: 'text-muted-foreground',
  faint: 'text-faint-foreground',
  signal: 'text-signal',
  info: 'text-info',
  success: 'text-success',
  destructive: 'text-destructive',
}

// Status as quiet text; states that need attention or are live get a dot in their tone.
export function StatusLabel({ state, className }: { state: DisplayState; className?: string }) {
  const dotted = state.tone !== 'neutral' && state.tone !== 'faint'
  return (
    <span className={cn('figures inline-flex items-center gap-1.5 text-[12.5px] font-medium whitespace-nowrap', tones[state.tone], className)}>
      {dotted && <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full bg-current', state.live && 'animate-pulse motion-reduce:animate-none')} />}
      {state.label}
    </span>
  )
}

// The media kind as a small hue dot and its name, so mixed lists stay scannable without coloured badges.
export function MediaKind({ type, label = mediaTypeLabel(type), className }: { type: MediaType; label?: string; className?: string }) {
  return (
    <span className={cn('inline-flex min-w-0 items-center gap-1.5', className)}>
      <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full', mediaStyles[type].dot)} />
      <span className="truncate">{label}</span>
    </span>
  )
}

// Keeps a button's width while its action runs by overlaying the spinner on the hidden label.
export function BusyLabel({ busy, children }: { busy: boolean; children: React.ReactNode }) {
  return (
    <>
      {busy && <Spinner className="absolute text-current" />}
      <span className={cn('inline-flex items-center gap-[inherit]', busy && 'invisible')}>{children}</span>
    </>
  )
}

export function MediaBadge({ type, className }: { type: MediaType; className?: string }) {
  const { icon: Icon, text } = mediaStyles[type]
  return (
    <span className={cn('inline-flex items-center gap-1 text-xs font-semibold', text, className)}>
      <Icon aria-hidden="true" className="size-3.5" />
      {mediaTypeLabel(type)}
    </span>
  )
}
