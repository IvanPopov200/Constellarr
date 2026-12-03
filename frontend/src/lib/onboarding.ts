import { request } from '@/lib/api'
import type { DownloadMethod, Onboarding, SetupStep } from '@/lib/setup'

export function getOnboarding(signal?: AbortSignal) {
  return request<Onboarding>('/onboarding', { signal })
}

export function saveOnboarding(step: SetupStep, methods: DownloadMethod[]) {
  return request<Onboarding>('/onboarding', { method: 'PUT', body: { step, methods } })
}
