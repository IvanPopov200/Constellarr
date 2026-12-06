import { useState, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Callout } from '@/components/ui/feedback'
import { PosterCard } from '@/components/ui/media'
import { StatusLabel } from '@/components/ui/status'
import { errorMessage } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import type { Album } from '@/lib/music-api'
import { albumCover, albumState } from '@/components/music-shared'

// Missing stays off the art wall; the Wanted tab already counts those albums.
export function AlbumTile({ album, subtitle, onOpen }: { album: Album; subtitle: ReactNode; onOpen: () => void }) {
  const state = albumState(album)
  return (
    <PosterCard
      square
      kind="music"
      title={album.title}
      poster={albumCover(album)}
      onOpen={onOpen}
      owned={album.size > 0}
      progress={state?.live ? { value: null, label: `${state.label} ${album.title}` } : undefined}
      meta={<span className="truncate">{subtitle}</span>}
      footer={state && !state.live && !state.missing && <StatusLabel state={state} className="-mt-1 flex text-xs" />}
    />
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
          <Button variant={destructive ? 'destructive' : 'default'} busy={busy} onClick={() => void confirm()} autoFocus={!destructive}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {children}
      {error && <p role="alert" className="text-[13px] text-destructive">{error}</p>}
    </DialogShell>
  )
}

// Explains a failed provider search and offers the fix: setup for missing configuration, retry otherwise; the message names the cause.
export function SourceError({ service, message, onRetry }: { service: string; message: string; onRetry?: () => void }) {
  const { can } = useAuth()
  const needsSetup = /not configured/i.test(message)
  return (
    <Callout
      tone="danger"
      title={needsSetup ? `${service} isn’t set up` : `Couldn’t search ${service}`}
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
