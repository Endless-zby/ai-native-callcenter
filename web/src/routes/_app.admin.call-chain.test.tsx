import { fireEvent, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type {
  CallChainAnomaly, CallChainDetail, CallChainEvent, CallChainStats, CallChainSummary,
} from '@/lib/call-chain'
import { renderApp } from '@/test/app'

const callId = '0199f3a2-7c41-7d22-9b1e-000000000001'
const at = '2026-12-23T09:05:53Z'

const summary: CallChainSummary = {
  callId,
  startedAt: at,
  callType: 'INBOUND',
  fromNumber: '2123',
  toNumber: '8003',
  did: '8003',
  status: 'ANSWERED',
  outcome: 'AI_HANDLED',
  isFinished: true,
  isContained: false,
  hangupParty: 'CALLER',
  hangupCause: 'NORMAL_CLEARING',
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
  abnormalCodes: ['MEDIA_NO_INBOUND_BEFORE_OPENING', 'MEDIA_FIRST_MEDIA_DELAY', 'AI_PROVIDER_NO_RESPONSE'],
  abnormalCategories: ['MEDIA', 'AI'],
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
  primaryIssues: { MEDIA_NO_INBOUND_BEFORE_OPENING: 1, SIP_UPSTREAM_FAILURE: 1 },
  anomalyCategories: { MEDIA: 2, AI: 1 },
  anomalyCodes: { MEDIA_NO_INBOUND_BEFORE_OPENING: 1 },
  severities: { ERROR: 1 },
  callers: { '2123': 1, '3501': 1 },
  callees: { '8003': 2, '8004': 1 },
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

const events: CallChainEvent[] = [
  {
    occurredAt: at,
    stage: 'MEDIA',
    eventCode: 'OPENING_BEFORE_MEDIA',
    source: 'AICC',
    sourceRole: 'AI_UAS',
    targetRole: 'CALLER',
    transport: 'RTP',
  },
  {
    occurredAt: '2026-12-23T09:06:00Z',
    stage: 'MEDIA',
    eventCode: 'FIRST_MEDIA',
    source: 'AICC',
    sourceRole: 'CALLER',
    targetRole: 'AI_UAS',
    transport: 'RTP',
  },
  {
    occurredAt: '2026-12-23T09:06:30Z',
    stage: 'HANGUP',
    eventCode: 'PARTY_STATE_CHANGED',
    source: 'FS',
    sourceRole: 'FS',
    targetRole: 'AICC',
    transport: 'ESL',
    status: 'RELEASED',
    attributes: { cause: 'NORMAL_TEMPORARY_FAILURE', sipStatus: 503 },
  },
]

const anomalies: CallChainAnomaly[] = [
  {
    code: 'MEDIA_NO_INBOUND_BEFORE_OPENING',
    category: 'MEDIA',
    stage: 'MEDIA',
    source: 'AICC',
    severity: 'ERROR',
    userImpact: 'DEGRADED',
    occurredAt: at,
    title: 'Opening before media',
    summary: 'The opening played before any inbound media.',
    evidence: { firstMediaMs: 7204 },
  },
]

const detail: CallChainDetail = {
  summary,
  events,
  anomalies,
  portFlow: {
    rows: [
      {
        occurredAt: at,
        leg: 'CALLER',
        protocol: 'SIP',
        sourceAddress: '192.0.2.1',
        sourcePort: 5060,
        direction: 'IN',
        destinationAddress: '10.0.0.1',
        destinationPort: 5080,
        content: 'INVITE',
        note: 'SIP INVITE From: <sip:2123@192.0.2.1:5060>',
      },
      {
        occurredAt: at,
        leg: 'AI',
        protocol: 'RTP',
        sourceAddress: '10.0.0.1',
        sourcePort: 20076,
        direction: 'OUT',
        destinationAddress: '198.51.100.1',
        destinationPort: 10074,
        content: 'RTP (PCMU/G.711U, 20ms)',
        note: 'FreeSWITCH 通道 sofia/external/8003',
      },
    ],
    warnings: [],
  },
}

function detailFor(path: string): CallChainDetail {
  const url = new URL(path, 'http://x')
  const includeEvents = url.searchParams.get('includeEvents') !== 'false'
  const includePortFlow = url.searchParams.get('includePortFlow') !== 'false'
  const out: CallChainDetail = {
    summary: detail.summary,
    events: includeEvents ? detail.events : [],
    anomalies: detail.anomalies,
  }
  if (includePortFlow) out.portFlow = detail.portFlow
  return out
}

function lastUrl(app: ReturnType<typeof renderApp>, pathname: string): URL {
  const match = [...app.backend.requests].reverse().find((request) => {
    const url = new URL(request.path, 'http://x')
    return url.pathname === pathname
  })
  return new URL(match!.path, 'http://x')
}

function backend() {
  return {
    handle: ({ path, method }: { path: string; method: string }) => {
      if (method !== 'GET') return undefined
      if (path.startsWith('/call-chain/stats')) return stats
      if (path.startsWith(`/call-chain/${callId}`)) return detailFor(path)
      if (path.startsWith('/call-chain')) return { items: [summary], total: 1 }
      return undefined
    },
  }
}

describe('call-chain overview', () => {
  it('shows the diagnosis, metrics and share of the current window', async () => {
    renderApp('/admin/call-chain', backend())

    expect((await screen.findAllByText('AI opening finished, user heard nothing')).length).toBeGreaterThan(0)
    expect(await screen.findByText(callId)).toBeInTheDocument()
    expect(screen.getByText('First media 7.2 s')).toBeInTheDocument()
    expect(screen.getAllByText('Media 7.2 s').length).toBeGreaterThan(0)
    expect(screen.getByText('Model 3.8 s')).toBeInTheDocument()
    expect(screen.getByText('AI 00:30 · Human 00:00')).toBeInTheDocument()
    expect(screen.getAllByText('No transfer').length).toBeGreaterThan(0)
    expect(screen.getByText('Errors')).toBeInTheDocument()
    expect(screen.getByText('1 call with errors')).toBeInTheDocument()
    expect(screen.getByText('Post-call errors')).toBeInTheDocument()
    expect(screen.getByText('Warnings')).toBeInTheDocument()
    expect(screen.getAllByText('Errors: 2').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Warnings: 1').length).toBeGreaterThan(0)
    expect(screen.getAllByText('SIP 503').length).toBeGreaterThan(0)
    // Primary issues start collapsed; expanding shows the share against the
    // current window's total call count.
    expect(screen.queryByText('1/1 · 100%')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Primary issues' }))
    expect(screen.getAllByText('1/1 · 100%').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Total calls in this window: 1 · 1/1 (100%) share').length).toBeGreaterThan(0)
  })

  it('lists only the issue types that occur in the current window', async () => {
    renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')

    fireEvent.click(screen.getByLabelText('Primary issue'))
    expect(await screen.findByRole('checkbox', {
      name: 'AI opening finished, user heard nothing',
    })).toBeInTheDocument()
    expect(screen.queryByRole('checkbox', {
      name: 'Phone audio too quiet for the AI to hear',
    })).not.toBeInTheDocument()
    expect(screen.queryByRole('checkbox', {
      name: 'Persistent noise on the caller uplink',
    })).not.toBeInTheDocument()
  })

  it('shows the filtered calls as a percentage of the unfiltered window total', async () => {
    const filteredStats: CallChainStats = {
      ...stats, total: 9, primaryIssues: { SIP_UPSTREAM_FAILURE: 9 },
    }
    const windowStats: CallChainStats = { ...stats, total: 500 }
    renderApp('/admin/call-chain', {
      handle: ({ path, method }) => {
        if (method !== 'GET') return undefined
        if (path.startsWith('/call-chain/stats')) {
          const params = new URL(path, 'http://x').searchParams
          return params.getAll('primaryIssueCodes').length > 0 ? filteredStats : windowStats
        }
        if (path.startsWith('/call-chain')) return { items: [summary], total: 1 }
        return undefined
      },
    })
    await screen.findByText('Caller → callee')
    expect(await screen.findByText('Total calls in this window: 500 · 500/500 (100%) share')).toBeInTheDocument()

    fireEvent.click(screen.getByLabelText('Primary issue'))
    fireEvent.click(await screen.findByRole('checkbox', {
      name: 'Upstream SIP / switch failure',
    }))
    expect(await screen.findByText('Total calls in this window: 500 · 9/500 (1.8%) share')).toBeInTheDocument()
  })

  it('filters by an anomaly type from the anomaly types card', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')

    fireEvent.click(screen.getByRole('button', { name: 'Anomaly types' }))
    fireEvent.click(await screen.findByRole('button', {
      name: 'Filter by AI opening finished, user heard nothing',
    }))
    await waitFor(() => {
      expect(lastUrl(app, '/call-chain').searchParams.get('anomalyCode'))
        .toBe('MEDIA_NO_INBOUND_BEFORE_OPENING')
      expect(lastUrl(app, '/call-chain/stats').searchParams.get('anomalyCode'))
        .toBe('MEDIA_NO_INBOUND_BEFORE_OPENING')
    })
  })

  it('refetches the list and statistics when Refresh is clicked', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText(callId)
    const count = (pathname: string) => app.backend.requests.filter((request) => {
      return new URL(request.path, 'http://x').pathname === pathname
    }).length
    const listBefore = count('/call-chain')
    const statsBefore = count('/call-chain/stats')

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))

    await waitFor(() => {
      expect(count('/call-chain')).toBeGreaterThan(listBefore)
      expect(count('/call-chain/stats')).toBeGreaterThan(statsBefore)
    })
  })

  it('lists error, post-call error and warning call shares from statistics', async () => {
    const postCallStats: CallChainStats = {
      ...stats,
      total: 10,
      verdicts: { NO_SERVICE: 1, DEGRADED: 2, BACKOFFICE_ONLY: 5, NORMAL: 2 },
      errorCalls: 3,
      warnCalls: 2,
    }
    renderApp('/admin/call-chain', {
      handle: ({ path, method }) => {
        if (method !== 'GET') return undefined
        if (path.startsWith('/call-chain/stats')) return postCallStats
        if (path.startsWith('/call-chain')) return { items: [summary], total: 1 }
        return undefined
      },
    })
    expect(await screen.findByText('30%')).toBeInTheDocument()
    expect(screen.getByText('Errors')).toBeInTheDocument()
    expect(screen.getByText('3 calls with errors')).toBeInTheDocument()
    expect(screen.getByText('Post-call errors')).toBeInTheDocument()
    expect(screen.getByText('50%')).toBeInTheDocument()
    expect(screen.getByText('5 calls backoffice-only')).toBeInTheDocument()
    expect(screen.getByText('Warnings')).toBeInTheDocument()
    expect(screen.getByText('20%')).toBeInTheDocument()
    expect(screen.getByText('2 calls with warnings only')).toBeInTheDocument()
    expect(screen.queryByText('User impact')).not.toBeInTheDocument()
  })

  it('sends verdict, issue and call-id filters to the server', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')
    await screen.findAllByText('AI opening finished, user heard nothing')

    fireEvent.change(screen.getByLabelText('Verdict'), { target: { value: 'NO_SERVICE' } })
    await waitFor(() => {
      expect(lastUrl(app, '/call-chain').searchParams.get('verdict')).toBe('NO_SERVICE')
      expect(lastUrl(app, '/call-chain/stats').searchParams.get('verdict')).toBe('NO_SERVICE')
    })

    fireEvent.click(screen.getByRole('button', { name: 'Primary issues' }))
    fireEvent.click(screen.getByLabelText('Primary issue'))
    fireEvent.click(await screen.findByRole('checkbox', {
      name: 'AI opening finished, user heard nothing',
    }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.getAll('primaryIssueCodes'))
        .toEqual(['MEDIA_NO_INBOUND_BEFORE_OPENING'])
      expect(url.searchParams.get('primaryIssueCode')).toBeNull()
      const statsUrl = lastUrl(app, '/call-chain/stats')
      expect(statsUrl.searchParams.getAll('primaryIssueCodes'))
        .toEqual(['MEDIA_NO_INBOUND_BEFORE_OPENING'])
      expect(statsUrl.searchParams.get('verdict')).toBe('NO_SERVICE')
    })

    fireEvent.change(screen.getByPlaceholderText('Caller, callee or call ID'), {
      target: { value: callId },
    })
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.get('callId')).toBe(callId)
      expect(url.searchParams.get('number')).toBeNull()
      expect(url.searchParams.get('from')).toBeNull()
      expect(url.searchParams.get('to')).toBeNull()
      expect(url.searchParams.get('verdict')).toBeNull()
      expect(url.searchParams.getAll('primaryIssueCodes')).toEqual([])
      const statsUrl = lastUrl(app, '/call-chain/stats')
      expect(statsUrl.searchParams.get('callId')).toBe(callId)
      expect(statsUrl.searchParams.get('number')).toBeNull()
      expect(statsUrl.searchParams.get('from')).toBeNull()
      expect(statsUrl.searchParams.get('verdict')).toBeNull()
      expect(statsUrl.searchParams.getAll('primaryIssueCodes')).toEqual([])
    })
  })

  it('sends every selected primary issue and shows the selection count', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')
    await screen.findAllByText('AI opening finished, user heard nothing')

    fireEvent.click(screen.getByRole('button', { name: 'Primary issues' }))
    fireEvent.click(screen.getByLabelText('Primary issue'))
    fireEvent.click(await screen.findByRole('checkbox', {
      name: 'AI opening finished, user heard nothing',
    }))
    fireEvent.click(await screen.findByRole('checkbox', {
      name: 'Upstream SIP / switch failure',
    }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.getAll('primaryIssueCodes'))
        .toEqual(['MEDIA_NO_INBOUND_BEFORE_OPENING', 'SIP_UPSTREAM_FAILURE'])
      expect(lastUrl(app, '/call-chain/stats').searchParams.getAll('primaryIssueCodes'))
        .toEqual(['MEDIA_NO_INBOUND_BEFORE_OPENING', 'SIP_UPSTREAM_FAILURE'])
    })
    expect(screen.getByLabelText('Primary issue')).toHaveTextContent('2 selected')
  })

  it('filters by multiple callers and callees', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')

    fireEvent.click(screen.getByLabelText('Caller'))
    fireEvent.click(await screen.findByRole('checkbox', { name: '2123' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '3501' }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.getAll('callers')).toEqual(['2123', '3501'])
      expect(lastUrl(app, '/call-chain/stats').searchParams.getAll('callers'))
        .toEqual(['2123', '3501'])
    })

    fireEvent.click(screen.getByLabelText('Callee'))
    fireEvent.click(await screen.findByRole('checkbox', { name: '8003' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '8004' }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.getAll('callers')).toEqual(['2123', '3501'])
      expect(url.searchParams.getAll('callees')).toEqual(['8003', '8004'])
      const statsUrl = lastUrl(app, '/call-chain/stats')
      expect(statsUrl.searchParams.getAll('callers')).toEqual(['2123', '3501'])
      expect(statsUrl.searchParams.getAll('callees')).toEqual(['8003', '8004'])
    })
  })

  it('applies preset filters from the statistic cards and anomaly categories', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')
    await screen.findAllByText('AI opening finished, user heard nothing')

    fireEvent.click(screen.getByRole('button', { name: /^Errors / }))
    await waitFor(() => {
      expect(lastUrl(app, '/call-chain').searchParams.get('hasError')).toBe('true')
      expect(lastUrl(app, '/call-chain/stats').searchParams.get('hasError')).toBe('true')
    })

    fireEvent.click(screen.getByRole('button', { name: /^Post-call errors / }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.get('verdict')).toBe('BACKOFFICE_ONLY')
      expect(url.searchParams.get('hasError')).toBeNull()
      const statsUrl = lastUrl(app, '/call-chain/stats')
      expect(statsUrl.searchParams.get('verdict')).toBe('BACKOFFICE_ONLY')
      expect(statsUrl.searchParams.get('hasError')).toBeNull()
    })

    fireEvent.click(screen.getByRole('button', { name: /^Warnings / }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.get('hasWarningOnly')).toBe('true')
      expect(url.searchParams.get('verdict')).toBeNull()
      expect(lastUrl(app, '/call-chain/stats').searchParams.get('hasWarningOnly')).toBe('true')
    })

    fireEvent.click(screen.getByRole('button', { name: 'Anomaly categories' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Filter by category: Media' }))
    await waitFor(() => {
      expect(lastUrl(app, '/call-chain').searchParams.get('anomalyCategory')).toBe('MEDIA')
      expect(lastUrl(app, '/call-chain/stats').searchParams.get('anomalyCategory')).toBe('MEDIA')
    })

    fireEvent.click(screen.getByRole('button', { name: /^Calls / }))
    await waitFor(() => {
      const url = lastUrl(app, '/call-chain')
      expect(url.searchParams.get('hasError')).toBeNull()
      expect(url.searchParams.get('hasWarningOnly')).toBeNull()
      expect(url.searchParams.get('anomalyCategory')).toBeNull()
      expect(url.searchParams.get('verdict')).toBeNull()
    })
  })

  it('opens the detail page from anywhere on the row', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findAllByText('AI opening finished, user heard nothing')

    await app.user.click(screen.getByText('AI 00:30 · Human 00:00'))
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe(`/admin/call-chain/${callId}`),
    )
  })

  it('filters the list when a primary issue is clicked', async () => {
    const app = renderApp('/admin/call-chain', backend())
    await screen.findByText('Caller → callee')
    fireEvent.click(screen.getByRole('button', { name: 'Primary issues' }))
    const issue = await screen.findByRole('button', {
      name: 'Filter by AI opening finished, user heard nothing',
    })
    fireEvent.click(issue)
    await waitFor(() => {
      expect(app.backend.requests.some((request) => {
        const url = new URL(request.path, 'http://x')
        return url.pathname === '/call-chain'
          && url.searchParams.getAll('primaryIssueCodes').includes('MEDIA_NO_INBOUND_BEFORE_OPENING')
      })).toBe(true)
    })
    expect(screen.getByLabelText('Primary issue'))
      .toHaveTextContent('AI opening finished, user heard nothing')
  })
})

describe('call-chain detail', () => {
  it('shows the primary diagnosis, anomaly evidence, events and the CDR link', async () => {
    renderApp(`/admin/call-chain/${callId}`, backend())

    expect(await screen.findByText('First media 7.2 s')).toBeInTheDocument()
    expect(await screen.findByText('All link ports')).toBeInTheDocument()
    expect(screen.queryByText('SIP INVITE From: <sip:2123@192.0.2.1:5060>')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Show all link ports' }))
    expect(await screen.findByText('SIP INVITE From: <sip:2123@192.0.2.1:5060>')).toBeInTheDocument()
    expect(screen.getAllByText('Caller').length).toBeGreaterThan(0)
    expect(screen.getByText('AI bot')).toBeInTheDocument()
    expect(screen.getAllByText('RTP (PCMU/G.711U, 20ms)').length).toBeGreaterThan(0)
    expect(screen.getByText('The opening played before any inbound media.')).toBeInTheDocument()
    expect(screen.getByText('Inbound')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Open CDR, recording and transcript' }))
      .toHaveAttribute('href', `/admin/cdr/${callId}`)
    expect(screen.queryByText('NORMAL_TEMPORARY_FAILURE')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Show chain events (5)' }))
    expect(await screen.findByText('NORMAL_TEMPORARY_FAILURE')).toBeInTheDocument()
    expect(screen.getByText('Opening before media')).toBeInTheDocument()
    expect(screen.getAllByText('SIP 503').length).toBeGreaterThan(0)
  })

  it('loads link ports and events only after their sections are expanded', async () => {
    const app = renderApp(`/admin/call-chain/${callId}`, backend())
    expect(await screen.findByText('First media 7.2 s')).toBeInTheDocument()
    await waitFor(() => {
      const detailRequests = app.backend.requests
        .map((request) => new URL(request.path, 'http://x'))
        .filter((url) => url.pathname === `/call-chain/${callId}`)
      expect(detailRequests.length).toBeGreaterThan(0)
      expect(detailRequests.some((url) => url.searchParams.get('includePortFlow') === 'true')).toBe(false)
      expect(detailRequests.some((url) => url.searchParams.get('includeEvents') === 'true')).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Show all link ports' }))
    expect(await screen.findByText('SIP INVITE From: <sip:2123@192.0.2.1:5060>')).toBeInTheDocument()
    expect(app.backend.requests.some((request) => {
      const url = new URL(request.path, 'http://x')
      return url.pathname === `/call-chain/${callId}`
        && url.searchParams.get('includePortFlow') === 'true'
        && url.searchParams.get('includeEvents') === 'false'
    })).toBe(true)
    expect(screen.getByRole('button', { name: 'Hide all link ports' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Show chain events (5)' }))
    expect(await screen.findByText('NORMAL_TEMPORARY_FAILURE')).toBeInTheDocument()
    expect(app.backend.requests.some((request) => {
      const url = new URL(request.path, 'http://x')
      return url.pathname === `/call-chain/${callId}`
        && url.searchParams.get('includeEvents') === 'true'
    })).toBe(true)
  })
})
