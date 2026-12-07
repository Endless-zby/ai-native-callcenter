import { screen, waitFor, within } from '@testing-library/react'
import { expect } from 'vitest'

import i18n from '@/lib/i18n'
import type { ScheduledTask, ScheduledTaskDelivery } from '@/lib/scheduled-tasks'
import { renderApp } from '@/test/app'
import { asciiRun, maxLengthOf } from '@/test/hostile'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const at = '2026-10-20T09:12:00Z'
const id = (suffix: string) => `0199f3a2-7c41-7d22-9b1e-${suffix.padStart(12, '0')}`
const taskId = id('1')
const didId = id('2')
const queueId = id('3')
const otherQueueId = id('4')
const lastError = asciiRun(600, 4)

const task: ScheduledTask = {
  taskId,
  name: maxLengthOf('ScheduledTaskWrite', 'name'),
  type: 'BOT_QUEUE_UNAVAILABLE',
  didId,
  queueId,
  channel: 'WEBHOOK',
  recipients: ['front-desk'],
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

restoreLanguage()

layoutTest('scheduled tasks with long values and a check window', async (ctx) => {
  const deliveries = [failedDelivery]
  const { user, backend } = renderApp('/admin/scheduled-tasks', {
    handle: ({ path, method }) => {
      if (method === 'GET') {
        if (path === '/scheduled-tasks') return { items: [task], availableChannels: ['SMS', 'WEBHOOK'] }
        if (path === '/dids') {
          return { items: [{
            id: didId, number: '95001', isEnabled: true, allowInbound: true,
            flowId: id('6'), fallbackQueueId: queueId,
          }] }
        }
        if (path === '/queues') {
          return { items: [
            { id: queueId, displayName: asciiRun(80, 2), isEnabled: true },
            { id: otherQueueId, displayName: 'Hotel front desk', isEnabled: true },
          ] }
        }
        if (path === `/scheduled-tasks/${taskId}/deliveries`) return { items: deliveries }
      }
      if (method === 'POST') {
        if (path === '/scheduled-tasks') return task
        if (path === `/scheduled-tasks/${taskId}/test-notification`) {
          const queued: ScheduledTaskDelivery = {
            deliveryId: id('7'), channel: 'WEBHOOK', recipient: 'front-desk',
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
  await expectLayout(ctx)

  await user.click(screen.getByRole('button', { name: t('scheduledTasks.test') }))
  await screen.findByText(t('scheduledTasks.deliveryStatus.PENDING'))
  expect(backend.commands).toContainEqual({
    method: 'POST', path: `/scheduled-tasks/${taskId}/test-notification`, body: undefined,
  })

  await user.click(screen.getByRole('button', { name: t('scheduledTasks.add') }))
  const dialog = await screen.findByRole('dialog')
  const form = within(dialog)
  await user.type(form.getByLabelText(t('scheduledTasks.name')), 'Hotel coverage')
  await user.selectOptions(form.getByLabelText(t('scheduledTasks.did')), didId)
  const queueSelect = form.getByLabelText<HTMLSelectElement>(t('scheduledTasks.queue'))
  expect(queueSelect.value).toBe(queueId)
  await user.selectOptions(queueSelect, otherQueueId)
  await user.type(form.getByLabelText(t('scheduledTasks.recipients')), '13800138000')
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
      name: 'Hotel coverage', type: 'BOT_QUEUE_UNAVAILABLE', didId, queueId: otherQueueId,
      thresholdSec: 1800, recipients: ['13800138000'], channel: 'SMS', isEnabled: false,
      window: { startTime: '09:00', endTime: '18:00', timezone: 'Asia/Shanghai' },
    },
  })
})
