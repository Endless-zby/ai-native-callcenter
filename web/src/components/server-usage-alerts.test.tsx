import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ServerUsageAlerts } from '@/components/server-usage-alerts'
import i18n from '@/lib/i18n'

const t = i18n.t.bind(i18n)
const at = '2026-12-25T08:00:00Z'

function baseConfig() {
  return {
    revision: 1,
    isEnabled: false,
    cpuThresholdPct: 90,
    memoryThresholdPct: 85,
    diskThresholdPct: 80,
    channels: ['SMS'],
    smsRecipients: ['13800138000'],
    dshRecipients: [],
    breachedMetrics: [],
    availableChannels: ['SMS', 'DSH_WORKBENCH'],
    updatedAt: at,
  }
}

function renderAlerts(handler: (url: string, method: string, body: unknown) => unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      return Response.json(handler(url, method, body))
    }),
  )
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <ServerUsageAlerts />
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('ServerUsageAlerts', () => {
  it('saves thresholds and sends a test notification', async () => {
    let config = baseConfig()
    let deliveries: unknown[] = []
    const commands: { method: string; url: string; body: unknown }[] = []
    renderAlerts((url, method, body) => {
      if (method === 'GET' && url.includes('/server-usage/alert-config/deliveries')) {
        return { items: deliveries }
      }
      if (method === 'GET' && url.includes('/server-usage/alert-config')) return config
      if (method === 'PUT') {
        commands.push({ method, url, body })
        config = {
          ...config,
          ...(body as Record<string, unknown>),
          revision: config.revision + 1,
          breachedMetrics: [],
        } as typeof config
        return config
      }
      if (method === 'POST') {
        commands.push({ method, url, body })
        deliveries = [{
          deliveryId: '0199f3a2-7c41-7d22-9b1e-000000000041', channel: 'SMS',
          recipient: '13800138000', isTest: true, status: 'PENDING', attempts: 0,
          createdAt: at, updatedAt: at,
        }]
        return { items: deliveries }
      }
      return {}
    })

    const cpu = await screen.findByRole<HTMLInputElement>('spinbutton', {
      name: t('serverUsageAlerts.cpuThreshold'),
    })
    expect(cpu.value).toBe('90')
    fireEvent.change(cpu, { target: { value: '95' } })
    fireEvent.click(screen.getByRole('checkbox', { name: t('serverUsageAlerts.enable') }))
    fireEvent.click(screen.getByRole('button', { name: t('serverUsageAlerts.save') }))

    await waitFor(() => {
      expect(commands).toContainEqual({
        method: 'PUT',
        url: expect.stringContaining('/server-usage/alert-config'),
        body: {
          revision: 1, isEnabled: true, cpuThresholdPct: 95, memoryThresholdPct: 85, diskThresholdPct: 80,
          channels: ['SMS'], smsRecipients: ['13800138000'], dshRecipients: [],
        },
      })
    })

    fireEvent.click(screen.getByRole('button', { name: t('serverUsageAlerts.test') }))
    await waitFor(() => {
      expect(commands).toContainEqual({
        method: 'POST',
        url: expect.stringContaining('/server-usage/alert-config/test-notification'),
        body: undefined,
      })
    })
    expect(await screen.findByText(t('serverUsageAlerts.testQueued'))).toBeVisible()
    expect(await screen.findByText(t('serverUsageAlerts.deliveryStatus.PENDING'))).toBeVisible()
  })

  it('validates thresholds and reveals DSH destination fields', async () => {
    const commands: unknown[] = []
    renderAlerts((url, method, body) => {
      if (method === 'GET' && url.includes('/deliveries')) return { items: [] }
      if (method === 'GET') return baseConfig()
      commands.push(body)
      return {}
    })

    const cpu = await screen.findByRole<HTMLInputElement>('spinbutton', {
      name: t('serverUsageAlerts.cpuThreshold'),
    })
    fireEvent.change(cpu, { target: { value: '101' } })
    fireEvent.click(screen.getByRole('button', { name: t('serverUsageAlerts.save') }))
    expect(await screen.findByText(t('serverUsageAlerts.invalidThreshold'))).toBeVisible()
    expect(commands).toHaveLength(0)

    fireEvent.change(cpu, { target: { value: '90' } })
    fireEvent.click(screen.getByRole('checkbox', { name: t('serverUsageAlerts.channels.DSH_WORKBENCH') }))
    expect(await screen.findByLabelText(t('serverUsageAlerts.dshChannelCode'))).toBeVisible()
    fireEvent.change(screen.getByLabelText(t('serverUsageAlerts.dshTargetType')), {
      target: { value: 'ALL' },
    })
    expect(await screen.findByText(t('serverUsageAlerts.dshAllHint'))).toBeVisible()
  })
})
