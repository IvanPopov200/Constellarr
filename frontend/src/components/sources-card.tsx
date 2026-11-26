import { useState } from 'react'
import type { Live } from '@/components/home-rails'
import { StatusDot } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorNote, SkeletonRows, Spinner } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { SectionHeader } from '@/components/ui/page'
import { api, errorMessage, type Sources, type SourceTest, type SourceTestResult } from '@/lib/api'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'

// Same words as Settings › Connections: configured services show nothing until tested.
function Status({ configured, result }: { configured: boolean; result?: SourceTestResult }) {
  if (result) return <StatusDot tone={result.ok ? 'success' : 'destructive'}>{result.ok ? 'Connected' : 'Failed'}</StatusDot>
  return configured ? null : <StatusDot tone="primary">Not set up</StatusDot>
}

// Home summary of the download sources, with a quick connection test.
export function SourcesCard({ live }: { live: Live<Sources> }) {
  const { can } = useAuth()
  const [testing, setTesting] = useState(false)
  const [test, setTest] = useState<SourceTest | null>(null)
  const [testError, setTestError] = useState('')
  const sources = live.data

  async function runTest() {
    setTesting(true)
    setTestError('')
    try {
      setTest(await api.testSources())
    } catch (cause) {
      setTestError(errorMessage(cause))
    } finally {
      setTesting(false)
    }
  }

  const failure = test && [test.indexer, test.usenet].find(result => !result.ok)?.error
  return (
    <section className="space-y-3">
      <SectionHeader
        title="Sources"
        action={
          <>
            {can(accessPermissions.settingsWrite) && sources && (
              <Button size="sm" variant="ghost" disabled={testing} onClick={() => void runTest()} className="relative">
                <span className={testing ? 'invisible' : undefined}>Test</span>
                {testing && <Spinner className="absolute text-current" />}
              </Button>
            )}
            <Button asChild size="sm" variant="ghost">
              <a href="#connections">Manage</a>
            </Button>
          </>
        }
      />
      {!sources && !live.error && <SkeletonRows rows={2} label="Loading sources" />}
      {live.error && !sources && <ErrorNote onRetry={live.retry}>{live.error}</ErrorNote>}
      {sources && (
        <List aria-live="polite">
          <ListRow title={sources.indexer.name} subtitle="Usenet indexer" trailing={<Status configured={sources.indexer.configured} result={test?.indexer} />} />
          <ListRow
            title={sources.usenet.name}
            subtitle={sources.usenet.host ? `${sources.usenet.host}:${sources.usenet.port} · ${sources.usenet.connections} connections` : 'No server set'}
            trailing={<Status configured={sources.usenet.configured} result={test?.usenet} />}
          />
        </List>
      )}
      {(testError || failure) && <p role="alert" className="text-[13px] break-words text-destructive">{testError || failure}</p>}
    </section>
  )
}
