import { useState, type FormEvent } from 'react'
import { AuthCard, FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'
import { isPublicCleartextHTTP } from '@/lib/jellyfin-url'

type Errors = { name?: string; password?: string; confirm?: string }
type JellyfinErrors = { url?: string; key?: string; name?: string }

function validate(name: string, password: string, confirm: string): Errors {
  return {
    name: name.trim().length < 2 ? 'Use at least 2 characters.' : undefined,
    password: password.length < 8 ? 'Use at least 8 characters.' : undefined,
    confirm: confirm !== password ? 'The passwords don’t match.' : undefined,
  }
}

function validateJellyfin(url: string, apiKey: string, name: string): JellyfinErrors {
  return {
    url: !url.trim() ? 'Enter the Jellyfin server URL.' : undefined,
    key: !apiKey.trim() ? 'Enter the Jellyfin API key.' : undefined,
    name: !name.trim() ? 'Enter the Jellyfin administrator name.' : undefined,
  }
}

function JellyfinSetup({ onBack }: { onBack: () => void }) {
  const { completeJellyfinSetup } = useAuth()
  const [url, setUrl] = useState('')
  const [apiKey, setApiKey] = useState('')
  const [publicURL, setPublicURL] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [checked, setChecked] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const errors = checked ? validateJellyfin(url, apiKey, name) : {}

  async function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    const found = validateJellyfin(url, apiKey, name)
    const first = (['url', 'key', 'name'] as const).find((key) => found[key])
    if (first) {
      document.getElementById(`setup-jellyfin-${first}`)?.focus()
      return
    }
    setBusy(true)
    setError('')
    try {
      await completeJellyfinSetup({
        url: url.trim(),
        apiKey: apiKey.trim(),
        ...(publicURL.trim() ? { publicURL: publicURL.trim() } : {}),
        name: name.trim(),
        password,
      })
      window.location.hash = 'setup'
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <AuthCard title="Set up with Jellyfin" description="Connect your Jellyfin server and sign in with a Jellyfin administrator account.">
      <form onSubmit={submit} noValidate className="flex flex-col gap-4">
        <Field label="Server URL" htmlFor="setup-jellyfin-url" error={errors.url}>
          <Input id="setup-jellyfin-url" type="url" value={url} onChange={(event) => setUrl(event.target.value)} placeholder="http://jellyfin:8096" spellCheck={false} autoFocus className="h-10" />
        </Field>
        {isPublicCleartextHTTP(url) && (
          <Callout tone="warning" live>
            The Jellyfin server URL uses unencrypted HTTP on a public address. Constellarr refuses to send passwords, tokens, or API keys over public plain HTTP — use HTTPS or a private network address.
          </Callout>
        )}
        <Field label="Jellyfin API key" htmlFor="setup-jellyfin-key" error={errors.key}>
          <Input id="setup-jellyfin-key" type="password" value={apiKey} onChange={(event) => setApiKey(event.target.value)} autoComplete="off" className="h-10" />
        </Field>
        <Field label="Public URL (optional)" htmlFor="setup-jellyfin-public-url">
          <Input id="setup-jellyfin-public-url" type="url" value={publicURL} onChange={(event) => setPublicURL(event.target.value)} placeholder="https://jellyfin.example.com" spellCheck={false} className="h-10" />
        </Field>
        <Field label="Jellyfin administrator name" htmlFor="setup-jellyfin-name" error={errors.name}>
          <Input id="setup-jellyfin-name" value={name} onChange={(event) => setName(event.target.value)} autoComplete="username" autoCapitalize="none" spellCheck={false} className="h-10" />
        </Field>
        <Field label="Password" htmlFor="setup-jellyfin-password">
          <Input id="setup-jellyfin-password" type="password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="current-password" className="h-10" />
        </Field>
        <FormError message={error} />
        <Button type="submit" size="lg" className="mt-2 w-full" busy={busy}>
          Connect and continue
        </Button>
        <Button type="button" variant="outline" size="lg" className="w-full" disabled={busy} onClick={onBack}>
          Create a local account instead
        </Button>
      </form>
    </AuthCard>
  )
}

export function AuthSetup() {
  const { completeSetup } = useAuth()
  const [jellyfinMode, setJellyfinMode] = useState(false)
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [checked, setChecked] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // Field errors appear after the first submit and then follow the input as it is corrected.
  const errors = checked ? validate(name, password, confirm) : {}

  if (jellyfinMode) return <JellyfinSetup onBack={() => setJellyfinMode(false)} />

  async function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    const found = validate(name, password, confirm)
    const first = (['name', 'password', 'confirm'] as const).find((key) => found[key])
    if (first) {
      document.getElementById(`setup-${first}`)?.focus()
      return
    }
    setBusy(true)
    setError('')
    try {
      await completeSetup({ name: name.trim(), password })
      window.location.hash = 'setup'
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <AuthCard title="Welcome to Constellarr" description="Create the administrator account. It manages users and server settings; a short setup guide comes next.">
      <form onSubmit={submit} noValidate className="flex flex-col gap-4">
        <Field label="Name" htmlFor="setup-name" error={errors.name}>
          <Input id="setup-name" value={name} onChange={(event) => setName(event.target.value)} autoComplete="username" autoCapitalize="none" spellCheck={false} autoFocus className="h-10" />
        </Field>
        <Field label="Password" htmlFor="setup-password" error={errors.password} hint={errors.password ? undefined : 'At least 8 characters.'}>
          <Input id="setup-password" type="password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="new-password" className="h-10" />
        </Field>
        <Field label="Confirm password" htmlFor="setup-confirm" error={errors.confirm}>
          <Input id="setup-confirm" type="password" value={confirm} onChange={(event) => setConfirm(event.target.value)} autoComplete="new-password" className="h-10" />
        </Field>
        <FormError message={error} />
        <Button type="submit" size="lg" className="mt-2 w-full" busy={busy}>
          Create account
        </Button>
        <Button type="button" variant="outline" size="lg" className="w-full" disabled={busy} onClick={() => setJellyfinMode(true)}>
          Connect existing Jellyfin
        </Button>
      </form>
    </AuthCard>
  )
}
