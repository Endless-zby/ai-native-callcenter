import { useQuery } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type ServerUsageSample = components['schemas']['ServerUsageSample']
export type ServerUsageSnapshot = components['schemas']['ServerUsageSnapshot']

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
