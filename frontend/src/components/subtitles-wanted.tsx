import { useState } from 'react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { List } from '@/components/ui/list'
import { TitleSubtitleDialog } from '@/components/subtitles-detail'
import { Thumb, VideoRow, plural, variantText } from '@/components/subtitles-ui'
import { useAuth } from '@/lib/auth-context'
import { relativeTime, subtitlesApi, type SubtitleWantedTitle } from '@/lib/subtitles-api'
import { usePoll } from '@/lib/use-downloads'

const pageSize = 50
const topics = ['subtitles']

// Loads titles of one kind that miss wanted languages; every shown page reloads when subtitle work changes.
// eslint-disable-next-line react-refresh/only-export-components -- this hook also supplies the tab count
export function useWantedSubtitles(kind: 'movie' | 'episode', enabled: boolean) {
  const [pages, setPages] = useState(1)
  const poll = usePoll(
    async (signal) => {
      const results = await Promise.all(Array.from({ length: pages }, (_, page) => subtitlesApi.wanted({ kind, limit: pageSize, offset: page * pageSize }, signal)))
      return { total: results[0].total, items: results.flatMap((result) => result.items) }
    },
    () => 60_000,
    enabled,
    topics,
  )
  return {
    ...poll,
    total: poll.data?.total ?? 0,
    more: () => {
      setPages(pages + 1)
      poll.refresh()
    },
  }
}

export type WantedSubtitles = ReturnType<typeof useWantedSubtitles>

// Movies stand alone; episodes, which arrive in series order, gather under their series.
function groupBySeries(items: SubtitleWantedTitle[]) {
  const groups = new Map<string, SubtitleWantedTitle[]>()
  for (const item of items) {
    const key = item.video.kind === 'episode' ? `series:${item.video.seriesId}` : `movie:${item.video.id}`
    const group = groups.get(key)
    if (group) group.push(item)
    else groups.set(key, [item])
  }
  return [...groups]
}

// The whole row opens Find; this label says so and lights up with the row.
const findLabel = (
  <span className="inline-flex h-7 items-center rounded-md px-2.5 text-muted-foreground transition-colors duration-150 group-hover:bg-foreground/[0.06] group-hover:text-foreground">Find</span>
)

export function WantedSubtitlesList({ wanted }: { wanted: WantedSubtitles }) {
  const canWrite = useAuth().can('subtitles.write')
  const [target, setTarget] = useState<{ kind: string; id: string } | null>(null)
  const items = wanted.data?.items

  if (!items) return wanted.error ? <ErrorNote onRetry={wanted.refresh}>Could not load missing subtitles. {wanted.error}</ErrorNote> : <SkeletonRows rows={6} label="Loading missing subtitles" />
  return (
    <div className="flex flex-col gap-4">
      {wanted.error && <ErrorNote onRetry={wanted.refresh}>Could not refresh missing subtitles. {wanted.error}</ErrorNote>}
      {items.length === 0 ? (
        <EmptyState compact title="No subtitles missing" description="Every file has the languages its movie or series asks for." />
      ) : (
        <List>
          {groupBySeries(items).map(([key, group]) => {
            const series = group[0].video.kind === 'episode'
            const rows = group.map(({ video, wanted: missing }) => {
              const next = missing.map((row) => row.nextAttemptAt).filter(Boolean).sort()[0]
              const failure = missing.find((row) => row.error)?.error
              return (
                <VideoRow
                  key={`${video.kind}:${video.id}`}
                  className={cn('group', series && 'min-h-12')}
                  leading={series ? <span aria-hidden="true" className="w-8 shrink-0" /> : <Thumb video={video} />}
                  title={video.title}
                  meta={
                    <>
                      {missing.map(variantText).join(', ')}
                      {failure ? <span className="text-destructive"> · Failed: {failure}</span> : next && ` · next try ${relativeTime(next)}`}
                    </>
                  }
                  status={canWrite && findLabel}
                  onClick={() => setTarget(video)}
                />
              )
            })
            if (!series) return rows
            return [
              <li key={key} className="flex min-h-14 items-center gap-3 px-4 pt-3 pb-1">
                <Thumb video={group[0].video} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13.5px] font-medium">{group[0].video.seriesTitle}</span>
                  <span className="figures mt-0.5 block text-[12.5px] text-muted-foreground">{plural(group.length, 'episode')}</span>
                </span>
              </li>,
              ...rows,
            ]
          })}
        </List>
      )}
      {items.length < wanted.total && (
        <Button variant="ghost" size="sm" className="w-full" onClick={wanted.more}>
          Show {Math.min(pageSize, wanted.total - items.length)} more
        </Button>
      )}
      <TitleSubtitleDialog target={target && { ...target, mode: 'search' }} onClose={() => setTarget(null)} onChanged={wanted.refresh} />
    </div>
  )
}
