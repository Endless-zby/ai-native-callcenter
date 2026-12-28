import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components, operations } from '@/generated/api'

import { request } from './api'
import { callChainWindowRange, type CallChainWindow } from './call-chain'

export type CallAuditStatus = components['schemas']['CallAuditStatus']
export type CallAuditNextAction = components['schemas']['CallAuditNextAction']
export type CallAuditSummary = components['schemas']['CallAuditSummary']
export type CallAuditDetail = components['schemas']['CallAuditDetail']
export type CallAuditList = components['schemas']['CallAuditList']
export type CallAuditStats = components['schemas']['CallAuditStats']
export type CallAuditSettings = components['schemas']['CallAuditSettings']
export type CallAuditSettingsWrite = components['schemas']['CallAuditSettingsWrite']
export type CallAuditFilter = NonNullable<operations['listCallAudits']['parameters']['query']>
export type CallAuditStatsFilter = NonNullable<operations['getCallAuditStats']['parameters']['query']>

function query(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value))
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

export const callAuditApi = {
  list: (filter: CallAuditFilter) => request<CallAuditList>(`/call-audits${query(filter)}`),
  stats: (filter: CallAuditStatsFilter) => request<CallAuditStats>(`/call-audits/stats${query(filter)}`),
  get: (callId: string) => request<CallAuditDetail>(`/call-audits/${callId}`),
  settings: () => request<CallAuditSettings>('/call-audit-settings'),
  saveSettings: (body: CallAuditSettingsWrite) =>
    request<CallAuditSettings>('/call-audit-settings', { method: 'PUT', body: JSON.stringify(body) }),
}

const KEY = ['call-audits']

export const CALL_AUDIT_REFRESH_MS = 15_000

const polling = { refetchInterval: CALL_AUDIT_REFRESH_MS, refetchOnWindowFocus: true }

// Resolved on every fetch so a page left open follows the moving window.
function withinWindow<T extends CallAuditStatsFilter>(filter: T, timeWindow?: CallChainWindow): T {
  return timeWindow ? { ...filter, from: callChainWindowRange(timeWindow).from } : filter
}

function isUnsettled(audit: CallAuditDetail | undefined): boolean {
  if (!audit) return false
  return ['PENDING', 'RUNNING', 'RETRY'].includes(audit.status) ||
    ['PENDING', 'SENDING'].includes(audit.notifyStatus)
}

export function useCallAudits(filter: CallAuditFilter, enabled = true, timeWindow?: CallChainWindow) {
  return useQuery({
    queryKey: [...KEY, 'list', filter, timeWindow],
    queryFn: () => callAuditApi.list(withinWindow(filter, timeWindow)),
    placeholderData: (previous) => previous,
    enabled,
    ...polling,
  })
}

export function useCallAuditStats(filter: CallAuditStatsFilter, enabled = true, timeWindow?: CallChainWindow) {
  return useQuery({
    queryKey: [...KEY, 'stats', filter, timeWindow],
    queryFn: () => callAuditApi.stats(withinWindow(filter, timeWindow)),
    placeholderData: (previous) => previous,
    enabled,
    ...polling,
  })
}

export function useCallAudit(callId: string) {
  return useQuery({
    queryKey: [...KEY, callId],
    queryFn: () => callAuditApi.get(callId),
    refetchInterval: ({ state }) => (isUnsettled(state.data) ? CALL_AUDIT_REFRESH_MS : false),
    refetchOnWindowFocus: ({ state }) => isUnsettled(state.data),
  })
}

export function useCallAuditSettings() {
  return useQuery({ queryKey: [...KEY, 'settings'], queryFn: () => callAuditApi.settings() })
}

export function useSaveCallAuditSettings() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: callAuditApi.saveSettings,
    onSuccess: (saved) => client.setQueryData([...KEY, 'settings'], saved),
  })
}
