import { useState } from 'react'
import { PlugZapIcon, SearchIcon, ServerIcon, SettingsIcon } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Live } from '@/components/home-rails'
import { Badge, StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { ErrorNote, Skeleton, Spinner } from '@/components/ui/feedback'
import { api, errorMessage, type Sources, type SourceTest, type SourceTestResult } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'

function SourceRow({ icon: Icon, name, detail, configured, result }: {
  icon: LucideIcon
  name: string
  detail: string
  configured: boolean
  result?: SourceTestResult
}) {
  return (
    <li className="flex items-center gap-3 py-3 first:pt-0 last:pb-0">
      <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-white/[0.05] text-muted-foreground">
        <Icon aria-hidden="true" className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-[13.5px] font-medium">{name}</p>
        <p className="truncate text-xs text-muted-foreground">{detail}</p>
        {result && !result.ok && result.error && <p className="mt-0.5 text-xs break-words text-destructive">{result.error}</p>}
      </div>
      {result ? (
        <Badge variant={result.ok ? 'success' : 'destructive'}>{result.ok ? 'Connected' : 'Failed'}</Badge>
      ) : (
        <StatusDot tone={configured ? 'success' : 'warning'} className="shrink-0 text-muted-foreground">
          {configured ? 'Configured' : 'Not configured'}
        </StatusDot>
      )}
    </li>
  )
}

export function SourcesCard({ live }: { live: Live<Sources> }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.settingsWrite)
  const [testing, setTesting] = useState(false)
  const [test, setTest] = useState<SourceTest | null>(null)
  const [testError, setTestError] = useState<string | null>(null)
  const sources = live.data

  const runTest = async () => {
    setTesting(true)
    setTest(null)
    setTestError(null)
    try {
      setTest(await api.testSources())
    } catch (cause) {
      setTestError(errorMessage(cause))
    } finally {
      setTesting(false)
    }
  }

  const configuredCount = sources ? Number(sources.indexer.configured) + Number(sources.usenet.configured) : 0

  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle role="heading" aria-level={2}>
          <PlugZapIcon aria-hidden="true" />
          Sources
        </CardTitle>
        <CardDescription>Indexer and Usenet connections.</CardDescription>
        {sources && (
          <CardAction>
            <Badge variant={configuredCount === 2 ? 'success' : 'warning'}>{configuredCount} of 2 configured</Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent>
        {sources === null && !live.error && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-full" />
          </div>
        )}

        {live.error && !sources && <ErrorNote onRetry={live.retry}>{live.error}</ErrorNote>}

        {sources && (
          <ul aria-live="polite" className="flex flex-col divide-y divide-border">
            <SourceRow icon={SearchIcon} name={sources.indexer.name} detail="Usenet indexer" configured={sources.indexer.configured} result={test?.indexer} />
            <SourceRow
              icon={ServerIcon}
              name={sources.usenet.name}
              detail={sources.usenet.host ? `${sources.usenet.host}:${sources.usenet.port} · ${sources.usenet.connections} connections` : 'No host configured'}
              configured={sources.usenet.configured}
              result={test?.usenet}
            />
          </ul>
        )}

        {testError && <p role="alert" className="text-[13px] text-destructive">{testError}</p>}

        <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3">
          {canWrite && (
            <Button size="sm" variant="outline" disabled={testing} onClick={() => void runTest()}>
              {testing && <Spinner className="text-current" />}
              {testing ? 'Testing…' : 'Test connections'}
            </Button>
          )}
          <Button asChild size="sm" variant="ghost">
            <a href="#connections">
              <SettingsIcon data-icon="inline-start" />
              Manage connections
            </a>
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
