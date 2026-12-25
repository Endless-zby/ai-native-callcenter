import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis,
} from 'recharts'

import { KpiCard } from '@/components/kpi-card'
import { ServerUsageAlerts } from '@/components/server-usage-alerts'
import { Button } from '@/components/ui/button'
import { describeError } from '@/lib/errors'
import {
  SERVER_USAGE_WINDOWS,
  useServerUsage,
  type ServerUsageSample,
} from '@/lib/server-usage'
import { formatDateTime } from '@/lib/utils'

type MetricKey = 'cpuUsagePct' | 'memoryUsagePct' | 'diskUsagePct'

const METRICS: { key: MetricKey; labelKey: string; stroke: string }[] = [
  { key: 'cpuUsagePct', labelKey: 'serverUsage.cpu', stroke: 'var(--chart-1)' },
  { key: 'memoryUsagePct', labelKey: 'serverUsage.memory', stroke: 'var(--chart-2)' },
  { key: 'diskUsagePct', labelKey: 'serverUsage.disk', stroke: 'var(--chart-3)' },
]

/**
 * Server resource dashboard: latest CPU, memory and disk usage plus one trend
 * chart per metric for the selected window.
 */
export function ServerUsageDashboard() {
  const { t, i18n } = useTranslation()
  const [windowSec, setWindowSec] = useState<number>(SERVER_USAGE_WINDOWS[0].windowSec)
  const usage = useServerUsage(windowSec)
  const snapshot = usage.data
  const latest = snapshot?.latest
  const samples = snapshot?.samples ?? []
  const days = snapshot ? Math.round(snapshot.retentionSec / 86400) : 3
  const interval = snapshot?.sampleIntervalSec ?? 30
  const formatBytes = (bytes: number) => formatByteSize(bytes, i18n.language)
  const rangeFormat = new Intl.DateTimeFormat(
    i18n.language,
    windowSec <= 86400
      ? { hour: '2-digit', minute: '2-digit' }
      : { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' },
  )

  return (
    <section className="mt-10 space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-base font-medium">{t('serverUsage.title')}</h2>
          <p className="text-xs text-muted-foreground">{t('serverUsage.description')}</p>
        </div>
        <div role="group" aria-label={t('serverUsage.range')} className="flex flex-wrap gap-1">
          {SERVER_USAGE_WINDOWS.map((option) => (
            <Button
              key={option.windowSec}
              size="sm"
              variant={option.windowSec === windowSec ? 'default' : 'outline'}
              aria-pressed={option.windowSec === windowSec}
              onClick={() => setWindowSec(option.windowSec)}
            >
              {t(option.labelKey)}
            </Button>
          ))}
        </div>
      </div>
      {usage.isError && (
        <p role="alert" className="text-sm text-destructive">{describeError(usage.error, t)}</p>
      )}
      {usage.isPending && (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
      {snapshot && !latest && (
        <p className="rounded-md border bg-card p-4 text-sm text-muted-foreground">
          {t('serverUsage.empty', { interval, days })}
        </p>
      )}
      {snapshot && latest && (
        <>
          <p className="tabular text-xs text-muted-foreground">
            {t('serverUsage.collected', {
              interval,
              days,
              at: formatDateTime(latest.sampledAt, i18n.language),
            })}
          </p>
          <div className="grid gap-4 md:grid-cols-3">
            <KpiCard
              label={t('serverUsage.cpu')}
              value={formatPct(latest.cpuUsagePct)}
              note={t('serverUsage.loadAverage', {
                one: latest.load1.toFixed(2),
                five: latest.load5.toFixed(2),
                fifteen: latest.load15.toFixed(2),
              })}
              tone={usageTone(latest.cpuUsagePct)}
            />
            <KpiCard
              label={t('serverUsage.memory')}
              value={formatPct(latest.memoryUsagePct)}
              note={t('serverUsage.bytesPair', {
                used: formatBytes(latest.memoryUsedBytes),
                total: formatBytes(latest.memoryTotalBytes),
              })}
              tone={usageTone(latest.memoryUsagePct)}
            />
            <KpiCard
              label={t('serverUsage.disk')}
              value={formatPct(latest.diskUsagePct)}
              note={t('serverUsage.bytesPair', {
                used: formatBytes(latest.diskUsedBytes),
                total: formatBytes(latest.diskTotalBytes),
              })}
              tone={usageTone(latest.diskUsagePct)}
            />
          </div>
          <div className="grid gap-4 lg:grid-cols-3">
            {METRICS.map((metric) => (
              <section key={metric.key} className="min-w-0 rounded-md border bg-card p-4">
                <h3 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
                  {t(metric.labelKey)}
                </h3>
                {samples.length === 0 ? (
                  <p className="flex h-[220px] items-center text-xs text-muted-foreground">
                    {t('serverUsage.noSamples')}
                  </p>
                ) : (
                  <div className="h-[220px]">
                    <ResponsiveContainer width="100%" height="100%">
                      <LineChart data={samples} margin={{ top: 4, right: 8, bottom: 0, left: -16 }}>
                        <CartesianGrid stroke="var(--border)" strokeDasharray="2 4" vertical={false} />
                        <XAxis
                          dataKey="sampledAt"
                          tickFormatter={(value: ServerUsageSample['sampledAt']) => rangeFormat.format(new Date(value))}
                          minTickGap={24}
                          tick={{ fill: 'var(--muted-foreground)', fontSize: 12 }}
                          tickLine={false}
                          axisLine={{ stroke: 'var(--border)' }}
                        />
                        <YAxis
                          domain={[0, 100]}
                          ticks={[0, 25, 50, 75, 100]}
                          width={44}
                          tickFormatter={(value: number) => `${value}%`}
                          tick={{ fill: 'var(--muted-foreground)', fontSize: 12 }}
                          tickLine={false}
                          axisLine={false}
                        />
                        <Tooltip
                          cursor={{ stroke: 'var(--border)' }}
                          labelFormatter={(label) => formatDateTime(String(label), i18n.language)}
                          formatter={(value) => [formatPct(Number(value)), t(metric.labelKey)]}
                          contentStyle={{
                            borderRadius: 6,
                            border: '1px solid var(--border)',
                            background: 'var(--popover)',
                            fontSize: 13,
                          }}
                        />
                        <Line
                          type="monotone"
                          dataKey={metric.key}
                          name={t(metric.labelKey)}
                          stroke={metric.stroke}
                          strokeWidth={2}
                          dot={false}
                          activeDot={{ r: 4 }}
                          isAnimationActive={false}
                        />
                      </LineChart>
                    </ResponsiveContainer>
                  </div>
                )}
              </section>
            ))}
          </div>
        </>
      )}
      <ServerUsageAlerts />
    </section>
  )
}

function formatPct(value: number): string {
  return `${value.toFixed(1)}%`
}

function usageTone(pct: number): string | undefined {
  if (pct >= 90) return '--state-breach'
  if (pct >= 75) return '--state-ringing'
  return undefined
}

function formatByteSize(bytes: number, locale: string): string {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let value = Math.max(0, bytes)
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  const formatter = new Intl.NumberFormat(locale, { maximumFractionDigits: unit === 0 ? 0 : 1 })
  return `${formatter.format(value)} ${units[unit]}`
}
