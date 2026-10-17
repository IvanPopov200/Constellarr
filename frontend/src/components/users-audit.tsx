import { useEffect, useState } from 'react'
import { ClipboardListIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Card } from '@/components/ui/card'
import { EmptyState, ErrorNote } from '@/components/ui/feedback'
import { LoadingRows } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { authApi, type AuditEntry } from '@/lib/auth-api'
import { formatAge } from '@/lib/format'

const auditLimit = 200

export function UsersAudit() {
  const [entries, setEntries] = useState<AuditEntry[] | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    void authApi
      .listAudit(auditLimit, controller.signal)
      .then(items => {
        if (active) setEntries(items)
      })
      .catch(cause => {
        if (active && !controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [attempt])

  return (
    <div className="space-y-4">
      <p className="text-[13px] text-muted-foreground">Administrative actions recorded by the server, newest first.</p>
      {error && (
        <ErrorNote
          onRetry={() => {
            setError('')
            setAttempt(value => value + 1)
          }}
        >
          {error}
        </ErrorNote>
      )}
      {!entries && !error && <LoadingRows label="Loading activity…" rows={5} />}
      {entries && entries.length === 0 && (
        <EmptyState icon={ClipboardListIcon} title="No recorded activity" description="Administrative changes will appear here." />
      )}

      {entries && entries.length > 0 && (
        <>
          <Card className="gap-0 py-0">
            <div className="overflow-x-auto">
              <table className="w-full min-w-[40rem] border-collapse text-[13px]">
                <thead>
                  <tr className="border-b border-border-strong text-left">
                    {['When', 'Who', 'Action', 'Target', 'Result'].map(heading => (
                      <th key={heading} scope="col" className="eyebrow px-5 py-3 whitespace-nowrap">{heading}</th>
                    ))}
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {entries.map((entry, index) => (
                    <tr key={`${entry.at}-${entry.action}-${index}`} className="align-top hover:bg-white/[0.02]">
                      <td className="px-5 py-3 whitespace-nowrap text-muted-foreground">
                        <time dateTime={entry.at || undefined} title={entry.at}>{entry.at ? formatAge(entry.at) : 'Unknown time'}</time>
                      </td>
                      <td className="px-5 py-3 font-semibold whitespace-nowrap">{entry.actorName || 'System'}</td>
                      <td className="px-5 py-3 font-mono text-xs break-words">{entry.action}</td>
                      <td className="max-w-64 px-5 py-3 break-words text-muted-foreground">{entry.target || '—'}</td>
                      <td className="px-5 py-3">
                        {entry.outcome === 'success' ? <Badge variant="success">Success</Badge> : entry.outcome ? <span className="text-warning break-words">{entry.outcome}</span> : <span className="text-faint-foreground">—</span>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
          {entries.length >= auditLimit && (
            <p className="text-xs text-muted-foreground">Showing the most recent {auditLimit} events.</p>
          )}
        </>
      )}
    </div>
  )
}
