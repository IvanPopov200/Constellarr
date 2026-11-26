import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import type { Resource, ServiceResult, SettingsDocument } from '@/components/settings-resources'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { SaveBar } from '@/components/ui/save-bar'

// The form for one settings page: Enter saves, the save bar appears only with unsaved changes, and leaving asks first.
export function SettingsForm({ doc, canWrite, children }: { doc: SettingsDocument; canWrite: boolean; children: ReactNode }) {
  return (
    <form
      onSubmit={(event: FormEvent) => {
        event.preventDefault()
        if (doc.dirty && !doc.saving) void doc.save()
      }}
    >
      <fieldset disabled={!canWrite} className="min-w-0">{children}</fieldset>
      {canWrite && (doc.dirty || doc.error) && (
        // The backdrop ends the page cleanly above the bar, and above the tab bar on phones.
        <div className="sticky bottom-[calc(64px+env(safe-area-inset-bottom))] z-20 mt-2 bg-background pt-2 pb-3 animate-in fade-in-0 slide-in-from-bottom-2 duration-200 motion-reduce:animate-none lg:bottom-0 lg:pb-4">
          <SaveBar
            dirty={doc.dirty}
            saving={doc.saving}
            disabled={doc.testing !== ''}
            status={doc.error ? <span className="text-destructive">{doc.error}</span> : <span className="truncate">Unsaved changes</span>}
            onDiscard={doc.discard}
            className={doc.error ? 'static' : 'static flex-nowrap'}
          />
        </div>
      )}
      <LeaveGuard doc={doc} active={canWrite && doc.dirty} />
    </form>
  )
}

// Hash navigation cannot be cancelled, so the previous address is restored and the move waits for a decision.
function LeaveGuard({ doc, active }: { doc: SettingsDocument; active: boolean }) {
  const [target, setTarget] = useState('')
  const leaving = useRef(false)
  const origin = useRef<Element | null>(null)
  const after = useRef<'origin' | 'error' | null>(null)

  useEffect(() => {
    leaving.current = false
    if (!active) return
    const current = window.location.href
    function unload(event: BeforeUnloadEvent) {
      event.preventDefault()
    }
    function navigate() {
      const next = window.location.href
      if (leaving.current || next === current) return
      window.history.replaceState(null, '', current)
      origin.current = document.activeElement
      setTarget(next)
    }
    // Capture runs before the router and page listeners (popstate fires first), so nothing switches underneath the dialog.
    window.addEventListener('beforeunload', unload)
    window.addEventListener('popstate', navigate, true)
    window.addEventListener('hashchange', navigate, true)
    return () => {
      window.removeEventListener('beforeunload', unload)
      window.removeEventListener('popstate', navigate, true)
      window.removeEventListener('hashchange', navigate, true)
    }
  }, [active])

  function go() {
    leaving.current = true
    window.location.href = target
  }

  // The dialog has no trigger, so once it closes focus returns to the link that started the move, or to a field that failed to save.
  useEffect(() => {
    if (target) return
    if (after.current === 'origin' && origin.current instanceof HTMLElement) origin.current.focus()
    if (after.current === 'error') doc.revealError()
    after.current = null
  }, [target, doc])

  function close(focus: 'origin' | 'error') {
    after.current = focus
    setTarget('')
  }

  return (
    <DialogShell
      open={Boolean(target)}
      onClose={() => close('origin')}
      size="sm"
      title="Leave without saving?"
      footer={
        <>
          <Button
            type="button"
            variant="ghost"
            className="mr-auto text-destructive hover:text-destructive"
            onClick={() => {
              doc.discard()
              go()
            }}
          >
            Discard changes
          </Button>
          <Button type="button" variant="outline" autoFocus onClick={() => close('origin')}>Keep editing</Button>
          <Button
            type="button"
            disabled={doc.saving}
            onClick={async () => {
              if (await doc.save()) go()
              else close('error')
            }}
          >
            {doc.saving && <Spinner className="text-current" />}
            Save
          </Button>
        </>
      }
    >
      <p className="text-[13.5px] leading-relaxed text-muted-foreground">This page has changes that are not saved yet.</p>
    </DialogShell>
  )
}

// Skeleton, load error with retry, or the controls once the resource has loaded.
export function Loaded<S, D>({ resource, rows = 2, children }: { resource: Resource<S, D>; rows?: number; children: (draft: D, saved: S) => ReactNode }) {
  if (resource.draft && resource.saved) return children(resource.draft, resource.saved)
  if (resource.error) return <ErrorNote onRetry={resource.reload}>{resource.error}</ErrorNote>
  return (
    <div aria-busy="true" className="grid gap-4 sm:grid-cols-2">
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className="space-y-2">
          <Skeleton className="h-3 w-24" />
          <Skeleton className="h-9 w-full" />
        </div>
      ))}
    </div>
  )
}

// Status and test button beside a service heading. Untested, configured services show no status at all.
// Only the service's own fields count as its edits, and "Save and test" saves just those.
export function ServiceStatus<S, D>({ doc, service, resource, fields, configured, optional = false, run }: {
  doc: SettingsDocument
  service: string
  resource: Resource<S, D>
  fields: (keyof D)[]
  configured: (saved: S) => boolean
  optional?: boolean
  run: () => Promise<Record<string, ServiceResult>>
}) {
  if (!resource.saved) return null
  const result = doc.results[service]
  const busy = doc.testing === service
  const dirty = resource.changed(fields)
  const ready = configured(resource.saved)
  return (
    <div className="flex items-center gap-3">
      {result ? (
        <StatusDot tone={result.ok ? 'success' : 'destructive'} className="text-muted-foreground">{result.ok ? 'Connected' : 'Failed'}</StatusDot>
      ) : (
        !ready && <StatusDot tone={optional ? 'neutral' : 'primary'} className="text-muted-foreground">{optional ? 'Off' : 'Not set up'}</StatusDot>
      )}
      {(ready || dirty) && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={doc.testing !== '' || doc.saving}
          onClick={() => doc.test(service, run, dirty ? () => resource.commit(fields) : undefined)}
          className="relative"
        >
          <span className={busy ? 'invisible' : undefined}>{dirty ? 'Save and test' : 'Test'}</span>
          {busy && <Spinner className="absolute text-current" />}
        </Button>
      )}
    </div>
  )
}

// The failure detail sits under the service's own fields.
export function ServiceError({ doc, service }: { doc: SettingsDocument; service: string }) {
  const result = doc.results[service]
  if (!result || result.ok) return null
  return <Callout tone="danger">{result.error || 'The connection failed. Check the address and credentials.'}</Callout>
}
