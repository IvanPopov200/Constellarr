import { useEffect, useState } from 'react'
import { ExternalLinkIcon, LoaderCircleIcon, RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Callout, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge } from '@/lib/format'
import { operationsApi, updatesChanged, type UpdateChannel, type Updates } from '@/lib/operations-api'

const channels: { value: UpdateChannel; label: string }[] = [
  { value: 'stable', label: 'Stable' },
  { value: 'nightly', label: 'Nightly' },
]

export function UpdatesPanel() {
  const { can } = useAuth()
  const [updates, setUpdates] = useState<Updates | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .updates(controller.signal)
      .then((next) => {
        setUpdates(next)
        setError('')
      })
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt])

  async function act(run: () => Promise<Updates>) {
    setBusy(true)
    try {
      const next = await run()
      setUpdates(next)
      window.dispatchEvent(new CustomEvent(updatesChanged, { detail: next.updateAvailable }))
    } catch (cause) {
      toast(`Couldn't update the release check. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  if (!updates) return error ? <ErrorNote onRetry={() => setAttempt((value) => value + 1)}>{error}</ErrorNote> : <SkeletonRows rows={3} />
  const { latest } = updates
  return (
    <div className="flex flex-col gap-8">
      <section className="space-y-3">
        <SectionHeader
          title="Release channel"
          description="Stable follows full releases only; nightly also follows pre-releases."
          action={
            can('settings.write') ? (
              <Segmented label="Release channel" options={channels} value={updates.channel} onChange={(channel) => void act(() => operationsApi.saveUpdateChannel(channel))} />
            ) : (
              <span className="text-[13px] text-muted-foreground">{updates.channel === 'stable' ? 'Stable' : 'Nightly'}</span>
            )
          }
        />
        <dl className="divide-y divide-border border-y border-border">
          <MetaRow label="Running">{updates.currentVersion}</MetaRow>
          <MetaRow label="Latest">
            {latest ? (
              <>
                {latest.version}
                <span className="text-muted-foreground"> · released {new Date(latest.publishedAt).toLocaleDateString()}</span>
              </>
            ) : (
              <span className="text-muted-foreground">{updates.checkedAt ? 'No release on this channel yet' : 'Not checked yet'}</span>
            )}
          </MetaRow>
          <MetaRow label="Checked">
            <span className="flex flex-wrap items-center justify-between gap-2">
              {updates.checkedAt ? formatAge(updates.checkedAt) : 'Never'}
              {can('settings.write') && (
                <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act(operationsApi.checkUpdates)}>
                  {busy ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <RefreshCwIcon data-icon="inline-start" />}
                  Check now
                </Button>
              )}
            </span>
          </MetaRow>
        </dl>
        {updates.message && <Callout tone="warning" live>{updates.message}</Callout>}
        {latest && !updates.message && (
          <Callout tone={updates.updateAvailable ? 'info' : 'success'} live>
            {updates.updateAvailable ? `Constellarr ${latest.version} is available.` : 'You are running the latest release on this channel.'}
          </Callout>
        )}
      </section>
      {latest && (
        <section className="space-y-3">
          <SectionHeader
            title={latest.name || latest.version}
            description={`${latest.prerelease ? 'Pre-release' : 'Release'} published ${new Date(latest.publishedAt).toLocaleString()}`}
            action={
              <a href={latest.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-[13px] font-medium text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
                View release
                <ExternalLinkIcon aria-hidden="true" className="size-3.5" />
              </a>
            }
          />
          <div className="max-h-[28rem] overflow-y-auto rounded-xl border border-border bg-card p-4 text-[13px] leading-relaxed break-words whitespace-pre-wrap text-foreground/90">
            {latest.notes || 'This release has no notes.'}
          </div>
        </section>
      )}
    </div>
  )
}
