import { useState } from 'react'
import { ClipboardListIcon, ShieldIcon, UserRoundIcon, UsersIcon } from 'lucide-react'
import { UsersAudit } from '@/components/users-audit'
import { UsersPeople } from '@/components/users-people'
import { UsersRoles } from '@/components/users-roles'
import { UsersSecurity } from '@/components/users-security'
import { Callout } from '@/components/ui/feedback'
import { PageHeader } from '@/components/ui/page'
import { Tabs, tabPanelProps, type TabItem } from '@/components/ui/tabs'
import { accessPermissions } from '@/lib/auth-api'
import { useAuth } from '@/lib/auth-context'

type Tab = 'users' | 'roles' | 'audit' | 'account'

const idBase = 'access'

export function UsersPage() {
  const { can, user } = useAuth()
  const manage = can(accessPermissions.usersManage)
  const [tab, setTab] = useState<Tab>(manage ? 'users' : 'account')
  const items: TabItem<Tab>[] = [
    ...(manage
      ? [
          { id: 'users' as const, label: 'Users', icon: UsersIcon },
          { id: 'roles' as const, label: 'Roles', icon: ShieldIcon },
          { id: 'audit' as const, label: 'Audit log', icon: ClipboardListIcon },
        ]
      : []),
    { id: 'account', label: 'My account', icon: UserRoundIcon },
  ]

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow="Access"
        icon={UsersIcon}
        title="Users & Access"
        description="Accounts, roles, personal API tokens, and the administrative audit trail."
      />
      {!manage && (
        <Callout tone="info">
          You can manage your own account here. Viewing accounts, roles, and the audit log requires the user management permission.
        </Callout>
      )}
      <Tabs label="Access sections" items={items} value={tab} onChange={setTab} idBase={idBase} />
      <div {...tabPanelProps(idBase, tab, true)}>
        {tab === 'users' && <UsersPeople currentUserId={user?.id ?? ''} />}
        {tab === 'roles' && <UsersRoles />}
        {tab === 'audit' && <UsersAudit />}
        {tab === 'account' && <UsersSecurity />}
      </div>
    </div>
  )
}
