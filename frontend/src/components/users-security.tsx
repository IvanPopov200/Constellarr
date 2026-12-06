import { useState, type FormEvent } from 'react'
import { CheckIcon, CopyIcon, PlusIcon } from 'lucide-react'
import { FormError } from '@/components/auth-gate'
import { Avatar } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { Segmented } from '@/components/ui/tabs'
import { toast } from '@/components/ui/toast'
import { permissionSummary, roleName, useLoad, useRowFocus } from '@/components/users-data'
import { Expiry, FormDialog } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { accessPermissions, authApi, permissionGroup, permissionLabel, type ApiToken } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { isCompanionToken } from '@/lib/companion'
import { formatAge } from '@/lib/format'

const loadTokens = (signal: AbortSignal) => authApi.listTokens(signal)

function ChangePassword() {
  const { logout } = useAuth()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!current) return setError('Enter your current password.')
    if (next.length < 8) return setError('Use a new password of at least 8 characters.')
    if (next !== confirm) return setError('The new passwords do not match.')
    setBusy(true)
    setError('')
    try {
      await authApi.changePassword({ currentPassword: current, newPassword: next })
      // The server ends every session, so return to the sign-in card with a clear next step.
      await logout('Password updated. Sign in again with your new password.')
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="Current password" htmlFor="password-current">
          <Input id="password-current" type="password" value={current} onChange={event => setCurrent(event.target.value)} autoComplete="current-password" />
        </Field>
        <Field label="New password" htmlFor="password-new" hint="At least 8 characters.">
          <Input id="password-new" type="password" value={next} onChange={event => setNext(event.target.value)} autoComplete="new-password" />
        </Field>
        <Field label="Confirm new password" htmlFor="password-confirm">
          <Input id="password-confirm" type="password" value={confirm} onChange={event => setConfirm(event.target.value)} autoComplete="new-password" />
        </Field>
      </div>
      <FormError message={error} />
      <Button type="submit" variant="outline" size="sm" disabled={busy || !current || !next} busy={busy}>
        Change password
      </Button>
    </form>
  )
}

function CreateTokenDialog({ ownPermissions, onClose, onCreated }: {
  ownPermissions: string[]
  onClose: () => void
  onCreated: (token: ApiToken, secret: string) => void
}) {
  const [name, setName] = useState('')
  const [inherit, setInherit] = useState(true)
  const [selected, setSelected] = useState<string[]>([])
  const [expiry, setExpiry] = useState('90')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const groups = [...new Set(ownPermissions.map(permissionGroup))]

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!name.trim()) return setError('Name the token so you can recognise it later.')
    if (!inherit && selected.length === 0) return setError('Choose at least one permission.')
    setBusy(true)
    setError('')
    try {
      const expiresAt = expiry === 'never' ? null : new Date(Date.now() + Number(expiry) * 86_400_000).toISOString()
      // A null grant list copies the account's current permissions onto the token.
      const created = await authApi.createToken({ name: name.trim(), permissions: inherit ? null : selected, expiresAt })
      onCreated(created.token, created.secret)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog id="create-token-form" title="New API token" size="md" busy={busy} error={error} submitLabel="Create token" onSubmit={submit} onClose={onClose}>
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_10rem]">
        <Field label="Name" htmlFor="token-name" hint="The device or script that will use it.">
          <Input id="token-name" value={name} onChange={event => setName(event.target.value)} autoFocus autoComplete="off" />
        </Field>
        <Field label="Expires" htmlFor="token-expiry">
          <Select id="token-expiry" className="w-full" value={expiry} onChange={event => setExpiry(event.target.value)}>
            <option value="30">In 30 days</option>
            <option value="90">In 90 days</option>
            <option value="365">In a year</option>
            <option value="never">Never</option>
          </Select>
        </Field>
      </div>
      <fieldset className="min-w-0 space-y-3">
        <legend className="mb-2 text-[13px] font-medium text-foreground/90">Access</legend>
        <Segmented
          label="Access"
          value={inherit ? 'all' : 'custom'}
          onChange={value => setInherit(value === 'all')}
          options={[
            { value: 'all', label: 'Everything I can do' },
            { value: 'custom', label: 'Choose' },
          ]}
        />
        {inherit ? (
          <p className="text-xs text-muted-foreground">Grants the permissions you have now. Permissions you gain later are not added.</p>
        ) : (
          <div className="space-y-4">
            {groups.map(group => (
              <div key={group} className="grid gap-x-4 gap-y-2 sm:grid-cols-[7rem_minmax(0,1fr)]">
                <p className="text-[13px] text-muted-foreground">{group}</p>
                <div className="flex flex-wrap gap-x-8 gap-y-2.5">
                  {ownPermissions.filter(key => permissionGroup(key) === group).map(key => (
                    <Checkbox
                      key={key}
                      label={permissionLabel(key).split(': ')[1] ?? key}
                      checked={selected.includes(key)}
                      onChange={() => setSelected(current => (current.includes(key) ? current.filter(item => item !== key) : [...current, key]))}
                    />
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </fieldset>
    </FormDialog>
  )
}

// The secret is shown once; closing before copying asks for a second, deliberate step.
function TokenSecretDialog({ secret, onClose }: { secret: string; onClose: () => void }) {
  const [copied, setCopied] = useState(false)
  const [warned, setWarned] = useState(false)

  async function copy() {
    try {
      await navigator.clipboard.writeText(secret)
      setCopied(true)
      toast('Token copied', { tone: 'success' })
    } catch {
      toast('Copying was blocked. Select the token and copy it manually.', { tone: 'error' })
    }
  }

  return (
    <DialogShell
      open
      onClose={() => (copied || warned ? onClose() : setWarned(true))}
      title="Copy your new token"
      footer={<Button onClick={onClose}>Done</Button>}
    >
      <div className="space-y-4">
        <p className="text-[13.5px] text-muted-foreground">This is the only time it is shown. Constellarr keeps just a hash.</p>
        <div className="flex gap-2">
          <Input readOnly value={secret} className="font-mono text-xs" onFocus={event => event.currentTarget.select()} aria-label="API token" />
          <Button variant="outline" onClick={() => void copy()} className="w-24">
            {copied ? <CheckIcon data-icon="inline-start" /> : <CopyIcon data-icon="inline-start" />}
            {copied ? 'Copied' : 'Copy'}
          </Button>
        </div>
        {warned && !copied && <Callout tone="warning">You have not copied the token. Close again or choose Done to discard it.</Callout>}
      </div>
    </DialogShell>
  )
}

function Tokens() {
  const { permissions } = useAuth()
  const { data, setData, error, retry } = useLoad(loadTokens)
  const [creating, setCreating] = useState(false)
  const [secret, setSecret] = useState('')
  const tokens = data?.filter(token => !isCompanionToken(token.name))
  const devices = (data?.length ?? 0) - (tokens?.length ?? 0)
  const { list: listRef, fallback: fallbackRef, removing } = useRowFocus(tokens)
  const scope = (token: ApiToken) =>
    token.permissions.length === 0 ? 'No permissions' : token.permissions.length === permissions.length && token.permissions.every(key => permissions.includes(key)) ? 'Everything you can do' : permissionSummary(token.permissions)

  return (
    <SettingsSection
      title="API tokens"
      aside={
        <Button ref={fallbackRef} size="sm" variant="outline" onClick={() => setCreating(true)}>
          <PlusIcon data-icon="inline-start" />
          New token
        </Button>
      }
    >
      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}
      {!data && !error && <SkeletonRows rows={2} label="Loading tokens" />}
      {tokens?.length === 0 && <EmptyState compact className="pt-0" title="No API tokens" description="Create one for a script or app that should act as you." />}
      {tokens && tokens.length > 0 && (
        <List ref={listRef}>
          {tokens.map((token, index) => (
            <ListRow
              key={token.id}
              title={token.name}
              subtitle={
                <span title={token.permissions.map(permissionLabel).join(', ')}>
                  <Expiry expiresAt={token.expiresAt} /> · {token.lastUsedAt ? `Used ${formatAge(token.lastUsedAt)}` : 'Never used'} · {scope(token)}
                </span>
              }
              trailing={
                <ConfirmDialog
                  trigger={<Button variant="ghost" size="sm" aria-label={`Revoke ${token.name}`}>Revoke</Button>}
                  title={`Revoke ${token.name}?`}
                  description="Anything using it loses access immediately."
                  confirmLabel="Revoke"
                  onConfirm={async () => {
                    await authApi.revokeToken(token.id)
                    removing(index)
                    setData(list => list?.filter(item => item.id !== token.id) ?? null)
                    toast(`${token.name} revoked`)
                  }}
                />
              }
            />
          ))}
        </List>
      )}
      {devices > 0 && (
        <p className="text-[13px] text-muted-foreground">
          {devices} iOS {devices === 1 ? 'device' : 'devices'} also {devices === 1 ? 'has' : 'have'} access.{' '}
          <a href="#companion" className="text-foreground underline decoration-foreground/30 underline-offset-4 transition-colors hover:decoration-foreground">Manage devices</a>
        </p>
      )}

      {creating && (
        <CreateTokenDialog
          ownPermissions={permissions}
          onClose={() => setCreating(false)}
          onCreated={(token, value) => {
            setData(list => [...(list ?? []), token])
            setCreating(false)
            setSecret(value)
          }}
        />
      )}
      {secret && (
        <TokenSecretDialog
          secret={secret}
          onClose={() => {
            setSecret('')
            window.setTimeout(() => fallbackRef.current?.focus())
          }}
        />
      )}
    </SettingsSection>
  )
}

export function UsersSecurity() {
  const { user, logout, can } = useAuth()
  return (
    <div>
      <SettingsSection title="Profile" description={can(accessPermissions.usersManage) ? undefined : 'An administrator manages your name and roles.'}>
        <div className="flex items-center gap-3">
          <Avatar name={user?.name ?? ''} className="w-11" />
          <div className="min-w-0 flex-1">
            <p className="truncate text-[15px] font-semibold">{user?.name}</p>
            <p className="truncate text-[13px] text-muted-foreground">
              {[user?.roles.map(roleName).join(', ') || 'No role', user?.createdAt && `Joined ${new Date(user.createdAt).toLocaleDateString(undefined, { month: 'long', year: 'numeric' })}`].filter(Boolean).join(' · ')}
            </p>
          </div>
          <Button variant="outline" size="sm" onClick={() => void logout()}>Sign out</Button>
        </div>
      </SettingsSection>
      <SettingsSection title="Password" description={user?.hasPassword === false ? 'Managed by Jellyfin.' : 'Changing it signs you out everywhere.'}>
        {user?.hasPassword === false ? <p className="text-[13px] text-muted-foreground">You sign in with your Jellyfin password. Change it in Jellyfin.</p> : <ChangePassword />}
      </SettingsSection>
      <Tokens />
    </div>
  )
}
