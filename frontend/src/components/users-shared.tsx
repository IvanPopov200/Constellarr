import { type FormEvent, type ReactNode } from 'react'
import { FormError } from '@/components/auth-gate'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm'
import { DialogShell } from '@/components/ui/dialog'
import { EmptyState, ErrorNote, SkeletonRows } from '@/components/ui/feedback'
import { List, ListRow } from '@/components/ui/list'
import { SettingsSection } from '@/components/ui/settings-section'
import { toast } from '@/components/ui/toast'
import { useLoad, useRowFocus } from '@/components/users-data'
import { authApi, type ApiToken } from '@/lib/auth-api'
import { expiryLabel, expiryTone } from '@/lib/companion'
import { formatAge } from '@/lib/format'

// A form in a dialog (a bottom sheet on phones); the submit button lives in the footer and targets the form by id.
export function FormDialog({ id, title, description, size = 'sm', busy, error, submitLabel, destructive, readOnly, canSubmit = true, footerStart, onSubmit, onClose, children }: {
  id: string
  title: string
  description?: string
  size?: 'sm' | 'md'
  busy: boolean
  error: string
  submitLabel: string
  destructive?: boolean
  readOnly?: boolean
  canSubmit?: boolean
  footerStart?: ReactNode
  onSubmit: (event: FormEvent) => void
  onClose: () => void
  children: ReactNode
}) {
  return (
    <DialogShell
      open
      onClose={() => !busy && onClose()}
      title={title}
      description={description}
      size={size}
      footer={
        <>
          {footerStart && <div className="mr-auto">{footerStart}</div>}
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            {readOnly ? 'Close' : 'Cancel'}
          </Button>
          {!readOnly && (
            <Button type="submit" form={id} variant={destructive ? 'destructive' : 'default'} disabled={busy || !canSubmit} busy={busy}>
              {submitLabel}
            </Button>
          )}
        </>
      }
    >
      <form id={id} onSubmit={onSubmit} className="space-y-5">
        {children}
        <FormError message={error} />
      </form>
    </DialogShell>
  )
}

// Expiry as quiet text: orange within two weeks, red once expired.
export function Expiry({ expiresAt }: { expiresAt: string | null }) {
  return <span className={expiryTone(expiresAt)}>{expiryLabel(expiresAt)}</span>
}

// Phones signed in to this account; each holds its own token that can be revoked here.
export function Devices({ tokens, aside }: { tokens: ReturnType<typeof useLoad<ApiToken[]>>; aside?: ReactNode }) {
  const { data, setData, error, retry } = tokens
  const devices = data?.filter(token => token.device)
  const { list, removing } = useRowFocus(devices)
  return (
    <SettingsSection title="Devices" description="Changing your password signs every device out." aside={aside}>
      {error && <ErrorNote onRetry={retry}>{error}</ErrorNote>}
      {!data && !error && <SkeletonRows rows={2} label="Loading devices" />}
      {devices?.length === 0 && <EmptyState compact className="pt-0" title="No devices yet" description="Phones you connect appear here." />}
      {devices && devices.length > 0 && (
        <List ref={list}>
          {devices.map((device, index) => (
            <ListRow
              key={device.id}
              title={device.name}
              subtitle={`Connected ${formatAge(device.createdAt)} · ${device.lastUsedAt ? `Used ${formatAge(device.lastUsedAt)}` : 'Never used'}`}
              trailing={
                <ConfirmDialog
                  trigger={<Button variant="ghost" size="sm" aria-label={`Revoke ${device.name}`}>Revoke</Button>}
                  title={`Revoke ${device.name}?`}
                  description="The app on that device loses access immediately."
                  confirmLabel="Revoke"
                  onConfirm={async () => {
                    await authApi.revokeToken(device.id)
                    removing(index)
                    setData(current => current?.filter(item => item.id !== device.id) ?? null)
                    toast(`${device.name} revoked`)
                  }}
                />
              }
            />
          ))}
        </List>
      )}
    </SettingsSection>
  )
}
