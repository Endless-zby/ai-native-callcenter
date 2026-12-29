import { Link, createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useState } from 'react'

import { CallChainDiagnosis, CallChainSeverity } from '@/components/call-chain-parts'
import { PageHeader } from '@/components/page-header'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useNameThisPage } from '@/lib/breadcrumb'
import { ApiError } from '@/lib/api'
import {
  formatDb, formatMs, useCallChain, useCallChainEvents, useCallChainPortFlow,
} from '@/lib/call-chain'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { formatDuration } from '@/lib/ledger'

const EVENT_RENDER_STEP = 200

/** One call chain: diagnosis first, then the evidence and the ordered events. */
export const Route = createFileRoute('/_app/admin/call-chain/$callId')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: CallChainDetail,
})

function CallChainDetail() {
  const { callId } = Route.useParams()
  const { t, i18n } = useTranslation()
  const { data, isPending, isError, error } = useCallChain(callId)
  const [eventsOpen, setEventsOpen] = useState(false)
  const [visibleEvents, setVisibleEvents] = useState(EVENT_RENDER_STEP)
  const [portFlowOpen, setPortFlowOpen] = useState(false)
  const portFlowQuery = useCallChainPortFlow(callId, portFlowOpen)
  const eventsQuery = useCallChainEvents(callId, eventsOpen)
  useNameThisPage(callId)

  if (isPending) {
    return <p className="text-xs text-muted-foreground">{t('common.loading')}</p>
  }
  if (error instanceof ApiError && error.status === 404) {
    return (
      <div role="status" className="max-w-md rounded-md border bg-card p-4 text-sm">
        <div className="font-medium">{t('callChain.detail.notFound')}</div>
        <p className="mt-1 text-xs text-muted-foreground">{t('callChain.detail.notFoundHint')}</p>
      </div>
    )
  }
  if (isError || !data) {
    return <p className="text-xs text-muted-foreground">{describeError(error, t)}</p>
  }

  const { summary, anomalies } = data
  const portFlow = portFlowQuery.data?.portFlow
  const portRows = portFlow?.rows ?? []
  const portWarnings = portFlow?.warnings ?? []
  const events = eventsQuery.data?.events ?? []
  const shownEvents = events.slice(0, visibleEvents)
  const timeFormat = new Intl.DateTimeFormat(i18n.language, {
    dateStyle: 'medium', timeStyle: 'medium',
  })
  const clockFormat = new Intl.DateTimeFormat(i18n.language, {
    hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3,
  })
  const stageLabel = (stage?: string) =>
    stage ? t(`callChain.stages.${stage}`, { defaultValue: stage }) : '—'
  const roleLabel = (role?: string) =>
    role ? t(`callChain.roles.${role}`, { defaultValue: role }) : '—'
  const eventLabel = (code: string) =>
    t(`callChain.events.${code}`, { defaultValue: code })
  const domainLabel = (domain?: string) =>
    domain ? t(`callChain.domains.${domain}`, { defaultValue: domain }) : '—'
  const portLegLabel = (leg: string) =>
    t(`callChain.detail.portFlowLegs.${leg}`, { defaultValue: leg })
  const endpoint = (address: string, port: number) =>
    `${address.includes(':') && !address.startsWith('[') ? `[${address}]` : address}:${port}`

  return (
    <>
      <PageHeader
        title={`${summary.fromNumber || t('cdr.unknownNumber')} → ${summary.toNumber || '—'}`}
        description={`${summary.startedAt ? timeFormat.format(new Date(summary.startedAt)) : '—'} · ${callId}`}
      />

      <div className="mb-4 rounded-md border bg-card p-4">
        <div className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">
              {t('callChain.detail.verdict')}
            </div>
            <CallChainDiagnosis summary={summary} size="lg" />
            <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
              <Badge>
                {t('callChain.detail.dataQuality')}:{' '}
                {t(`callChain.dataQualities.${summary.dataQuality}`, {
                  defaultValue: summary.dataQuality,
                })}
              </Badge>
              {summary.primaryProblemStage && (
                <Badge>
                  {t('callChain.detail.stage')}: {stageLabel(summary.primaryProblemStage)}
                </Badge>
              )}
              {summary.primaryProblemDomain && (
                <Badge>{domainLabel(summary.primaryProblemDomain)}</Badge>
              )}
            </div>
          </div>
          {summary.hasCdr ? (
            <Link
              to="/admin/cdr/$callId"
              params={{ callId }}
              className="shrink-0 text-xs text-primary hover:underline"
            >
              {t('callChain.detail.openCdr')}
            </Link>
          ) : (
            <span className="shrink-0 text-xs text-muted-foreground">
              {t('callChain.detail.noCdr')}
            </span>
          )}
        </div>
      </div>

      <div className="mb-4 rounded-md border bg-card p-4">
        <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          {t('callChain.detail.factsTitle')}
        </h2>
        <dl className="grid grid-cols-2 gap-x-4 gap-y-3 xl:grid-cols-3">
          <Fact label={t('callChain.detail.facts.callId')}>
            <span className="tabular wrap-anywhere">{summary.callId}</span>
          </Fact>
          {summary.sipCallId && (
            <Fact label={t('callChain.detail.facts.sipCallId')}>
              <span className="tabular wrap-anywhere">{summary.sipCallId}</span>
            </Fact>
          )}
          <Fact label={t('callChain.detail.facts.started')}>
            {summary.startedAt ? timeFormat.format(new Date(summary.startedAt)) : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.callType')}>
            {summary.callType
              ? t(`callTypes.${summary.callType}`, { defaultValue: summary.callType })
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.answered')}>
            {summary.answeredAt ? timeFormat.format(new Date(summary.answeredAt)) : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.ended')}>
            {summary.endedAt ? timeFormat.format(new Date(summary.endedAt)) : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.did')}>
            <span className="tabular">{summary.did || '—'}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.queue')}>
            <span className="tabular">{formatDuration(summary.queueWaitSec ?? 0)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.ai')}>
            <span className="tabular">{formatDuration(summary.botSec ?? 0)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.human')}>
            <span className="tabular">{formatDuration(summary.talkSec ?? 0)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.total')}>
            <span className="tabular">{formatDuration(summary.totalSec ?? 0)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.hangupParty')}>
            {summary.hangupParty
              ? t(`callChain.hangupParties.${summary.hangupParty}`, {
                  defaultValue: summary.hangupParty,
                })
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.hangupCause')}>
            <span className="wrap-anywhere">{summary.hangupCause || '—'}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.sipStatus')}>
            {summary.hangupSipStatus
              ? t('callChain.sipStatus', { status: summary.hangupSipStatus })
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.transfer')}>
            {summary.transferAttempted ? t('common.yes') : t('common.no')}
          </Fact>
          <Fact label={t('callChain.detail.facts.humanAnswered')}>
            {summary.humanAnswered ? t('common.yes') : t('common.no')}
          </Fact>
          <Fact label={t('callChain.detail.facts.firstMedia')}>
            {summary.firstMediaAt
              ? `${timeFormat.format(new Date(summary.firstMediaAt))} · ${formatMs(summary.firstMediaMs)}`
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.firstCallerSpeech')}>
            {summary.firstCallerSpeechAt
              ? timeFormat.format(new Date(summary.firstCallerSpeechAt))
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.callerSpeechLevel')}>
            <span className="tabular">{formatDb(summary.callerSpeechLevelDb)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.callerNoiseFloor')}>
            <span className="tabular">{formatDb(summary.callerNoiseFloorDb)}</span>
          </Fact>
          <Fact label={t('callChain.detail.facts.openingAudio')}>
            {summary.openingAudioAt
              ? `${timeFormat.format(new Date(summary.openingAudioAt))} · ${formatMs(summary.openingAudioMs)}`
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.firstModelResponse')}>
            {summary.firstModelResponseAt
              ? timeFormat.format(new Date(summary.firstModelResponseAt))
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.firstModelReply')}>
            {summary.firstModelReplyAt
              ? `${timeFormat.format(new Date(summary.firstModelReplyAt))} · ${formatMs(summary.firstModelReplyMs)}`
              : '—'}
          </Fact>
          <Fact label={t('callChain.detail.facts.dataQuality')}>
            {t(`callChain.dataQualities.${summary.dataQuality}`, {
              defaultValue: summary.dataQuality,
            })}
          </Fact>
          <Fact label={t('callChain.detail.facts.eventCount')}>
            <span className="tabular">{summary.eventCount}</span>
          </Fact>
        </dl>
      </div>

      <div className="mb-4 rounded-md border bg-card p-4">
        <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          {t('callChain.detail.anomalies')}
        </h2>
        {anomalies.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('callChain.detail.noAnomalies')}</p>
        ) : (
          <div className="space-y-3">
            {anomalies.map((anomaly) => (
              <div key={`${anomaly.code}-${anomaly.occurredAt}`} className="rounded-md border p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <CallChainSeverity severity={anomaly.severity} />
                  <span className="text-sm font-medium wrap-anywhere">
                    {t(`callChain.codes.${anomaly.code}`, { defaultValue: anomaly.code })}
                  </span>
                  <span className="text-xs text-muted-foreground">
                    {t(`callChain.categories.${anomaly.category}`, {
                      defaultValue: anomaly.category,
                    })}
                  </span>
                  <span className="ml-auto tabular text-xs text-muted-foreground">
                    {timeFormat.format(new Date(anomaly.occurredAt))}
                  </span>
                </div>
                {anomaly.summary && (
                  <p className="mt-1 text-sm wrap-anywhere">{anomaly.summary}</p>
                )}
                <details className="mt-2 text-xs text-muted-foreground">
                  <summary className="cursor-pointer">{t('callChain.detail.evidence')}</summary>
                  <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
                    <span>
                      {t('callChain.detail.source')}: {anomaly.source}
                    </span>
                    <span>
                      {t('callChain.detail.stage')}: {stageLabel(anomaly.stage)}
                    </span>
                    {anomaly.ruleVersion && (
                      <span>
                        {t('callChain.detail.ruleVersion')}: {anomaly.ruleVersion}
                      </span>
                    )}
                  </div>
                  <pre className="mt-2 overflow-auto whitespace-pre-wrap wrap-anywhere rounded bg-muted p-2">
                    {JSON.stringify(anomaly.evidence ?? {}, null, 2)}
                  </pre>
                </details>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="mb-4 rounded-md border bg-card p-4">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
            {t('callChain.detail.portFlow')}
          </h2>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => setPortFlowOpen((open) => !open)}
          >
            {portFlowOpen
              ? t('callChain.detail.hidePortFlow')
              : t('callChain.detail.showPortFlow')}
          </Button>
        </div>
        <p className="mb-3 mt-1 text-xs text-muted-foreground">
          {t('callChain.detail.portFlowHint')}
        </p>
        {portFlowOpen && (
          <>
            <DataTable>
              <THead>
                <Th>{t('callChain.detail.portFlowColumns.time')}</Th>
                <Th>{t('callChain.detail.portFlowColumns.leg')}</Th>
                <Th>{t('callChain.detail.portFlowColumns.protocol')}</Th>
                <Th>{t('callChain.detail.portFlowColumns.endpoints')}</Th>
                <Th>{t('callChain.detail.portFlowColumns.content')}</Th>
                <Th>{t('callChain.detail.portFlowColumns.note')}</Th>
              </THead>
              <TBody>
                {portFlowQuery.isPending && (
                  <TableMessage colSpan={6}>{t('callChain.detail.portFlowLoading')}</TableMessage>
                )}
                {portFlowQuery.isError && (
                  <TableMessage colSpan={6}>
                    {describeError(portFlowQuery.error, t)}
                  </TableMessage>
                )}
                {!portFlowQuery.isPending && !portFlowQuery.isError && portRows.length === 0 && (
                  <TableMessage colSpan={6}>{t('callChain.detail.portFlowEmpty')}</TableMessage>
                )}
                {portRows.map((row, index) => (
                  <Tr key={`${row.occurredAt}-${row.leg}-${row.sourcePort}-${row.direction}-${row.destinationPort}-${index}`}>
                    <Td className="tabular whitespace-nowrap">
                      {clockFormat.format(new Date(row.occurredAt))}
                    </Td>
                    <Td className="whitespace-nowrap">
                      <Badge>{portLegLabel(row.leg)}</Badge>
                    </Td>
                    <Td className="tabular whitespace-nowrap">{row.protocol}</Td>
                    <Td>
                      <CellText wrap maxWidth="max-w-72">
                        {endpoint(row.sourceAddress, row.sourcePort)} →{' '}
                        {endpoint(row.destinationAddress, row.destinationPort)}
                      </CellText>
                    </Td>
                    <Td>
                      <CellText wrap maxWidth="max-w-56">{row.content}</CellText>
                    </Td>
                    <Td>
                      <CellText wrap maxWidth="max-w-80">{row.note}</CellText>
                    </Td>
                  </Tr>
                ))}
              </TBody>
            </DataTable>
            {portWarnings.length > 0 && (
              <ul className="mt-2 space-y-1 text-xs text-muted-foreground">
                {portWarnings.map((warning, index) => (
                  <li key={`${index}-${warning}`}>{warning}</li>
                ))}
              </ul>
            )}
          </>
        )}
      </div>

      <div className="mb-4">
        <div className="mb-3 flex flex-wrap items-center gap-3">
          <h2 className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
            {t('callChain.detail.events')}
          </h2>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              setEventsOpen((open) => !open)
              setVisibleEvents(EVENT_RENDER_STEP)
            }}
          >
            {eventsOpen
              ? t('callChain.detail.hideEvents')
              : t('callChain.detail.showEvents', { count: summary.eventCount })}
          </Button>
        </div>
        {eventsOpen && (
          <>
            <DataTable>
              <THead>
                <Th>{t('callChain.table.time')}</Th>
                <Th>{t('callChain.detail.stage')}</Th>
                <Th>{t('callChain.detail.direction')}</Th>
                <Th>{t('callChain.detail.event')}</Th>
                <Th>{t('callChain.detail.status')}</Th>
              </THead>
              <TBody>
                {eventsQuery.isPending && (
                  <TableMessage colSpan={5}>{t('callChain.detail.eventsLoading')}</TableMessage>
                )}
                {eventsQuery.isError && (
                  <TableMessage colSpan={5}>{describeError(eventsQuery.error, t)}</TableMessage>
                )}
                {!eventsQuery.isPending && !eventsQuery.isError && events.length === 0 && (
                  <TableMessage colSpan={5}>{t('callChain.detail.noEvents')}</TableMessage>
                )}
                {shownEvents.map((event, index) => {
                  const attributes = event.attributes ?? {}
                  const cause = typeof attributes.cause === 'string' ? attributes.cause : ''
                  const sipStatus = typeof attributes.sipStatus === 'number' ? attributes.sipStatus : 0
                  return (
                    <Tr key={`${event.eventCode}-${event.occurredAt}-${index}`}>
                      <Td className="tabular whitespace-nowrap">
                        {clockFormat.format(new Date(event.occurredAt))}
                      </Td>
                      <Td>{stageLabel(event.stage)}</Td>
                      <Td>
                        <div className="wrap-anywhere">
                          {roleLabel(event.sourceRole)} → {roleLabel(event.targetRole)}
                        </div>
                        {(event.transport || event.protocol) && (
                          <div className="text-xs text-muted-foreground wrap-anywhere">
                            {[event.transport, event.protocol].filter(Boolean).join(' · ')}
                          </div>
                        )}
                      </Td>
                      <Td>
                        <span title={event.eventCode} className="wrap-anywhere">
                          {eventLabel(event.eventCode)}
                        </span>
                      </Td>
                      <Td>
                        <span className="wrap-anywhere">{event.status || '—'}</span>
                        {cause && (
                          <div className="text-xs text-muted-foreground wrap-anywhere">{cause}</div>
                        )}
                        {sipStatus > 0 && (
                          <div className="text-xs tabular text-muted-foreground">
                            {t('callChain.sipStatus', { status: sipStatus })}
                          </div>
                        )}
                      </Td>
                    </Tr>
                  )
                })}
              </TBody>
            </DataTable>
            {events.length > visibleEvents && (
              <Button
                className="mt-2"
                size="sm"
                variant="ghost"
                onClick={() => setVisibleEvents((count) => count + EVENT_RENDER_STEP)}
              >
                {t('callChain.detail.showMoreEvents', { count: events.length - visibleEvents })}
              </Button>
            )}
          </>
        )}
      </div>
    </>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-muted-foreground wrap-anywhere">{label}</dt>
      <dd className="text-[13px] wrap-anywhere">{children}</dd>
    </div>
  )
}
