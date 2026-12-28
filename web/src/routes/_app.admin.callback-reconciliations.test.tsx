import { fireEvent, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type {
  CallbackReconciliationDetail,
  CallbackReconciliationSummary,
} from '@/lib/callback-reconciliations'
import { renderApp } from '@/test/app'

const callId = '0199f3a2-7c41-7d22-9b1e-000000000001'
const at = '2026-12-08T11:40:51Z'

const summary: CallbackReconciliationSummary = {
  callId,
  status: 'DONE',
  attempts: 1,
  model: 'qwen-plus',
  expectedCount: 2,
  existingCount: 1,
  createdCount: 1,
  lastError: '',
  createdAt: at,
  completedAt: at,
}

const detail: CallbackReconciliationDetail = {
  ...summary,
  nextAttemptAt: at,
  workerId: 'worker-a',
  promptVersion: 'callback-reconcile-v1',
  createdCallbackIds: ['0199f3a2-7c41-7d22-9b1e-000000000002'],
  modelAttempts: [],
  modelInput: { model: 'qwen-plus', messages: [{ role: 'user', content: '{"deliverableItems":["成人拖鞋"]}' }] },
  modelOutput: { expectedCount: 2, missingMessages: ['送一双拖鞋'] },
}

describe('callback reconciliation list', () => {
  it('shows the important fields, filters, and opens the detail', async () => {
    const app = renderApp('/admin/callback-reconciliations', {
      handle: ({ path, method }) => {
        if (method !== 'GET' || !path.startsWith('/callback-reconciliations')) return undefined
        if (path === `/callback-reconciliations/${callId}`) return detail
        return { items: [summary], total: 1 }
      },
    })

    expect(await screen.findByText('qwen-plus')).toBeInTheDocument()
    expect(screen.getByText('2 / 1 / 1')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'FAILED' } })
    await waitFor(() => expect(app.backend.requests.at(-1)?.path).toContain('status=FAILED'))

    await app.user.click(screen.getByText(callId))
    expect(app.router.state.location.pathname).toBe(`/admin/callback-reconciliations/${callId}`)
  })

  it('does not send a malformed call ID to the server', async () => {
    const app = renderApp('/admin/callback-reconciliations', {
      handle: ({ path }) => path.startsWith('/callback-reconciliations')
        ? { items: [summary], total: 1 }
        : undefined,
    })
    await screen.findByText('qwen-plus')
    const requestCount = app.backend.requests.length
    fireEvent.change(screen.getByPlaceholderText('Exact call ID'), { target: { value: 'not-a-call-id' } })
    expect(await screen.findByRole('alert')).toHaveTextContent('valid call ID')
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(app.backend.requests).toHaveLength(requestCount)
  })

  it('filters by local start and inclusive end minutes', async () => {
    const app = renderApp('/admin/callback-reconciliations', {
      handle: ({ path }) => path.startsWith('/callback-reconciliations')
        ? { items: [summary], total: 1 }
        : undefined,
    })
    await screen.findByText('qwen-plus')

    fireEvent.change(screen.getByLabelText('Start time'), { target: { value: '2026-12-08T10:15' } })
    fireEvent.change(screen.getByLabelText('End time'), { target: { value: '2026-12-08T10:30' } })

    const expectedFrom = new Date('2026-12-08T10:15').toISOString()
    const expectedTo = new Date(new Date('2026-12-08T10:30').getTime() + 60_000).toISOString()
    await waitFor(() => {
      const url = new URL(app.backend.requests.at(-1)!.path, 'http://x')
      expect(url.searchParams.get('from')).toBe(expectedFrom)
      expect(url.searchParams.get('to')).toBe(expectedTo)
    })
  })

  it('filters by whether the reconciliation created callbacks', async () => {
    const app = renderApp('/admin/callback-reconciliations', {
      handle: ({ path }) => path.startsWith('/callback-reconciliations')
        ? { items: [summary], total: 1 }
        : undefined,
    })
    await screen.findByText('qwen-plus')

    fireEvent.change(screen.getByLabelText('Backfill result'), { target: { value: 'CREATED' } })
    await waitFor(() => {
      const url = new URL(app.backend.requests.at(-1)!.path, 'http://x')
      expect(url.searchParams.get('hasCreatedCallbacks')).toBe('true')
    })

    fireEvent.change(screen.getByLabelText('Backfill result'), { target: { value: 'NOT_CREATED' } })
    await waitFor(() => {
      const url = new URL(app.backend.requests.at(-1)!.path, 'http://x')
      expect(url.searchParams.get('hasCreatedCallbacks')).toBe('false')
    })
  })
})

describe('callback reconciliation detail', () => {
  it('shows every result group and formats the model output', async () => {
    renderApp(`/admin/callback-reconciliations/${callId}`, {
      handle: ({ path, method }) => method === 'GET' && path === `/callback-reconciliations/${callId}`
        ? detail
        : undefined,
    })

    expect(await screen.findByText('worker-a')).toBeInTheDocument()
    expect(screen.getByText('callback-reconcile-v1')).toBeInTheDocument()
    expect(screen.getByText(/deliverableItems/)).toBeInTheDocument()
    expect(screen.getByText(/送一双拖鞋/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: callId })).toHaveAttribute('href', `/admin/cdr/${callId}`)
  })

  it('shows every model attempt with its input, raw output and error', async () => {
    const attempts = [
      {
        attempt: 1,
        status: 'FAILED' as const,
        workerId: 'worker-a',
        startedAt: at,
        completedAt: at,
        error: 'callback message contains unsupported number "2"',
        modelInput: { model: 'qwen-plus', messages: [{ role: 'user', content: 'attempt-one-input' }] },
        rawOutput: '{"missingCallbacks":[{"message":"2人足疗，1人头疗"}]}',
      },
      {
        attempt: 2,
        status: 'DONE' as const,
        workerId: 'worker-a',
        startedAt: at,
        completedAt: at,
        error: '',
        modelInput: { model: 'qwen-plus', messages: [{ role: 'user', content: 'attempt-two-input' }] },
        rawOutput: '{"missingCallbacks":[]}',
      },
    ]
    renderApp(`/admin/callback-reconciliations/${callId}`, {
      handle: ({ path, method }) => method === 'GET' && path === `/callback-reconciliations/${callId}`
        ? { ...detail, modelAttempts: attempts }
        : undefined,
    })

    expect(await screen.findByText('Model attempts')).toBeInTheDocument()
    expect(screen.getByText('Attempt 1')).toBeInTheDocument()
    expect(screen.getByText('Attempt 2')).toBeInTheDocument()
    expect(screen.getByText('callback message contains unsupported number "2"')).toBeInTheDocument()
    expect(screen.getByText(/attempt-one-input/)).toBeInTheDocument()
    expect(screen.getByText(/attempt-two-input/)).toBeInTheDocument()
    expect(screen.getByText('{"missingCallbacks":[{"message":"2人足疗，1人头疗"}]}')).toBeInTheDocument()
    expect(screen.getByText('{"missingCallbacks":[]}')).toBeInTheDocument()
  })
})
