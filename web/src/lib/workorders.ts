import { useQuery } from '@tanstack/react-query'

import type { components } from '@/generated/api'

import { request } from './api'

export type WorkOrder = components['schemas']['WorkOrder']

export type WorkOrderList = components['schemas']['WorkOrderList']

export type WorkOrderCategory = components['schemas']['WorkOrderCategory']

export type WorkOrderTaskStatus = components['schemas']['WorkOrderTaskStatus']

export type WorkOrderRemoteTask = components['schemas']['WorkOrderTask']

export type WorkOrderRemoteTaskList = components['schemas']['WorkOrderTaskList']

export const WORK_ORDER_PAGE_SIZE = 50

export interface WorkOrderFilter {
  category?: WorkOrderCategory
  taskStatus?: WorkOrderTaskStatus
  callId?: string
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
  tasks: (workOrderId: string) =>
    request<WorkOrderRemoteTaskList>(`/work-orders/${encodeURIComponent(workOrderId)}/tasks`),
}

export const WORK_ORDERS_KEY = ['work-orders']

/** Work orders are written by a background worker, so poll for fresh results. */
export function useWorkOrders(filter: WorkOrderFilter, enabled = true) {
  return useQuery({
    queryKey: [...WORK_ORDERS_KEY, filter],
    queryFn: () => workOrdersApi.list(filter),
    refetchInterval: 5000,
    enabled,
    placeholderData: (previous) => previous,
  })
}

export const WORK_ORDER_TASKS_KEY = ['work-order-tasks']

/** The hotel task platform is external; fetch it only while its dialog is open. */
export function useWorkOrderTasks(workOrderId: string | null) {
  return useQuery({
    queryKey: [...WORK_ORDER_TASKS_KEY, workOrderId],
    queryFn: () => workOrdersApi.tasks(workOrderId as string),
    enabled: workOrderId !== null,
  })
}
