import { useRef, useState, type FormEvent } from 'react'
import { EyeIcon, EyeOffIcon } from 'lucide-react'
import { AuthCard, FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'

export function AuthLogin({ notice = '' }: { notice?: string }) {
  const { login, jellyfin } = useAuth()
  const [viaJellyfin, setViaJellyfin] = useState(false)
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [visible, setVisible] = useState(false)
  const [missing, setMissing] = useState({ name: false, password: false })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [submitted, setSubmitted] = useState(false)
  const passwordRef = useRef<HTMLInputElement>(null)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSubmitted(true)
    // Jellyfin allows accounts without a password.
    const empty = { name: !name.trim(), password: !password && !viaJellyfin }
    setMissing(empty)
    if (empty.name || empty.password) {
      document.getElementById(empty.name ? 'login-name' : 'login-password')?.focus()
      return
    }
    setBusy(true)
    setError('')
    try {
      await login({ name: name.trim(), password }, viaJellyfin)
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
      // Selecting the password lets the next attempt be typed straight over it.
      requestAnimationFrame(() => {
        passwordRef.current?.focus()
        passwordRef.current?.select()
      })
    }
  }

  return (
    <AuthCard title={viaJellyfin ? 'Sign in with Jellyfin' : 'Sign in to Constellarr'} description={viaJellyfin ? 'Use your Jellyfin name and password.' : undefined}>
      <form onSubmit={submit} noValidate className="flex flex-col gap-4">
        {notice && !submitted && <Callout tone="warning" live>{notice}</Callout>}
        <Field label="Name" htmlFor="login-name" error={missing.name && 'Enter your name.'}>
          <Input
            id="login-name"
            value={name}
            onChange={(event) => {
              setName(event.target.value)
              setMissing((current) => ({ ...current, name: false }))
            }}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            className="h-10"
          />
        </Field>
        <Field label="Password" htmlFor="login-password" error={missing.password && 'Enter your password.'}>
          <div className="relative">
            <Input
              id="login-password"
              ref={passwordRef}
              type={visible ? 'text' : 'password'}
              value={password}
              onChange={(event) => {
                setPassword(event.target.value)
                setMissing((current) => ({ ...current, password: false }))
              }}
              autoComplete="current-password"
              aria-invalid={missing.password || undefined}
              aria-describedby={missing.password ? 'login-password-error' : undefined}
              className="h-10 pr-11"
            />
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="absolute top-1 right-1"
              aria-label={visible ? 'Hide password' : 'Show password'}
              aria-pressed={visible}
              onClick={() => setVisible(!visible)}
            >
              {visible ? <EyeOffIcon /> : <EyeIcon />}
            </Button>
          </div>
        </Field>
        <FormError message={error} />
        <Button type="submit" size="lg" className="mt-2 w-full" busy={busy}>
          {viaJellyfin ? 'Sign in with Jellyfin' : 'Sign in'}
        </Button>
        {jellyfin && (
          <Button
            type="button"
            variant="outline"
            size="lg"
            className="w-full"
            disabled={busy}
            onClick={() => {
              setViaJellyfin(!viaJellyfin)
              setError('')
              setMissing({ name: false, password: false })
            }}
          >
            {viaJellyfin ? 'Use a Constellarr account' : 'Sign in with Jellyfin'}
          </Button>
        )}
        {error && !viaJellyfin && <p className="text-[13px] leading-relaxed text-muted-foreground">Forgot your password? Another administrator can reset it in Users & access.</p>}
      </form>
    </AuthCard>
  )
}
