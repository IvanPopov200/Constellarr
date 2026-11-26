import { useState, type FormEvent } from 'react'
import { AuthCard, FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/api'
import { useAuth } from '@/lib/auth-context'

type Errors = { name?: string; password?: string; confirm?: string }

function validate(name: string, password: string, confirm: string): Errors {
  return {
    name: name.trim().length < 2 ? 'Use at least 2 characters.' : undefined,
    password: password.length < 8 ? 'Use at least 8 characters.' : undefined,
    confirm: confirm !== password ? 'The passwords don’t match.' : undefined,
  }
}

export function AuthSetup() {
  const { completeSetup } = useAuth()
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [checked, setChecked] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // Field errors appear after the first submit and then follow the input as it is corrected.
  const errors = checked ? validate(name, password, confirm) : {}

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
    } catch (cause) {
      setError(errorMessage(cause))
      setBusy(false)
    }
  }

  return (
    <AuthCard title="Welcome to Constellarr" description="Create the administrator account. It manages users, roles, and server settings.">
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
        <Button type="submit" size="lg" className="mt-2 w-full" disabled={busy}>
          <span className={busy ? 'invisible' : undefined}>Create account</span>
          {busy && <Spinner className="absolute text-current" />}
        </Button>
      </form>
    </AuthCard>
  )
}
