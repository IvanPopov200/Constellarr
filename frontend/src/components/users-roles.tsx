import { Fragment, useState, type FormEvent } from 'react'
import { CheckIcon, MinusIcon, PlusIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { Toolbar } from '@/components/ui/page'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { roleName, useLoad, useRowFocus } from '@/components/users-data'
import { FormDialog } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { authApi, permissionGroup, permissionLabel, type Role } from '@/lib/auth-api'

const loadRoles = (signal: AbortSignal) => Promise.all([authApi.listRoles(signal), authApi.listPermissions(signal)])

function permissionGroups(keys: string[]) {
  const groups = new Map<string, string[]>()
  for (const key of keys) groups.set(permissionGroup(key), [...(groups.get(permissionGroup(key)) ?? []), key])
  return [...groups.entries()]
}

// The group heading already names the area, so rows show only the action.
function actionLabel(key: string) {
  return permissionLabel(key).split(': ')[1] ?? permissionLabel(key)
}

// Built-in roles read as a list of what they grant; custom roles are edited with the same grouping.
function Permissions({ catalog, selected, readOnly, onChange }: { catalog: string[]; selected: string[]; readOnly: boolean; onChange: (next: string[]) => void }) {
  return (
    <div className="space-y-5">
      {permissionGroups([...new Set([...catalog, ...selected])]).map(([group, keys]) => (
        <fieldset key={group} className="min-w-0">
          <legend className="mb-2 flex w-full items-baseline justify-between text-[13px] font-medium text-foreground/90">
            {group}
            <span className="figures text-xs font-normal text-faint-foreground">{keys.filter(key => selected.includes(key)).length} of {keys.length}</span>
          </legend>
          <div className="grid gap-x-4 gap-y-2.5 sm:grid-cols-2">
            {keys.map(key =>
              readOnly ? (
                <p key={key} className={selected.includes(key) ? 'flex items-center gap-2 text-sm' : 'flex items-center gap-2 text-sm text-faint-foreground'}>
                  {selected.includes(key) ? <CheckIcon aria-label="Granted" className="size-4 text-foreground" /> : <MinusIcon aria-label="Not granted" className="size-4" />}
                  {actionLabel(key)}
                </p>
              ) : (
                <Checkbox key={key} label={actionLabel(key)} checked={selected.includes(key)} onChange={() => onChange(selected.includes(key) ? selected.filter(item => item !== key) : [...selected, key])} />
              ),
            )}
          </div>
        </fieldset>
      ))}
    </div>
  )
}

function RoleDialog({ role, catalog, onClose, onSaved, onDeleted }: {
  role: Role | null
  catalog: string[]
  onClose: () => void
  onSaved: (role: Role, created: boolean) => void
  onDeleted: (role: Role) => void
}) {
  const [name, setName] = useState(role?.name ?? '')
  const [permissions, setPermissions] = useState<string[]>(role?.permissions ?? [])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const readOnly = Boolean(role?.builtin)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (name.trim().length < 2) return setError('Use a role name of at least 2 characters.')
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
      title={role ? roleName(role.name) : 'New role'}
      description={readOnly ? 'Built-in roles cannot be changed.' : undefined}
      size="md"
      busy={busy}
      error={error}
      submitLabel={role ? 'Save' : 'Create role'}
      readOnly={readOnly}
      footerStart={role && !readOnly && (
        <ConfirmDialog
          trigger={<Button type="button" variant="ghost" className="text-destructive hover:text-destructive">Delete role</Button>}
          title={`Delete ${roleName(role.name)}?`}
          description="Accounts that use this role must be moved to another role first."
          confirmLabel="Delete"
          onConfirm={async () => {
            await authApi.deleteRole(role.id)
            onDeleted(role)
          }}
        />
      )}
      onSubmit={submit}
      onClose={onClose}
    >
      {!readOnly && (
        <Field label="Name" htmlFor="role-name" className="sm:max-w-xs">
          <Input id="role-name" value={name} autoFocus={!role} onChange={event => setName(event.target.value)} />
        </Field>
      )}
      <Permissions catalog={catalog} selected={permissions} readOnly={readOnly} onChange={setPermissions} />
    </FormDialog>
  )
}

function RoleMatrix({ roles, catalog }: { roles: Role[]; catalog: string[] }) {
  const keys = [...new Set([...catalog, ...roles.flatMap(role => role.permissions)])]
  return (
    <Table className="min-w-[30rem]">
      <TableHead>
        <tr>
          <TableHeader>Permission</TableHeader>
          {roles.map(role => <TableHeader key={role.id} className="text-center">{roleName(role.name)}</TableHeader>)}
        </tr>
      </TableHead>
      <tbody>
        {permissionGroups(keys).map(([group, groupKeys]) => (
          <Fragment key={group}>
            <tr>
              <th scope="rowgroup" colSpan={roles.length + 1} className="pt-4 pb-1 text-left text-xs font-medium text-muted-foreground">{group}</th>
            </tr>
            {groupKeys.map(key => (
              <TableRow key={key}>
                <TableCell>{actionLabel(key)}</TableCell>
                {roles.map(role => (
                  <TableCell key={role.id} className="text-center">
                    {role.permissions.includes(key)
                      ? <CheckIcon aria-label="Granted" className="mx-auto size-4" />
                      : <MinusIcon aria-label="Not granted" className="mx-auto size-4 text-faint-foreground/60" />}
                  </TableCell>
                ))}
              </TableRow>
            ))}
          </Fragment>
        ))}
      </tbody>
    </Table>
  )
}

export function UsersRoles() {
  const { data, setData, error, retry } = useLoad(loadRoles)
  const [editing, setEditing] = useState<Role | 'new' | null>(null)
  const [roles, catalog] = data ?? [null, []]
  const { list: listRef, fallback: fallbackRef, removing } = useRowFocus(roles)

  function apply(next: (list: Role[]) => Role[]) {
    setData(current => (current ? [next(current[0]), current[1]] : current))
  }

  return (
    <div className="space-y-4">
      <Toolbar className="justify-between">
        <p className="figures text-[13px] text-muted-foreground">{roles ? `${roles.length} roles` : ''}</p>
        <Button ref={fallbackRef} size="sm" onClick={() => setEditing('new')} disabled={!data}>
          <PlusIcon data-icon="inline-start" />
          New role
        </Button>
      </Toolbar>

      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}
      {!roles && !error && <SkeletonRows rows={4} label="Loading roles" />}

      {roles && roles.length > 0 && (
        <>
          <List ref={listRef}>
            {roles.map(role => (
              <ListRow
                key={role.id}
                title={roleName(role.name)}
                subtitle={`${role.builtin ? 'Built-in' : 'Custom'} · ${role.permissions.length} ${role.permissions.length === 1 ? 'permission' : 'permissions'}${role.permissions.length ? ` · ${[...new Set(role.permissions.map(permissionGroup))].join(', ')}` : ''}`}
                chevron
                onClick={() => setEditing(role)}
              />
            ))}
          </List>
          <Disclosure title="Compare roles">
            <RoleMatrix roles={roles} catalog={catalog} />
          </Disclosure>
        </>
      )}

      {editing && (
        <RoleDialog
          key={editing === 'new' ? 'new' : editing.id}
          role={editing === 'new' ? null : editing}
          catalog={catalog}
          onClose={() => setEditing(null)}
          onSaved={(saved, created) => {
            apply(list => (created ? [...list, saved] : list.map(item => (item.id === saved.id ? saved : item))))
            setEditing(null)
            toast(created ? `Role ${roleName(saved.name)} created` : `Role ${roleName(saved.name)} saved`, { tone: 'success' })
          }}
          onDeleted={deleted => {
            removing(roles?.findIndex(item => item.id === deleted.id) ?? 0)
            apply(list => list.filter(item => item.id !== deleted.id))
            setEditing(null)
            toast(`Role ${roleName(deleted.name)} deleted`)
          }}
        />
      )}
    </div>
  )
}
