import { ConnectionsSettings } from '@/components/settings-connections'
import { StorageSettings } from '@/components/settings-storage'
import { Callout } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'

const titles = { connections: 'Connections', storage: 'Storage & paths' }

// Each section is its own component, so a draft never carries over between the two routes.
export function SettingsPage({ section }: { section: 'connections' | 'storage' }) {
  const { can } = useAuth()
  const canWrite = can(accessPermissions.settingsWrite)
  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title={titles[section]} />
      {!can(accessPermissions.settingsRead) ? (
        <Callout tone="warning">Your role cannot view server settings. Ask an administrator for access.</Callout>
      ) : (
        <>
          {!canWrite && <Callout>Your role can view these settings but not change them.</Callout>}
          {section === 'connections' ? <ConnectionsSettings canWrite={canWrite} /> : <StorageSettings canWrite={canWrite} />}
        </>
      )}
    </div>
  )
}
