import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { StatusDot } from '@/components/status-pill'
import { formatMs } from '@/lib/call-chain'
import type { CallChainSummary } from '@/lib/call-chain'
import { formatDuration } from '@/lib/ledger'
import { cn } from '@/lib/utils'

function verdictTone(verdict: string): string {
  if (verdict === 'NORMAL') return '--state-available'
  if (verdict === 'DEGRADED') return '--state-ringing'
  if (verdict === 'NO_SERVICE') return '--state-breach'
  if (verdict === 'BACKOFFICE_ONLY') return '--state-aux'
  return '--state-offline'
}

function severityTone(severity: string): string {
  if (severity === 'ERROR' || severity === 'CRITICAL') return '--state-breach'
  if (severity === 'WARN') return '--state-ringing'
  return '--state-aux'
}

/** The verdict as a dot plus label. Colour lives in the dot, never a filled
 * surface (web/CLAUDE.md). */
export function CallChainVerdict({ summary, className }: { summary: CallChainSummary; className?: string }) {
  const { t } = useTranslation()
  return (
    <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap', className)}>
      <StatusDot color={`var(${verdictTone(summary.verdict)})`} />
      <span>{t(`callChain.verdicts.${summary.verdict}`, { defaultValue: summary.verdict })}</span>
    </span>
  )
}

export function CallChainSeverity({ severity }: { severity: string }) {
  const { t } = useTranslation()
  return (
    <Badge className="gap-1.5">
      <StatusDot color={`var(${severityTone(severity)})`} />
      {t(`callChain.severity.${severity}`, { defaultValue: severity })}
    </Badge>
  )
}

/**
 * The conclusion-first cell. The primary issue label is localized from the
 * stable code; the measured detail beneath it is filled from the summary's
 * metrics, so the row does not depend on a server-side prose language.
 */
export function CallChainDiagnosis({
  summary,
  size = 'sm',
}: {
  summary: CallChainSummary
  size?: 'sm' | 'lg'
}) {
  const { t } = useTranslation()
  const code = summary.primaryIssueCode ?? ''
  const primaryLabel = code ? t(`callChain.codes.${code}`, { defaultValue: code }) : ''
  const warnCount = summary.warnCount ?? 0
  const errorCount = summary.errorCount ?? 0
  const unclassifiedCount = Math.max(
    (summary.abnormalCount ?? 0) - warnCount - errorCount,
    0,
  )
  const hasSeverityCounts = errorCount > 0 || warnCount > 0
  let detail = ''
  if (code === 'MEDIA_NO_INBOUND_BEFORE_OPENING' || code === 'MEDIA_FIRST_MEDIA_DELAY') {
    if (summary.firstMediaMs != null) {
      detail = t('callChain.detailValues.mediaDelay', { value: formatMs(summary.firstMediaMs) })
    }
  } else if (code === 'AI_PROVIDER_NO_RESPONSE' || code === 'AI_TURN_LATENCY_HIGH') {
    if (summary.firstModelReplyMs != null) {
      detail = t('callChain.detailValues.modelDelay', { value: formatMs(summary.firstModelReplyMs) })
    }
  } else if (code === 'QUEUE_NO_OFFER' || code === 'QUEUE_WAIT_LONG') {
    detail = t('callChain.detailValues.queueWait', {
      value: formatDuration(summary.queueWaitSec ?? 0),
    })
  } else if (code === 'SIP_UPSTREAM_FAILURE' || code === 'SIP_UPSTREAM_RELEASE') {
    detail = [
      summary.hangupCause,
      summary.hangupSipStatus ? t('callChain.sipStatus', { status: summary.hangupSipStatus }) : '',
    ].filter(Boolean).join(' · ')
  }

  return (
    <div className={cn('min-w-0', size === 'lg' ? 'space-y-1' : 'space-y-0.5')}>
      <div className="flex flex-wrap items-center gap-2">
        <CallChainVerdict summary={summary} className={size === 'lg' ? 'text-base' : undefined} />
        {hasSeverityCounts && (
          <>
            <Badge className="gap-1.5 tabular">
              {errorCount > 0 && <StatusDot color={`var(${severityTone('ERROR')})`} />}
              {t('callChain.severityCounts.error', { n: errorCount })}
            </Badge>
            <Badge className="gap-1.5 tabular">
              {warnCount > 0 && <StatusDot color={`var(${severityTone('WARN')})`} />}
              {t('callChain.severityCounts.warn', { n: warnCount })}
            </Badge>
          </>
        )}
        {unclassifiedCount > 0 && (
          <Badge className="tabular">
            {t('callChain.anomalyCount', { count: unclassifiedCount })}
          </Badge>
        )}
      </div>
      {primaryLabel && (
        <div className={cn('font-medium wrap-anywhere', size === 'lg' ? 'text-base' : 'text-[13px]')}>
          {primaryLabel}
        </div>
      )}
      {detail && (
        <div className="text-xs text-muted-foreground wrap-anywhere">{detail}</div>
      )}
    </div>
  )
}

/** A neutral share list. Bars are deliberately foreground tones: colour is
 * reserved for findings and call state, not decoration. */
export function DistributionCard({
  title,
  rows,
  labelFor,
  unitKey,
  onSelect,
  selectedKey,
}: {
  title: string
  rows: Array<[string, number]>
  labelFor: (key: string) => string
  unitKey: 'calls' | 'anomalies'
  /** When present, each row becomes a drill-down control. */
  onSelect?: (key: string) => void
  selectedKey?: string
}) {
  const { t } = useTranslation()
  const total = rows.reduce((sum, [, count]) => sum + count, 0)
  return (
    <div className="rounded-md border bg-card p-4">
      <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
        {title}
      </h2>
      {onSelect && (
        <p className="mb-2 text-xs text-muted-foreground">{t('callChain.clickToFilter')}</p>
      )}
      {rows.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t('callChain.noBreakdown')}</p>
      ) : (
        <div className="space-y-2.5">
          {rows.map(([key, count]) => {
            const label = labelFor(key)
            const unit = t(`callChain.units.${unitKey}`, { count })
            const percent = total > 0 ? (count / total) * 100 : 0
            const content = (
              <>
                <div className="flex items-baseline justify-between gap-2">
                  <span className="min-w-0 flex-1 truncate text-sm" title={label}>
                    {label}
                  </span>
                  <span className="shrink-0 tabular text-xs text-muted-foreground">
                    {t('callChain.share', {
                      count,
                      percent: Math.round(percent),
                      unit,
                    })}
                  </span>
                </div>
                <div className="mt-1 h-1.5 rounded-full bg-muted">
                  <div
                    className="h-1.5 rounded-full bg-foreground/50"
                    style={{ width: `${Math.max(percent, 2)}%` }}
                  />
                </div>
              </>
            )
            if (!onSelect) {
              return (
                <div key={key} className="min-w-0">
                  {content}
                </div>
              )
            }
            return (
              <button
                key={key}
                type="button"
                onClick={() => onSelect(key)}
                aria-pressed={selectedKey === key}
                aria-label={t('callChain.filterByIssue', { issue: label })}
                className={cn(
                  'w-full rounded-sm border-0 bg-transparent p-0 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/30',
                  selectedKey === key ? 'bg-muted' : 'hover:bg-muted/60',
                )}
              >
                {content}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
