import { useQuery } from '@tanstack/react-query'

import type { components } from '@/generated/api'

import { request } from './api'

export type SwitchSnapshot = components['schemas']['SwitchSnapshot']
export type SwitchRegistration = components['schemas']['SwitchRegistration']
export type SwitchGateway = components['schemas']['SwitchGateway']
export type SwitchDialplan = components['schemas']['SwitchDialplan']
export type SwitchDialplanRule = components['schemas']['SwitchDialplanRule']
export type SwitchMatchResult = components['schemas']['SwitchMatchResult']
export type SwitchMatchStep = components['schemas']['SwitchMatchStep']

export const SWITCH_KEY = ['switch'] as const

/** The live SIP view; one request, because the three tables share a moment. */
export function useSwitch() {
  return useQuery({
    queryKey: SWITCH_KEY,
    queryFn: () => request<SwitchSnapshot>('/switch'),
    staleTime: 5_000,
  })
}

export function matchSwitchNumber(context: 'AICC' | 'PUBLIC' | 'BOTH', number: string) {
  return request<SwitchMatchResult>('/switch/match', {
    method: 'POST',
    body: JSON.stringify({ context, number }),
  })
}
