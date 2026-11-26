import { useState } from 'react'
import type { DragEvent, FormEvent } from 'react'
import { UploadIcon } from 'lucide-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { DialogShell } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { torrentsApi, type TorrentAddInput, type TorrentJob } from '@/lib/torrents-api'
import { fileToBase64, magnetIsValid, torrentName } from '@/components/torrents-shared'

// Paste a magnet, pick a .torrent file, or drop one anywhere on the dialog.
export function AddTorrentDialog({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: (job: TorrentJob) => void }) {
  const [magnet, setMagnet] = useState('')
  const [magnetError, setMagnetError] = useState<string | null>(null)
  const [fileError, setFileError] = useState<string | null>(null)
  const [busy, setBusy] = useState<'magnet' | 'file' | null>(null)
  const [dragging, setDragging] = useState(false)

  const close = () => {
    if (busy) return
    setMagnet('')
    setMagnetError(null)
    setFileError(null)
    setDragging(false)
    onClose()
  }

  const add = async (kind: 'magnet' | 'file', input: () => Promise<TorrentAddInput>) => {
    const setError = kind === 'magnet' ? setMagnetError : setFileError
    setBusy(kind)
    setMagnetError(null)
    setFileError(null)
    try {
      const job = await torrentsApi.add(await input())
      onAdded(job)
      toast(`Added ${torrentName(job)}`, { tone: 'success' })
      setMagnet('')
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(null)
    }
  }

  const addFile = (file: File | undefined) => {
    if (!file) return
    if (!/\.torrent$/i.test(file.name)) return setFileError(`${file.name} is not a .torrent file.`)
    void add('file', async () => ({ torrent: await fileToBase64(file), filename: file.name }))
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!magnetIsValid(magnet)) return setMagnetError('That is not a magnet link. It starts with magnet:?xt=urn:btih:')
    void add('magnet', async () => ({ magnet: magnet.trim() }))
  }

  const drop = (event: DragEvent) => {
    event.preventDefault()
    setDragging(false)
    addFile(event.dataTransfer.files[0])
  }

  return (
    <DialogShell
      open={open}
      onClose={close}
      size="sm"
      title="Add torrent"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={close} disabled={busy !== null}>
            Cancel
          </Button>
          <Button type="submit" form="add-torrent" disabled={busy !== null || !magnet.trim()}>
            {busy === 'magnet' && <Spinner className="text-current" />}
            Add magnet
          </Button>
        </>
      }
    >
      <form
        id="add-torrent"
        onSubmit={submit}
        onDragOver={(event) => {
          event.preventDefault()
          setDragging(true)
        }}
        onDragLeave={(event) => !event.currentTarget.contains(event.relatedTarget as Node | null) && setDragging(false)}
        onDrop={drop}
        className={cn('-m-2 space-y-5 rounded-xl p-2 transition-colors duration-150', dragging && 'bg-signal/[0.06] ring-1 ring-signal/50')}
      >
        <Field label="Magnet link" error={magnetError}>
          <Input
            autoFocus
            value={magnet}
            onChange={(event) => {
              setMagnet(event.target.value)
              setMagnetError(null)
            }}
            placeholder="magnet:?xt=urn:btih:…"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <div className="border-t border-border pt-5">
          <div className="flex items-center gap-3">
            <Button asChild variant="outline" size="sm" className={cn('cursor-pointer has-focus-visible:ring-2 has-focus-visible:ring-ring has-focus-visible:ring-offset-2 has-focus-visible:ring-offset-background', busy !== null && 'pointer-events-none opacity-40')}>
              <label>
                {busy === 'file' ? <Spinner className="text-current" /> : <UploadIcon data-icon="inline-start" aria-hidden="true" />}
                Choose .torrent file
                <input
                  type="file"
                  accept=".torrent,application/x-bittorrent"
                  className="sr-only"
                  disabled={busy !== null}
                  onChange={(event) => {
                    addFile(event.target.files?.[0])
                    event.target.value = ''
                  }}
                />
              </label>
            </Button>
            <span className="text-[13px] text-muted-foreground">or drop one here</span>
          </div>
          {fileError && (
            <p role="alert" className="mt-2 text-xs font-medium text-destructive [overflow-wrap:anywhere]">
              {fileError}
            </p>
          )}
        </div>
      </form>
    </DialogShell>
  )
}
