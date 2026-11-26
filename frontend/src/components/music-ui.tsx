import { useState, type ComponentProps, type ReactNode } from 'react'
import { DropdownMenu } from 'radix-ui'
import { EllipsisIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, Spinner } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import type { Album } from '@/lib/music-api'
import { albumCover, albumState, toneText, type AlbumState } from '@/components/music-shared'

export function StateLabel({ state, className }: { state: AlbumState; className?: string }) {
  return (
    <span className={cn('inline-flex min-w-0 items-center gap-1.5', toneText[state.tone], className)}>
      {state.live && <span aria-hidden="true" className="size-1.5 shrink-0 animate-breathe rounded-full bg-current" />}
      <span className="truncate">{state.label}</span>
    </span>
  )
}

export function AlbumTile({ album, subtitle, onOpen }: { album: Album; subtitle: ReactNode; onOpen: () => void }) {
  const state = albumState(album)
  return (
    <PosterCard
      square
      kind="music"
      title={album.title}
      poster={albumCover(album)}
      onOpen={onOpen}
      progress={state?.live ? { value: null, label: `${state.label} ${album.title}` } : undefined}
      meta={<span className="truncate">{subtitle}</span>}
      footer={state && !state.live && <StateLabel state={state} className="-mt-1 flex text-xs" />}
    />
  )
}

const initials = (name: string) =>
  name
    .split(/\s+/)
    .filter((word) => /\p{L}|\d/u.test(word[0] ?? ''))
    .slice(0, 2)
    .map((word) => word[0].toUpperCase())
    .join('')

// Circular artist artwork; the initials stay underneath until the cover loads or when it is missing.
export function ArtistAvatar({ name, src, className }: { name: string; src: string | null; className?: string }) {
  const [loaded, setLoaded] = useState<string | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  return (
    <div className={cn('@container relative grid aspect-square shrink-0 place-items-center overflow-hidden rounded-full bg-raised ring-1 ring-foreground/[0.06]', className)}>
      <span aria-hidden="true" className="text-[30cqw] font-semibold tracking-[-0.02em] text-faint-foreground">{initials(name)}</span>
      {src && failed !== src && (
        <img
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          onLoad={() => setLoaded(src)}
          onError={() => setFailed(src)}
          className={cn('absolute inset-0 size-full object-cover transition-opacity duration-300', loaded === src ? 'opacity-100' : 'opacity-0')}
        />
      )}
    </div>
  )
}

// Keeps its width while busy: the label turns invisible and a spinner sits on top.
export function BusyButton({ busy = false, disabled, children, className, ...props }: ComponentProps<typeof Button> & { busy?: boolean }) {
  return (
    <Button {...props} disabled={busy || disabled} aria-busy={busy || undefined} className={cn('aria-busy:opacity-100', className)}>
      <span className={cn('contents', busy && 'invisible')}>{children}</span>
      {busy && <Spinner className="absolute inset-0 m-auto text-current" />}
    </Button>
  )
}

export type MenuItem = { label: string; onSelect: () => void; disabled?: boolean; destructive?: boolean }

export function MusicMenu({ label, items, className }: { label: string; items: MenuItem[]; className?: string }) {
  return (
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger asChild>
        <Button variant="outline" size="icon" aria-label={label} className={className}>
          <EllipsisIcon />
        </Button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={6}
          collisionPadding={12}
          className="z-50 min-w-52 rounded-xl border border-border bg-popover p-1 shadow-overlay outline-none duration-150 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-[0.97] motion-reduce:animate-none"
        >
          {items.map((item) => (
            <DropdownMenu.Item
              key={item.label}
              disabled={item.disabled}
              onSelect={item.onSelect}
              className={cn(
                'flex h-9 cursor-default items-center rounded-lg px-3 text-[13.5px] outline-none select-none data-[disabled]:opacity-40 data-[highlighted]:bg-foreground/[0.08] pointer-coarse:h-11',
                item.destructive && 'text-destructive',
              )}
            >
              {item.label}
            </DropdownMenu.Item>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  )
}

// Controlled confirmation that can carry extra controls; it stays open with the error when the action fails.
export function MusicConfirm({
  title,
  description,
  confirmLabel,
  destructive = true,
  onConfirm,
  onClose,
  children,
}: {
  title: string
  description: ReactNode
  confirmLabel: string
  destructive?: boolean
  onConfirm: () => Promise<unknown>
  onClose: () => void
  children?: ReactNode
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const confirm = async () => {
    setBusy(true)
    setError('')
    try {
      await onConfirm()
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }
  return (
    <DialogShell
      open
      size="sm"
      title={title}
      description={description}
      onClose={() => !busy && onClose()}
      bodyClassName={children || error ? 'flex flex-col gap-4' : 'p-0'}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose} autoFocus={destructive}>
            Cancel
          </Button>
          <BusyButton variant={destructive ? 'destructive' : 'default'} busy={busy} onClick={() => void confirm()} autoFocus={!destructive}>
            {confirmLabel}
          </BusyButton>
        </>
      }
    >
      {children}
      {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
    </DialogShell>
  )
}

// Explains a failed provider call and offers the fix: setup for missing configuration, retry otherwise.
export function SourceError({ service, message, onRetry }: { service: string; message: string; onRetry?: () => void }) {
  const { can } = useAuth()
  const needsSetup = /not configured/i.test(message)
  return (
    <Callout
      tone="danger"
      title={needsSetup ? `${service} isn’t set up` : `Couldn’t reach ${service}`}
      action={
        needsSetup ? (
          can(accessPermissions.settingsRead) && (
            <Button asChild size="sm" variant="outline">
              <a href="#connections">Open connections</a>
            </Button>
          )
        ) : (
          onRetry && (
            <Button size="sm" variant="outline" onClick={onRetry}>
              Try again
            </Button>
          )
        )
      }
    >
      {message}
    </Callout>
  )
}
