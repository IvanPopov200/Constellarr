import { useEffect, useState } from 'react'
import { CheckIcon, CopyIcon } from 'lucide-react'
import { encode } from 'uqr'
import { FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { loadTokens, useLoad } from '@/components/users-data'
import { Devices } from '@/components/users-shared'
import { errorMessage } from '@/lib/api'
import { authApi, type Pairing } from '@/lib/auth-api'
import { defaultServerURL, isLoopbackServerURL, normalizeServerURL, pairingLink } from '@/lib/companion'

// Copy with a brief "Copied" state; the fixed width keeps the button from jumping.
function CopyButton({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 2000)
    return () => window.clearTimeout(timer)
  }, [copied])
  return (
    <Button
      type="button"
      variant="outline"
      className="min-w-28"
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

// Dark modules on a white tile so phone cameras read it in either theme.
function QrCode({ value }: { value: string }) {
  const { size, data } = encode(value, { ecc: 'M', border: 2 })
  const path = data.flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : ''))).join('')
  return (
    <svg viewBox={`0 0 ${size} ${size}`} role="img" aria-label="QR code for the pairing link" className="size-56 shrink-0 rounded-lg bg-white" shapeRendering="crispEdges">
      <path d={path} fill="#000" />
    </svg>
  )
}

export function CompanionPage() {
  const tokens = useLoad(loadTokens)
  const [address, setAddress] = useState(() => defaultServerURL(window.location.origin, import.meta.env.BASE_URL))
  const [pairing, setPairing] = useState<Pairing | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const addressResult = normalizeServerURL(address)
  const addressURL = 'url' in addressResult ? addressResult.url : ''
  const loopback = Boolean(addressURL) && isLoopbackServerURL(addressURL)
  const link = pairing && addressURL ? pairingLink(addressURL, pairing.code) : ''

  // Hide the code once it expires so nobody scans a dead link.
  useEffect(() => {
    if (!pairing) return
    const timer = window.setTimeout(() => setPairing(null), Math.max(0, Date.parse(pairing.expiresAt) - Date.now()))
    return () => window.clearTimeout(timer)
  }, [pairing])

  async function start() {
    setBusy(true)
    setError('')
    try {
      setPairing(await authApi.startPairing())
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  function done() {
    setPairing(null)
    tokens.retry()
  }

  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Connect a phone" />
      <div>
        <SettingsSection title="Server address" description="How your phone reaches this server, as you would type it in its browser.">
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

        <SettingsSection
          title="Pair a phone"
          description="Scan the code with the Constellarr app on Android or iOS. You can also sign in from the app with your name and password, or paste an API token from My account."
        >
          {pairing && link ? (
            <div className="flex flex-col gap-5 sm:flex-row sm:items-start">
              <QrCode value={link} />
              <div className="min-w-0 flex-1 space-y-4">
                <p className="text-[13.5px] leading-relaxed">
                  Open the camera or the app and scan the code. It works once and expires at {new Date(pairing.expiresAt).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}.
                </p>
                <Field label="Pairing link" htmlFor="companion-link">
                  <div className="flex gap-2">
                    <Input id="companion-link" readOnly value={link} className="font-mono text-[12.5px]" onFocus={event => event.currentTarget.select()} />
                    <CopyButton value={link} label="Copy" />
                  </div>
                </Field>
                <Button type="button" variant="outline" onClick={done}>Done</Button>
              </div>
            </div>
          ) : (
            <div className="space-y-3">
              <FormError message={error} />
              <Button type="button" onClick={() => void start()} disabled={busy || !addressURL} busy={busy}>
                Show pairing code
              </Button>
            </div>
          )}
        </SettingsSection>

        <Devices tokens={tokens} />
      </div>
    </div>
  )
}
