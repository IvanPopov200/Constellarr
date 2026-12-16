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
  'login.offline': 'Signed in while Jellyfin was unavailable',
  logout: 'Signed out',
  setup: 'Set up the server',
  'setup.jellyfin': 'Set up the server with Jellyfin',
  'users.jellyfin.settings': 'Changed the default role for Jellyfin users',
  'password.change': 'Changed their password',
  'user.password': 'Reset a password',
  'users.jellyfin.sync': 'Synced Jellyfin users',
  'user.jellyfin.link': 'Linked Jellyfin account',
  'user.jellyfin.unlink': 'Unlinked Jellyfin account',
  'device.pair.start': 'Started pairing a device',
  'device.pair': 'Paired a device',
  'device.revoke': 'Revoked a device',
}

const nouns: Record<string, string> = { token: 'API token', user: 'account', role: 'role', device: 'device' }
const pastTense: Record<string, string> = { create: 'Created', update: 'Updated', delete: 'Deleted' }
const methodVerbs: Record<string, string> = { POST: 'created', PUT: 'updated', PATCH: 'updated', DELETE: 'deleted' }
// POST sub-actions that look or check rather than change anything.
const inspections = new Set(['search', 'test', 'preview', 'scan', 'refresh'])

function routeParts(entry: AuditEntry) {
  return entry.target.replace(/^\/api\/v1\//, '').split('/').filter(part => part && !part.startsWith('{'))
}

// Requests are recorded as a method and route pattern; "PUT /api/v1/subtitle-profiles" reads as "Subtitle profiles: updated".
function describe(entry: AuditEntry) {
  if (named[entry.action]) return named[entry.action]
  const [kind, verb] = entry.action.split('.')
  // Deletes record an ID, so only creates and updates name their target.
  if (nouns[kind] && pastTense[verb]) return `${pastTense[verb]} ${nouns[kind]}${verb === 'delete' ? '' : ` ${entry.target}`}`
  const parts = routeParts(entry).map(part => (part === 'tv' ? 'TV' : part === 'ai' ? 'AI' : part.replace(/-/g, ' ')))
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

const isSignIn = (entry: AuditEntry) => entry.action === 'login' || entry.action === 'login.offline' || entry.action === 'logout'
const isChange = (entry: AuditEntry) => !isSignIn(entry) && !(entry.action === 'POST' && inspections.has(routeParts(entry).at(-1) ?? ''))

type Row = { entry: AuditEntry; text: string; failed: string; who: string; count: number }

// Repeats in a row (four connection tests, say) collapse into one line with a count.
function collapse(entries: AuditEntry[]) {
  const rows: Row[] = []
  for (const entry of entries) {
    const row = { entry, text: describe(entry), failed: failure(entry.outcome), who: entry.actorName || 'System', count: 1 }
    const last = rows.at(-1)
    if (last && last.text === row.text && last.failed === row.failed && last.who === row.who) last.count += 1
    else rows.push(row)
  }
  return rows
}

const filters = { changes: isChange, 'sign-ins': isSignIn, all: () => true }

export function UsersAudit() {
  const { data: entries, error, retry } = useLoad(loadAudit)
  const [filter, setFilter] = useState<keyof typeof filters>('changes')
  const [shown, setShown] = useState(pageSize)
  const rows = collapse(entries?.filter(filters[filter]) ?? [])
  const page = rows.slice(0, shown)
  const actors = new Set(page.map(row => row.who)).size > 1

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
      {entries && rows.length === 0 && <EmptyState compact title={filter === 'sign-ins' ? 'No sign-ins recorded' : 'No changes recorded'} />}
      {rows.length > 0 && (
        <>
          <Table className="table-fixed">
            <TableHead>
              <tr>
                <TableHeader>Action</TableHeader>
                {actors && <TableHeader className="w-36 max-sm:hidden">Who</TableHeader>}
                <TableHeader className="w-24 text-right">When</TableHeader>
              </tr>
            </TableHead>
            <tbody>
              {page.map(({ entry, text, failed, who, count }, index) => (
                <TableRow key={`${entry.at}-${index}`}>
                  <TableCell className="min-w-0">
                    <span className="flex min-w-0 items-baseline gap-2" title={entry.target}>
                      <span className="truncate">{text}</span>
                      {count > 1 && <span className="figures shrink-0 text-xs text-muted-foreground">×{count}</span>}
                    </span>
                    {(failed || actors) && (
                      <span className="block truncate text-xs text-muted-foreground">
                        {failed && <span className="text-destructive">{failed}</span>}
                        {failed && actors && <span className="sm:hidden"> · </span>}
                        {actors && <span className="sm:hidden">{who}</span>}
                      </span>
                    )}
                  </TableCell>
                  {actors && <TableCell className="truncate text-muted-foreground max-sm:hidden">{who}</TableCell>}
                  <TableCell className="figures text-right whitespace-nowrap text-muted-foreground">
                    <time dateTime={entry.at} title={new Date(entry.at).toLocaleString()}>{formatAge(entry.at)}</time>
                  </TableCell>
                </TableRow>
              ))}
            </tbody>
          </Table>
          {rows.length > shown ? (
            <Button variant="ghost" size="sm" className="-ml-2.5" onClick={() => setShown(value => value + pageSize)}>Show more</Button>
          ) : (
            entries && entries.length >= auditLimit && <p className="text-xs text-muted-foreground">The server keeps the most recent {auditLimit} events here.</p>
          )}
        </>
      )}
    </div>
  )
}
