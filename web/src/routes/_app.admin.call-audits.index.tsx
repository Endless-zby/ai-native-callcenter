import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useId, useMemo, useState } from 'react'

import { CallAuditSettingsDialog } from '@/components/call-audit-settings-dialog'
import { KpiCard } from '@/components/kpi-card'
import { PageHeader } from '@/components/page-header'
import { Pager } from '@/components/pager'
import { Select } from '@/components/record-dialog'
import { SearchSelect } from '@/components/search-select'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  useCallAuditStats, useCallAudits,
  type CallAuditNextAction, type CallAuditStatsFilter, type CallAuditStatus,
} from '@/lib/call-audits'
import { distributionRows, formatMs, type CallChainWindow } from '@/lib/call-chain'
import { describeError } from '@/lib/errors'
import { useFlows } from '@/lib/flows'
import { requireRole } from '@/lib/guards'

export const Route = createFileRoute('/_app/admin/call-audits/')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: CallAuditListPage,
})

const PAGE_SIZE = 50
const MIN_REFRESH_MS = 500
const WINDOWS: Array<[CallChainWindow, string]> = [
  ['today', 'today'], ['24h', 'last24h'], ['7d', 'last7d'], ['30d', 'last30d'],
]
const STATUSES: Array<CallAuditStatus | ''> = ['', 'PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED', 'SKIPPED']
// A filter-only choice: every next action other than NO_ACTION.
const ACTION_REQUIRED = 'ACTION_REQUIRED'
type ActionFilter = CallAuditNextAction | typeof ACTION_REQUIRED | ''
const ACTIONS: ActionFilter[] = [
  '', ACTION_REQUIRED, 'NO_ACTION', 'SILENT_ORDER_FIX', 'HUMAN_CALLBACK_REMEDY', 'COMPLAINT_CARE_ALERT', 'QA_LOG_ONLY', 'MANUAL_VERIFY',
]
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function CallAuditListPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [timeWindow, setTimeWindow] = useState<CallChainWindow>('today')
  const [status, setStatus] = useState<CallAuditStatus | ''>('')
  const [nextAction, setNextAction] = useState<ActionFilter>('')
  const [flowId, setFlowId] = useState('')
  const flowFilterId = useId()
  const flows = useFlows()
  const hotels = useMemo(() => (flows.data?.items ?? []).map((flow) => ({ value: flow.flowId, label: flow.name })), [flows.data])
  const [callId, setCallId] = useState('')
  const [page, setPage] = useState(0)
  const [isConfiguring, setIsConfiguring] = useState(false)
  const trimmed = callId.trim()
  const validCallId = trimmed === '' || UUID.test(trimmed)
  const statsFilter = useMemo<CallAuditStatsFilter>(() => {
    const next: CallAuditStatsFilter = {}
    if (status) next.status = status
    if (nextAction === ACTION_REQUIRED) next.isActionRequired = true
    else if (nextAction) next.nextAction = nextAction
    if (flowId) next.flowId = flowId
    if (validCallId && trimmed) next.callId = trimmed
    return next
  }, [status, nextAction, flowId, trimmed, validCallId])
  // A lookup by call ID finds the call whatever window is selected.
  const windowFilter = statsFilter.callId ? undefined : timeWindow
  const list = useCallAudits({ ...statsFilter, limit: PAGE_SIZE, offset: page * PAGE_SIZE }, validCallId, windowFilter)
  const stats = useCallAuditStats(statsFilter, validCallId, windowFilter)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const refresh = async () => {
    setIsRefreshing(true)
    try {
      await Promise.all([
        list.refetch({ cancelRefetch: false }),
        stats.refetch({ cancelRefetch: false }),
        // A fast answer would otherwise flash by unseen.
        new Promise((resolve) => setTimeout(resolve, MIN_REFRESH_MS)),
      ])
    } finally {
      setIsRefreshing(false)
    }
  }
  const hasRefreshFailed = list.isError || stats.isError
  const updatedAt = Math.min(list.dataUpdatedAt, stats.dataUpdatedAt)
  const rows = list.data?.items ?? []
  const total = list.data?.total ?? 0
  const timeFormat = new Intl.DateTimeFormat(i18n.language, {
    month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
  })
  const updatedFormat = new Intl.DateTimeFormat(i18n.language, {
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  })
  const actionRows = distributionRows(stats.data?.actions)
  const issueRows = distributionRows(stats.data?.issues)
  const summary = stats.data

  return (
    <div>
      <PageHeader
        title={t('callAudits.title')}
        description={t('callAudits.description')}
        actions={
          <Button variant="outline" size="sm" onClick={() => setIsConfiguring(true)}>
            {t('callAuditSettings.open')}
          </Button>
        }
      />
      {isConfiguring && <CallAuditSettingsDialog onClose={() => setIsConfiguring(false)} />}
      <div className="mb-4 w-40">
        <Select
          value={timeWindow}
          ariaLabel={t('callChain.window')}
          onChange={(value) => { setTimeWindow(value as CallChainWindow); setPage(0) }}
          options={WINDOWS.map(([value, key]) => ({ value, label: t(`callChain.${key}`) }))}
        />
      </div>
      <div className="mb-4 grid grid-cols-2 gap-4 lg:grid-cols-4">
        <KpiCard
          label={t('callAudits.kpi.total')}
          value={summary?.completed ?? '—'}
          note={summary ? t('callAudits.kpi.totalNote', { total: summary.total }) : undefined}
        />
        <KpiCard
          label={t('callAudits.kpi.failed')}
          value={percent(summary?.failedQuality ?? 0, summary?.completed ?? 0)}
          note={summary ? t('callAudits.kpi.failedNote', { count: summary.failedQuality }) : undefined}
        />
        <KpiCard
          label={t('callAudits.kpi.notified')}
          value={percent(summary?.notifySucceeded ?? 0, summary?.notifyAttempted ?? 0)}
          note={summary ? t('callAudits.kpi.notifiedNote', { sent: summary.notifySucceeded, attempted: summary.notifyAttempted }) : undefined}
        />
        <KpiCard label={t('callAudits.kpi.duration')} value={formatMs(summary?.avgDurationMs)} />
      </div>
      <div className="mb-4 grid gap-4 lg:grid-cols-2">
        <Distribution title={t('callAudits.actions')} rows={actionRows} empty={t('callAudits.noStats')} label={(code) => t(`callAudits.action.${code}`, { defaultValue: code })} />
        <Distribution title={t('callAudits.issues')} rows={issueRows} empty={t('callAudits.noStats')} label={(code) => t(`callAudits.issueNames.${code}`, { defaultValue: code })} />
      </div>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <label className="w-40 text-xs text-muted-foreground">
          {t('callAudits.status')}
          <Select
            value={status}
            ariaLabel={t('callAudits.status')}
            onChange={(value) => { setStatus(value as CallAuditStatus | ''); setPage(0) }}
            options={STATUSES.map((value) => ({
              value, label: value ? t(`callAudits.statuses.${value}`) : t('callAudits.all'),
            }))}
          />
        </label>
        <label className="w-52 text-xs text-muted-foreground">
          {t('callAudits.nextAction')}
          <Select
            value={nextAction}
            ariaLabel={t('callAudits.nextAction')}
            onChange={(value) => { setNextAction(value as ActionFilter); setPage(0) }}
            options={ACTIONS.map((value) => ({
              value,
              label: value === ACTION_REQUIRED
                ? t('callAudits.actionRequired')
                : value ? t(`callAudits.action.${value}`) : t('callAudits.all'),
            }))}
          />
        </label>
        <div className="w-52 text-xs text-muted-foreground">
          <label htmlFor={flowFilterId}>{t('callAudits.hotel')}</label>
          <SearchSelect
            id={flowFilterId}
            value={flowId}
            onChange={(value) => { setFlowId(value); setPage(0) }}
            options={hotels}
            allLabel={t('callAudits.all')}
            emptyLabel={t('callAudits.noHotelMatch')}
            searchLabel={t('callAudits.searchHotel')}
          />
        </div>
        <label className="w-72 text-xs text-muted-foreground">
          {t('callAudits.callId')}
          <Input value={callId} onChange={(event) => { setCallId(event.target.value); setPage(0) }} />
        </label>
        <div className="flex h-8 items-center gap-2">
          <Button
            variant="outline"
            className="cursor-pointer bg-card aria-busy:opacity-100"
            disabled={!validCallId || isRefreshing}
            aria-busy={isRefreshing}
            onClick={() => void refresh()}
          >
            <RefreshCw className={isRefreshing ? 'animate-spin' : undefined} />
            {/* Both labels share one cell so the button keeps its width. */}
            <span className="grid justify-items-center">
              <span className="invisible col-start-1 row-start-1" aria-hidden="true">{t(isRefreshing ? 'common.refresh' : 'callAudits.refreshing')}</span>
              <span className="col-start-1 row-start-1">{t(isRefreshing ? 'callAudits.refreshing' : 'common.refresh')}</span>
            </span>
          </Button>
          {validCallId && hasRefreshFailed && (
            <span role="alert" className="text-xs whitespace-nowrap" style={{ color: 'var(--state-breach)' }} title={describeError(list.error ?? stats.error, t)}>
              {t('callAudits.refreshFailed')}
            </span>
          )}
          {validCallId && !hasRefreshFailed && updatedAt > 0 && (
            <span className="text-xs whitespace-nowrap tabular text-muted-foreground">
              {t('callAudits.updatedAt', { time: updatedFormat.format(updatedAt) })}
            </span>
          )}
        </div>
      </div>
      {!validCallId && (
        <p className="mb-2 text-xs" role="alert" style={{ color: 'var(--state-breach)' }}>
          {t('callAudits.invalidCallId')}
        </p>
      )}
      <DataTable>
        <THead>
          <Th>{t('callAudits.callTime')}</Th>
          <Th>{t('callAudits.callId')}</Th>
          <Th>{t('callAudits.hotel')}</Th>
          <Th>{t('callAudits.caller')}</Th>
          <Th>{t('callAudits.status')}</Th>
          <Th>{t('callAudits.nextAction')}</Th>
          <Th>{t('callAudits.notify')}</Th>
        </THead>
        <TBody>
          {validCallId && list.isPending && <TableMessage colSpan={7}>{t('common.loading')}</TableMessage>}
          {list.isError && !list.data && <TableMessage colSpan={7}>{describeError(list.error, t)}</TableMessage>}
          {validCallId && !list.isPending && (!list.isError || list.data) && rows.length === 0 && (
            <TableMessage colSpan={7}>{t('callAudits.empty')}</TableMessage>
          )}
          {rows.map((row) => (
            <Tr
              key={row.callId}
              className="cursor-pointer"
              onClick={() => void navigate({ to: '/admin/call-audits/$callId', params: { callId: row.callId } })}
            >
              <Td className="whitespace-nowrap tabular text-muted-foreground">{timeFormat.format(new Date(row.startedAtCall ?? row.createdAt))}</Td>
              <Td><CellText maxWidth="max-w-48">{row.callId}</CellText></Td>
              <Td><CellText maxWidth="max-w-40" minWidth="min-w-upto-24">{row.flowName || '—'}</CellText></Td>
              <Td><CellText maxWidth="max-w-32" minWidth="min-w-upto-16">{row.fromNumber || '—'}</CellText></Td>
              <Td>{t(`callAudits.statuses.${row.status}`, { defaultValue: row.status })}</Td>
              <Td><CellText maxWidth="max-w-48">{row.nextActionLabel || (row.skipReason ? t(`callAudits.skipReasons.${row.skipReason}`, { defaultValue: row.skipReason }) : row.lastError || '—')}</CellText></Td>
              <Td>{row.notifyStatus ? t(`callAudits.notifyStatus.${row.notifyStatus}`, { defaultValue: row.notifyStatus }) : '—'}</Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
      <Pager page={page} pageSize={PAGE_SIZE} total={total} onPage={setPage} />
    </div>
  )
}

function percent(part: number, whole: number): string {
  return whole > 0 ? `${Math.round((part / whole) * 100)}%` : '—'
}

function Distribution({ title, rows, empty, label }: {
  title: string
  rows: Array<[string, number]>
  empty: string
  label: (code: string) => string
}) {
  const whole = rows.reduce((sum, [, count]) => sum + count, 0)
  return (
    <section className="rounded-md border bg-card p-4">
      <h2 className="text-xs font-medium uppercase tracking-wide text-muted-foreground">{title}</h2>
      {rows.length === 0 ? <p className="mt-2 text-xs text-muted-foreground">{empty}</p> : (
        <ul className="mt-2 space-y-1">
          {rows.map(([code, count]) => (
            <li key={code} className="flex justify-between gap-3 text-sm">
              <span className="min-w-0 truncate" title={label(code)}>{label(code)}</span>
              <span className="shrink-0 whitespace-nowrap tabular">
                {count} <span className="text-muted-foreground">({percent(count, whole)})</span>
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
