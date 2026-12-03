import { useState } from 'react'
import type { FormEvent } from 'react'
import { Switch } from '@/components/ui/checkbox'
import { Callout, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { NumberInput } from '@/components/ui/number-input'
import { SaveBar } from '@/components/ui/save-bar'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { errorMessage, kibPerSecondToMib, mibPerSecondToKib } from '@/lib/api'
import { torrentsApi, type TorrentSettings } from '@/lib/torrents-api'
import { usePoll } from '@/lib/use-downloads'
import { zeroLimitHint } from '@/components/torrents-shared'
import { TorrentSourceSettings, type TorrentSourceSettingsProps } from '@/components/torrent-source-settings'
import { SeedTimeInput } from '@/components/torrents-seed-time'

type Draft = {
  listenPort: number | null
  maxActiveJobs: number | null
  dhtEnabled: boolean
  pexEnabled: boolean
  uploadMib: number | null
  seedRatioLimit: number | null
  seedTimeLimitMinutes: number | null
  privateSeedRatioLimit: number | null
  privateSeedTimeLimitMinutes: number | null
}

const draftOf = (settings: TorrentSettings): Draft => ({
  listenPort: settings.listenPort,
  maxActiveJobs: settings.maxActiveJobs,
  dhtEnabled: settings.dhtEnabled,
  pexEnabled: settings.pexEnabled,
  uploadMib: settings.uploadLimitKBps > 0 ? Number(kibPerSecondToMib(settings.uploadLimitKBps).toFixed(2)) : null,
  seedRatioLimit: settings.seedRatioLimit,
  seedTimeLimitMinutes: settings.seedTimeLimitMinutes,
  privateSeedRatioLimit: settings.privateSeedRatioLimit,
  privateSeedTimeLimitMinutes: settings.privateSeedTimeLimitMinutes,
})

const same = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b)

export function TorrentSettingsCard({ sources, sourcesError, canWrite, onSourcesChanged }: TorrentSourceSettingsProps) {
  const settings = usePoll(torrentsApi.settings, () => 30_000)
  const [base, setBase] = useState<TorrentSettings | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [attempted, setAttempted] = useState(false)
  const [saving, setSaving] = useState(false)
  const dirty = Boolean(base && draft && !same(draft, draftOf(base)))
  // Adopt fresh server values unless the form holds unsaved edits.
  if (settings.data && settings.data !== base) {
    setBase(settings.data)
    if (!dirty) setDraft(draftOf(settings.data))
  }

  const issues = draft && {
    listenPort: draft.listenPort === null || draft.listenPort < 1 || draft.listenPort > 65535 ? 'Enter a port from 1 to 65535.' : undefined,
    maxActiveJobs: draft.maxActiveJobs === null || draft.maxActiveJobs < 1 ? 'Enter at least 1.' : undefined,
    privateSeedRatioLimit: draft.privateSeedRatioLimit === null ? 'Enter a ratio, 0 or more.' : undefined,
    privateSeedTimeLimitMinutes: draft.privateSeedTimeLimitMinutes === null ? 'Enter a time, 0 or more.' : undefined,
  }
  const shown = attempted ? issues : null

  const patch = (changes: Partial<Draft>) => setDraft((current) => current && { ...current, ...changes })

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft || !base) return
    setAttempted(true)
    if (issues && Object.values(issues).some(Boolean)) return
    setSaving(true)
    try {
      const saved = await torrentsApi.saveSettings({
        listenPort: draft.listenPort ?? base.listenPort,
        maxActiveJobs: draft.maxActiveJobs ?? base.maxActiveJobs,
        dhtEnabled: draft.dhtEnabled,
        pexEnabled: draft.pexEnabled,
        downloadLimitKBps: base.downloadLimitKBps,
        uploadLimitKBps: draft.uploadMib ? mibPerSecondToKib(draft.uploadMib) : 0,
        seedRatioLimit: draft.seedRatioLimit ?? 0,
        seedTimeLimitMinutes: draft.seedTimeLimitMinutes ?? 0,
        privateSeedRatioLimit: draft.privateSeedRatioLimit ?? base.privateSeedRatioLimit,
        privateSeedTimeLimitMinutes: draft.privateSeedTimeLimitMinutes ?? base.privateSeedTimeLimitMinutes,
      })
      // The poll keeps the pre-save values until its next run; replacing them stops the form reverting.
      settings.setData(saved)
      setBase(saved)
      setDraft(draftOf(saved))
      setAttempted(false)
      toast(saved.restartRequired ? 'Saved. Restart the server to apply the port or peer discovery change.' : 'Torrent settings saved', { tone: 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setSaving(false)
    }
  }

  return (
    <div>
      <form onSubmit={save}>
        {base?.restartRequired && (
          <Callout tone="warning" className="mb-4">
            Restart the server to apply the new port or peer discovery setting.
          </Callout>
        )}
        {!draft ? (
          settings.error ? <ErrorNote onRetry={settings.refresh}>Could not load torrent settings. {settings.error}</ErrorNote> : <SkeletonRows rows={3} />
        ) : (
          <fieldset disabled={!canWrite} className="min-w-0">
            <SettingsSection title="Connections" description="The upload limit covers every torrent. Download caps and schedules are shared with Usenet under Speed & schedule.">
              {base?.directory && (
                <p className="text-[13px] text-muted-foreground">
                  Saves to <span className="font-mono text-xs break-all text-foreground/90">{base.directory}</span>
                </p>
              )}
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="Listening port" hint="Applies after a restart." error={shown?.listenPort}>
                  <NumberInput value={draft.listenPort} onChange={(listenPort) => patch({ listenPort })} min={1} max={65535} step={1} />
                </Field>
                <Field label="Downloads at once" hint="Seeding torrents do not count." error={shown?.maxActiveJobs}>
                  <NumberInput value={draft.maxActiveJobs} onChange={(maxActiveJobs) => patch({ maxActiveJobs })} min={1} max={20} step={1} />
                </Field>
                <Field label="Upload limit" hint="Empty means no limit.">
                  <NumberInput value={draft.uploadMib} onChange={(uploadMib) => patch({ uploadMib })} min={0} step={0.1} suffix="MB/s" />
                </Field>
              </div>
              <Switch label="DHT" description="Find peers without a tracker." checked={draft.dhtEnabled} onChange={(dhtEnabled) => patch({ dhtEnabled })} />
              <Switch label="Peer exchange" description="Learn about peers from connected peers." checked={draft.pexEnabled} onChange={(pexEnabled) => patch({ pexEnabled })} />
            </SettingsSection>
            <SettingsSection title="Public torrents" description="Public torrents stop seeding at whichever limit they reach first. With both at 0, seeding stops when the download finishes.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Stop at ratio" hint={zeroLimitHint.either}>
                  <NumberInput value={draft.seedRatioLimit} onChange={(seedRatioLimit) => patch({ seedRatioLimit })} min={0} step={0.1} />
                </Field>
                <Field label="Or after" hint={zeroLimitHint.either}>
                  <SeedTimeInput minutes={draft.seedTimeLimitMinutes} onChange={(seedTimeLimitMinutes) => patch({ seedTimeLimitMinutes })} />
                </Field>
              </div>
            </SettingsSection>
            <SettingsSection title="Private trackers" description="Private torrents seed until both are reached, so a quick ratio never ends seeding early. Sources and single torrents can override this.">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Seed until ratio" hint={zeroLimitHint.both} error={shown?.privateSeedRatioLimit}>
                  <NumberInput value={draft.privateSeedRatioLimit} onChange={(privateSeedRatioLimit) => patch({ privateSeedRatioLimit })} min={0} step={0.1} />
                </Field>
                <Field label="And at least" hint="Trackers often ask for 3 to 14 days." error={shown?.privateSeedTimeLimitMinutes}>
                  <SeedTimeInput minutes={draft.privateSeedTimeLimitMinutes} onChange={(privateSeedTimeLimitMinutes) => patch({ privateSeedTimeLimitMinutes })} preferDays />
                </Field>
              </div>
              {draft.privateSeedRatioLimit === 0 && draft.privateSeedTimeLimitMinutes === 0 && (
                <Callout tone="warning">Private torrents will stop seeding as soon as they finish, which most trackers count as a hit-and-run.</Callout>
              )}
            </SettingsSection>
          </fieldset>
        )}
        {canWrite && dirty && <SaveBar dirty saving={saving} onDiscard={() => base && setDraft(draftOf(base))} saveLabel="Save settings" className="mb-2" />}
      </form>

      <TorrentSourceSettings sources={sources} sourcesError={sourcesError} canWrite={canWrite} onSourcesChanged={onSourcesChanged} />
    </div>
  )
}
