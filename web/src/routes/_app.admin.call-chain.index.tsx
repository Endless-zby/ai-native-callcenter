import { Link, createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useMemo, useRef, useState } from 'react'
import { Download, RefreshCw } from 'lucide-react'

import {
  CallChainDiagnosis, DistributionCard, FilterMultiSelect, IssueMultiSelect,
} from '@/components/call-chain-parts'
import { KpiCard } from '@/components/kpi-card'
import { PageHeader } from '@/components/page-header'
import { Pager } from '@/components/pager'
import { Select } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  callChainWindowRange, distributionRows, formatDb, formatMs, formatPercent,
  callChainApi, useCallChainList, useCallChainStats,
  type CallChainFilter, type CallChainStatsFilter, type CallChainSummary, type CallChainWindow,
} from '@/lib/call-chain'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { formatDuration } from '@/lib/ledger'
import { cn } from '@/lib/utils'

/** One diagnosis per call, filterable, newest first. */
export const Route = createFileRoute('/_app/admin/call-chain/')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: CallChainList,
})

const PAGE_SIZE = 50
const MIN_REFRESH_MS = 500
const WINDOWS: CallChainWindow[] = ['today', '24h', '7d', '30d']
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function CallChainList() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [window, setWindow] = useState<CallChainWindow>('today')
  const [verdict, setVerdict] = useState('')
  const [issues, setIssues] = useState<string[]>([])
  const [anomalyCategory, setAnomalyCategory] = useState('')
  const [anomalyCode, setAnomalyCode] = useState('')
  const [hasError, setHasError] = useState(false)
  const [hasWarningOnly, setHasWarningOnly] = useState(false)
  const [callers, setCallers] = useState<string[]>([])
  const [callees, setCallees] = useState<string[]>([])
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(0)
  const [exporting, setExporting] = useState(false)
  const [exportError, setExportError] = useState<unknown>(null)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [rangeNow, setRangeNow] = useState(() => new Date())
  const listRef = useRef<HTMLDivElement>(null)
  const { from, to } = useMemo(() => callChainWindowRange(window, rangeNow), [window, rangeNow])
  const searchText = search.trim()

  const statsFilter = useMemo<CallChainStatsFilter>(() => {
    // A call ID identifies one call on its own; the window and every other
    // filter are ignored so a lookup works regardless of the current view.
    if (searchText && UUID.test(searchText)) return { callId: searchText }
    const next: CallChainStatsFilter = { from, to }
    if (verdict) next.verdict = verdict
    if (issues.length > 0) next.primaryIssueCodes = issues
    if (anomalyCategory) next.anomalyCategory = anomalyCategory
    if (anomalyCode) next.anomalyCode = anomalyCode
    if (hasError) next.hasError = true
    if (hasWarningOnly) next.hasWarningOnly = true
    if (callers.length > 0) next.callers = callers
    if (callees.length > 0) next.callees = callees
    if (searchText) next.number = searchText
    return next
  }, [
    from, to, verdict, issues, anomalyCategory, anomalyCode, hasError, hasWarningOnly,
    callers, callees, searchText,
  ])
  const filter = useMemo<CallChainFilter>(
    () => ({ ...statsFilter, limit: PAGE_SIZE, offset: page * PAGE_SIZE }),
    [statsFilter, page],
  )
  // Facet options stay on the time window alone so picking one value never
  // removes the other choices from its own dropdown.
  const facetFilter = useMemo<CallChainStatsFilter>(() => ({ from, to }), [from, to])

  const list = useCallChainList(filter)
  const stats = useCallChainStats(statsFilter)
  const facetStats = useCallChainStats(facetFilter)
  const rows = list.data?.items ?? []
  const total = list.data?.total ?? 0
  const statsData = stats.data
  const facetData = facetStats.data
  const verdicts = statsData?.verdicts ?? {}
  const postCallErrors = verdicts.BACKOFFICE_ONLY ?? 0
  const errorCalls = statsData?.errorCalls ?? 0
  const warnCalls = statsData?.warnCalls ?? 0
  const calls = statsData?.total ?? 0
  // The unfiltered window total is the denominator of every issue's share, so
  // selecting one issue still shows "9/500" against the current time range.
  const windowTotal = facetData?.total ?? calls
  const issueRows = useMemo(
    () => distributionRows(statsData?.primaryIssues),
    [statsData?.primaryIssues],
  )
  const categoryRows = useMemo(
    () => distributionRows(statsData?.anomalyCategories),
    [statsData?.anomalyCategories],
  )
  const codeRows = useMemo(
    () => distributionRows(statsData?.anomalyCodes),
    [statsData?.anomalyCodes],
  )
  const issueOptions = useMemo(() => {
    const codes = new Set(Object.keys(facetData?.primaryIssues ?? {}))
    for (const code of issues) codes.add(code)
    return [...codes].map((code) => ({
      value: code,
      label: t(`callChain.codes.${code}`, { defaultValue: code }),
    }))
  }, [facetData?.primaryIssues, issues, t])
  const callerOptions = useMemo(() => {
    const counts = new Map(Object.entries(facetData?.callers ?? {}))
    for (const number of callers) if (!counts.has(number)) counts.set(number, 0)
    return [...counts.entries()]
      .sort((left, right) => right[1] - left[1] || left[0].localeCompare(right[0]))
      .map(([value]) => ({ value, label: value }))
  }, [facetData?.callers, callers])
  const calleeOptions = useMemo(() => {
    const counts = new Map(Object.entries(facetData?.callees ?? {}))
    for (const number of callees) if (!counts.has(number)) counts.set(number, 0)
    return [...counts.entries()]
      .sort((left, right) => right[1] - left[1] || left[0].localeCompare(right[0]))
      .map(([value]) => ({ value, label: value }))
  }, [facetData?.callees, callees])
  const verdictOptions = [
    { value: '', label: t('callChain.allVerdicts') },
    ...['NORMAL', 'DEGRADED', 'NO_SERVICE', 'BACKOFFICE_ONLY', 'DATA_INCOMPLETE', 'IN_PROGRESS'].map(
      (value) => ({
        value,
        label: t(`callChain.verdicts.${value}`, { defaultValue: value }),
      }),
    ),
  ]
  const timeFormat = new Intl.DateTimeFormat(i18n.language, {
    month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit',
  })
  const updatedFormat = new Intl.DateTimeFormat(i18n.language, {
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  })
  const refreshing = isRefreshing || list.isFetching || stats.isFetching || facetStats.isFetching
  const updatedAt = list.dataUpdatedAt > 0 && stats.dataUpdatedAt > 0
    ? Math.min(list.dataUpdatedAt, stats.dataUpdatedAt)
    : 0
  const refresh = async () => {
    const nextNow = new Date()
    const nextRange = callChainWindowRange(window, nextNow)
    const rangeChanged = nextRange.from !== from || nextRange.to !== to
    setIsRefreshing(true)
    if (rangeChanged) setRangeNow(nextNow)
    try {
      await Promise.all([
        // A moved window fetches under its new keys on render; the live keys
        // otherwise need an explicit refetch. A fast answer would flash by
        // unseen, so the refreshing state lasts at least MIN_REFRESH_MS.
        ...(rangeChanged ? [] : [
          list.refetch({ cancelRefetch: false }),
          stats.refetch({ cancelRefetch: false }),
          facetStats.refetch({ cancelRefetch: false }),
        ]),
        new Promise((resolve) => setTimeout(resolve, MIN_REFRESH_MS)),
      ])
    } finally {
      setIsRefreshing(false)
    }
  }

  const exportCsv = async () => {
    setExporting(true)
    setExportError(null)
    try {
      const all: CallChainSummary[] = []
      let offset = 0
      while (true) {
        // The next offset depends on the page just returned, so this cursor is
        // intentionally sequential; running pages in parallel would skip or
        // duplicate rows when the result set changes underneath the export.
        // oxlint-disable-next-line no-await-in-loop
        const next = await callChainApi.list({ ...filter, limit: 200, offset })
        all.push(...next.items)
        offset += next.items.length
        if (next.items.length === 0 || all.length >= next.total) break
      }
      const headers = [
        'time', 'caller', 'callee', 'callId', 'sipCallId', 'verdict', 'primaryIssue',
        'primaryIssueCode', 'problemStage', 'hangupParty', 'hangupCause', 'transfer',
        'humanAnswered', 'aiSec', 'humanSec', 'queueWaitSec', 'firstMediaMs',
        'firstModelMs', 'anomalies', 'highestSeverity', 'dataQuality', 'anomalyCodes',
        'eventCount',
      ].map((key) => t(`callChain.csv.${key}`))
      const lines = all.map((row) => [
        row.startedAt ?? '',
        row.fromNumber ?? '',
        row.toNumber ?? '',
        row.callId,
        row.sipCallId ?? '',
        t(`callChain.verdicts.${row.verdict}`, { defaultValue: row.verdict }),
        row.primaryIssueCode
          ? t(`callChain.codes.${row.primaryIssueCode}`, { defaultValue: row.primaryIssueCode })
          : '',
        row.primaryIssueCode ?? '',
        row.primaryProblemStage
          ? t(`callChain.stages.${row.primaryProblemStage}`, { defaultValue: row.primaryProblemStage })
          : '',
        row.hangupParty
          ? t(`callChain.hangupParties.${row.hangupParty}`, { defaultValue: row.hangupParty })
          : '',
        row.hangupCause ?? '',
        row.transferAttempted
          ? `${t('callChain.flow.transfer')} / ${row.humanAnswered ? t('callChain.flow.answered') : t('callChain.flow.missed')}`
          : t('callChain.flow.none'),
        row.humanAnswered ? t('common.yes') : t('common.no'),
        String(row.botSec ?? 0),
        String(row.talkSec ?? 0),
        String(row.queueWaitSec ?? 0),
        row.firstMediaMs == null ? '' : String(row.firstMediaMs),
        row.firstModelReplyMs == null ? '' : String(row.firstModelReplyMs),
        String(row.abnormalCount ?? 0),
        row.highestSeverity
          ? t(`callChain.severity.${row.highestSeverity}`, { defaultValue: row.highestSeverity })
          : '',
        t(`callChain.dataQualities.${row.dataQuality}`, { defaultValue: row.dataQuality }),
        row.abnormalCodes?.join(';') ?? '',
        String(row.eventCount ?? 0),
      ])
      const csv = '\ufeff' + [headers, ...lines]
        .map((row) => row.map(csvCell).join(','))
        .join('\r\n')
      const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }))
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = `aicc-call-chain-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.csv`
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      URL.revokeObjectURL(url)
    } catch (error) {
      setExportError(error)
    } finally {
      setExporting(false)
    }
  }

  const changeVerdict = (next: string) => {
    setVerdict(next)
    setPage(0)
  }
  const changeIssues = (next: string[]) => {
    setIssues(next)
    setPage(0)
  }
  const changeCallers = (next: string[]) => {
    setCallers(next)
    setPage(0)
  }
  const changeCallees = (next: string[]) => {
    setCallees(next)
    setPage(0)
  }
  const toggleIssue = (code: string) => {
    setIssues((current) => (
      current.includes(code)
        ? current.filter((item) => item !== code)
        : [...current, code]
    ))
    setVerdict('')
    setAnomalyCategory('')
    setAnomalyCode('')
    setHasError(false)
    setHasWarningOnly(false)
    setSearch('')
    setPage(0)
    requestAnimationFrame(() => {
      const target = listRef.current
      if (target && typeof target.scrollIntoView === 'function') {
        target.scrollIntoView({ behavior: 'smooth', block: 'start' })
      }
    })
  }
  const toggleAnomalyCategory = (category: string) => {
    setAnomalyCategory((current) => (current === category ? '' : category))
    setPage(0)
  }
  const toggleAnomalyCode = (code: string) => {
    setAnomalyCode((current) => (current === code ? '' : code))
    setPage(0)
  }
  // The KPI cards are mutually exclusive presets: choosing one replaces the
  // others' conditions (and the verdict they own), choosing it again clears it.
  const toggleErrorCalls = () => {
    const next = !hasError
    setHasError(next)
    setHasWarningOnly(false)
    if (next) setVerdict('')
    setPage(0)
  }
  const togglePostCallErrors = () => {
    const next = verdict === 'BACKOFFICE_ONLY' ? '' : 'BACKOFFICE_ONLY'
    setVerdict(next)
    setHasError(false)
    setHasWarningOnly(false)
    setPage(0)
  }
  const toggleWarnCalls = () => {
    const next = !hasWarningOnly
    setHasWarningOnly(next)
    setHasError(false)
    if (next) setVerdict('')
    setPage(0)
  }
  const clearFilters = () => {
    setVerdict('')
    setIssues([])
    setAnomalyCategory('')
    setAnomalyCode('')
    setHasError(false)
    setHasWarningOnly(false)
    setCallers([])
    setCallees([])
    setSearch('')
    setPage(0)
  }
  const changeWindow = (next: string) => {
    setWindow(next as CallChainWindow)
    setPage(0)
  }
  const changeSearch = (next: string) => {
    setSearch(next)
    setPage(0)
  }

  const transferLabel = (row: (typeof rows)[number]) => {
    if (!row.transferAttempted) return t('callChain.flow.none')
    const state = row.humanAnswered ? t('callChain.flow.answered') : t('callChain.flow.missed')
    const base = `${t('callChain.flow.transfer')} · ${state}`
    if ((row.queueWaitSec ?? 0) > 0) {
      return `${base} · ${t('callChain.flow.queue', { wait: formatDuration(row.queueWaitSec ?? 0) })}`
    }
    return base
  }

  return (
    <>
      <PageHeader title={t('nav.callChain')} description={t('callChain.hint')} />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="w-40">
          <Select
            value={window}
            onChange={changeWindow}
            ariaLabel={t('callChain.window')}
            options={WINDOWS.map((value) => ({ value, label: t(`callChain.${value === 'today' ? 'today' : value === '24h' ? 'last24h' : value === '7d' ? 'last7d' : 'last30d'}`) }))}
          />
        </div>
        <div className="w-44">
          <Select
            value={verdict}
            onChange={changeVerdict}
            ariaLabel={t('callChain.verdictFilter')}
            options={verdictOptions}
          />
        </div>
        <div className="w-60">
          <IssueMultiSelect options={issueOptions} selected={issues} onChange={changeIssues} />
        </div>
        <div className="flex items-center gap-1">
          <div className="w-36">
            <FilterMultiSelect
              options={callerOptions}
              selected={callers}
              onChange={changeCallers}
              ariaLabel={t('callChain.callerFilter')}
              placeholder={t('callChain.allCallers')}
              clearLabel={t('callChain.allCallers')}
              selectedLabel={(count) => t('callChain.selectedCallers', { count })}
            />
          </div>
          <span aria-hidden="true" className="text-sm text-muted-foreground">→</span>
          <div className="w-36">
            <FilterMultiSelect
              options={calleeOptions}
              selected={callees}
              onChange={changeCallees}
              ariaLabel={t('callChain.calleeFilter')}
              placeholder={t('callChain.allCallees')}
              clearLabel={t('callChain.allCallees')}
              selectedLabel={(count) => t('callChain.selectedCallees', { count })}
            />
          </div>
        </div>
        <Input
          className="h-8 w-64"
          placeholder={t('callChain.searchPlaceholder')}
          value={search}
          onChange={(event) => changeSearch(event.target.value)}
          aria-label={t('callChain.searchPlaceholder')}
        />
        <Button
          size="sm"
          variant="ghost"
          disabled={refreshing}
          aria-busy={refreshing}
          onClick={() => void refresh()}
        >
          <RefreshCw className={cn('size-4', refreshing && 'animate-spin')} />
          {/* Both labels share one cell so the button keeps its width. */}
          <span className="grid justify-items-center">
            <span className="invisible col-start-1 row-start-1" aria-hidden="true">
              {t(refreshing ? 'common.refresh' : 'callChain.refreshing')}
            </span>
            <span className="col-start-1 row-start-1">
              {t(refreshing ? 'callChain.refreshing' : 'common.refresh')}
            </span>
          </span>
        </Button>
        {updatedAt > 0 && !list.isError && !stats.isError && (
          <span className="text-xs whitespace-nowrap tabular text-muted-foreground">
            {t('callChain.updatedAt', { time: updatedFormat.format(updatedAt) })}
          </span>
        )}
        <Button
          size="sm"
          variant="ghost"
          onClick={() => void exportCsv()}
          disabled={exporting || total === 0}
        >
          <Download className="size-4" />
          {exporting ? t('callChain.exporting') : t('callChain.exportCsv')}
        </Button>
      </div>

      {(stats.isError || facetStats.isError || list.isError || exportError != null) && (
        <p className="mb-4 text-xs text-muted-foreground">
          {describeError(stats.error ?? facetStats.error ?? list.error ?? exportError, t)}
        </p>
      )}

      <div className="mb-4 grid grid-cols-2 gap-4 lg:grid-cols-3 xl:grid-cols-6">
        <KpiCard
          label={t('callChain.totalCalls')}
          value={statsData ? calls : '—'}
          note={t('callChain.totalCallsWindowShare', {
            part: statsData ? calls : '—',
            total: windowTotal,
            percent: statsData ? formatPercent(calls, windowTotal) : '—',
          })}
          onClick={clearFilters}
        />
        <KpiCard
          label={t('callChain.errorCalls')}
          value={calls > 0 ? `${Math.round((errorCalls / calls) * 100)}%` : '—'}
          note={t('callChain.errorCallsNote', { count: errorCalls })}
          tone={errorCalls > 0 ? '--state-breach' : undefined}
          onClick={toggleErrorCalls}
          active={hasError}
        />
        <KpiCard
          label={t('callChain.postCallErrors')}
          value={calls > 0 ? `${Math.round((postCallErrors / calls) * 100)}%` : '—'}
          note={t('callChain.postCallErrorsNote', { count: postCallErrors })}
          onClick={togglePostCallErrors}
          active={verdict === 'BACKOFFICE_ONLY'}
        />
        <KpiCard
          label={t('callChain.warnCalls')}
          value={calls > 0 ? `${Math.round((warnCalls / calls) * 100)}%` : '—'}
          note={t('callChain.warnCallsNote', { count: warnCalls })}
          onClick={toggleWarnCalls}
          active={hasWarningOnly}
        />
        <KpiCard
          label={t('callChain.firstMediaP95')}
          value={formatMs(statsData?.p95FirstMediaMs)}
          note={
            statsData?.avgFirstMediaMs != null
              ? t('callChain.firstMediaNote', { value: formatMs(statsData.avgFirstMediaMs) })
              : undefined
          }
        />
        <KpiCard
          label={t('callChain.firstModelP95')}
          value={formatMs(statsData?.p95FirstModelMs)}
          note={
            statsData?.avgFirstModelMs != null
              ? t('callChain.firstModelNote', { value: formatMs(statsData.avgFirstModelMs) })
              : undefined
          }
        />
      </div>

      <div className="mb-4 grid grid-cols-2 items-start gap-4 xl:grid-cols-3">
        <DistributionCard
          title={t('callChain.primaryIssues')}
          rows={issueRows}
          labelFor={(code) => t(`callChain.codes.${code}`, { defaultValue: code })}
          unitKey="calls"
          onSelect={toggleIssue}
          selectedKeys={issues}
          denominator={windowTotal}
          collapsible
          defaultOpen={false}
        />
        <DistributionCard
          title={t('callChain.anomalyCategories')}
          rows={categoryRows}
          labelFor={(category) =>
            t(`callChain.categories.${category}`, { defaultValue: category })
          }
          unitKey="anomalies"
          onSelect={toggleAnomalyCategory}
          selectedKeys={anomalyCategory ? [anomalyCategory] : []}
          filterLabelFor={(label) => t('callChain.filterByCategory', { category: label })}
          collapsible
          defaultOpen={false}
        />
        <DistributionCard
          title={t('callChain.anomalyCodes')}
          rows={codeRows}
          labelFor={(code) => t(`callChain.codes.${code}`, { defaultValue: code })}
          unitKey="anomalies"
          onSelect={toggleAnomalyCode}
          selectedKeys={anomalyCode ? [anomalyCode] : []}
          filterLabelFor={(label) => t('callChain.filterByIssue', { issue: label })}
          collapsible
          defaultOpen={false}
        />
      </div>

      {/* Six cells: the table is allowed to scroll horizontally inside its own
          card at 1024px; the page itself never scrolls sideways. */}
      <div ref={listRef} className="scroll-mt-4">
        <DataTable>
        <THead>
          <Th>{t('callChain.table.timeCallId')}</Th>
          <Th>{t('callChain.table.parties')}</Th>
          <Th>{t('callChain.table.diagnosis')}</Th>
          <Th>{t('callChain.table.flow')}</Th>
          <Th>{t('callChain.table.metrics')}</Th>
          <Th>{t('callChain.table.hangup')}</Th>
        </THead>
        <TBody>
          {list.isPending && <TableMessage colSpan={6}>{t('common.loading')}</TableMessage>}
          {list.isError && <TableMessage colSpan={6}>{describeError(list.error, t)}</TableMessage>}
          {!list.isPending && !list.isError && rows.length === 0 && (
            <TableMessage colSpan={6}>{t('callChain.noCalls')}</TableMessage>
          )}
          {rows.map((row) => {
            const started = row.startedAt ? new Date(row.startedAt) : null
            return (
              <Tr
                key={row.callId}
                className="cursor-pointer"
                onClick={() => void navigate({
                  to: '/admin/call-chain/$callId',
                  params: { callId: row.callId },
                })}
              >
                <Td className="tabular">
                  <Link
                    to="/admin/call-chain/$callId"
                    params={{ callId: row.callId }}
                    className="text-foreground hover:text-primary"
                    title={row.callId}
                    onClick={(event) => event.stopPropagation()}
                  >
                    {started ? timeFormat.format(started) : '—'}
                  </Link>
                  <CellText
                    maxWidth="max-w-40"
                    wrap
                    className="mt-0.5 text-xs text-muted-foreground"
                  >
                    {row.callId}
                  </CellText>
                </Td>
                <Td>
                  <div className="flex min-w-0 items-center gap-1.5">
                    <CellText maxWidth="max-w-40" minWidth="min-w-upto-24">
                      {row.fromNumber || '—'}
                    </CellText>
                    <span className="text-muted-foreground/50">→</span>
                    <CellText maxWidth="max-w-40" minWidth="min-w-upto-24">
                      {row.toNumber || '—'}
                    </CellText>
                  </div>
                </Td>
                <Td>
                  <div className="min-w-0 max-w-72">
                    <CallChainDiagnosis summary={row} />
                  </div>
                </Td>
                <Td>
                  <div className="space-y-0.5 text-xs">
                    <div className="tabular">
                      {t('callChain.flow.durations', {
                        ai: formatDuration(row.botSec ?? 0),
                        human: formatDuration(row.talkSec ?? 0),
                      })}
                    </div>
                    <div className="text-muted-foreground">{transferLabel(row)}</div>
                  </div>
                </Td>
                <Td>
                  <div className="space-y-0.5 tabular text-xs">
                    <div>
                      {t('callChain.metrics.firstMedia', {
                        value: formatMs(row.firstMediaMs),
                      })}
                    </div>
                    <div>
                      {t('callChain.metrics.firstModel', {
                        value: formatMs(row.firstModelReplyMs),
                      })}
                    </div>
                    {row.callerSpeechLevelDb != null && (
                      <div>
                        {t('callChain.metrics.callerSpeech', {
                          value: formatDb(row.callerSpeechLevelDb),
                        })}
                      </div>
                    )}
                    {row.callerNoiseFloorDb != null && (
                      <div>
                        {t('callChain.metrics.callerNoise', {
                          value: formatDb(row.callerNoiseFloorDb),
                        })}
                      </div>
                    )}
                  </div>
                </Td>
                <Td>
                  <div className="space-y-0.5 text-xs">
                    <div>
                      {row.hangupParty
                        ? t(`callChain.hangupParties.${row.hangupParty}`, {
                            defaultValue: row.hangupParty,
                          })
                        : '—'}
                    </div>
                    {row.hangupCause && (
                      <CellText maxWidth="max-w-40" minWidth="min-w-upto-16">
                        {row.hangupCause}
                      </CellText>
                    )}
                    {row.hangupSipStatus != null && row.hangupSipStatus > 0 && (
                      <div className="text-muted-foreground tabular">
                        {t('callChain.sipStatus', { status: row.hangupSipStatus })}
                      </div>
                    )}
                  </div>
                </Td>
              </Tr>
            )
          })}
        </TBody>
        </DataTable>
        <Pager page={page} pageSize={PAGE_SIZE} total={total} onPage={setPage} />
      </div>
    </>
  )
}

function csvCell(value: string): string {
  return /[",\r\n]/.test(value) ? `"${value.replace(/"/g, '""')}"` : value
}
