import { screen, waitFor, within } from '@testing-library/react'
import { expect } from 'vitest'

import type { CallChainMonitorDelivery, CallChainMonitorTask } from '@/lib/call-chain-monitor'
import i18n from '@/lib/i18n'
import type { ScheduledTask, ScheduledTaskDelivery } from '@/lib/scheduled-tasks'
import { renderApp } from '@/test/app'
import { asciiRun, maxLengthOf } from '@/test/hostile'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const at = '2026-10-20T09:12:00Z'
const id = (suffix: string) => `0199f3a2-7c41-7d22-9b1e-${suffix.padStart(12, '0')}`
const taskId = id('1')
const queueId = id('3')
const otherQueueId = id('4')
const flowId = id('6')
const otherFlowId = id('8')
const invalidFlowId = id('9')
const overnightQueueId = id('12')
const flowName = 'Hotel assistant'
const otherFlowName = 'Support assistant'
const invalidFlowName = 'Unrouted assistant'
const firstQueueName = asciiRun(80, 2)
const otherQueueName = 'Hotel front desk'
const overnightQueueName = 'Overnight support'
const lastError = asciiRun(600, 4)
const savedSmsContent = '请景区前台查看接听状态。'

const task: ScheduledTask = {
  taskId,
  name: maxLengthOf('ScheduledTaskWrite', 'name'),
  type: 'BOT_QUEUE_UNAVAILABLE',
  flowId: invalidFlowId,
  queueId,
  queueIds: [queueId, otherQueueId],
  channel: 'SMS',
  recipients: ['13800138000'],
  smsContent: savedSmsContent,
  thresholdSec: 1800,
  isEnabled: true,
  status: 'UNAVAILABLE',
  availableAgentCount: 0,
  unavailableSinceAt: at,
  lastCheckedAt: at,
  window: { startTime: '19:00', endTime: '08:00', timezone: 'Asia/Shanghai' },
}
const failedDelivery: ScheduledTaskDelivery = {
  deliveryId: id('5'),
  channel: task.channel,
  recipient: asciiRun(120, 3),
  isTest: false,
  status: 'FAILED',
  attempts: 3,
  createdAt: at,
  updatedAt: at,
  lastError,
}
const usageSample = {
  sampledAt: at,
  cpuUsagePct: 23.4,
  load1: 0.42,
  load5: 0.51,
  load15: 0.63,
  memoryUsedBytes: 4 * 1024 ** 3,
  memoryTotalBytes: 8 * 1024 ** 3,
  memoryUsagePct: 50,
  diskUsedBytes: 30 * 1024 ** 3,
  diskTotalBytes: 100 * 1024 ** 3,
  diskUsagePct: 30,
}
const serverUsage = {
  windowSec: 3600,
  sampleIntervalSec: 30,
  retentionSec: 259200,
  latest: usageSample,
  samples: [usageSample],
}
const serverUsageAlertConfig = {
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

restoreLanguage()

layoutTest('scheduled tasks with long values and a check window', async (ctx) => {
  const deliveries = [failedDelivery]
  const { user, backend } = renderApp('/admin/scheduled-tasks', {
    handle: ({ path, method }) => {
      if (method === 'GET') {
        if (path === '/scheduled-tasks') return { items: [task], availableChannels: ['SMS', 'WEBHOOK'] }
        if (path === '/call-chain-monitor-tasks') return { items: [], availableChannels: ['SMS', 'DSH_WORKBENCH'], availableAnomalyCodes: ['CALLER_AUDIO_TOO_QUIET', 'SIP_UPSTREAM_FAILURE'] }
        if (path === '/server-usage' || path.startsWith('/server-usage?')) return serverUsage
        if (path === '/server-usage/alert-config') return serverUsageAlertConfig
        if (path === '/server-usage/alert-config/deliveries') return { items: [] }
        if (path === '/flows') {
          return { items: [
            { flowId, name: flowName },
            { flowId: otherFlowId, name: otherFlowName },
            { flowId: invalidFlowId, name: invalidFlowName },
          ] }
        }
        if (path === '/dids') {
          return { items: [
            {
              id: id('2'), number: '95001', isEnabled: true, allowInbound: true,
              flowId, fallbackQueueId: queueId,
            },
            {
              id: id('13'), number: '95002', isEnabled: true, allowInbound: true,
              flowId, fallbackQueueId: otherQueueId,
            },
            {
              id: id('14'), number: '95003', isEnabled: true, allowInbound: true,
              flowId, fallbackQueueId: otherQueueId,
            },
            { id: id('15'), number: '95004', isEnabled: true, allowInbound: true, flowId },
            {
              id: id('16'), number: '95005', isEnabled: true, allowInbound: true,
              flowId: invalidFlowId, fallbackQueueId: id('11'),
            },
            {
              id: id('17'), number: '95006', isEnabled: true, allowInbound: false,
              flowId: invalidFlowId, fallbackQueueId: queueId,
            },
            {
              id: id('18'), number: '95007', isEnabled: false, allowInbound: true,
              flowId: invalidFlowId, fallbackQueueId: queueId,
            },
            {
              id: id('19'), number: '95008', isEnabled: true, allowInbound: true,
              flowId: otherFlowId, fallbackQueueId: overnightQueueId,
            },
          ] }
        }
        if (path === '/queues') {
          return { items: [
            { id: queueId, displayName: firstQueueName, isEnabled: true },
            { id: otherQueueId, displayName: otherQueueName, isEnabled: true },
            { id: id('11'), displayName: 'Disabled queue', isEnabled: false },
            { id: overnightQueueId, displayName: overnightQueueName, isEnabled: true },
          ] }
        }
        if (path === `/scheduled-tasks/${taskId}/deliveries`) return { items: deliveries }
      }
      if (method === 'POST') {
        if (path === '/scheduled-tasks') return task
        if (path === `/scheduled-tasks/${taskId}/test-notification`) {
          const queued: ScheduledTaskDelivery = {
            deliveryId: id('7'), channel: task.channel, recipient: task.recipients[0],
            isTest: true, status: 'PENDING', attempts: 0, createdAt: at, updatedAt: at,
          }
          deliveries.unshift(queued)
          return { items: [queued] }
        }
      }
      return undefined
    },
  })
  const t = i18n.t.bind(i18n)

  await user.click(await screen.findByRole('button', { name: t('scheduledTasks.history') }))
  await screen.findByText(lastError)
  await screen.findByText(`${firstQueueName}, ${otherQueueName}`)
  await expectLayout(ctx)

  await user.click(screen.getByRole('button', { name: t('scheduledTasks.test') }))
  await screen.findByText(t('scheduledTasks.deliveryStatus.PENDING'))
  expect(backend.commands).toContainEqual({
    method: 'POST', path: `/scheduled-tasks/${taskId}/test-notification`, body: undefined,
  })

  await user.click(screen.getByRole('button', { name: t('common.edit') }))
  const editing = within(await screen.findByRole('dialog'))
  const smsLabel = t('scheduledTasks.smsContent')
  const channelLabel = t('scheduledTasks.channel')
  expect(editing.getByRole<HTMLTextAreaElement>('textbox', { name: smsLabel }).value).toBe(savedSmsContent)
  const invalidFlow = editing.getByRole<HTMLOptionElement>('option', {
    name: t('scheduledTasks.unavailableFlow', { name: invalidFlowName }),
  })
  expect(invalidFlow.selected).toBe(true)
  expect(invalidFlow.disabled).toBe(true)
  expect(editing.getByText(t('scheduledTasks.noFallbackQueues'))).toBeVisible()
  await user.click(editing.getByRole('button', { name: t('common.cancel') }))

  await user.click(screen.getByRole('button', { name: t('scheduledTasks.add') }))
  const dialog = await screen.findByRole('dialog')
  const form = within(dialog)
  await user.type(form.getByLabelText(t('scheduledTasks.name')), 'Hotel coverage')
  const bot = form.getByRole('combobox', { name: t('scheduledTasks.flow') })
  expect(within(bot).getAllByRole('option').map((option) => option.textContent)).toEqual([
    t('scheduledTasks.chooseFlow'), flowName, otherFlowName,
  ])
  const queueLabel = t('scheduledTasks.fallbackQueues')
  const fallbackQueues = within(form.getByRole('list', { name: queueLabel }))
  expect(form.queryByRole('combobox', { name: queueLabel })).toBeNull()
  await user.selectOptions(bot, otherFlowId)
  expect(fallbackQueues.getAllByRole('listitem').map((item) => item.textContent)).toEqual([overnightQueueName])
  await user.selectOptions(bot, flowId)
  expect(fallbackQueues.getAllByRole('listitem')).toHaveLength(2)
  expect(fallbackQueues.getByText(firstQueueName)).toBeVisible()
  expect(fallbackQueues.getByText(otherQueueName)).toBeVisible()
  await user.type(form.getByLabelText(t('scheduledTasks.recipients')), '13800138000')
  const customSms = '前台暂时无人接听，请检查坐席状态。'
  await user.type(form.getByRole('textbox', { name: smsLabel }), customSms)
  const channel = form.getByRole('combobox', { name: channelLabel })
  await user.selectOptions(channel, 'WEBHOOK')
  expect(form.queryByRole('textbox', { name: smsLabel })).toBeNull()
  await user.selectOptions(channel, 'SMS')
  expect(form.getByRole<HTMLTextAreaElement>('textbox', { name: smsLabel }).value).toBe(customSms)
  await user.click(form.getByLabelText(t('scheduledTasks.limitHours')))
  await expectLayout(ctx)
  const bounds = dialog.getBoundingClientRect()
  expect(bounds.top).toBeGreaterThanOrEqual(0)
  expect(bounds.bottom).toBeLessThanOrEqual(ctx.viewport.height)

  await user.click(form.getByRole('button', { name: t('common.save') }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(backend.commands).toContainEqual({
    method: 'POST', path: '/scheduled-tasks',
    body: {
      name: 'Hotel coverage', type: 'BOT_QUEUE_UNAVAILABLE', flowId,
      thresholdSec: 1800, recipients: ['13800138000'], channel: 'SMS', isEnabled: false, smsContent: customSms,
      window: { startTime: '09:00', endTime: '18:00', timezone: 'Asia/Shanghai' },
    },
  })

  await user.click(screen.getByRole('button', { name: t('scheduledTasks.add') }))
  const webhookForm = within(await screen.findByRole('dialog'))
  await user.type(webhookForm.getByLabelText(t('scheduledTasks.name')), 'Webhook coverage')
  await user.selectOptions(webhookForm.getByRole('combobox', { name: t('scheduledTasks.flow') }), flowId)
  await user.type(webhookForm.getByRole('textbox', { name: smsLabel }), customSms)
  await user.selectOptions(webhookForm.getByRole('combobox', { name: channelLabel }), 'WEBHOOK')
  expect(webhookForm.queryByRole('textbox', { name: smsLabel })).toBeNull()
  await user.type(webhookForm.getByLabelText(t('scheduledTasks.recipients')), 'front-desk')
  await user.click(webhookForm.getByRole('button', { name: t('common.save') }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(backend.commands).toContainEqual({
    method: 'POST', path: '/scheduled-tasks',
    body: {
      name: 'Webhook coverage', type: 'BOT_QUEUE_UNAVAILABLE', flowId,
      thresholdSec: 1800, recipients: ['front-desk'], channel: 'WEBHOOK', isEnabled: false,
    },
  })
})

layoutTest('independent call-chain monitor section', async (ctx) => {
  const caller = asciiRun(120, 8)
  const callee = asciiRun(120, 9)
  const monitorTask: CallChainMonitorTask = {
    taskId: id('31'),
    name: 'Chain watcher',
    status: 'ACTIVE',
    isEnabled: true,
    scanIntervalSec: 300,
    channels: ['SMS', 'DSH_WORKBENCH'],
    anomalyCodes: ['SIP_UPSTREAM_FAILURE'],
    smsRecipients: ['13800138000'],
    dshRecipients: ['2078974'],
    dshNotification: { targetType: 'USER', channelCode: '10190' },
    lastScannedAt: at,
  }
  const monitorDelivery: CallChainMonitorDelivery = {
    deliveryId: id('32'),
    channel: 'SMS',
    recipient: '13800138000',
    isTest: false,
    status: 'FAILED',
    attempts: 1,
    createdAt: at,
    updatedAt: at,
    callId: id('33'),
    fromNumber: caller,
    toNumber: callee,
    anomalySeverity: 'ERROR',
    anomalyCode: 'SIP_UPSTREAM_FAILURE',
    anomalyTitle: asciiRun(80, 10),
    anomalySummary: asciiRun(600, 11),
    lastError: asciiRun(200, 12),
  }
  const { user, backend } = renderApp('/admin/scheduled-tasks', {
    handle: ({ path, method }) => {
      if (method === 'GET') {
        if (path === '/scheduled-tasks') return { items: [], availableChannels: ['SMS', 'WEBHOOK'] }
        if (path === '/call-chain-monitor-tasks') {
          return {
            items: [monitorTask], availableChannels: ['SMS', 'DSH_WORKBENCH'],
            availableAnomalyCodes: ['CALLER_AUDIO_TOO_QUIET', 'SIP_UPSTREAM_FAILURE'],
          }
        }
        if (path === '/flows' || path === '/dids' || path === '/queues') return { items: [] }
        if (path === '/server-usage' || path.startsWith('/server-usage?')) return serverUsage
        if (path === '/server-usage/alert-config') return serverUsageAlertConfig
        if (path === '/server-usage/alert-config/deliveries') return { items: [] }
        if (path === `/call-chain-monitor-tasks/${monitorTask.taskId}/deliveries`) {
          return { items: [monitorDelivery] }
        }
      }
      if (method === 'POST' && path === '/call-chain-monitor-tasks') return monitorTask
      return undefined
    },
  })
  const t = i18n.t.bind(i18n)
  await screen.findByText(monitorTask.name)
  await screen.findByText(t('callChainMonitor.title'))
  await user.click(screen.getByRole('button', { name: t('callChainMonitor.history') }))
  await screen.findByText(t('callChainMonitor.callDirection', { caller, callee }))
  await screen.findByText(monitorDelivery.callId!)
  await screen.findByText(monitorDelivery.anomalySummary!)
  await expectLayout(ctx)

  await user.click(screen.getByRole('button', { name: t('callChainMonitor.add') }))
  const dialog = await screen.findByRole('dialog')
  const form = within(dialog)
  await user.type(form.getByRole('textbox', { name: t('callChainMonitor.name') }), 'All-channel chain')
  expect(form.getByRole<HTMLInputElement>('spinbutton', { name: t('callChainMonitor.scanInterval') }).value).toBe('5')
  expect(form.queryByRole('combobox', { name: t('scheduledTasks.flow') })).toBeNull()
  expect(form.queryByRole('spinbutton', { name: t('scheduledTasks.threshold') })).toBeNull()
  await user.click(form.getByRole('checkbox', { name: t('callChainMonitor.channels.DSH_WORKBENCH') }))
  expect(form.getByRole<HTMLInputElement>('checkbox', { name: t('callChainMonitor.allAnomalyTypes') }).checked).toBe(true)
  await user.click(form.getByRole('checkbox', { name: t('callChain.codes.CALLER_AUDIO_TOO_QUIET') }))
  expect(form.getByRole<HTMLInputElement>('checkbox', { name: t('callChainMonitor.allAnomalyTypes') }).checked).toBe(false)
  await user.type(form.getByRole('textbox', { name: t('callChainMonitor.smsRecipients') }), '13800138000')
  await user.type(form.getByRole('textbox', { name: t('callChainMonitor.dshChannelCode') }), '10190')
  await user.type(form.getByRole('textbox', { name: t('callChainMonitor.dshUserUids') }), '2078974')
  await expectLayout(ctx)
  const bounds = dialog.getBoundingClientRect()
  expect(bounds.top).toBeGreaterThanOrEqual(0)
  expect(bounds.bottom).toBeLessThanOrEqual(ctx.viewport.height)
  await user.click(form.getByRole('button', { name: t('common.save') }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(backend.commands).toContainEqual({
    method: 'POST', path: '/call-chain-monitor-tasks',
    body: {
      name: 'All-channel chain', scanIntervalSec: 300, isEnabled: false,
      channels: ['SMS', 'DSH_WORKBENCH'],
      anomalyCodes: ['CALLER_AUDIO_TOO_QUIET'],
      smsRecipients: ['13800138000'], dshRecipients: ['2078974'],
      dshNotification: { targetType: 'USER', channelCode: '10190' },
    },
  })
})

layoutTest('DSH workbench audience, content, and channel switching', async (ctx) => {
  const title = asciiRun(200, 5)
  const text = asciiRun(2000, 6)
  const workbenchTask: ScheduledTask = {
    ...task, flowId, channel: 'DSH_WORKBENCH', recipients: ['2078974'],
    smsContent: undefined, dshNotification: { targetType: 'USER', channelCode: '10190', title, text },
  }
  const { user, backend } = renderApp('/admin/scheduled-tasks', {
    handle: ({ path, method }) => {
      if (method === 'GET') {
        if (path === '/scheduled-tasks') return { items: [workbenchTask], availableChannels: ['SMS', 'DSH_WORKBENCH'] }
        if (path === '/call-chain-monitor-tasks') return { items: [], availableChannels: ['SMS', 'DSH_WORKBENCH'], availableAnomalyCodes: ['CALLER_AUDIO_TOO_QUIET', 'SIP_UPSTREAM_FAILURE'] }
        if (path === '/server-usage' || path.startsWith('/server-usage?')) return serverUsage
        if (path === '/server-usage/alert-config') return serverUsageAlertConfig
        if (path === '/server-usage/alert-config/deliveries') return { items: [] }
        if (path === '/flows') return { items: [{ flowId, name: flowName }] }
        if (path === '/dids') return { items: [{ id: id('2'), isEnabled: true, allowInbound: true, flowId, fallbackQueueId: queueId }] }
        if (path === '/queues') return { items: [{ id: queueId, displayName: otherQueueName, isEnabled: true }] }
      }
      if (method === 'PUT' && path === `/scheduled-tasks/${taskId}`) return workbenchTask
      return undefined
    },
  })
  const t = i18n.t.bind(i18n)
  await screen.findByText(t('scheduledTasks.channels.DSH_WORKBENCH'))

  async function verifyAudience(targetType: 'USER' | 'DEPARTMENT' | 'ALL') {
    await user.click(screen.getByRole('button', { name: t('common.edit') }))
    const dialog = await screen.findByRole('dialog')
    const form = within(dialog)
    const hotelChannel = form.getByRole<HTMLInputElement>('textbox', { name: t('scheduledTasks.dshChannelCode') })
    expect(hotelChannel.value).toBe('10190')
    await user.clear(hotelChannel)
    await user.type(hotelChannel, '90001')
    expect(form.getByRole<HTMLInputElement>('textbox', { name: t('scheduledTasks.dshTitle') }).value).toBe(title)
    expect(form.getByRole<HTMLTextAreaElement>('textbox', { name: t('scheduledTasks.dshText') }).value).toBe(text)
    await user.selectOptions(form.getByRole('combobox', { name: t('scheduledTasks.dshTargetType') }), targetType)
    const recipient = targetType === 'DEPARTMENT' ? 'Customer support' : '2078974'
    if (targetType === 'ALL') {
      expect(form.queryByLabelText(t('scheduledTasks.dshUserUids'))).toBeNull()
      expect(form.getByText(t('scheduledTasks.dshAllHint'))).toBeVisible()
    } else {
      const input = form.getByRole('textbox', { name: t(targetType === 'DEPARTMENT' ? 'scheduledTasks.dshDepartments' : 'scheduledTasks.dshUserUids') })
      if (targetType === 'USER') {
        await user.clear(input)
        await user.type(input, '2078974_hotel_10190')
        await user.click(form.getByRole('button', { name: t('common.save') }))
        expect(form.getByText(t('errors.rules.INVALID_DSH_UID'))).toBeVisible()
        expect(backend.commands.some((command) => command.method === 'PUT')).toBe(false)
      }
      await user.clear(input)
      await user.type(input, recipient)
    }
    await expectLayout(ctx)
    await user.click(form.getByRole('button', { name: t('common.save') }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(backend.commands).toContainEqual({
      method: 'PUT', path: `/scheduled-tasks/${taskId}`,
      body: {
        name: workbenchTask.name, type: 'BOT_QUEUE_UNAVAILABLE', flowId,
        thresholdSec: 1800, channel: 'DSH_WORKBENCH', isEnabled: true,
        recipients: targetType === 'ALL' ? ['ALL'] : [recipient],
        dshNotification: { targetType, channelCode: '90001', title, text }, window: workbenchTask.window,
      },
    })
  }
  await verifyAudience('USER')
  await verifyAudience('DEPARTMENT')
  await verifyAudience('ALL')

  await user.click(screen.getByRole('button', { name: t('common.edit') }))
  const form = within(await screen.findByRole('dialog'))
  await user.selectOptions(form.getByRole('combobox', { name: t('scheduledTasks.channel') }), 'SMS')
  expect(form.queryByRole('combobox', { name: t('scheduledTasks.dshTargetType') })).toBeNull()
  const phone = form.getByRole<HTMLInputElement>('textbox', { name: t('scheduledTasks.recipients') })
  expect(phone.value).toBe('')
  await user.type(phone, '13800138000')
  await user.click(form.getByRole('button', { name: t('common.save') }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(backend.commands).toContainEqual({
    method: 'PUT', path: `/scheduled-tasks/${taskId}`,
    body: {
      name: workbenchTask.name, type: 'BOT_QUEUE_UNAVAILABLE', flowId,
      thresholdSec: 1800, channel: 'SMS', isEnabled: true,
      recipients: ['13800138000'], window: workbenchTask.window,
    },
  })
})

layoutTest('server resource usage dashboard', async (ctx) => {
  let alertConfig = { ...serverUsageAlertConfig }
  let alertDeliveries: unknown[] = []
  const { user, backend } = renderApp('/admin/scheduled-tasks', {
    handle: ({ path, method, body }) => {
      if (method === 'GET') {
        if (path === '/scheduled-tasks') return { items: [], availableChannels: ['SMS', 'WEBHOOK'] }
        if (path === '/call-chain-monitor-tasks') return { items: [], availableChannels: ['SMS', 'DSH_WORKBENCH'], availableAnomalyCodes: ['CALLER_AUDIO_TOO_QUIET', 'SIP_UPSTREAM_FAILURE'] }
        if (path === '/flows' || path === '/dids' || path === '/queues') return { items: [] }
        if (path === '/server-usage' || path.startsWith('/server-usage?')) return serverUsage
        if (path === '/server-usage/alert-config') return alertConfig
        if (path === '/server-usage/alert-config/deliveries') return { items: alertDeliveries }
      }
      if (method === 'PUT' && path === '/server-usage/alert-config') {
        alertConfig = {
          ...alertConfig,
          ...(body as Record<string, unknown>),
          revision: alertConfig.revision + 1,
          breachedMetrics: [],
        }
        return alertConfig
      }
      if (method === 'POST' && path === '/server-usage/alert-config/test-notification') {
        const queued = {
          deliveryId: id('41'), channel: 'SMS', recipient: '13800138000',
          isTest: true, status: 'PENDING', attempts: 0, createdAt: at, updatedAt: at,
        }
        alertDeliveries = [queued]
        return { items: alertDeliveries }
      }
      return undefined
    },
  })
  const t = i18n.t.bind(i18n)
  await screen.findByText(t('serverUsage.title'))
  expect(await screen.findByText('23.4%')).toBeVisible()
  expect(screen.getAllByText(t('serverUsage.cpu')).length).toBeGreaterThanOrEqual(2)
  expect(screen.getByText(t('serverUsage.loadAverage', { one: '0.42', five: '0.51', fifteen: '0.63' }))).toBeVisible()
  await expectLayout(ctx)

  await user.click(screen.getByRole('button', { name: t('serverUsage.ranges.threeDays') }))
  await waitFor(() => {
    expect(backend.requests).toContainEqual({
      method: 'GET', path: '/server-usage?windowSec=259200', body: undefined,
    })
  })
  await expectLayout(ctx)

  const cpuThreshold = screen.getByRole<HTMLInputElement>('spinbutton', { name: t('serverUsageAlerts.cpuThreshold') })
  expect(cpuThreshold.value).toBe('90')
  await user.clear(cpuThreshold)
  await user.type(cpuThreshold, '95')
  await user.click(screen.getByRole('checkbox', { name: t('serverUsageAlerts.enable') }))
  await user.click(screen.getByRole('button', { name: t('serverUsageAlerts.save') }))
  await waitFor(() => {
    expect(backend.commands).toContainEqual({
      method: 'PUT',
      path: '/server-usage/alert-config',
      body: {
        revision: 1, isEnabled: true, cpuThresholdPct: 95, memoryThresholdPct: 85, diskThresholdPct: 80,
        channels: ['SMS'], smsRecipients: ['13800138000'], dshRecipients: [],
      },
    })
  })
  await user.click(screen.getByRole('button', { name: t('serverUsageAlerts.test') }))
  await waitFor(() => {
    expect(backend.commands).toContainEqual({
      method: 'POST', path: '/server-usage/alert-config/test-notification', body: undefined,
    })
  })
  await screen.findByText(t('serverUsageAlerts.testQueued'))
  await screen.findAllByText(t('serverUsageAlerts.deliveryStatus.PENDING'))
  await expectLayout(ctx)
})
