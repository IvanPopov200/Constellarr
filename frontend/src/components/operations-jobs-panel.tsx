import { useCallback, useEffect, useState } from 'react'
import { LoaderCircleIcon, PlayIcon } from 'lucide-react'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { toast } from '@/components/ui/toast'
import { useAuth } from '@/lib/auth-context'
import { errorMessage } from '@/lib/api'
import { formatAge, formatUntil } from '@/lib/format'
import { operationsApi, type Job, type JobRun } from '@/lib/operations-api'

function every(seconds: number) {
  if (seconds % 3600 === 0) return `Every ${seconds / 3600}h`
  return seconds % 60 === 0 ? `Every ${seconds / 60} min` : `Every ${seconds}s`
}

function took(ms: number) {
  if (ms < 1000) return `${ms} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  return `${Math.floor(ms / 60_000)}m ${Math.round((ms % 60_000) / 1000)}s`
}

function nextIn(iso: string) {
  const seconds = Math.ceil((Date.parse(iso) - Date.now()) / 1000)
  return seconds < 60 ? (seconds > 0 ? `in ${seconds}s` : 'now') : formatUntil(iso)
}

function RunLine({ run }: { run: JobRun }) {
  return (
    <span className="figures">
      <time dateTime={run.startedAt} title={new Date(run.startedAt).toLocaleString()}>{formatAge(run.startedAt)}</time>
      {` · took ${took(run.durationMs)}${run.trigger === 'manual' ? ' · run manually' : ''}`}
    </span>
  )
}

export function JobsPanel() {
  const { can } = useAuth()
  const [jobs, setJobs] = useState<Job[] | null>(null)
  const [error, setError] = useState('')
  const [starting, setStarting] = useState('')

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await operationsApi.jobs(signal)
      setJobs(next)
      setError('')
    } catch (cause) {
      if (!signal?.aborted) setError(errorMessage(cause))
    }
  }, [])

  const running = jobs?.some((job) => job.running) ?? false
  useEffect(() => {
    const controller = new AbortController()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set only after the fetch settles
    void load(controller.signal)
    const timer = window.setInterval(() => void load(controller.signal), running ? 2000 : 15000)
    return () => {
      window.clearInterval(timer)
      controller.abort()
    }
  }, [load, running])

  async function runNow(job: Job) {
    setStarting(job.name)
    try {
      await operationsApi.runJob(job.name)
      toast(`${job.title} started`, { tone: 'success' })
      await load()
    } catch (cause) {
      toast(`Couldn't start ${job.title}. ${errorMessage(cause)}`, { tone: 'error' })
    } finally {
      setStarting('')
    }
  }

  if (!jobs) return error ? <ErrorNote onRetry={() => void load()}>{error}</ErrorNote> : <SkeletonRows rows={6} />
  return (
    <div className="flex flex-col gap-4">
      {error && <ErrorNote onRetry={() => void load()}>{`Couldn't refresh jobs. ${error}`}</ErrorNote>}
      <ul className="divide-y divide-border border-y border-border">
        {jobs.map((job) => {
          const runs = job.runs ?? []
          const [last] = runs
          const tone = job.running ? 'info' : !last ? 'neutral' : last.error ? 'destructive' : 'success'
          const state = job.running ? 'Running' : !last ? 'Not run yet' : last.error ? 'Failed' : 'Succeeded'
          return (
            <li key={job.name} className="py-4">
              <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                <div className="min-w-0 flex-1 basis-64">
                  <StatusDot tone={tone} pulse={job.running} className="gap-2 text-[13.5px]">
                    {job.title}
                    <span className="sr-only">: {state}</span>
                  </StatusDot>
                  <p className="mt-0.5 text-[13px] text-muted-foreground">{job.detail}</p>
                  <p className="figures mt-1.5 text-xs text-faint-foreground">
                    {[
                      job.intervalSeconds > 0 ? every(job.intervalSeconds) : 'Not scheduled',
                      job.running ? 'running now' : job.nextRunAt && `next ${nextIn(job.nextRunAt)}`,
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                    {last && <> · last <RunLine run={last} /></>}
                  </p>
                  {last?.error && !job.running && <p className="mt-1.5 text-[13px] break-words text-destructive">{last.error}</p>}
                </div>
                {can('settings.write') && (
                  <Button size="sm" variant="outline" disabled={job.running || starting === job.name} onClick={() => void runNow(job)}>
                    {starting === job.name ? <LoaderCircleIcon data-icon="inline-start" className="animate-spin motion-reduce:animate-none" /> : <PlayIcon data-icon="inline-start" />}
                    Run now
                  </Button>
                )}
              </div>
              {runs.length > 1 && (
                <Disclosure title={`Last ${runs.length} runs`} className="mt-3 border-t-0 [&>summary]:py-1">
                  <ol className="space-y-1.5 text-xs text-muted-foreground">
                    {runs.map((run) => (
                      <li key={run.startedAt} className="flex items-baseline gap-2">
                        <StatusDot tone={run.error ? 'destructive' : 'success'}><span className="sr-only">{run.error ? 'Failed' : 'Succeeded'}</span></StatusDot>
                        <span className="min-w-0 break-words">
                          <RunLine run={run} />
                          {run.error && <span className="text-destructive"> · {run.error}</span>}
                        </span>
                      </li>
                    ))}
                  </ol>
                </Disclosure>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}
