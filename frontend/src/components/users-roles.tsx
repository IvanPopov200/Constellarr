import { Fragment, useEffect, useState, type FormEvent } from 'react'
import { CheckIcon, PlusIcon, ShieldCheckIcon, ShieldIcon, ShieldPlusIcon } from 'lucide-react'
import { IconTile } from '@/components/settings-shared'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Toolbar } from '@/components/ui/page'
import { FormDialog, LoadingRows } from '@/components/users-shared'
import { ConfirmDialog } from '@/components/ui/confirm'
import { errorMessage } from '@/lib/api'
import { authApi, permissionGroup, permissionLabel, type Role } from '@/lib/auth-api'

function permissionGroups(keys: string[]) {
  const groups = new Map<string, string[]>()
  for (const key of keys) {
    const group = permissionGroup(key)
    groups.set(group, [...(groups.get(group) ?? []), key])
  }
  return [...groups.entries()]
}

// The group heading already names the area, so rows show only the action.
function actionLabel(key: string) {
  return permissionLabel(key).split(': ')[1] ?? permissionLabel(key)
}

function PermissionPicker({ catalog, selected, readOnly, onChange }: {
  catalog: string[]
  selected: string[]
  readOnly: boolean
  onChange: (next: string[]) => void
}) {
  function toggle(key: string) {
    onChange(selected.includes(key) ? selected.filter(item => item !== key) : [...selected, key])
  }

  return (
    <div className="space-y-3">
      {permissionGroups([...catalog, ...selected.filter(key => !catalog.includes(key))]).map(([group, keys]) => (
        <fieldset key={group} className="well min-w-0">
          <legend className="sr-only">{group}</legend>
          <div aria-hidden="true" className="flex items-center justify-between border-b border-border px-4 py-2">
            <span className="eyebrow">{group}</span>
            <span className="text-xs text-muted-foreground tabular-nums">{keys.filter(key => selected.includes(key)).length} of {keys.length}</span>
          </div>
          <div className="grid gap-x-4 gap-y-3 p-4 sm:grid-cols-2">
            {keys.map(key => (
              <Checkbox key={key} label={actionLabel(key)} checked={selected.includes(key)} disabled={readOnly} onChange={() => toggle(key)} />
            ))}
          </div>
        </fieldset>
      ))}
      {catalog.length === 0 && <p className="text-[13px] text-muted-foreground">The permission catalog is empty.</p>}
    </div>
  )
}

function RoleDialog({ role, catalog, onClose, onSaved }: {
  role: Role | null
  catalog: string[]
  onClose: () => void
  onSaved: (role: Role, created: boolean) => void
}) {
  const [name, setName] = useState(role?.name ?? '')
  const [permissions, setPermissions] = useState<string[]>(role?.permissions ?? [])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const readOnly = Boolean(role?.builtin)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (name.trim().length < 2) {
      setError('Enter a role name of at least 2 characters.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const body = { name: name.trim(), permissions }
      onSaved(role ? await authApi.updateRole(role.id, body) : await authApi.createRole(body), !role)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="role-form"
      title={readOnly ? `${role?.name} permissions` : role ? `Edit ${role.name}` : 'Create role'}
      description={readOnly ? 'Built-in roles are managed by Constellarr and cannot be changed.' : 'Roles bundle permissions that can be assigned to accounts.'}
      size="md"
      busy={busy}
      error={error}
      submitLabel={role ? 'Save role' : 'Create role'}
      busyLabel="Saving…"
      readOnly={readOnly}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field label="Name" htmlFor="role-name">
        <Input id="role-name" value={name} disabled={readOnly} onChange={event => setName(event.target.value)} required />
      </Field>
      <div className="space-y-2">
        <div className="flex items-baseline justify-between gap-3">
          <p className="text-[13px] font-semibold text-foreground/90">Permissions</p>
          <p className="text-xs text-muted-foreground tabular-nums">{permissions.length} selected</p>
        </div>
        <PermissionPicker catalog={catalog} selected={permissions} readOnly={readOnly} onChange={setPermissions} />
      </div>
    </FormDialog>
  )
}

function RoleMatrix({ roles, catalog }: { roles: Role[]; catalog: string[] }) {
  const keys = [...catalog, ...roles.flatMap(role => role.permissions).filter(key => !catalog.includes(key))]
  return (
    <div className="well overflow-x-auto">
      <table className="w-full min-w-[34rem] border-collapse text-[13px]">
        <thead>
          <tr className="text-left text-muted-foreground">
            <th scope="col" className="sticky left-0 z-10 bg-inset px-4 py-2.5 font-semibold">Permission</th>
            {roles.map(role => <th key={role.id} scope="col" className="px-3 py-2.5 text-center font-semibold whitespace-nowrap">{role.name}</th>)}
          </tr>
        </thead>
        <tbody>
          {permissionGroups([...new Set(keys)]).map(([group, groupKeys]) => (
            <Fragment key={group}>
              <tr>
                <th scope="rowgroup" colSpan={roles.length + 1} className="eyebrow border-t border-border bg-white/[0.025] px-4 py-1.5 text-left">{group}</th>
              </tr>
              {groupKeys.map(key => (
                <tr key={key} className="border-t border-border">
                  <th scope="row" className="sticky left-0 bg-inset px-4 py-2 text-left font-normal">{actionLabel(key)}</th>
                  {roles.map(role => (
                    <td key={role.id} className="px-3 py-2 text-center">
                      {role.permissions.includes(key)
                        ? <CheckIcon aria-label="Granted" className="mx-auto size-4 text-primary" />
                        : <span aria-label="Not granted" className="text-faint-foreground">–</span>}
                    </td>
                  ))}
                </tr>
              ))}
            </Fragment>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function UsersRoles() {
  const [roles, setRoles] = useState<Role[] | null>(null)
  const [catalog, setCatalog] = useState<string[]>([])
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [editing, setEditing] = useState<Role | null>(null)
  const [creating, setCreating] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    void Promise.all([authApi.listRoles(controller.signal), authApi.listPermissions(controller.signal)])
      .then(([roleList, permissions]) => {
        if (!active) return
        setRoles(roleList)
        setCatalog(permissions)
      })
      .catch(cause => {
        if (active && !controller.signal.aborted) setError(errorMessage(cause))
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [attempt])

  function replaceRole(updated: Role, created: boolean) {
    setRoles(list => (created ? [...(list ?? []), updated] : list?.map(role => (role.id === updated.id ? updated : role)) ?? null))
    setEditing(null)
    setCreating(false)
    setNotice(created ? `Role ${updated.name} created.` : `Role ${updated.name} updated.`)
  }

  function startCreate() {
    setNotice('')
    setCreating(true)
  }

  return (
    <div className="space-y-4">
      <Toolbar className="justify-between">
        <p className="text-[13px] text-muted-foreground">Built-in roles are managed by Constellarr. Create custom roles for other access levels.</p>
        <Button onClick={startCreate} disabled={catalog.length === 0}>
          <PlusIcon data-icon="inline-start" />
          Create role
        </Button>
      </Toolbar>

      {notice && <Callout tone="success">{notice}</Callout>}
      {error && (
        <ErrorNote
          onRetry={() => {
            setError('')
            setNotice('')
            setAttempt(value => value + 1)
          }}
        >
          {error}
        </ErrorNote>
      )}
      {!roles && !error && <LoadingRows label="Loading roles…" />}
      {roles && roles.length === 0 && (
        <EmptyState
          icon={ShieldPlusIcon}
          title="No roles"
          description="Create a role to describe an access level."
          action={<Button onClick={startCreate} disabled={catalog.length === 0}>Create role</Button>}
        />
      )}

      {roles && roles.length > 0 && (
        <>
          <Card className="gap-0 py-0">
            <ul className="divide-y divide-border">
              {roles.map(role => (
                <li key={role.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 py-4">
                  <IconTile icon={role.builtin ? ShieldCheckIcon : ShieldIcon} className="size-10 rounded-xl" />
                  <div className="min-w-0 flex-1 basis-56">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="truncate text-sm font-semibold">{role.name}</p>
                      <Badge variant={role.builtin ? 'secondary' : 'outline'}>{role.builtin ? 'Built-in' : 'Custom'}</Badge>
                    </div>
                    <p className="mt-1 truncate text-xs text-muted-foreground">
                      {role.permissions.length} {role.permissions.length === 1 ? 'permission' : 'permissions'}
                      {role.permissions.length > 0 && ` · ${permissionGroups(role.permissions).map(([group]) => group).join(', ')}`}
                    </p>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setNotice('')
                        setEditing(role)
                      }}
                      disabled={catalog.length === 0}
                    >
                      {role.builtin ? 'View' : 'Edit'}
                    </Button>
                    {!role.builtin && (
                      <ConfirmDialog
                        trigger={
                          <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive">
                            Delete
                          </Button>
                        }
                        title="Delete role"
                        description={`Delete ${role.name}? Accounts using it must be reassigned first.`}
                        confirmLabel="Delete role"
                        onConfirm={async () => {
                          await authApi.deleteRole(role.id)
                          setRoles(list => list?.filter(item => item.id !== role.id) ?? null)
                          setNotice(`Role ${role.name} deleted.`)
                        }}
                      />
                    )}
                  </div>
                </li>
              ))}
            </ul>
          </Card>
          <Disclosure title="Compare roles" description="Which permissions each role grants, grouped by area.">
            <RoleMatrix roles={roles} catalog={catalog} />
          </Disclosure>
        </>
      )}

      {creating && <RoleDialog role={null} catalog={catalog} onClose={() => setCreating(false)} onSaved={replaceRole} />}
      {editing && (
        <RoleDialog key={editing.id} role={editing} catalog={catalog} onClose={() => setEditing(null)} onSaved={replaceRole} />
      )}
    </div>
  )
}
