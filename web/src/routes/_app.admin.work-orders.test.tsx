import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import i18n from '@/lib/i18n'
import type { WorkOrder } from '@/lib/workorders'
import { Route } from '@/routes/_app.admin.work-orders'
import { renderApp } from '@/test/app'
import { identityFixture } from '@/test/harness'

const id = (n: number) => `0199f3a2-7c41-7d22-9b1e-${String(n).padStart(12, '0')}`
const at = '2026-10-20T09:12:00Z'

function order(n: number, over: Partial<WorkOrder> = {}): WorkOrder {
  return {
    id: id(n), callId: id(100 + n), phoneNumber: `+86138000000${String(n).padStart(2, '0')}`,
    platformId: '711',
    message: `work order ${n}`, category: 'DELIVERY', status: null,
    taskStatus: 'PENDING_RECEIPT', robotDeliveryStatus: null, createdAt: at, ...over,
  }
}

afterEach(() => vi.unstubAllGlobals())

function render(handle: (path: string) => unknown) {
  const rendered = renderApp('/admin/work-orders', {
    handle: ({ path, method }) => {
      if (method !== 'GET') return undefined
      return path.startsWith('/work-orders') ? handle(path) : undefined
    },
  })
  return { ...rendered, api: rendered.backend }
}

const orderRequests = (api: { requests: Array<{ path: string }> }) =>
  api.requests.filter((r) => r.path.startsWith('/work-orders')).map((r) => r.path)

describe('the reconstructed work order list', () => {
  it('asks for the first page and shows classification, task and robot status', async () => {
    const { api } = render(() => ({
      items: [order(1, {
        category: 'ROOM_SERVICE', taskStatus: 'IN_PROGRESS',
        robotDeliveryStatus: 'DELIVERING', message: '加床并补充两瓶水',
      })],
      total: 1,
    }))
    expect(await screen.findByText('加床并补充两瓶水')).toBeInTheDocument()
    expect(orderRequests(api)[0]).toBe('/work-orders?limit=50&offset=0')
    const table = screen.getByRole('table')
    expect(within(table).getByText('Room service')).toBeInTheDocument()
    expect(within(table).getByText('In progress')).toBeInTheDocument()
    expect(within(table).getByText('Delivering')).toBeInTheDocument()
  })

  it('filters by category and task status and returns to the first page', async () => {
    const { api } = render((path) => {
      const offset = new URL(path, 'http://x').searchParams.get('offset')
      return { items: [order(offset === '50' ? 2 : 1)], total: 120 }
    })
    await screen.findByText('work order 1')
    await screen.findByRole('button', { name: 'Next' })
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    await screen.findByText('work order 2')
    expect(orderRequests(api).at(-1)).toBe('/work-orders?limit=50&offset=50')

    const [category, taskStatus] = screen.getAllByRole('combobox')
    fireEvent.change(category, { target: { value: 'OTHER' } })
    await waitFor(() =>
      expect(orderRequests(api).at(-1)).toBe('/work-orders?category=OTHER&limit=50&offset=0'),
    )
    fireEvent.change(taskStatus, { target: { value: 'EXCEPTION' } })
    await waitFor(() =>
      expect(orderRequests(api).at(-1))
        .toBe('/work-orders?category=OTHER&taskStatus=EXCEPTION&limit=50&offset=0'),
    )
  })

  it('offers no callback workflow actions', async () => {
    render(() => ({ items: [order(1, { status: null })], total: 1 }))
    await screen.findByText('work order 1')
    expect(screen.queryByRole('button', { name: /claim|release|done|dismiss|edit/i })).toBeNull()
  })

  it('filters by exact call ID and ignores an incomplete UUID', async () => {
    const { api } = render(() => ({ items: [order(1)], total: 1 }))
    await screen.findByText('work order 1')
    const input = screen.getByPlaceholderText('Enter a full call ID')

    fireEvent.change(input, { target: { value: 'not-a-uuid' } })
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a complete, valid call ID.')
    expect(orderRequests(api).some((path) => path.includes('callId='))).toBe(false)

    fireEvent.change(input, { target: { value: `  ${id(101)}  ` } })
    await waitFor(() => {
      const last = orderRequests(api).at(-1) as string
      expect(new URL(last, 'http://x').searchParams.get('callId')).toBe(id(101))
    })
  })

  it('links the call ID in each row to the call-record detail', async () => {
    render(() => ({ items: [order(1)], total: 1 }))
    await screen.findByText('work order 1')
    expect(screen.getByRole('link', { name: id(101) })).toHaveAttribute(
      'href',
      `/admin/cdr/${id(101)}`,
    )
  })

  it('offers Tasks only when the work order has a platform id and shows the task rows', async () => {
    const task = {
      taskId: '2136026271590621184',
      summary: '0913房送矿泉水',
      status: 'DONE',
      users: ['前台工作机', '方忠菊'],
      createTime: '2026-12-24 17:08:43',
    }
    const { api } = render((path) => path.endsWith('/tasks')
      ? { items: [task] }
      : { items: [order(1), order(2, { platformId: null })], total: 2 })
    await screen.findByText('work order 1')
    const rows = screen.getAllByRole('row')
    expect(within(rows[1]).getByRole('button', { name: 'Tasks' })).toBeInTheDocument()
    expect(within(rows[2]).queryByRole('button', { name: 'Tasks' })).toBeNull()
    expect(screen.queryByRole('columnheader', { name: 'Platform ID' })).toBeNull()

    fireEvent.click(within(rows[1]).getByRole('button', { name: 'Tasks' }))
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('2136026271590621184')).toBeInTheDocument()
    expect(within(dialog).getByText('0913房送矿泉水')).toBeInTheDocument()
    expect(within(dialog).getByText('Done')).toBeInTheDocument()
    expect(within(dialog).getByText('前台工作机、方忠菊')).toBeInTheDocument()
    expect(within(dialog).getByText('2026-12-24 17:08:43')).toBeInTheDocument()
    expect(api.requests.some((r) =>
      r.path === `/work-orders/${id(1)}/tasks`)).toBe(true)
  })

  it('shows the remote task statuses in Chinese', async () => {
    await i18n.changeLanguage('zh')
    const labels: Array<[string, string]> = [
      ['PENDING_RECEIPT', '待受理'],
      ['TODO', '待办'],
      ['IN_PROGRESS', '进行中'],
      ['DONE', '已完成'],
      ['EXCEPTION', '异常'],
    ]
    try {
      render((path) => path.endsWith('/tasks')
        ? {
            items: labels.map(([status], index) => ({
              taskId: `task-${index}`, summary: `task ${index}`, status,
              users: [], createTime: '2026-12-24 17:08:43',
            })),
          }
        : { items: [order(1)], total: 1 })
      await screen.findByText('work order 1')
      fireEvent.click(screen.getByRole('button', { name: '任务' }))
      const dialog = await screen.findByRole('dialog')
      for (const [, label] of labels) {
        expect(await within(dialog).findByText(label)).toBeInTheDocument()
      }
    } finally {
      await i18n.changeLanguage('en')
    }
  })
})

const bounce = (role: 'ADMIN' | 'SUPERVISOR' | 'AGENT') => {
  try {
    Route.options.beforeLoad?.({ context: { user: identityFixture({ role }) } } as never)
  } catch (thrown) {
    return (thrown as { options?: { to?: string } }).options?.to
  }
  return undefined
}

describe('who may open the work order list', () => {
  it('lets an administrator and a supervisor in', () => {
    expect(bounce('ADMIN')).toBeUndefined()
    expect(bounce('SUPERVISOR')).toBeUndefined()
  })

  it('turns an agent away to their own home', () => {
    expect(bounce('AGENT')).toBe('/agent')
  })
})
