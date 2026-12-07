import { useEffect, useState, type ReactNode } from 'react'
import { ClipboardCopyIcon, ExternalLinkIcon } from 'lucide-react'
import { TMDBAttribution } from '@/components/tmdb-attribution'
import { Button } from '@/components/ui/button'
import { ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { MetaRow, SectionHeader } from '@/components/ui/page'
import { toast } from '@/components/ui/toast'
import { errorMessage } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { operationsApi, repositoryUrl, type About } from '@/lib/operations-api'
import { copyText } from '@/lib/clipboard'

function uptime(seconds: number) {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  return [days && `${days}d`, (days || hours) && `${hours}h`, `${minutes}m`].filter(Boolean).join(' ')
}

const when = (iso?: string) => (iso ? new Date(iso).toLocaleString() : 'Never')

// Label and value pairs shared by the page and the copied diagnostics; nothing here is a credential.
function facts(about: About): [string, [string, string][]][] {
  return [
    ['Build', [
      ['Version', about.version],
      ['Commit', about.commit || 'Unknown'],
      ['Built', about.buildDate ? when(about.buildDate) : 'Unknown'],
      ['Go', about.goVersion],
      ['Platform', `${about.os}/${about.arch}${about.docker ? ' in Docker' : ''}`],
      ['Started', `${when(about.startedAt)} (up ${uptime(about.uptimeSeconds)})`],
    ]],
    ['Database', [
      ['Path', about.databasePath],
      ['Size', formatBytes(about.databaseBytes)],
      ['SQLite', about.sqliteVersion],
      ['Schema', `Migration ${about.schemaVersion}`],
      ['Last backup', when(about.lastBackupAt)],
    ]],
    ['Folders', [
      ['Data', about.dataDir],
      ['Config', about.configDir],
    ]],
  ]
}

export function AboutPanel() {
  const [about, setAbout] = useState<About | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [manualCopy, setManualCopy] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    operationsApi
      .about(controller.signal)
      .then((next) => {
        setAbout(next)
        setError('')
      })
      .catch((cause) => !controller.signal.aborted && setError(errorMessage(cause)))
    return () => controller.abort()
  }, [attempt])

  if (!about) return error ? <ErrorNote onRetry={() => setAttempt((value) => value + 1)}>{error}</ErrorNote> : <SkeletonRows rows={5} />
  const sections = facts(about)

  async function copy() {
    const text = sections.map(([title, rows]) => [`## ${title}`, ...rows.map(([label, value]) => `${label}: ${value}`)].join('\n')).join('\n\n')
    try {
      await copyText(text)
      toast('Diagnostics copied', { tone: 'success' })
    } catch {
      // Some browsers block every way of copying, so the text is shown to copy by hand.
      setManualCopy(text)
    }
  }

  const links: [string, string][] = [
    ['Repository', repositoryUrl],
    ['Release notes', `${repositoryUrl}/releases`],
    ['Issue tracker', `${repositoryUrl}/issues`],
  ]
  return (
    <div className="flex flex-col gap-8">
      {sections.map(([title, rows]) => (
        <section key={title} className="space-y-1">
          <SectionHeader title={title} />
          <dl className="divide-y divide-border border-y border-border">
            {rows.map(([label, value]) => (
              <MetaRow key={label} label={label}>
                <span className="figures break-all">{value}</span>
              </MetaRow>
            ))}
          </dl>
        </section>
      ))}
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
        <Button size="sm" variant="outline" onClick={() => void copy()}>
          <ClipboardCopyIcon data-icon="inline-start" />
          Copy diagnostics
        </Button>
        {links.map(([label, href]) => (
          <Link key={label} href={href}>{label}</Link>
        ))}
      </div>
      {manualCopy && (
        <label className="flex flex-col gap-2 text-[13px] text-muted-foreground">
          This browser blocks copying here. Select the text and copy it.
          <textarea readOnly rows={12} value={manualCopy} onFocus={(event) => event.currentTarget.select()} className="figures rounded-lg border border-border bg-card p-3 text-xs text-foreground" />
        </label>
      )}
      <TMDBAttribution className="border-t border-border pt-6" />
    </div>
  )
}

function Link({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-[13px] font-medium text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
      {children}
      <ExternalLinkIcon aria-hidden="true" className="size-3.5" />
    </a>
  )
}
