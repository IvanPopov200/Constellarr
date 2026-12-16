import { useState, type FormEvent } from 'react'
import { PlusIcon } from 'lucide-react'
import { Avatar } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Callout, EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { Toolbar } from '@/components/ui/page'
import { toast } from '@/components/ui/toast'
import { roleName, useLoad, useRowFocus } from '@/components/users-data'
import { JellyfinUsers } from '@/components/users-jellyfin'
import { FormDialog } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { authApi, permissionGroup, type AuthUser, type Role } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge } from '@/lib/format'

const loadPeople = (signal: AbortSignal) => Promise.all([authApi.listUsers(signal), authApi.listRoles(signal), authApi.jellyfin(signal)])

function roleIdsFor(person: AuthUser, roles: Role[]) {
  const byName = new Map(roles.map(role => [role.name.toLowerCase(), role.id]))
  return person.roles.map(name => byName.get(name.toLowerCase())).filter((id): id is string => Boolean(id))
}

// What a role covers, in the words of its permission areas.
function roleScope(role: Role) {
  const groups = [...new Set(role.permissions.map(permissionGroup))]
  return groups.length ? groups.join(', ') : 'No permissions'
}

function RolePicker({ roles, selected, onChange }: { roles: Role[]; selected: string[]; onChange: (next: string[]) => void }) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-2 text-[13px] font-medium text-foreground/90">Roles</legend>
      <div className="divide-y divide-border rounded-lg border border-border">
        {roles.map(role => (
          <Checkbox
            key={role.id}
            className="px-3 py-2.5"
            label={roleName(role.name)}
            description={roleScope(role)}
            checked={selected.includes(role.id)}
            onChange={() => onChange(selected.includes(role.id) ? selected.filter(item => item !== role.id) : [...selected, role.id])}
          />
        ))}
      </div>
      {selected.length === 0 && <p className="mt-2 text-xs text-signal">Without a role the account can sign in but do nothing.</p>}
    </fieldset>
  )
}

function AccountDialog({ person, roles, self, jellyfin, onClose, onChange, onSaved, onDeleted, onReset }: {
  person: AuthUser | null
  roles: Role[]
  self: boolean
  jellyfin: boolean
  onClose: () => void
  onChange: (user: AuthUser) => void
  onSaved: (user: AuthUser, created: boolean) => void
  onDeleted: (user: AuthUser) => void
  onReset: (user: AuthUser) => void
}) {
  const viewer = roles.find(role => role.name.toLowerCase() === 'viewer')
  const [name, setName] = useState(person?.name ?? '')
  const [password, setPassword] = useState('')
  const [selected, setSelected] = useState(() => (person ? roleIdsFor(person, roles) : viewer ? [viewer.id] : []))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const removed = Boolean(person?.jellyfinRemoved)
  const changed = !person || name.trim() !== person.name || selected.join() !== roleIdsFor(person, roles).join()

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (name.trim().length < 1) return setError('Enter a name.')
    if (!person && password.length < 8) return setError('Use a password of at least 8 characters.')
    setBusy(true)
    setError('')
    try {
      const body = { name: name.trim(), roles: selected }
      onSaved(person ? await authApi.updateUser(person.id, body) : await authApi.createUser({ ...body, password, active: true }), !person)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  async function link() {
    if (!person) return
    try {
      onChange(await authApi.linkJellyfin(person.id))
      toast(`${person.name} is linked to Jellyfin`, { tone: 'success' })
    } catch (cause) {
      toast(errorMessage(cause), { tone: 'error' })
    }
  }

  async function setActive(active: boolean) {
    if (!person) return
    onChange(await authApi.updateUser(person.id, { active }))
    toast(active ? `${person.name} can sign in again` : `${person.name} is disabled and signed out`)
  }

  return (
    <FormDialog
      id="account-form"
      title={person ? person.name : 'New account'}
      description={!person && jellyfin ? 'Also creates this account in Jellyfin.' : undefined}
      busy={busy}
      error={error}
      submitLabel={person ? 'Save' : 'Create account'}
      readOnly={removed}
      canSubmit={changed}
      onSubmit={submit}
      onClose={onClose}
    >
      {removed ? (
        <Callout tone="warning">Removed in Jellyfin. This user was deleted in Jellyfin and can no longer sign in; you can delete the account here.</Callout>
      ) : (
        <>
          <div className={person ? undefined : 'grid gap-4 sm:grid-cols-2'}>
            <Field label="Name" htmlFor="account-name" hint={person ? undefined : 'Used to sign in.'}>
              <Input id="account-name" value={name} autoFocus autoComplete="off" spellCheck={false} onChange={event => setName(event.target.value)} />
            </Field>
            {!person && (
              <Field label="Password" htmlFor="account-password" hint="At least 8 characters.">
                <Input id="account-password" type="password" value={password} autoComplete="new-password" onChange={event => setPassword(event.target.value)} />
              </Field>
            )}
          </div>
          <RolePicker roles={roles} selected={selected} onChange={setSelected} />
        </>
      )}
      {person && self && !removed && jellyfin && !person.jellyfinId && (
        <List>
          <ListRow
            title="Jellyfin"
            subtitle="Links to Jellyfin on next sign-in, or link now to a matching Jellyfin user."
            trailing={<Button type="button" variant="outline" size="sm" onClick={() => void link()}>Link</Button>}
          />
        </List>
      )}
      {person && !self && (
        <List>
          {!removed && (
            <>
              <ListRow
                title="Password"
                subtitle={jellyfin ? 'Set a new one in Constellarr and Jellyfin and sign them out.' : 'Set a new one and sign them out.'}
                trailing={<Button type="button" variant="outline" size="sm" onClick={() => onReset(person)}>Reset</Button>}
              />
              {person.jellyfinId ? (
                <ListRow title="Jellyfin" subtitle="Linked with Jellyfin." />
              ) : jellyfin && (
                <ListRow
                  title="Jellyfin"
                  subtitle="Links to Jellyfin on next sign-in, or link now to a matching Jellyfin user."
                  trailing={<Button type="button" variant="outline" size="sm" onClick={() => void link()}>Link</Button>}
                />
              )}
              <ListRow
                title={person.active ? 'Sign-in allowed' : 'Disabled'}
                subtitle={person.active ? `Last signed in ${person.lastLoginAt ? formatAge(person.lastLoginAt) : 'never'}.` : 'This account cannot sign in.'}
                trailing={person.active ? (
                  <ConfirmDialog
                    trigger={<Button type="button" variant="outline" size="sm">Disable</Button>}
                    title={`Disable ${person.name}?`}
                    description={jellyfin && person.jellyfinId
                      ? 'This also disables their Jellyfin account. They are signed out and their API tokens are revoked.'
                      : 'They are signed out everywhere and their API tokens stop working. Enabling the account later does not restore the tokens.'}
                    confirmLabel="Disable"
                    onConfirm={() => setActive(false)}
                  />
                ) : (
                  <Button type="button" variant="outline" size="sm" onClick={() => setActive(true).catch(cause => toast(errorMessage(cause), { tone: 'error' }))}>Enable</Button>
                )}
              />
            </>
          )}
          <ListRow
            title="Delete account"
            subtitle="Removes the account and its tokens."
            trailing={
              <ConfirmDialog
                trigger={<Button type="button" variant="destructive" size="sm">Delete</Button>}
                title={`Delete ${person.name}?`}
                description={jellyfin && person.jellyfinId && !person.jellyfinRemoved
                  ? 'This also deletes their Jellyfin account, watch history, and playlists. Disable the account instead to keep watch history. This cannot be undone.'
                  : 'Their sessions and API tokens stop working immediately. This cannot be undone.'}
                confirmLabel="Delete"
                onConfirm={async () => {
                  await authApi.deleteUser(person.id)
                  onDeleted(person)
                }}
              />
            }
          />
        </List>
      )}
    </FormDialog>
  )
}

function ResetPasswordDialog({ user, onClose }: { user: AuthUser; onClose: () => void }) {
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (password.length < 8) return setError('Use a password of at least 8 characters.')
    if (password !== confirm) return setError('The passwords do not match.')
    setBusy(true)
    setError('')
    try {
      await authApi.resetUserPassword(user.id, password)
      toast(`Password reset for ${user.name}`, { tone: 'success' })
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="reset-password-form"
      title={`Reset password for ${user.name}`}
      description="Their sessions and API tokens stop working immediately. Share the new password through a secure channel."
      busy={busy}
      error={error}
      submitLabel="Reset password"
      destructive
      onSubmit={submit}
      onClose={onClose}
    >
      <Field label="New password" htmlFor="reset-user-password" hint="At least 8 characters.">
        <Input id="reset-user-password" type="password" value={password} onChange={event => setPassword(event.target.value)} autoComplete="new-password" autoFocus />
      </Field>
      <Field label="Confirm new password" htmlFor="reset-user-confirm">
        <Input id="reset-user-confirm" type="password" value={confirm} onChange={event => setConfirm(event.target.value)} autoComplete="new-password" />
      </Field>
    </FormDialog>
  )
}

export function UsersPeople({ currentUserId }: { currentUserId: string }) {
  const { refresh } = useAuth()
  const { data, setData, error, retry } = useLoad(loadPeople)
  const [editing, setEditing] = useState<AuthUser | 'new' | null>(null)
  const [resetting, setResetting] = useState<AuthUser | null>(null)
  const [users, roles, jellyfin] = data ?? [null, [], null]
  const { list: listRef, fallback: fallbackRef, removing } = useRowFocus(users)

  function apply(next: (list: AuthUser[]) => AuthUser[]) {
    setData(current => (current ? [next(current[0]), current[1], current[2]] : current))
  }

  function replace(user: AuthUser) {
    apply(list => list.map(item => (item.id === user.id ? user : item)))
    if (user.id === currentUserId) void refresh().catch(() => undefined)
  }

  return (
    <div className="space-y-4">
      <Toolbar className="justify-between">
        <p className="figures text-[13px] text-muted-foreground">{users ? `${users.length} ${users.length === 1 ? 'account' : 'accounts'}` : ''}</p>
        <Button ref={fallbackRef} size="sm" onClick={() => setEditing('new')} disabled={!data}>
          <PlusIcon data-icon="inline-start" />
          New account
        </Button>
      </Toolbar>

      {jellyfin?.connected && (
        <JellyfinUsers
          status={jellyfin}
          roles={roles}
          onChange={next => setData(current => (current ? [current[0], current[1], next] : current))}
          onSynced={() => {
            retry()
            void refresh().catch(() => undefined)
          }}
        />
      )}

      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}
      {!users && !error && <SkeletonRows rows={4} label="Loading accounts" />}
      {users?.length === 0 && <EmptyState compact title="No accounts yet" description="Create one to give someone access to this server." />}

      {users && users.length > 0 && (
        <List ref={listRef}>
          {users.map(person => (
            <ListRow
              key={person.id}
              leading={<Avatar name={person.name} className={person.active ? undefined : 'opacity-50'} />}
              title={person.name}
              subtitle={[
                person.id === currentUserId && 'You',
                person.jellyfinRemoved
                  ? 'Removed in Jellyfin'
                  : person.jellyfinId
                    ? 'Jellyfin'
                    : jellyfin?.conflicts.some(item => item.userId === person.id)
                      ? 'Matches a Jellyfin user'
                      : jellyfin?.connected && 'Links to Jellyfin on next sign-in',
                person.roles.map(roleName).join(', ') || 'No role',
                person.lastLoginAt ? `Signed in ${formatAge(person.lastLoginAt)}` : 'Never signed in',
              ].filter(Boolean).join(' · ')}
              trailing={!person.active && <span className="text-faint-foreground">Disabled</span>}
              chevron
              onClick={() => setEditing(person)}
            />
          ))}
        </List>
      )}

      {editing && (
        <AccountDialog
          key={editing === 'new' ? 'new' : editing.id}
          person={editing === 'new' ? null : editing}
          roles={roles}
          self={editing !== 'new' && editing.id === currentUserId}
          jellyfin={Boolean(jellyfin?.connected)}
          onClose={() => setEditing(null)}
          onChange={changed => {
            replace(changed)
            setEditing(changed)
          }}
          onSaved={(saved, created) => {
            if (created) apply(list => [...list, saved])
            else replace(saved)
            setEditing(null)
            if (created) toast(`${saved.name} can now sign in`, { tone: 'success' })
          }}
          onDeleted={deleted => {
            removing(users?.findIndex(item => item.id === deleted.id) ?? 0)
            apply(list => list.filter(item => item.id !== deleted.id))
            setEditing(null)
            toast(`${deleted.name} deleted`)
          }}
          onReset={person => {
            setEditing(null)
            setResetting(person)
          }}
        />
      )}
      {resetting && <ResetPasswordDialog key={resetting.id} user={resetting} onClose={() => setResetting(null)} />}
    </div>
  )
}
