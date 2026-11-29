import type { ReactNode } from 'react'
import { RotateCcwIcon } from 'lucide-react'
import { AuthLogin } from '@/components/auth-login'
import { AuthSetup } from '@/components/auth-setup'
import { BrandMark } from '@/components/brand-mark'
import { Button } from '@/components/ui/button'
import { Callout, Spinner } from '@/components/ui/feedback'
import { useAuth } from '@/lib/auth-context'

// Signed-out screens: the mark, a large title, and the form in one quiet column.
export function AuthCard({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <main className="grid min-h-svh place-items-center px-4 py-12">
      <div className="w-full max-w-[22rem] animate-rise motion-reduce:animate-none">
        <BrandMark className="size-8 text-foreground" />
        <h1 className="mt-7 font-display text-[28px] leading-tight">{title}</h1>
        {description && <p className="mt-1.5 text-[14px] leading-relaxed text-muted-foreground">{description}</p>}
        <div className="mt-7">{children}</div>
      </div>
    </main>
  )
}

export function AuthGate({ children }: { children: ReactNode }) {
  const { status, error, retry } = useAuth()

  if (status === 'authenticated') return <>{children}</>

  if (status === 'loading') {
    return (
      <main className="grid min-h-svh place-items-center" role="status" aria-label="Checking your session">
        {/* Delayed so a fast session check never flashes a spinner. */}
        <div className="[animation:rise_200ms_400ms_both]">
          <Spinner className="size-5" />
        </div>
      </main>
    )
  }

  if (status === 'setup') return <AuthSetup />

  if (status === 'error') {
    return (
      <AuthCard title="Can’t reach Constellarr">
        <div className="flex flex-col gap-5">
          <Callout tone="danger">{error || 'The server did not answer. Check that it is running, then try again.'}</Callout>
          <Button size="lg" className="w-full" onClick={retry}>
            <RotateCcwIcon data-icon="inline-start" />
            Try again
          </Button>
        </div>
      </AuthCard>
    )
  }

  return <AuthLogin notice={error} />
}

// Inline form error that renders nothing while the message is empty.
export function FormError({ message, className }: { message: string; className?: string }) {
  return message ? <Callout tone="danger" className={className}>{message}</Callout> : null
}
