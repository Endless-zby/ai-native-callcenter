import { describe } from 'vitest'

import type { CallChainStats, CallChainSummary } from '@/lib/call-chain'
import { renderApp, waitForRows } from '@/test/app'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const callId = '0199f3a2-7c41-7d22-9b1e-000000000001'
const at = '2026-12-23T09:05:53Z'

const summary: CallChainSummary = {
  callId,
  startedAt: at,
  callType: 'INBOUND',
  fromNumber: '2123',
  toNumber: '8003',
  status: 'ANSWERED',
  outcome: 'AI_HANDLED',
  isFinished: true,
  hangupParty: 'CALLER',
  hangupSipStatus: 503,
  transferAttempted: false,
  humanAnswered: false,
  queueWaitSec: 0,
  botSec: 30,
  talkSec: 0,
  totalSec: 30,
  firstMediaMs: 7204,
  firstModelReplyMs: 3831,
  verdict: 'DEGRADED',
  primaryIssueCode: 'MEDIA_NO_INBOUND_BEFORE_OPENING',
  primaryIssueText: '首媒体延迟 7.2s，开场白在媒体到达前已播放',
  primaryProblemStage: 'MEDIA',
  primaryProblemDomain: 'MEDIA_PATH',
  primaryUserImpact: 'DEGRADED',
  primaryConfidence: 'HIGH',
  abnormalCount: 3,
  warnCount: 1,
  errorCount: 2,
  highestSeverity: 'ERROR',
  abnormalCodes: ['MEDIA_NO_INBOUND_BEFORE_OPENING'],
  abnormalCategories: ['MEDIA'],
  hasUserImpact: true,
  hasBackofficeImpact: false,
  dataQuality: 'FULL',
  eventCount: 5,
  hasCdr: true,
  hasRecording: true,
}

const stats: CallChainStats = {
  total: 1,
  verdicts: { DEGRADED: 1 },
  outcomes: { AI_HANDLED: 1 },
  hangupParties: { CALLER: 1 },
  primaryIssues: { MEDIA_NO_INBOUND_BEFORE_OPENING: 1 },
  anomalyCategories: { MEDIA: 1 },
  callers: { '2123': 1 },
  callees: { '8003': 1 },
  errorCalls: 1,
  warnCalls: 0,
  avgFirstMediaMs: 7204,
  p95FirstMediaMs: 7204,
  avgFirstModelMs: 3831,
  p95FirstModelMs: 3831,
  avgBotSec: 30,
  avgTalkSec: 0,
  avgQueueWaitSec: 0,
  p95QueueWaitSec: 0,
  avgTotalSec: 30,
}

function render() {
  return renderApp('/admin/call-chain', {
    handle: ({ path, method }) => {
      if (method !== 'GET') return undefined
      if (path.startsWith('/call-chain/stats')) return stats
      if (path.startsWith('/call-chain')) return { items: [summary], total: 1 }
      return undefined
    },
  })
}

restoreLanguage()

describe('call-chain overview with ordinary data', () => {
  layoutTest('call chain (ordinary data)', async (ctx) => {
    render()
    await waitForRows(1)
    await expectLayout(ctx)
  })
})
