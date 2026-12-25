import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type ServerUsageSample = components['schemas']['ServerUsageSample']
export type ServerUsageSnapshot = components['schemas']['ServerUsageSnapshot']
export type ServerUsageAlertChannel = components['schemas']['ServerUsageAlertChannel']
export type ServerUsageAlertMetric = components['schemas']['ServerUsageAlertMetric']
export type ServerUsageAlertDshNotification = components['schemas']['ServerUsageAlertDshNotification']
export type ServerUsageAlertConfig = components['schemas']['ServerUsageAlertConfig']
export type ServerUsageAlertConfigWrite = components['schemas']['ServerUsageAlertConfigWrite']
export type ServerUsageAlertDelivery = components['schemas']['ServerUsageAlertDelivery']

type ServerUsageAlertDeliveryList = components['schemas']['ServerUsageAlertDeliveryList']

export const SERVER_USAGE_WINDOWS = [
  { windowSec: 3600, labelKey: 'serverUsage.ranges.hour' },
  { windowSec: 21600, labelKey: 'serverUsage.ranges.sixHours' },
  { windowSec: 86400, labelKey: 'serverUsage.ranges.day' },
  { windowSec: 259200, labelKey: 'serverUsage.ranges.threeDays' },
] as const

export function useServerUsage(windowSec: number) {
  return useQuery({
    queryKey: ['server-usage', windowSec],
    queryFn: () => request<ServerUsageSnapshot>(`/server-usage?windowSec=${windowSec}`),
    refetchInterval: 30_000,
    placeholderData: (previous) => previous,
  })
}

const ALERT_CONFIG_KEY = ['server-usage-alert-config'] as const
const ALERT_DELIVERIES_KEY = ['server-usage-alert-deliveries'] as const

export function useServerUsageAlertConfig() {
  return useQuery({
    queryKey: ALERT_CONFIG_KEY,
    queryFn: () => request<ServerUsageAlertConfig>('/server-usage/alert-config'),
    refetchInterval: 15_000,
  })
}

export function useServerUsageAlertDeliveries() {
  return useQuery({
    queryKey: ALERT_DELIVERIES_KEY,
    queryFn: () => request<ServerUsageAlertDeliveryList>('/server-usage/alert-config/deliveries'),
    refetchInterval: 5_000,
  })
}

export function useServerUsageAlertMutations() {
  const client = useQueryClient()
  return {
    save: useMutation({
      mutationFn: (config: ServerUsageAlertConfigWrite) =>
        request<ServerUsageAlertConfig>('/server-usage/alert-config', {
          method: 'PUT',
          body: JSON.stringify(config),
        }),
      onSuccess: (saved) => {
        client.setQueryData(ALERT_CONFIG_KEY, saved)
        void client.invalidateQueries({ queryKey: ALERT_DELIVERIES_KEY })
      },
    }),
    test: useMutation({
      mutationFn: () =>
        request<ServerUsageAlertDeliveryList>('/server-usage/alert-config/test-notification', {
          method: 'POST',
        }),
      onSuccess: () => void client.invalidateQueries({ queryKey: ALERT_DELIVERIES_KEY }),
    }),
  }
}
