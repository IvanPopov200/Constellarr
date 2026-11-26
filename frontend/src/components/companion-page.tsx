import { useEffect, useRef, useState, type FormEvent, type ReactNode, type Ref } from 'react'
import { CheckIcon, ClipboardCopyIcon, ExternalLinkIcon, EyeIcon, EyeOffIcon, SmartphoneIcon } from 'lucide-react'
import { FormError } from '@/components/auth-gate'
import { IconTile, StepMarker } from '@/components/settings-shared'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/checkbox'
import { Callout, EmptyState, ErrorNote, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { ExpiryBadge, LoadingRows } from '@/components/users-shared'
import { ConfirmDialog } from '@/components/ui/confirm'
import { errorMessage } from '@/lib/api'
import { authApi, type ApiToken } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'
import {
  capabilityLabel,
  companionCapabilities,
  companionDeepLink,
  companionDeviceLabel,
  companionScopes,
  companionSetup,
  defaultServerURL,
  deviceTokenName,
  expiryDateISO,
  isCompanionToken,
  isLoopbackServerURL,
  normalizeServerURL,
} from '@/lib/companion'
import { formatAge } from '@/lib/format'

type DeviceSetup = { id: string; name: string; token: string; serverURL: string }

const expiryChoices = [
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '365', label: '1 year' },
]

function Step({ step, title, description, state, children }: {
  step: number
  title: string
  description: string
  state: 'done' | 'current' | 'todo'
  children: ReactNode
}) {
  return (
    <section aria-label={`Step ${step}: ${title}`} className="space-y-4 px-5 py-5">
      <div className="flex items-center gap-3">
        <StepMarker step={step} state={state} />
        <div className="min-w-0">
          <h2 className="font-heading text-[15px] font-semibold tracking-[-0.01em]">{title}</h2>
          <p className="text-[13px] leading-relaxed text-muted-foreground">{description}</p>
        </div>
      </div>
      <div className="space-y-4 sm:pl-11">{children}</div>
    </section>
  )
}

function CopyField({ id, label, value, copied, onCopy, hint, type, inputRef, children }: {
  id: string
  label: string
  value: string
  copied: boolean
  onCopy: () => void
  hint?: string
  type?: string
  inputRef?: Ref<HTMLInputElement>
  children?: ReactNode
}) {
  return (
    <Field label={label} htmlFor={id} hint={hint}>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id={id} ref={inputRef} readOnly type={type} value={value} title={type === 'password' ? undefined : value} className="font-mono text-xs" onFocus={event => event.currentTarget.select()} />
        <div className="flex gap-2">
          {children}
          <Button type="button" variant="outline" className="flex-1 sm:flex-none" onClick={onCopy}>
            <ClipboardCopyIcon data-icon="inline-start" />
            {copied ? 'Copied' : `Copy ${label.toLowerCase()}`}
          </Button>
        </div>
      </div>
    </Field>
  )
}

export function CompanionPage() {
  const { user, permissions, can } = useAuth()
  const [address, setAddress] = useState(() => defaultServerURL(window.location.origin, import.meta.env.BASE_URL))
  const [deviceName, setDeviceName] = useState('iPhone')
  const [expiryDays, setExpiryDays] = useState('90')
  const [allowDownloads, setAllowDownloads] = useState(() => can('downloads.write'))
  const [busy, setBusy] = useState(false)
  const [createError, setCreateError] = useState('')
  const [setup, setSetup] = useState<DeviceSetup | null>(null)
  const [secretVisible, setSecretVisible] = useState(false)
  const [copied, setCopied] = useState('')
  const [copyError, setCopyError] = useState('')
  const [tokens, setTokens] = useState<ApiToken[] | null>(null)
  const [listError, setListError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const setupRef = useRef<HTMLInputElement>(null)
  const tokenListRevision = useRef(0)

  const addressResult = normalizeServerURL(address)
  const addressValid = 'url' in addressResult
  const loopbackAddress = addressValid && isLoopbackServerURL(addressResult.url)
  const scopes = companionScopes(permissions, allowDownloads)
  const devices = tokens?.filter(token => isCompanionToken(token.name)) ?? []
  const setupURL = setup ? (addressValid ? addressResult.url : setup.serverURL) : ''
  const setupJSON = setup ? companionSetup(setupURL, setup.token) : ''
  const deepLink = setupURL ? companionDeepLink(setupURL) : ''

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    const revision = tokenListRevision.current
    void authApi
      .listTokens(controller.signal)
      .then(items => {
        if (active && revision === tokenListRevision.current) {
          setTokens(items)
          setListError('')
        }
      })
      .catch(cause => {
        if (active && revision === tokenListRevision.current && !controller.signal.aborted) setListError(errorMessage(cause))
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [attempt])

  useEffect(() => {
    if (setup) setupRef.current?.focus()
  }, [setup])

  async function createDevice(event: FormEvent) {
    event.preventDefault()
    if (!user || busy) return
    if (!addressValid) {
      setCreateError(addressResult.error)
      return
    }
    if (!deviceName.trim()) {
      setCreateError('Name this device so you can recognize it later.')
      return
    }
    if (scopes.length === 0) {
      setCreateError('Your account has no permissions supported by the iOS app, so a device token cannot be created.')
      return
    }
    setBusy(true)
    setCreateError('')
    setCopyError('')
    setCopied('')
    try {
      // The API scopes token ownership to this account; permissions are always explicit.
      const created = await authApi.createToken({
        name: deviceTokenName(deviceName),
        permissions: scopes,
        expiresAt: expiryDateISO(Number(expiryDays)),
      })
      setSetup({ id: created.token.id, name: deviceName.trim(), token: created.secret, serverURL: addressResult.url })
      tokenListRevision.current += 1
      setTokens(list => [created.token, ...(list ?? []).filter(item => item.id !== created.token.id)])
      setAttempt(value => value + 1)
      setSecretVisible(false)
    } catch (cause) {
      setCreateError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  async function copy(label: string, value: string) {
    setCopyError('')
    try {
      if (!navigator.clipboard) throw new Error('The clipboard is unavailable.')
      await navigator.clipboard.writeText(value)
      setCopied(label)
    } catch {
      setCopied('')
      setCopyError('Copying was blocked. Select the value and copy it manually.')
    }
  }

  function hideSetup() {
    setSetup(null)
    setSecretVisible(false)
    setCopied('')
    setCopyError('')
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow="Access"
        icon={SmartphoneIcon}
        title="Connect iOS"
        description="Pair the Constellarr iOS app with this server to browse movies and TV, follow downloads, and check requests and upcoming releases from your phone."
      />

      <Card className="gap-0 py-0">
        <div className="divide-y divide-border">
          <Step step={1} title="Server address" description="Use the same server address you can open in Safari on your phone." state={addressValid ? 'done' : 'current'}>
            <Field
              label="Server address"
              htmlFor="companion-address"
              hint="Include the scheme and port, for example http://192.168.1.10:8080."
              error={address.trim() !== '' && !addressValid ? addressResult.error : undefined}
            >
              <Input
                id="companion-address"
                value={address}
                onChange={event => setAddress(event.target.value)}
                inputMode="url"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={!addressValid}
                aria-describedby={loopbackAddress ? 'companion-loopback-help' : undefined}
                className="font-mono text-xs"
              />
            </Field>
            {loopbackAddress && (
              <div id="companion-loopback-help">
                <Callout tone="warning">
                  A phone cannot reach localhost; that address only works on this computer. Use the server's LAN address or a VPN hostname instead, for example http://192.168.1.10:8080.
                </Callout>
              </div>
            )}
          </Step>

          <Step step={2} title="Device access" description="Name this device and choose what it can do." state={setup ? 'done' : addressValid ? 'current' : 'todo'}>
            <form onSubmit={createDevice} className="space-y-4">
              <FormError message={createError} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Device name" htmlFor="companion-device" hint="Shown in the device list below.">
                  <Input id="companion-device" value={deviceName} onChange={event => setDeviceName(event.target.value)} maxLength={58} required />
                </Field>
                <Field label="Expiry" htmlFor="companion-expiry" hint="The token stops working after this period.">
                  <Select id="companion-expiry" className="w-full" value={expiryDays} onChange={event => setExpiryDays(event.target.value)}>
                    {expiryChoices.map(choice => (
                      <option key={choice.value} value={choice.value}>{choice.label}</option>
                    ))}
                  </Select>
                </Field>
              </div>
              {can('downloads.write') && can('downloads.read') && (
                <Switch
                  id="companion-downloads"
                  label="Allow download controls"
                  description="Pause and resume Usenet and torrent downloads from the phone."
                  checked={allowDownloads}
                  onChange={setAllowDownloads}
                />
              )}
              <div className="well p-4">
                <p className="eyebrow">This device can</p>
                {scopes.length > 0 ? (
                  <ul className="mt-3 grid gap-x-6 gap-y-2 text-[13px] sm:grid-cols-2">
                    {companionCapabilities
                      .filter(capability => scopes.includes(capability.permission))
                      .map(capability => (
                        <li key={capability.permission} className="flex items-start gap-2">
                          <CheckIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-primary" />
                          {capability.label}
                        </li>
                      ))}
                  </ul>
                ) : (
                  <p className="mt-2 text-[13px] text-muted-foreground">
                    Your account has no permissions supported by the iOS app, so a device token cannot be created here.
                  </p>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <Button type="submit" disabled={busy || !addressValid || !deviceName.trim() || scopes.length === 0}>
                  {busy ? <Spinner className="text-current" /> : <SmartphoneIcon data-icon="inline-start" />}
                  {busy ? 'Creating device access…' : 'Create device access'}
                </Button>
                <span className="text-xs text-muted-foreground">The token is shown once, and Constellarr stores only its hash.</span>
              </div>
            </form>
          </Step>

          <Step
            step={3}
            title="Connect the app"
            description={setup ? 'Paste this setup into the iPhone app while the phone is on the same network or VPN.' : 'The setup appears here one time, ready to paste.'}
            state={setup ? 'current' : 'todo'}
          >
            {!setup && (
              <p className="text-[13px] text-muted-foreground">
                Create device access above, then copy the setup into Connect to your server → Paste connection in the iOS app.
              </p>
            )}
            {setup && (
              <>
                <FormError message={copyError} />
                {!addressValid && (
                  <Callout tone="warning">
                    The address in step 1 is not valid right now, so this setup still uses {setup.serverURL}. Fix the address to update it.
                  </Callout>
                )}
                <p className="text-[13px]">
                  Setup for <span className="font-semibold">{setup.name}</span> at <span className="font-mono text-xs break-all">{setupURL}</span>
                </p>
                <CopyField
                  id="companion-setup"
                  label="Setup"
                  value={setupJSON}
                  inputRef={setupRef}
                  copied={copied === 'setup'}
                  onCopy={() => void copy('setup', setupJSON)}
                  hint="In the app, choose Paste connection and paste this text."
                />
                <Callout tone="warning">
                  This token is shown only now; Constellarr stores just its hash. If you lose it, revoke the device below and create a new one.
                </Callout>
                <div className="well space-y-4 p-4">
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                    <Button asChild variant="outline">
                      <a href={deepLink}>
                        <ExternalLinkIcon data-icon="inline-start" />
                        Open Constellarr for iOS
                      </a>
                    </Button>
                    <span className="min-w-0 flex-1 basis-56 text-xs text-muted-foreground">
                      Opens the app on this iPhone with the server address filled in; paste the setup or the token there to finish.
                    </span>
                  </div>
                  <CopyField id="companion-address-copy" label="Server address" value={setupURL} copied={copied === 'address'} onCopy={() => void copy('address', setupURL)} />
                  <CopyField
                    id="companion-token"
                    label="Token"
                    value={setup.token}
                    type={secretVisible ? 'text' : 'password'}
                    copied={copied === 'token'}
                    onCopy={() => void copy('token', setup.token)}
                  >
                    <Button type="button" variant="outline" aria-pressed={secretVisible} onClick={() => setSecretVisible(value => !value)}>
                      {secretVisible ? <EyeOffIcon data-icon="inline-start" /> : <EyeIcon data-icon="inline-start" />}
                      {secretVisible ? 'Hide' : 'Show'}
                    </Button>
                  </CopyField>
                </div>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                  <Button type="button" variant="ghost" onClick={hideSetup}>Hide setup</Button>
                  <span className="min-w-0 flex-1 basis-56 text-xs text-muted-foreground">
                    Hiding removes the token from this page; the device stays connected until you revoke it below.
                  </span>
                </div>
              </>
            )}
            <p role="status" className="sr-only">{copied ? `${copied} copied` : ''}</p>
          </Step>
        </div>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>iOS devices</CardTitle>
          <CardDescription>Manage access for your devices. Signed in as {user?.name}.</CardDescription>
        </CardHeader>
        <CardContent className="gap-3">
          {listError && (
            <ErrorNote
              onRetry={() => {
                setListError('')
                setAttempt(value => value + 1)
              }}
            >
              {listError}
            </ErrorNote>
          )}
          {!tokens && !listError && <LoadingRows label="Loading devices…" rows={2} />}
          {tokens && devices.length === 0 && (
            <EmptyState compact icon={SmartphoneIcon} title="No iOS devices yet" description="Create device access above to connect your first phone." />
          )}
          {devices.length > 0 && (
            <ul className="well divide-y divide-border">
              {devices.map(token => {
                const label = companionDeviceLabel(token.name)
                return (
                  <li key={token.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3.5">
                    <IconTile icon={SmartphoneIcon} />
                    <div className="min-w-0 flex-1 basis-56 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                        <p className="truncate text-sm font-semibold">{label}</p>
                        <ExpiryBadge expiresAt={token.expiresAt} />
                        <span className="text-xs text-muted-foreground">{token.lastUsedAt ? `Used ${formatAge(token.lastUsedAt)}` : 'Never used'}</span>
                      </div>
                      <p className="text-xs break-words text-muted-foreground">
                        {token.permissions.length ? token.permissions.map(capabilityLabel).join(' · ') : 'No permissions'}
                      </p>
                    </div>
                    <ConfirmDialog
                      trigger={
                        <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" aria-label={`Revoke ${label}`}>
                          Revoke
                        </Button>
                      }
                      title="Revoke device access"
                      description={`Revoke ${label}? The app using it loses access immediately.`}
                      confirmLabel="Revoke token"
                      onConfirm={async () => {
                        await authApi.revokeToken(token.id)
                        tokenListRevision.current += 1
                        setAttempt(value => value + 1)
                        setTokens(list => list?.filter(item => item.id !== token.id) ?? null)
                        if (setup?.id === token.id) hideSetup()
                      }}
                    />
                  </li>
                )
              })}
            </ul>
          )}
        </CardContent>
      </Card>

      <p className="max-w-3xl text-[13px] text-muted-foreground">
        Library editing and server settings open in the web companion. Widgets, Live Activities, and playback currently use the iOS app’s direct-service connections.
      </p>
    </div>
  )
}
