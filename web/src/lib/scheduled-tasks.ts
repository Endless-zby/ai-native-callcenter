import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type ScheduledTask = components['schemas']['ScheduledTask']
export type ScheduledTaskWrite = components['schemas']['ScheduledTaskWrite']
export type ScheduledTaskChannel = components['schemas']['ScheduledTaskChannel']
export type ScheduledTaskDelivery = components['schemas']['ScheduledTaskDelivery']
export type ScheduledTaskWindow = components['schemas']['ScheduledTaskWindow']
export type ScheduledTaskType = components['schemas']['ScheduledTaskType']
export type ScheduledTaskDshNotification = components['schemas']['ScheduledTaskDshNotification']

type ScheduledTaskList = components['schemas']['ScheduledTaskList']
type ScheduledTaskDeliveryList = components['schemas']['ScheduledTaskDeliveryList']

const KEY = ['scheduled-tasks'] as const
const deliveriesKey = (taskId?: string) => [...KEY, taskId, 'deliveries'] as const

export function useScheduledTasks() {
  return useQuery({
    queryKey: KEY,
    queryFn: () => request<ScheduledTaskList>('/scheduled-tasks'),
    refetchInterval: 15_000,
  })
}

export function useScheduledTaskDeliveries(taskId: string) {
  return useQuery({
    queryKey: deliveriesKey(taskId),
    queryFn: () => request<ScheduledTaskDeliveryList>(`/scheduled-tasks/${taskId}/deliveries`),
    refetchInterval: 5_000,
  })
}

export function useScheduledTaskMutations() {
  const client = useQueryClient()
  return {
    save: useMutation({
      mutationFn: ({ taskId, task }: { taskId?: string; task: ScheduledTaskWrite }) =>
        request<ScheduledTask>(taskId ? `/scheduled-tasks/${taskId}` : '/scheduled-tasks', {
          method: taskId ? 'PUT' : 'POST',
          body: JSON.stringify(task),
        }),
      onSuccess: () => void client.invalidateQueries({ queryKey: KEY }),
    }),
    remove: useMutation({
      mutationFn: (taskId: string) =>
        request<void>(`/scheduled-tasks/${taskId}`, { method: 'DELETE' }),
      onSuccess: () => void client.invalidateQueries({ queryKey: KEY, exact: true }),
    }),
    test: useMutation({
      mutationFn: (taskId: string) =>
        request<ScheduledTaskDeliveryList>(`/scheduled-tasks/${taskId}/test-notification`, {
          method: 'POST',
        }),
      onSuccess: (_result, taskId) => void client.invalidateQueries({ queryKey: deliveriesKey(taskId) }),
    }),
  }
}
