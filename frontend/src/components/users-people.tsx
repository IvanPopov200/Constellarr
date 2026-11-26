import { useEffect, useState, type FormEvent } from 'react'
import { UserPlusIcon, UsersIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Callout, EmptyState, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Toolbar } from '@/components/ui/page'
import { Avatar, FormDialog, LoadingRows } from '@/components/users-shared'
import { ConfirmDialog } from '@/components/ui/confirm'
import { errorMessage } from '@/lib/api'
import { authApi, type AuthUser, type Role } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge } from '@/lib/format'

function roleIdsFor(person: AuthUser, roles: Role[]) {
  const byName = new Map(roles.map(role => [role.name.toLowerCase(), role.id]))
  return person.roles
    .map(name => byName.get(name.toLowerCase()))
    .filter((id): id is string => Boolean(id))
}

function RolePicker({ roles, selected, onChange }: {
  roles: Role[]
  selected: string[]
  onChange: (next: string[]) => void
}) {
  function toggle(id: string) {
    onChange(selected.includes(id) ? selected.filter(item => item !== id) : [...selected, id])
  }

  return (
    <div className="well divide-y divide-border">
      {roles.map(role => (
        <Checkbox
          key={role.id}
          className="px-3 py-2.5"
          checked={selected.includes(role.id)}
          onChange={() => toggle(role.id)}
          label={
            <span className="flex flex-wrap items-center gap-2">
              {role.name}
              <Badge variant={role.builtin ? 'secondary' : 'outline'}>{role.builtin ? 'Built-in' : 'Custom'}</Badge>
            </span>
          }
        />
      ))}
      {roles.length === 0 && <p className="p-3 text-[13px] text-muted-foreground">No roles are available.</p>}
    </div>
  )
}

function CreateUserDialog({ roles, onClose, onCreated }: {
  roles: Role[]
  onClose: () => void
  onCreated: (user: AuthUser) => void
}) {
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [selected, setSelected] = useState<string[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (name.trim().length < 2) {
      setError('Choose a name of at least 2 characters.')
      return
    }
    if (password.length < 8) {
      setError('Use a password of at least 8 characters.')
      return
    }
    setBusy(true)
    setError('')
    try {
      onCreated(await authApi.createUser({ name: name.trim(), password, active: true, roles: selected }))
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="create-user-form"
      title="Create account"
      description="The account can sign in immediately with this password."
      busy={busy}
      error={error}
      submitLabel="Create account"
      busyLabel="Creating…"
      onSubmit={submit}
      onClose={onClose}
    >
      <Field label="Name" htmlFor="new-user-name" hint="Used to sign in and shown beside their activity.">
        <Input id="new-user-name" value={name} onChange={event => setName(event.target.value)} autoComplete="off" required />
      </Field>
      <Field label="Password" htmlFor="new-user-password" hint="At least 8 characters. Share it through a secure channel.">
        <Input id="new-user-password" type="password" value={password} onChange={event => setPassword(event.target.value)} autoComplete="new-password" required />
      </Field>
      <fieldset className="min-w-0 space-y-1.5">
        <legend className="mb-1.5 text-[13px] font-semibold text-foreground/90">Roles</legend>
        <RolePicker roles={roles} selected={selected} onChange={setSelected} />
        <p className="text-xs text-muted-foreground">Accounts without a role can sign in but have no permissions.</p>
      </fieldset>
    </FormDialog>
  )
}

function EditUserDialog({ user, roles, onClose, onSaved }: {
  user: AuthUser
  roles: Role[]
  onClose: () => void
  onSaved: (user: AuthUser) => void
}) {
  const [name, setName] = useState(user.name)
  const [selected, setSelected] = useState(() => roleIdsFor(user, roles))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (name.trim().length < 2) {
      setError('Enter a name of at least 2 characters.')
      return
    }
    setBusy(true)
    setError('')
    try {
      onSaved(await authApi.updateUser(user.id, { name: name.trim(), roles: selected }))
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="edit-user-form"
      title={`Edit ${user.name}`}
      description="Change the account name or assigned roles."
      busy={busy}
      error={error}
      submitLabel="Save changes"
      busyLabel="Saving…"
      onSubmit={submit}
      onClose={onClose}
    >
      <Field label="Name" htmlFor="edit-user-name">
        <Input id="edit-user-name" value={name} onChange={event => setName(event.target.value)} required />
      </Field>
      <fieldset className="min-w-0 space-y-1.5">
        <legend className="mb-1.5 text-[13px] font-semibold text-foreground/90">Roles</legend>
        <RolePicker roles={roles} selected={selected} onChange={setSelected} />
        <p className="text-xs text-muted-foreground">Roles carry the permissions this account receives.</p>
      </fieldset>
    </FormDialog>
  )
}

function ResetPasswordDialog({ user, onClose, onDone }: {
  user: AuthUser
  onClose: () => void
  onDone: () => void
}) {
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (password.length < 8) {
      setError('Use a password of at least 8 characters.')
      return
    }
    if (password !== confirm) {
      setError('The passwords do not match.')
      return
    }
    setBusy(true)
    setError('')
    try {
      await authApi.resetUserPassword(user.id, password)
      onDone()
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="reset-password-form"
      title={`Reset password for ${user.name}`}
      description="Set a new password and share it with the account owner."
      busy={busy}
      error={error}
      submitLabel="Reset password"
      busyLabel="Resetting…"
      destructive
      onSubmit={submit}
      onClose={onClose}
    >
      <Callout tone="warning">Every signed-in session and API token for this account stops working immediately.</Callout>
      <Field label="New password" htmlFor="reset-user-password" hint="At least 8 characters.">
        <Input
          id="reset-user-password"
          type="password"
          value={password}
          onChange={event => setPassword(event.target.value)}
          autoComplete="new-password"
          autoFocus
          required
        />
      </Field>
      <Field label="Confirm new password" htmlFor="reset-user-confirm">
        <Input
          id="reset-user-confirm"
          type="password"
          value={confirm}
          onChange={event => setConfirm(event.target.value)}
          autoComplete="new-password"
          required
        />
      </Field>
    </FormDialog>
  )
}

export function UsersPeople({ currentUserId }: { currentUserId: string }) {
  const { refresh } = useAuth()
  const [users, setUsers] = useState<AuthUser[] | null>(null)
  const [roles, setRoles] = useState<Role[]>([])
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<AuthUser | null>(null)
  const [resetting, setResetting] = useState<AuthUser | null>(null)
  const [pendingId, setPendingId] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    void Promise.all([authApi.listUsers(controller.signal), authApi.listRoles(controller.signal)])
      .then(([people, roleList]) => {
        if (!active) return
        setUsers(people)
        setRoles(roleList)
      })
      .catch(cause => {
        if (active && !controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [attempt])

  function retry() {
    setError('')
    setAttempt(value => value + 1)
  }

  function replaceUser(updated: AuthUser) {
    setUsers(list => list?.map(item => (item.id === updated.id ? updated : item)) ?? null)
    if (updated.id === currentUserId) void refresh().catch(() => undefined)
  }

  async function toggleActive(person: AuthUser) {
    setPendingId(person.id)
    setError('')
    setNotice('')
    try {
      replaceUser(await authApi.updateUser(person.id, { active: !person.active }))
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setPendingId('')
    }
  }

  return (
    <div className="space-y-4">
      <Toolbar className="justify-between">
        <p className="text-[13px] text-muted-foreground">
          {users ? `${users.length} ${users.length === 1 ? 'account' : 'accounts'}` : 'Loading accounts…'}
        </p>
        <Button onClick={() => setCreating(true)} disabled={roles.length === 0}>
          <UserPlusIcon data-icon="inline-start" />
          Create account
        </Button>
      </Toolbar>

      {notice && <Callout tone="success">{notice}</Callout>}
      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}

      {!users && !error && <LoadingRows label="Loading accounts…" />}
      {users && users.length === 0 && (
        <EmptyState
          icon={UsersIcon}
          title="No accounts yet"
          description="Create an account to give someone access to this server."
          action={<Button onClick={() => setCreating(true)} disabled={roles.length === 0}>Create account</Button>}
        />
      )}

      {users && users.length > 0 && (
        <Card className="gap-0 py-0">
          <ul className="divide-y divide-border">
            {users.map(person => (
              <li key={person.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 py-4">
                <Avatar name={person.name} />
                <div className="min-w-0 flex-1 basis-56">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <p className="truncate text-sm font-semibold">{person.name}</p>
                    {person.id === currentUserId && <Badge variant="outline">You</Badge>}
                    {!person.active && <Badge variant="destructive">Disabled</Badge>}
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                    {person.roles.length ? person.roles.map(role => <Badge key={role} variant="secondary">{role}</Badge>) : <span>No role</span>}
                    <span>{person.lastLoginAt ? `Signed in ${formatAge(person.lastLoginAt)}` : 'Never signed in'}</span>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button variant="outline" size="sm" onClick={() => setEditing(person)} disabled={roles.length === 0}>
                    Edit
                  </Button>
                  {person.id !== currentUserId && (
                    <>
                      {person.active ? (
                        <ConfirmDialog
                          trigger={
                            <Button variant="ghost" size="sm" disabled={pendingId === person.id}>
                              {pendingId === person.id && <Spinner className="text-current" />}
                              Disable
                            </Button>
                          }
                          title="Disable account"
                          description={`Disable ${person.name}? They are signed out everywhere and their API tokens stop working immediately. Re-enabling the account does not bring those tokens back.`}
                          confirmLabel="Disable account"
                          onConfirm={async () => {
                            replaceUser(await authApi.updateUser(person.id, { active: false }))
                            setNotice(`${person.name} is disabled and signed out everywhere.`)
                          }}
                        />
                      ) : (
                        <Button variant="ghost" size="sm" disabled={pendingId === person.id} onClick={() => void toggleActive(person)}>
                          {pendingId === person.id && <Spinner className="text-current" />}
                          Enable
                        </Button>
                      )}
                      <Button variant="ghost" size="sm" onClick={() => setResetting(person)}>
                        Reset password
                      </Button>
                      <ConfirmDialog
                        trigger={
                          <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive">
                            Delete
                          </Button>
                        }
                        title="Delete account"
                        description={`Delete ${person.name}? Their sessions and API tokens stop working immediately. This cannot be undone.`}
                        confirmLabel="Delete account"
                        onConfirm={async () => {
                          await authApi.deleteUser(person.id)
                          setUsers(list => list?.filter(item => item.id !== person.id) ?? null)
                          setNotice('Account deleted.')
                        }}
                      />
                    </>
                  )}
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}

      {creating && (
        <CreateUserDialog
          roles={roles}
          onClose={() => setCreating(false)}
          onCreated={created => {
            setUsers(list => (list ? [...list, created] : [created]))
            setCreating(false)
            setNotice('Account created.')
          }}
        />
      )}
      {editing && (
        <EditUserDialog
          key={editing.id}
          user={editing}
          roles={roles}
          onClose={() => setEditing(null)}
          onSaved={saved => {
            replaceUser(saved)
            setEditing(null)
            setNotice('Account updated.')
          }}
        />
      )}
      {resetting && (
        <ResetPasswordDialog
          key={resetting.id}
          user={resetting}
          onClose={() => setResetting(null)}
          onDone={() => {
            setNotice(`Password reset for ${resetting.name}. Their previous sessions and tokens no longer work.`)
            setResetting(null)
          }}
        />
      )}
    </div>
  )
}
