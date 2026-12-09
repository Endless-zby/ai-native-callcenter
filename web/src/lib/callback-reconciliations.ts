import { useQuery } from '@tanstack/react-query'

import type { components, operations } from '@/generated/api'

import { request } from './api'

export type CallbackReconciliationStatus = components['schemas']['CallbackReconciliationStatus']
export type CallbackReconciliationSummary = components['schemas']['CallbackReconciliationSummary']
export type CallbackReconciliationDetail = components['schemas']['CallbackReconciliationDetail']
export type CallbackReconciliationList = components['schemas']['CallbackReconciliationList']
export type CallbackReconciliationFilter = NonNullable<
  operations['listCallbackReconciliations']['parameters']['query']
>

function query(params: CallbackReconciliationFilter): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value))
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

export const callbackReconciliationApi = {
  list: (filter: CallbackReconciliationFilter) =>
    request<CallbackReconciliationList>(`/callback-reconciliations${query(filter)}`),
  get: (callId: string) =>
    request<CallbackReconciliationDetail>(`/callback-reconciliations/${callId}`),
}

const KEY = ['callback-reconciliations']

export function useCallbackReconciliations(filter: CallbackReconciliationFilter, enabled = true) {
  return useQuery({
    queryKey: [...KEY, filter],
    queryFn: () => callbackReconciliationApi.list(filter),
    enabled,
    placeholderData: (previous) => previous,
  })
}

export function useCallbackReconciliation(callId: string) {
  return useQuery({
    queryKey: [...KEY, callId],
    queryFn: () => callbackReconciliationApi.get(callId),
  })
}
