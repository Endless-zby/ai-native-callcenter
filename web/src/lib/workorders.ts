import { useQuery } from '@tanstack/react-query'

import type { components } from '@/generated/api'

import { request } from './api'

export type WorkOrder = components['schemas']['WorkOrder']

export type WorkOrderList = components['schemas']['WorkOrderList']

export type WorkOrderCategory = components['schemas']['WorkOrderCategory']

export type WorkOrderTaskStatus = components['schemas']['WorkOrderTaskStatus']

export const WORK_ORDER_PAGE_SIZE = 50

export interface WorkOrderFilter {
  category?: WorkOrderCategory
  taskStatus?: WorkOrderTaskStatus
  limit?: number
  offset?: number
}

function query(params: WorkOrderFilter): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value))
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

export const workOrdersApi = {
  list: (filter: WorkOrderFilter) => request<WorkOrderList>(`/work-orders${query(filter)}`),
}

export const WORK_ORDERS_KEY = ['work-orders']

/** Work orders are written by a background worker, so poll for fresh results. */
export function useWorkOrders(filter: WorkOrderFilter) {
  return useQuery({
    queryKey: [...WORK_ORDERS_KEY, filter],
    queryFn: () => workOrdersApi.list(filter),
    refetchInterval: 5000,
    placeholderData: (previous) => previous,
  })
}
