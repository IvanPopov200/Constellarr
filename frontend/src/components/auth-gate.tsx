import type { ReactNode } from 'react'
import { RotateCcwIcon } from 'lucide-react'
import { AuthLogin } from '@/components/auth-login'
import { AuthSetup } from '@/components/auth-setup'
import { BrandMark } from '@/components/brand-mark'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Callout, LoadingState } from '@/components/ui/feedback'
import { useAuth } from '@/lib/auth-context'

// These screens render outside the app shell, so they bring their own sky.
function AuthStage({ children }: { children: ReactNode }) {
  return (
    <>
      <div aria-hidden="true" className="app-sky" />
      <main className="grid min-h-svh place-items-center px-4 py-10">{children}</main>
    </>
  )
}

function BrandTile() {
  return (
    <span className="grid size-14 place-items-center rounded-2xl bg-gradient-to-br from-primary/25 to-primary/5 text-primary shadow-[0_0_56px_-8px_color-mix(in_oklab,var(--primary)_60%,transparent)] ring-1 ring-primary/30">
      <BrandMark className="size-8" />
    </span>
  )
}

export function AuthCard({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <AuthStage>
      <div className="w-full max-w-[26rem]">
        <div className="mb-7 flex flex-col items-center gap-3.5">
          <BrandTile />
          <span className="font-heading text-2xl font-extrabold tracking-[-0.03em]">Constellarr</span>
        </div>
        <Card className="[--card-spacing:--spacing(6)] shadow-overlay">
          <CardHeader>
            <CardTitle className="text-lg">{title}</CardTitle>
            <CardDescription>{description}</CardDescription>
          </CardHeader>
          <CardContent>{children}</CardContent>
        </Card>
      </div>
    </AuthStage>
  )
}

export function AuthGate({ children }: { children: ReactNode }) {
  const { status, error, retry } = useAuth()

  if (status === 'authenticated') return <>{children}</>

  if (status === 'loading') {
    return (
      <AuthStage>
        <div className="flex flex-col items-center gap-5">
          <BrandTile />
          <LoadingState>Checking your session…</LoadingState>
        </div>
      </AuthStage>
    )
  }

  if (status === 'setup') return <AuthSetup />

  if (status === 'error') {
    return (
      <AuthCard title="Can’t reach Constellarr" description="The server did not answer the session check.">
        <div className="space-y-4">
          <Callout tone="danger">{error || 'The backend could not be reached.'}</Callout>
          <Button className="w-full" onClick={retry}>
            <RotateCcwIcon data-icon="inline-start" />
            Try again
          </Button>
        </div>
      </AuthCard>
    )
  }

  return <AuthLogin notice={error} />
}

export function Can({
  permission,
  mode = 'all',
  fallback = null,
  children,
}: {
  permission: string | string[]
  mode?: 'all' | 'any'
  fallback?: ReactNode
  children: ReactNode
}) {
  const { can } = useAuth()
  return <>{can(permission, mode) ? children : fallback}</>
}

// Inline form error that renders nothing while the message is empty.
export function FormError({ message, className }: { message: string; className?: string }) {
  return message ? <Callout tone="danger" className={className}>{message}</Callout> : null
}
