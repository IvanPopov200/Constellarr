import { useEffect, useState, type FormEvent } from 'react'
import { ClipboardCopyIcon, KeyRoundIcon, LogOutIcon, PlusIcon, SmartphoneIcon } from 'lucide-react'
import { Field } from '@/components/ui/field'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogShell } from '@/components/ui/dialog'
import { Callout, EmptyState, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Segmented } from '@/components/ui/tabs'
import { FormError } from '@/components/auth-gate'
import { Avatar, FormDialog, ExpiryBadge, LoadingRows } from '@/components/users-shared'
import { ConfirmDialog } from '@/components/ui/confirm'
import { errorMessage } from '@/lib/api'
import { authApi, permissionLabel, type ApiToken } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import { formatAge } from '@/lib/format'

const shownScopes = 5

function ChangePassword() {
  const { logout } = useAuth()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!current) {
      setError('Enter your current password.')
      return
    }
    if (next.length < 8) {
      setError('Use a new password of at least 8 characters.')
      return
    }
    if (next !== confirm) {
      setError('The new passwords do not match.')
      return
    }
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
    <Card>
      <CardHeader>
        <CardTitle>Password</CardTitle>
        <CardDescription>Changing your password signs you out everywhere, including this browser.</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="space-y-4">
          <FormError message={error} />
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label="Current password" htmlFor="password-current">
              <Input id="password-current" type="password" value={current} onChange={event => setCurrent(event.target.value)} autoComplete="current-password" required />
            </Field>
            <Field label="New password" htmlFor="password-new" hint="At least 8 characters.">
              <Input id="password-new" type="password" value={next} onChange={event => setNext(event.target.value)} autoComplete="new-password" required />
            </Field>
            <Field label="Confirm new password" htmlFor="password-confirm">
              <Input id="password-confirm" type="password" value={confirm} onChange={event => setConfirm(event.target.value)} autoComplete="new-password" required />
            </Field>
          </div>
          <Button type="submit" disabled={busy}>
            {busy && <Spinner className="text-current" />}
            {busy ? 'Updating…' : 'Update password'}
          </Button>
        </form>
      </CardContent>
    </Card>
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

  const choices = [...ownPermissions].sort()

  function toggle(key: string) {
    setSelected(current => (current.includes(key) ? current.filter(item => item !== key) : [...current, key]))
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!name.trim()) {
      setError('Name this token so you can recognize it later.')
      return
    }
    if (!inherit && selected.length === 0) {
      setError('Choose at least one permission, or grant all of your permissions.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const expiresAt = expiry === 'never' ? null : new Date(Date.now() + Number(expiry) * 86_400_000).toISOString()
      // A null grant list means the token inherits the account's current permissions.
      const created = await authApi.createToken({ name: name.trim(), permissions: inherit ? null : selected, expiresAt })
      onCreated(created.token, created.secret)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <FormDialog
      id="create-token-form"
      title="Create API token"
      description="Tokens authenticate the native app or automation without your password."
      size="md"
      busy={busy}
      error={error}
      submitLabel="Create token"
      busyLabel="Creating…"
      onSubmit={submit}
      onClose={onClose}
    >
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_11rem]">
        <Field label="Name" htmlFor="token-name" hint="For example, the device or script that will use it.">
          <Input id="token-name" value={name} onChange={event => setName(event.target.value)} autoFocus required />
        </Field>
        <Field label="Expiry" htmlFor="token-expiry">
          <Select id="token-expiry" className="w-full" value={expiry} onChange={event => setExpiry(event.target.value)}>
            <option value="30">30 days</option>
            <option value="90">90 days</option>
            <option value="365">1 year</option>
            <option value="never">No expiry</option>
          </Select>
        </Field>
      </div>
      <fieldset className="space-y-2">
        <legend className="mb-1.5 text-[13px] font-semibold text-foreground/90">Scopes</legend>
        <Segmented
          label="Token scopes"
          value={inherit ? 'all' : 'custom'}
          onChange={value => setInherit(value === 'all')}
          options={[
            { value: 'all', label: 'All my permissions' },
            { value: 'custom', label: 'Choose permissions' },
          ]}
        />
        {inherit ? (
          <p className="text-xs text-muted-foreground">The token follows this account and cannot grant access you lose later.</p>
        ) : (
          <div className="well grid max-h-56 gap-x-4 gap-y-3 overflow-y-auto p-4 sm:grid-cols-2">
            {choices.map(key => (
              <Checkbox key={key} label={permissionLabel(key)} checked={selected.includes(key)} onChange={() => toggle(key)} />
            ))}
            {choices.length === 0 && <p className="text-[13px] text-muted-foreground">This account holds no permissions to delegate.</p>}
          </div>
        )}
      </fieldset>
    </FormDialog>
  )
}

function TokenSecretDialog({ secret, onClose }: { secret: string; onClose: () => void }) {
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState('')

  async function copy() {
    try {
      await navigator.clipboard.writeText(secret)
      setCopied(true)
    } catch {
      setError('Copying was blocked. Select the token and copy it manually.')
    }
  }

  return (
    <DialogShell
      open
      onClose={onClose}
      title="Copy your API token"
      description="Shown once, at creation."
      footer={<Button onClick={onClose}>Done</Button>}
    >
      <div className="space-y-4">
        <Callout tone="warning">Constellarr stores only a hash of this token. If you lose it, revoke the token and create a new one.</Callout>
        <FormError message={error} />
        <div className="flex gap-2">
          <Input readOnly value={secret} className="font-mono text-xs" onFocus={event => event.currentTarget.select()} aria-label="API token secret" />
          <Button variant="outline" onClick={() => void copy()}>
            <ClipboardCopyIcon data-icon="inline-start" />
            {copied ? 'Copied' : 'Copy'}
          </Button>
        </div>
      </div>
    </DialogShell>
  )
}

function Tokens() {
  const { permissions } = useAuth()
  const [tokens, setTokens] = useState<ApiToken[] | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [creating, setCreating] = useState(false)
  const [secret, setSecret] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    void authApi
      .listTokens(controller.signal)
      .then(items => {
        if (active) setTokens(items)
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
    <Card>
      <CardHeader>
        <div>
          <CardTitle>API tokens</CardTitle>
          <CardDescription>Personal tokens for the native app, scripts, or other automation.</CardDescription>
        </div>
        <CardAction className="max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-2 max-sm:mt-3 max-sm:justify-self-start">
          <Button asChild variant="outline" size="sm">
            <a href="#companion">
              <SmartphoneIcon data-icon="inline-start" />
              Connect iOS
            </a>
          </Button>
          <Button size="sm" onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Create token
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="gap-4">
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
        {!tokens && !error && <LoadingRows label="Loading tokens…" rows={2} />}
        {tokens && tokens.length === 0 && (
          <EmptyState
            compact
            icon={KeyRoundIcon}
            title="No API tokens"
            description="Create one for a device or script that should act as you."
          />
        )}
        {tokens && tokens.length > 0 && (
          <ul className="well divide-y divide-border">
            {tokens.map(token => (
              <li key={token.id} className="flex flex-wrap items-start gap-x-4 gap-y-3 px-4 py-3.5">
                <div className="min-w-0 flex-1 basis-64 space-y-2">
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                    <p className="truncate text-sm font-semibold">{token.name}</p>
                    <ExpiryBadge expiresAt={token.expiresAt} />
                    <span className="text-xs text-muted-foreground">{token.lastUsedAt ? `Used ${formatAge(token.lastUsedAt)}` : 'Never used'}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {token.permissions.slice(0, shownScopes).map(key => (
                      <Badge key={key} variant="outline" className="font-mono font-normal">{key}</Badge>
                    ))}
                    {token.permissions.length > shownScopes && (
                      <Badge variant="neutral" title={token.permissions.slice(shownScopes).join(', ')}>+{token.permissions.length - shownScopes} more</Badge>
                    )}
                    {token.permissions.length === 0 && <span className="text-xs text-muted-foreground">No permissions</span>}
                  </div>
                </div>
                <ConfirmDialog
                  trigger={
                    <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive">
                      Revoke
                    </Button>
                  }
                  title="Revoke token"
                  description={`Revoke ${token.name}? Any app using it loses access immediately.`}
                  confirmLabel="Revoke token"
                  onConfirm={async () => {
                    await authApi.revokeToken(token.id)
                    setTokens(list => list?.filter(item => item.id !== token.id) ?? null)
                  }}
                />
              </li>
            ))}
          </ul>
        )}
      </CardContent>

      {creating && (
        <CreateTokenDialog
          ownPermissions={permissions}
          onClose={() => setCreating(false)}
          onCreated={(token, value) => {
            setTokens(list => (list ? [...list, token] : [token]))
            setCreating(false)
            setSecret(value)
          }}
        />
      )}
      {secret && <TokenSecretDialog secret={secret} onClose={() => setSecret('')} />}
    </Card>
  )
}

export function UsersSecurity() {
  const { user, permissions, logout } = useAuth()

  return (
    <div className="space-y-6">
      <Card>
        <CardContent className="flex-row flex-wrap items-center gap-x-4 gap-y-3">
          <Avatar name={user?.name ?? ''} className="size-12 text-sm" />
          <div className="min-w-0 flex-1 basis-56">
            <div className="flex flex-wrap items-center gap-2">
              <p className="text-[15px] font-semibold">{user?.name}</p>
              {user?.roles.map(role => (
                <Badge key={role} variant="secondary">{role}</Badge>
              ))}
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              {permissions.length} {permissions.length === 1 ? 'permission' : 'permissions'} from your roles
              {user?.createdAt ? ` · Member for ${formatAge(user.createdAt).replace(' ago', '')}` : ''}
              {' · '}Your name and roles are managed by an administrator.
            </p>
          </div>
          <Button variant="outline" size="sm" onClick={() => void logout()}>
            <LogOutIcon data-icon="inline-start" />
            Sign out
          </Button>
        </CardContent>
      </Card>
      <ChangePassword />
      <Tokens />
    </div>
  )
}
