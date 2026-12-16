import type { CloudPersonalization, CloudPreference, CloudSettings, CloudStatus } from '@api/types'
import { request } from '@/lib/api'

export const cloudApi = {
  status: (signal: AbortSignal) => request<CloudStatus>('/cloud', { signal }),
  save: (body: CloudSettings) => request<CloudStatus>('/cloud', { method: 'PUT', body }),
  personalization: (signal: AbortSignal) => request<CloudPersonalization>('/cloud/personalization', { signal }),
  personalize: (body: CloudPreference) => request<CloudPersonalization>('/cloud/personalization', { method: 'PUT', body }),
}
