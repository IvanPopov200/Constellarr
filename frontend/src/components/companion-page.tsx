import { useEffect, useState, type FormEvent } from 'react'
import { CheckIcon, CopyIcon, EyeIcon, EyeOffIcon } from 'lucide-react'
import { FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm'
import { Disclosure } from '@/components/ui/disclosure'
import { Callout, EmptyState, ErrorNote, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { List, ListRow } from '@/components/ui/list'
import { PageHeader } from '@/components/ui/page'
import { Select } from '@/components/ui/select'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { useLoad, useRowFocus } from '@/components/users-data'
import { Expiry } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { authApi } from '@/lib/auth-api'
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

const loadTokens = (signal: AbortSignal) => authApi.listTokens(signal)

// Copy with a brief "Copied" state; the fixed width keeps the button from jumping.
function CopyButton({ value, label, variant = 'outline', autoFocus }: { value: string; label: string; variant?: 'default' | 'outline'; autoFocus?: boolean }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 2000)
    return () => window.clearTimeout(timer)
  }, [copied])
  return (
    <Button
      type="button"
      variant={variant}
      autoFocus={autoFocus}
      className="min-w-32"
      onClick={() =>
        navigator.clipboard
          .writeText(value)
          .then(() => setCopied(true))
          .catch(() => toast('Copying was blocked. Select the text and copy it manually.', { tone: 'error' }))
      }
    >
      {copied ? <CheckIcon data-icon="inline-start" /> : <CopyIcon data-icon="inline-start" />}
      {copied ? 'Copied' : label}
      <span role="status" className="sr-only">{copied ? 'Copied' : ''}</span>
    </Button>
  )
}

function Setup({ setup, serverURL, onDone }: { setup: DeviceSetup; serverURL: string; onDone: () => void }) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="space-y-4">
      <p className="text-[13.5px] leading-relaxed">
        <span className="font-medium">{setup.name}</span> is ready. In the iOS app, choose <span className="font-medium">Connect to your server › Paste connection</span> and paste the setup.
      </p>
      <div className="flex flex-wrap gap-2">
        <CopyButton value={companionSetup(serverURL, setup.token)} label="Copy setup" variant="default" autoFocus />
        <Button asChild variant="outline">
          <a href={companionDeepLink(serverURL)}>Open the iOS app</a>
        </Button>
      </div>
      <p className="text-xs text-muted-foreground">The token is shown only now. If you lose it, revoke the device and create another.</p>
      <Disclosure title="Enter the details by hand">
        <div className="space-y-4">
          <Field label="Server address" htmlFor="companion-setup-address">
            <div className="flex gap-2">
              <Input id="companion-setup-address" readOnly value={serverURL} className="font-mono text-[12.5px]" onFocus={event => event.currentTarget.select()} />
              <CopyButton value={serverURL} label="Copy" />
            </div>
          </Field>
          <Field label="Token" htmlFor="companion-setup-token">
            <div className="flex gap-2">
              <div className="relative min-w-0 flex-1">
                <Input id="companion-setup-token" readOnly type={visible ? 'text' : 'password'} value={setup.token} className="pr-10 font-mono text-[12.5px]" onFocus={event => event.currentTarget.select()} />
                <button
                  type="button"
                  aria-label={visible ? 'Hide token' : 'Show token'}
                  aria-pressed={visible}
                  onClick={() => setVisible(value => !value)}
                  className="absolute inset-y-0 right-0 grid w-10 place-items-center rounded-r-lg text-faint-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                >
                  {visible ? <EyeOffIcon aria-hidden="true" className="size-4" /> : <EyeIcon aria-hidden="true" className="size-4" />}
                </button>
              </div>
              <CopyButton value={setup.token} label="Copy" />
            </div>
          </Field>
        </div>
      </Disclosure>
      <Button type="button" variant="outline" onClick={onDone}>Done</Button>
    </div>
  )
}

export function CompanionPage() {
  const { user, permissions, can } = useAuth()
  const { data: tokens, setData: setTokens, error: listError, retry } = useLoad(loadTokens)
  const [address, setAddress] = useState(() => defaultServerURL(window.location.origin, import.meta.env.BASE_URL))
  const [deviceName, setDeviceName] = useState('iPhone')
  const [expiryDays, setExpiryDays] = useState('90')
  const [allowDownloads, setAllowDownloads] = useState(() => can('downloads.write'))
  const [busy, setBusy] = useState(false)
  const [createError, setCreateError] = useState('')
  const [setup, setSetup] = useState<DeviceSetup | null>(null)

  const addressResult = normalizeServerURL(address)
  const addressURL = 'url' in addressResult ? addressResult.url : ''
  const loopback = Boolean(addressURL) && isLoopbackServerURL(addressURL)
  const usable = Boolean(addressURL) && !loopback
  const scopes = companionScopes(permissions, allowDownloads)
  const devices = tokens?.filter(token => isCompanionToken(token.name))
  const { list: listRef, fallback: fallbackRef, removing } = useRowFocus<HTMLInputElement>(devices)

  async function createDevice(event: FormEvent) {
    event.preventDefault()
    if (!user || busy) return
    if (!usable) return setCreateError('error' in addressResult ? addressResult.error : 'Use an address your phone can reach.')
    if (!deviceName.trim()) return setCreateError('Name this device so you can recognise it later.')
    setBusy(true)
    setCreateError('')
    try {
      // Device tokens always carry explicit permissions, never the account's full set.
      const created = await authApi.createToken({ name: deviceTokenName(deviceName), permissions: scopes, expiresAt: expiryDateISO(Number(expiryDays)) })
      setSetup({ id: created.token.id, name: deviceName.trim(), token: created.secret, serverURL: addressURL })
      setTokens(list => [created.token, ...(list ?? [])])
    } catch (cause) {
      setCreateError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Connect iOS" />
      <div>
        <SettingsSection title="Server address" description="How your iPhone reaches this server, as you would type it in Safari.">
          <Field label="Address" htmlFor="companion-address" error={address.trim() && 'error' in addressResult ? addressResult.error : undefined}>
            <Input
              id="companion-address"
              value={address}
              onChange={event => setAddress(event.target.value)}
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              placeholder="http://192.168.1.10:8080"
              className="font-mono text-[12.5px]"
            />
          </Field>
          {loopback && (
            <Callout tone="warning">
              <span className="text-foreground">Your phone cannot reach {new URL(addressURL).hostname}; it only works on this computer. Use the server’s network address or VPN name instead, such as http://192.168.1.10:8080.</span>
            </Callout>
          )}
        </SettingsSection>

        <SettingsSection title="New device" description={setup ? undefined : 'Creates a token that only this device uses.'}>
          {setup ? (
            <Setup setup={setup} serverURL={usable ? addressURL : setup.serverURL} onDone={() => setSetup(null)} />
          ) : scopes.length === 0 ? (
            <p className="text-[13px] text-muted-foreground">Your role has none of the permissions the iOS app uses, so it cannot be connected.</p>
          ) : (
            <form onSubmit={createDevice} className="space-y-5">
              <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_10rem]">
                <Field label="Device name" htmlFor="companion-device">
                  <Input ref={fallbackRef} id="companion-device" value={deviceName} onChange={event => setDeviceName(event.target.value)} maxLength={58} autoComplete="off" />
                </Field>
                <Field label="Expires" htmlFor="companion-expiry">
                  <Select id="companion-expiry" className="w-full" value={expiryDays} onChange={event => setExpiryDays(event.target.value)}>
                    <option value="30">In 30 days</option>
                    <option value="90">In 90 days</option>
                    <option value="365">In a year</option>
                  </Select>
                </Field>
              </div>
              {can('downloads.write') && can('downloads.read') && (
                <Switch id="companion-downloads" label="Allow download controls" checked={allowDownloads} onChange={setAllowDownloads} />
              )}
              <div>
                <p className="eyebrow">This device can</p>
                <ul className="mt-2 grid gap-x-6 gap-y-1.5 text-[13px] sm:grid-cols-2">
                  {companionCapabilities.filter(capability => scopes.includes(capability.permission)).map(capability => (
                    <li key={capability.permission} className="flex items-start gap-2">
                      <CheckIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                      {capability.label}
                    </li>
                  ))}
                </ul>
              </div>
              <FormError message={createError} />
              <Button type="submit" disabled={busy || !usable || !deviceName.trim()} className="relative">
                <span className={busy ? 'invisible' : undefined}>Create device access</span>
                {busy && <Spinner className="absolute text-current" />}
              </Button>
            </form>
          )}
        </SettingsSection>

        <SettingsSection title="Devices">
          {listError && <ErrorNote onRetry={retry}>{listError}</ErrorNote>}
          {!tokens && !listError && <SkeletonRows rows={2} label="Loading devices" />}
          {devices?.length === 0 && <EmptyState compact className="pt-0" title="No devices yet" description="Phones you connect appear here." />}
          {devices && devices.length > 0 && (
            <List ref={listRef}>
              {devices.map((token, index) => {
                const label = companionDeviceLabel(token.name)
                return (
                  <ListRow
                    key={token.id}
                    title={label}
                    subtitle={
                      <span title={token.permissions.map(capabilityLabel).join(', ')}>
                        <Expiry expiresAt={token.expiresAt} /> · {token.lastUsedAt ? `Used ${formatAge(token.lastUsedAt)}` : 'Never used'}
                      </span>
                    }
                    trailing={
                      <ConfirmDialog
                        trigger={<Button variant="ghost" size="sm" aria-label={`Revoke ${label}`}>Revoke</Button>}
                        title={`Revoke ${label}?`}
                        description="The app on that device loses access immediately."
                        confirmLabel="Revoke"
                        onConfirm={async () => {
                          await authApi.revokeToken(token.id)
                          removing(index)
                          setTokens(list => list?.filter(item => item.id !== token.id) ?? null)
                          if (setup?.id === token.id) setSetup(null)
                          toast(`${label} revoked`)
                        }}
                      />
                    }
                  />
                )
              })}
            </List>
          )}
        </SettingsSection>
      </div>
    </div>
  )
}
