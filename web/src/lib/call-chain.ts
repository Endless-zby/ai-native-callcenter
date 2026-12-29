import { useQuery } from '@tanstack/react-query'

import type { components, operations } from '@/generated/api'

import { ApiError, request } from './api'

/**
 * The call-chain read model. Wire types come from the generated contract; this
 * module only names them and owns the query keys and filters.
 */

export type CallChainSummary = components['schemas']['CallChainSummary']
export type CallChainEvent = components['schemas']['CallChainEvent']
export type CallChainAnomaly = components['schemas']['CallChainAnomaly']
export type CallChainDetail = components['schemas']['CallChainDetail']
export type CallChainList = components['schemas']['CallChainList']
export type CallChainStats = components['schemas']['CallChainStats']

/** The query of GET /call-chain, as the contract declares it. */
export type CallChainFilter = NonNullable<operations['listCallChain']['parameters']['query']>

/** The query of GET /call-chain/stats: the same filters without pagination. */
export type CallChainStatsFilter = NonNullable<operations['getCallChainStats']['parameters']['query']>

export type CallChainWindow = 'today' | '24h' | '7d' | '30d'

function query(params: Record<string, string | number | boolean | string[] | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (Array.isArray(value)) {
      for (const item of value) {
        if (item !== '') search.append(key, item)
      }
    } else if (value !== undefined && value !== '') {
      search.set(key, String(value))
    }
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

/** From/to in RFC3339. "Today" is local midnight to the next local midnight. */
export function callChainWindowRange(
  window: CallChainWindow,
  now: Date = new Date(),
): { from: string; to: string } {
  if (window === 'today') {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate())
    const end = new Date(start)
    end.setDate(end.getDate() + 1)
    return { from: start.toISOString(), to: end.toISOString() }
  }
  const from = new Date(now)
  if (window === '24h') from.setHours(from.getHours() - 24)
  if (window === '7d') from.setDate(from.getDate() - 7)
  if (window === '30d') from.setDate(from.getDate() - 30)
  return { from: from.toISOString(), to: now.toISOString() }
}

export type CallChainDetailOptions = {
  includeEvents?: boolean
  includePortFlow?: boolean
}

export const callChainApi = {
  list: (filter: CallChainFilter) =>
    request<CallChainList>(`/call-chain${query({ ...filter })}`),
  stats: (filter: CallChainStatsFilter) =>
    request<CallChainStats>(`/call-chain/stats${query({ ...filter })}`),
  detail: (callId: string, options: CallChainDetailOptions = {}) =>
    request<CallChainDetail>(`/call-chain/${callId}${query({
      includeEvents: options.includeEvents,
      includePortFlow: options.includePortFlow,
    })}`),
}

export const CALL_CHAIN_KEY = ['call-chain']

export function useCallChainList(filter: CallChainFilter) {
  return useQuery({
    queryKey: [...CALL_CHAIN_KEY, 'list', filter],
    queryFn: () => callChainApi.list(filter),
    placeholderData: (previous) => previous,
  })
}

export function useCallChainStats(filter: CallChainStatsFilter) {
  return useQuery({
    queryKey: [...CALL_CHAIN_KEY, 'stats', filter],
    queryFn: () => callChainApi.stats(filter),
    placeholderData: (previous) => previous,
  })
}

// A call that has no projection yet will keep answering 404; do not make the
// page sit on Loading for the query client's retry delay before saying so.
function retryCallChainDetail(count: number, error: unknown) {
  return !(error instanceof ApiError && error.status === 404) && count < 1
}

/** Summary and anomalies only: the fast first paint of the detail screen. */
export function useCallChain(callId: string) {
  return useQuery({
    queryKey: [...CALL_CHAIN_KEY, 'detail', callId, 'summary'],
    queryFn: () => callChainApi.detail(callId, { includeEvents: false, includePortFlow: false }),
    retry: retryCallChainDetail,
  })
}

/** The slow viewer-backed link-port table, fetched only after the operator expands the section. */
export function useCallChainPortFlow(callId: string, enabled: boolean) {
  return useQuery({
    queryKey: [...CALL_CHAIN_KEY, 'detail', callId, 'portFlow'],
    queryFn: () => callChainApi.detail(callId, { includeEvents: false, includePortFlow: true }),
    enabled,
    retry: retryCallChainDetail,
  })
}

/** The ordered event list, fetched only after the operator expands the section. */
export function useCallChainEvents(callId: string, enabled: boolean) {
  return useQuery({
    queryKey: [...CALL_CHAIN_KEY, 'detail', callId, 'events'],
    queryFn: () => callChainApi.detail(callId, { includeEvents: true, includePortFlow: false }),
    enabled,
    retry: retryCallChainDetail,
  })
}

/** A compact duration for a millisecond measurement, preserving the first
 * tenth of a second for the "first media" / "first model audio" numbers that
 * are the whole point of this screen. */
export function formatMs(value?: number | null): string {
  if (value == null) return '—'
  if (value < 1000) return `${Math.round(value)} ms`
  return `${(value / 1000).toFixed(1)} s`
}

/** A one-decimal dBFS level for caller uplink measurements. */
export function formatDb(value?: number | null): string {
  if (value == null) return '—'
  return `${value.toFixed(1)} dBFS`
}

/** A one-decimal share of a whole, for KPI notes and issue rows. */
export function formatPercent(part: number, whole: number): string {
  if (whole <= 0) return '—'
  return `${Math.round((part / whole) * 1000) / 10}%`
}

/** Stable descending distribution rows for the small share lists. */
export function distributionRows(map?: Record<string, number>): Array<[string, number]> {
  if (!map) return []
  return Object.entries(map).toSorted((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
}
