import { describe, expect } from 'vitest'
import { waitFor } from '@testing-library/react'

import type {
  CallbackReconciliationDetail,
  CallbackReconciliationSummary,
} from '@/lib/callback-reconciliations'
import { renderApp, waitForRows } from '@/test/app'
import { asciiRun, mixedNote, nestedJson } from '@/test/hostile'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const callId = '0199f3a2-7c41-7d22-9b1e-000000000001'
const at = '2026-12-08T11:40:51Z'

function summary(overrides: Partial<CallbackReconciliationSummary> = {}): CallbackReconciliationSummary {
  return {
    callId,
    status: 'FAILED',
    attempts: 3,
    model: 'qwen-plus',
    expectedCount: 2,
    existingCount: 1,
    createdCount: 0,
    lastError: 'the call has no usable callback number',
    createdAt: at,
    completedAt: at,
    ...overrides,
  }
}

function detail(overrides: Partial<CallbackReconciliationDetail> = {}): CallbackReconciliationDetail {
  return {
    ...summary(),
    nextAttemptAt: at,
    workerId: 'worker-a',
    claimToken: '0199f3a2-7c41-7d22-9b1e-000000000002',
    flowRevisionId: '0199f3a2-7c41-7d22-9b1e-000000000003',
    promptVersion: 'callback-reconcile-v1',
    createdCallbackIds: ['0199f3a2-7c41-7d22-9b1e-000000000004'],
    modelAttempts: [],
    modelInput: { system: asciiRun(6000, 3), user: nestedJson(12) },
    modelOutput: nestedJson(12) as Record<string, unknown>,
    ...overrides,
  }
}

restoreLanguage()

describe('callback reconciliation list layout', () => {
  layoutTest('callback reconciliation list (long stored values)', async (ctx) => {
    renderApp('/admin/callback-reconciliations', {
      handle: ({ path, method }) => method === 'GET' && path.startsWith('/callback-reconciliations')
        ? {
            items: [
              summary({ model: asciiRun(6000, 1), lastError: mixedNote() }),
              summary({ callId: '0199f3a2-7c41-7d22-9b1e-000000000005' }),
            ],
            total: 2,
          }
        : undefined,
    })
    await waitForRows(2)
    await expectLayout(ctx)
  })
})

describe('callback reconciliation detail layout', () => {
  layoutTest('callback reconciliation detail (long stored values)', async (ctx) => {
    renderApp(`/admin/callback-reconciliations/${callId}`, {
      handle: ({ path, method }) => method === 'GET' && path === `/callback-reconciliations/${callId}`
        ? detail({ workerId: asciiRun(6000, 2), lastError: mixedNote() })
        : undefined,
    })
    await waitFor(() => expect(document.querySelector('pre')).not.toBeNull())
    await expectLayout(ctx)
  })

  layoutTest('callback reconciliation detail (attempt history)', async (ctx) => {
    renderApp(`/admin/callback-reconciliations/${callId}`, {
      handle: ({ path, method }) => method === 'GET' && path === `/callback-reconciliations/${callId}`
        ? detail({
            modelAttempts: [{
              attempt: 1,
              status: 'FAILED',
              workerId: asciiRun(6000, 2),
              startedAt: at,
              completedAt: at,
              error: mixedNote(),
              modelInput: { system: asciiRun(6000, 3), user: nestedJson(12) },
              rawOutput: asciiRun(6000, 4),
            }],
          })
        : undefined,
    })
    await waitFor(() => expect(document.querySelector('pre')).not.toBeNull())
    await expectLayout(ctx)
  })
})
