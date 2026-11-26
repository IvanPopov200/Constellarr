import { useState } from 'react'
import { UsersAudit } from '@/components/users-audit'
import { UsersPeople } from '@/components/users-people'
import { UsersRoles } from '@/components/users-roles'
import { UsersSecurity } from '@/components/users-security'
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
          { id: 'users' as const, label: 'Accounts' },
          { id: 'roles' as const, label: 'Roles' },
          { id: 'audit' as const, label: 'Activity' },
        ]
      : []),
    { id: 'account', label: 'My account' },
  ]

  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title={manage ? 'Users & access' : 'My account'} />
      {manage && <Tabs label="Access sections" items={items} value={tab} onChange={setTab} idBase={idBase} />}
      <div {...(manage ? tabPanelProps(idBase, tab, true) : {})}>
        {tab === 'users' && <UsersPeople currentUserId={user?.id ?? ''} />}
        {tab === 'roles' && <UsersRoles />}
        {tab === 'audit' && <UsersAudit />}
        {tab === 'account' && <UsersSecurity />}
      </div>
    </div>
  )
}
