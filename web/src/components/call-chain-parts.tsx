import { useTranslation } from 'react-i18next'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { Popover } from 'radix-ui'
import { useState } from 'react'

import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { StatusDot } from '@/components/status-pill'
import { formatDb, formatMs, formatPercent } from '@/lib/call-chain'
import type { CallChainSummary } from '@/lib/call-chain'
import { formatDuration } from '@/lib/ledger'
import { cn } from '@/lib/utils'

export function FilterMultiSelect({
  options,
  selected,
  onChange,
  ariaLabel,
  placeholder,
  clearLabel,
  selectedLabel,
}: {
  options: Array<{ value: string; label: string }>
  selected: string[]
  onChange: (next: string[]) => void
  ariaLabel: string
  placeholder: string
  clearLabel: string
  selectedLabel: (count: number) => string
}) {
  const { t } = useTranslation()
  const triggerLabel = selected.length === 0
    ? placeholder
    : selected.length === 1
      ? options.find((option) => option.value === selected[0])?.label ?? selected[0]
      : selectedLabel(selected.length)
  const toggle = (value: string) => {
    onChange(selected.includes(value)
      ? selected.filter((item) => item !== value)
      : [...selected, value])
  }
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <Button
          type="button"
          variant="outline"
          className="h-8 w-full justify-between bg-card px-2 font-normal"
          aria-label={ariaLabel}
        >
          <span className="truncate">{triggerLabel}</span>
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="start"
          sideOffset={4}
          className="z-50 w-72 rounded-md border bg-popover p-2 text-sm shadow-md"
        >
          {options.length === 0 ? (
            <p className="px-2 py-1.5 text-xs text-muted-foreground">
              {t('callChain.noBreakdown')}
            </p>
          ) : (
            <div className="max-h-80 overflow-y-auto">
              {options.map((option) => (
                <label
                  key={option.value}
                  className="flex cursor-pointer items-start gap-2 rounded-sm px-2 py-1.5 hover:bg-muted"
                >
                  <input
                    type="checkbox"
                    className="mt-0.5"
                    checked={selected.includes(option.value)}
                    onChange={() => toggle(option.value)}
                  />
                  <span className="min-w-0 flex-1 wrap-anywhere">{option.label}</span>
                </label>
              ))}
            </div>
          )}
          {selected.length > 0 && (
            <>
              <div className="my-1 h-px bg-border" />
              <button
                type="button"
                onClick={() => onChange([])}
                className="w-full rounded-sm px-2 py-1.5 text-left text-xs text-muted-foreground hover:bg-muted"
              >
                {clearLabel}
              </button>
            </>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  )
}

export function IssueMultiSelect({
  options,
  selected,
  onChange,
}: {
  options: Array<{ value: string; label: string }>
  selected: string[]
  onChange: (next: string[]) => void
}) {
  const { t } = useTranslation()
  return (
    <FilterMultiSelect
      options={options}
      selected={selected}
      onChange={onChange}
      ariaLabel={t('callChain.issueFilter')}
      placeholder={t('callChain.allIssues')}
      clearLabel={t('callChain.allIssues')}
      selectedLabel={(count) => t('callChain.selectedIssues', { count })}
    />
  )
}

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
  } else if (code === 'CALLER_AUDIO_TOO_QUIET' && summary.callerSpeechLevelDb != null) {
    detail = t('callChain.detailValues.callerSpeech', {
      value: formatDb(summary.callerSpeechLevelDb),
    })
  } else if (code === 'CALLER_NOISE_FLOOR_HIGH' && summary.callerNoiseFloorDb != null) {
    detail = t('callChain.detailValues.callerNoise', {
      value: formatDb(summary.callerNoiseFloorDb),
    })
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
  selectedKeys,
  filterLabelFor,
  denominator,
  collapsible = false,
  defaultOpen = true,
}: {
  title: string
  rows: Array<[string, number]>
  labelFor: (key: string) => string
  unitKey: 'calls' | 'anomalies'
  /** When present, each row becomes a drill-down control. */
  onSelect?: (key: string) => void
  selectedKeys?: string[]
  /** Share denominator shown as count/total; defaults to the sum of the rows. */
  denominator?: number
  /** Accessible label of a drill-down row; defaults to the primary-issue wording. */
  filterLabelFor?: (label: string) => string
  /** When true, the rows start according to defaultOpen and the header toggles them. */
  collapsible?: boolean
  defaultOpen?: boolean
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(defaultOpen)
  const expanded = !collapsible || open
  const rowTotal = rows.reduce((sum, [, count]) => sum + count, 0)
  const shareBase = denominator ?? rowTotal
  return (
    <div className="rounded-md border bg-card p-4">
      {collapsible ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
          className={cn(
            'flex w-full items-center gap-1.5 text-left text-xs font-medium uppercase tracking-wide text-muted-foreground',
            open && 'mb-3',
          )}
        >
          {open ? (
            <ChevronDown className="size-3.5 shrink-0" />
          ) : (
            <ChevronRight className="size-3.5 shrink-0" />
          )}
          <span>{title}</span>
        </button>
      ) : (
        <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          {title}
        </h2>
      )}
      {expanded && (
        <>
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
                const percent = shareBase > 0 ? (count / shareBase) * 100 : 0
                const content = (
                  <>
                    <div className="flex items-baseline justify-between gap-2">
                      <span className="min-w-0 flex-1 truncate text-sm" title={label}>
                        {label}
                      </span>
                      <span className="shrink-0 tabular text-xs text-muted-foreground">
                        {denominator != null
                          ? t('callChain.shareOfTotal', {
                              count,
                              total: denominator,
                              percent: formatPercent(count, denominator),
                            })
                          : t('callChain.share', {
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
                    aria-pressed={selectedKeys?.includes(key) ?? false}
                    aria-label={filterLabelFor
                      ? filterLabelFor(label)
                      : t('callChain.filterByIssue', { issue: label })}
                    className={cn(
                      'w-full rounded-sm border-0 bg-transparent p-0 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/30',
                      selectedKeys?.includes(key) ? 'bg-muted' : 'hover:bg-muted/60',
                    )}
                  >
                    {content}
                  </button>
                )
              })}
            </div>
          )}
          {denominator != null && (
            <p className="mt-3 text-xs text-muted-foreground">
              {t('callChain.totalCallsWindow', { count: denominator })}
            </p>
          )}
        </>
      )}
    </div>
  )
}
