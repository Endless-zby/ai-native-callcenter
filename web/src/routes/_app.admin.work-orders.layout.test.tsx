import { fireEvent, screen } from '@testing-library/react'
import { describe, expect } from 'vitest'

import i18n from '@/lib/i18n'
import type { WorkOrder, WorkOrderRemoteTask } from '@/lib/workorders'
import { renderApp, waitForRows } from '@/test/app'
import { expectDialogFits } from '@/test/dialog-layout'
import { asciiRun, chineseRun, digits, longUrl } from '@/test/hostile'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const id = (n: number) => `0199f3a2-7c41-7d22-9b1e-${String(n).padStart(12, '0')}`
const at = '2026-10-20T09:12:00Z'

function order(n: number, overrides: Partial<WorkOrder> = {}): WorkOrder {
  return {
    id: id(n), callId: id(100 + n), phoneNumber: '+8613800000000',
    platformId: '711',
    message: 'Please send two bottles of water to room 713.',
    category: 'DELIVERY', status: null, taskStatus: 'IN_PROGRESS',
    robotDeliveryStatus: 'DELIVERING', createdAt: at, ...overrides,
  }
}

function render(rows: WorkOrder[], tasks: WorkOrderRemoteTask[] = [],
  role: 'ADMIN' | 'SUPERVISOR' = 'ADMIN') {
  return renderApp('/admin/work-orders', {
    handle: ({ path, method }) => {
      if (method !== 'GET') return undefined
      if (path.endsWith('/tasks')) return { items: tasks }
      return path.startsWith('/work-orders') ? { items: rows, total: 120 } : undefined
    },
  }, { role })
}

async function loaded(count: number) {
  await waitForRows(count)
  await screen.findAllByText('Please send two bottles of water to room 713.')
}

restoreLanguage()

describe('work order list with ordinary and hostile input', () => {
  layoutTest('admin/work-orders (ordinary data)', async (ctx) => {
    render([order(1), order(2, { category: 'OTHER', taskStatus: 'EXCEPTION' })])
    await loaded(2)
    await expectLayout(ctx)
  })

  layoutTest('admin/work-orders (long message, number and URL)', async (ctx) => {
    render([
      order(1, { message: chineseRun(2000, 7) }),
      order(2, { message: asciiRun(6000, 1) }),
      order(3, { phoneNumber: digits(40, 1), message: longUrl() }),
    ])
    await waitForRows(3)
    await expectLayout(ctx)
  })

  layoutTest('admin/work-orders (full call ID in the filter)', async (ctx) => {
    render([order(1)])
    await loaded(1)
    const input = screen.getByLabelText(i18n.t('workOrders.callId'))
    fireEvent.change(input, { target: { value: id(101) } })
    expect(input.scrollWidth).toBeLessThanOrEqual(input.clientWidth + 1)
    await expectLayout(ctx)
  })

  layoutTest('admin/work-orders (task dialog)', async (ctx) => {
    render([order(1)], [{
      taskId: '2136026271590621184',
      summary: '0913房送矿泉水1瓶、牙刷1支、牙膏1支、火柴1盒',
      status: 'DONE',
      users: ['前台工作机', '方忠菊', '何莹', '杨琴'],
      createTime: '2026-12-24 17:08:43',
    }])
    await loaded(1)
    fireEvent.click(screen.getByRole('button', { name: /^(Tasks|任务)$/ }))
    await screen.findByRole('dialog')
    await screen.findByText('2136026271590621184')
    expectDialogFits(ctx)
  })
})
