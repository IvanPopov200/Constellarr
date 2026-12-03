import { useEffect, useState, type ComponentProps } from 'react'
import { ArrowUpIcon, ChevronRightIcon, FolderIcon, FolderOpenIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { errorMessage, request } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'

type Listing = { path: string; parent: string; folders: string[]; truncated: boolean }
type Result = { kind: 'ready'; listing: Listing } | { kind: 'error'; message: string }

type Props = Omit<ComponentProps<typeof Input>, 'value' | 'onChange' | 'type'> & {
  label: string
  value: string
  onChange: (path: string) => void
  onCommit?: (path: string) => void
}

export function FolderPicker({ label, value, onChange, onCommit, onBlur, disabled, ...props }: Props) {
  const { user } = useAuth()
  const [open, setOpen] = useState(false)
  const [path, setPath] = useState('')
  return (
    <div className="flex min-w-0 flex-1 items-center gap-1">
      <Input {...props} disabled={disabled} aria-label={label} spellCheck={false} value={value} onChange={event => onChange(event.target.value)} onBlur={event => { onBlur?.(event); onCommit?.(event.currentTarget.value) }} />
      {user?.roles.includes('admin') && (
        <Button type="button" variant="outline" size="sm" disabled={disabled} aria-label={`Browse ${label}`} onClick={() => { setPath(value.startsWith('/') ? value : ''); setOpen(true) }}>
          <FolderOpenIcon />Browse
        </Button>
      )}
      <DialogShell open={open} onClose={() => setOpen(false)} title={`Choose ${label}`} description="Browse folders visible to the Constellarr server." size="sm">
        {open && <Directory key={path} path={path} navigate={setPath} choose={folder => { onChange(folder); onCommit?.(folder); setOpen(false) }} />}
      </DialogShell>
    </div>
  )
}

function Directory({ path, navigate, choose }: { path: string; navigate: (path: string) => void; choose: (path: string) => void }) {
  const [result, setResult] = useState<Result>()
  useEffect(() => {
    const controller = new AbortController()
    request<Listing>(`/storage/folders?path=${encodeURIComponent(path)}`, { signal: controller.signal }).then(
      listing => { if (!controller.signal.aborted) setResult({ kind: 'ready', listing }) },
      cause => { if (!controller.signal.aborted) setResult({ kind: 'error', message: errorMessage(cause) }) },
    )
    return () => controller.abort()
  }, [path])
  if (!result) return <p role="status" className="text-sm text-muted-foreground">Loading folders…</p>
  if (result.kind === 'error') return (
    <div className="space-y-3">
      <p role="alert" className="text-sm text-destructive">{result.message}</p>
      {path !== '/' && <Button type="button" variant="outline" onClick={() => navigate('/')}>Browse from /</Button>}
    </div>
  )
  const { listing } = result
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-2">
        {listing.parent && <Button type="button" size="icon-sm" variant="outline" aria-label="Parent folder" onClick={() => navigate(listing.parent)}><ArrowUpIcon /></Button>}
        <p aria-live="polite" className="min-w-0 break-all font-mono text-sm">{listing.path}</p>
      </div>
      {listing.folders.length > 0 ? (
        <ul className="max-h-[40dvh] divide-y divide-border overflow-y-auto rounded-lg border">
          {listing.folders.map(folder => (
            <li key={folder}><button type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted focus-visible:bg-muted" onClick={() => navigate(`${listing.path.endsWith('/') ? listing.path : listing.path + '/'}${folder}`)}>
              <FolderIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 break-all">{folder}</span><ChevronRightIcon aria-hidden="true" className="size-4 shrink-0" />
            </button></li>
          ))}
        </ul>
      ) : <p className="text-sm text-muted-foreground">No subfolders.</p>}
      {listing.truncated && <p className="text-sm text-muted-foreground">Showing 1,000 folders. You can also enter a path directly.</p>}
      <Button type="button" disabled={!listing.parent} onClick={() => choose(listing.path)}>Use this folder</Button>
    </div>
  )
}
