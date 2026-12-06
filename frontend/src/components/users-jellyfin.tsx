import { useState } from 'react'
import { RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { Select } from '@/components/ui/select'
import { toast } from '@/components/ui/toast'
import { roleName } from '@/components/users-data'
import { errorMessage } from '@/lib/api'
import { authApi, type JellyfinSync, type Role } from '@/lib/auth-api'
import { formatAge } from '@/lib/format'

// Jellyfin users become accounts here; sync runs every 15 minutes and on demand.
export function JellyfinUsers({ status, roles, onChange, onSynced }: {
  status: JellyfinSync
  roles: Role[]
  onChange: (status: JellyfinSync) => void
  onSynced: () => void
}) {
  const [busy, setBusy] = useState(false)

  async function sync() {
    setBusy(true)
    try {
      const next = await authApi.syncJellyfin()
      onChange(next)
      onSynced()
      toast(next.error || 'Jellyfin users synced', { tone: next.error ? 'error' : 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    } finally {
      setBusy(false)
    }
  }

  async function changeRole(role: string) {
    try {
      onChange(await authApi.setJellyfinRole(role))
      toast(`New Jellyfin users get ${roleName(role)}`)
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
  }

  return (
    <div className="space-y-3">
      <List>
        <ListRow
          title="Jellyfin users"
          subtitle={status.syncedAt ? `Synced ${formatAge(status.syncedAt)}. Disabled or deleted Jellyfin users are disabled here.` : 'Not synced yet.'}
          trailing={
            <Button variant="outline" size="sm" busy={busy} onClick={sync}>
              <RefreshCwIcon data-icon="inline-start" />
              Sync now
            </Button>
          }
        />
        <ListRow
          title="Role for new Jellyfin users"
          subtitle="Jellyfin administrators get it too."
          trailing={
            <Select aria-label="Role for new Jellyfin users" className="w-36" value={status.defaultRole} onChange={event => void changeRole(event.target.value)}>
              {roles.map(role => <option key={role.id} value={role.id}>{roleName(role.name)}</option>)}
            </Select>
          }
        />
      </List>
      {status.error && <Callout tone="danger">{status.error}</Callout>}
      {status.notes.length > 0 && (
        <Callout tone="warning" title="Some Jellyfin users need attention">
          <ul className="list-disc space-y-1 pl-4">{status.notes.map(note => <li key={note}>{note}</li>)}</ul>
        </Callout>
      )}
    </div>
  )
}
