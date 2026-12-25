import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type CallChainMonitorTask = components['schemas']['CallChainMonitorTask']
export type CallChainMonitorTaskWrite = components['schemas']['CallChainMonitorTaskWrite']
export type CallChainMonitorChannel = components['schemas']['CallChainMonitorChannel']
export type CallChainMonitorDelivery = components['schemas']['CallChainMonitorDelivery']
export type CallChainMonitorDshNotification = components['schemas']['CallChainMonitorDshNotification']
export type CallChainMonitorTaskStatus = components['schemas']['CallChainMonitorTaskStatus']

type CallChainMonitorTaskList = components['schemas']['CallChainMonitorTaskList']
type CallChainMonitorDeliveryList = components['schemas']['CallChainMonitorDeliveryList']

const KEY = ['call-chain-monitor-tasks'] as const
const deliveriesKey = (taskId?: string) => [...KEY, taskId, 'deliveries'] as const

export function useCallChainMonitorTasks() {
  return useQuery({
    queryKey: KEY,
    queryFn: () => request<CallChainMonitorTaskList>('/call-chain-monitor-tasks'),
    refetchInterval: 15_000,
  })
}

export function useCallChainMonitorDeliveries(taskId: string) {
  return useQuery({
    queryKey: deliveriesKey(taskId),
    queryFn: () => request<CallChainMonitorDeliveryList>(`/call-chain-monitor-tasks/${taskId}/deliveries`),
    refetchInterval: 5_000,
  })
}

export function useCallChainMonitorMutations() {
  const client = useQueryClient()
  return {
    save: useMutation({
      mutationFn: ({ taskId, task }: { taskId?: string; task: CallChainMonitorTaskWrite }) =>
        request<CallChainMonitorTask>(taskId ? `/call-chain-monitor-tasks/${taskId}` : '/call-chain-monitor-tasks', {
          method: taskId ? 'PUT' : 'POST',
          body: JSON.stringify(task),
        }),
      onSuccess: () => void client.invalidateQueries({ queryKey: KEY }),
    }),
    remove: useMutation({
      mutationFn: (taskId: string) =>
        request<void>(`/call-chain-monitor-tasks/${taskId}`, { method: 'DELETE' }),
      onSuccess: () => void client.invalidateQueries({ queryKey: KEY, exact: true }),
    }),
    test: useMutation({
      mutationFn: (taskId: string) =>
        request<CallChainMonitorDeliveryList>(`/call-chain-monitor-tasks/${taskId}/test-notification`, {
          method: 'POST',
        }),
      onSuccess: (_result, taskId) => void client.invalidateQueries({ queryKey: deliveriesKey(taskId) }),
    }),
  }
}
