import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Segmented } from '@/components/ui/tabs'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useLoad } from '@/components/users-data'
import { authApi, type AuditEntry } from '@/lib/auth-api'
import { formatAge } from '@/lib/format'

const auditLimit = 200
const pageSize = 50
const loadAudit = (signal: AbortSignal) => authApi.listAudit(auditLimit, signal)

const named: Record<string, string> = {
  login: 'Signed in',
  logout: 'Signed out',
  setup: 'Set up the server',
  'password.change': 'Changed their password',
}

const methodVerbs: Record<string, string> = { POST: 'created', PUT: 'updated', PATCH: 'updated', DELETE: 'deleted' }

// Requests are recorded as a method and route pattern; "PUT /api/v1/subtitle-profiles" reads as "Subtitle profiles: updated".
function describe(entry: AuditEntry) {
  if (named[entry.action]) return named[entry.action]
  const parts = entry.target.replace(/^\/api\/v1\//, '').split('/').filter(part => part && !part.startsWith('{')).map(part => (part === 'tv' ? 'TV' : part.replace(/-/g, ' ')))
  if (!parts.length) return entry.action
  // POST to a nested route names an action (refresh, search); other methods change the resource itself.
  const action = entry.action === 'POST' && parts.length > 1 ? parts.pop() : methodVerbs[entry.action] ?? entry.action.toLowerCase()
  const subject = parts.join(' ')
  return `${subject[0].toUpperCase()}${subject.slice(1)}: ${action}`
}

// Outcomes are "success", "failure", or an HTTP status code.
function failure(outcome: string) {
  if (outcome === 'failure') return 'Failed'
  const status = Number(outcome)
  return status >= 400 ? `Failed · ${status}` : ''
}

const isSignIn = (entry: AuditEntry) => entry.action === 'login' || entry.action === 'logout'

export function UsersAudit() {
  const { data: entries, error, retry } = useLoad(loadAudit)
  const [filter, setFilter] = useState<'changes' | 'sign-ins' | 'all'>('changes')
  const [shown, setShown] = useState(pageSize)
  const visible = entries?.filter(entry => filter === 'all' || (filter === 'sign-ins') === isSignIn(entry)) ?? []

  return (
    <div className="space-y-4">
      <Segmented
        label="Show"
        value={filter}
        onChange={value => {
          setFilter(value)
          setShown(pageSize)
        }}
        options={[
          { value: 'changes', label: 'Changes' },
          { value: 'sign-ins', label: 'Sign-ins' },
          { value: 'all', label: 'All' },
        ]}
      />
      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}
      {!entries && !error && <SkeletonRows rows={6} label="Loading activity" />}
      {entries && visible.length === 0 && <EmptyState compact title={filter === 'sign-ins' ? 'No sign-ins recorded' : 'No changes recorded'} />}
      {visible.length > 0 && (
        <>
          <Table className="table-fixed">
            <TableHead>
              <tr>
                <TableHeader>Action</TableHeader>
                <TableHeader className="w-36 max-sm:hidden">Who</TableHeader>
                <TableHeader className="w-24 text-right">When</TableHeader>
              </tr>
            </TableHead>
            <tbody>
              {visible.slice(0, shown).map((entry, index) => {
                const failed = failure(entry.outcome)
                return (
                  <TableRow key={`${entry.at}-${index}`}>
                    <TableCell className="min-w-0">
                      <span className="block truncate" title={entry.target}>{describe(entry)}</span>
                      {(failed || entry.actorName) && (
                        <span className="block truncate text-xs text-muted-foreground">
                          {failed && <span className="text-destructive">{failed}</span>}
                          {failed && entry.actorName && <span className="sm:hidden"> · </span>}
                          <span className="sm:hidden">{entry.actorName || 'System'}</span>
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="truncate text-muted-foreground max-sm:hidden">{entry.actorName || 'System'}</TableCell>
                    <TableCell className="figures text-right whitespace-nowrap text-muted-foreground">
                      <time dateTime={entry.at} title={new Date(entry.at).toLocaleString()}>{formatAge(entry.at)}</time>
                    </TableCell>
                  </TableRow>
                )
              })}
            </tbody>
          </Table>
          {visible.length > shown ? (
            <Button variant="ghost" size="sm" className="-ml-2.5" onClick={() => setShown(value => value + pageSize)}>Show more</Button>
          ) : (
            entries && entries.length >= auditLimit && <p className="text-xs text-muted-foreground">The server keeps the most recent {auditLimit} events here.</p>
          )}
        </>
      )}
    </div>
  )
}
