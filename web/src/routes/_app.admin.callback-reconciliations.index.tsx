import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useMemo, useState } from 'react'

import { PageHeader } from '@/components/page-header'
import { Select } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  useCallbackReconciliations,
  type CallbackReconciliationStatus,
} from '@/lib/callback-reconciliations'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'

export const Route = createFileRoute('/_app/admin/callback-reconciliations/')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: CallbackReconciliationListPage,
})

const PAGE_SIZE = 50
const STATUSES: Array<CallbackReconciliationStatus | ''> = [
  '', 'PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED',
]
const CREATION_RESULTS = ['', 'CREATED', 'NOT_CREATED'] as const
type CreationResult = typeof CREATION_RESULTS[number]

function CallbackReconciliationListPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [status, setStatus] = useState<CallbackReconciliationStatus | ''>('')
  const [creationResult, setCreationResult] = useState<CreationResult>('')
  const [callId, setCallId] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [page, setPage] = useState(0)
  const trimmedCallId = callId.trim()
  const validCallId = trimmedCallId === ''
    || /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(trimmedCallId)
  const validRange = !from || !to || new Date(from).getTime() <= new Date(to).getTime()
  const { data, isPending, isError, error } = useCallbackReconciliations(
    {
      status: status || undefined,
      callId: trimmedCallId || undefined,
      hasCreatedCallbacks: creationResult === '' ? undefined : creationResult === 'CREATED',
      from: from ? new Date(from).toISOString() : undefined,
      to: to ? new Date(new Date(to).getTime() + 60_000).toISOString() : undefined,
      limit: PAGE_SIZE,
      offset: page * PAGE_SIZE,
    },
    validCallId && validRange,
  )

  const rows = data?.items ?? []
  const total = data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const timeFormat = useMemo(
    () => new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'medium' }),
    [i18n.language],
  )

  return (
    <>
      <PageHeader
        title={t('nav.callbackReconciliations')}
        description={t('callbackReconciliations.hint')}
      />

      <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_160px_160px_220px_220px]">
        <label className="min-w-0 space-y-1 text-xs text-muted-foreground">
          <span>{t('callbackReconciliations.callId')}</span>
            <Input
              placeholder={t('callbackReconciliations.filterCallId')}
              value={callId}
              aria-invalid={!validCallId}
              onChange={(event) => {
                setCallId(event.target.value)
                setPage(0)
              }}
            />
        </label>
        <label className="min-w-0 space-y-1 text-xs text-muted-foreground">
          <span>{t('callbackReconciliations.creationResult')}</span>
          <Select
            value={creationResult}
            ariaLabel={t('callbackReconciliations.creationResult')}
            onChange={(next) => {
              setCreationResult(next as CreationResult)
              setPage(0)
            }}
            options={CREATION_RESULTS.map((value) => ({
              value,
              label: value === ''
                ? t('callbackReconciliations.allCreationResults')
                : t(`callbackReconciliations.creationResults.${value}`),
            }))}
          />
        </label>
        <label className="min-w-0 space-y-1 text-xs text-muted-foreground">
          <span>{t('callbackReconciliations.status')}</span>
            <Select
              value={status}
              ariaLabel={t('callbackReconciliations.status')}
              onChange={(next) => {
                setStatus(next as CallbackReconciliationStatus | '')
                setPage(0)
              }}
              options={STATUSES.map((value) => ({
                value,
                label: value === ''
                  ? t('callbackReconciliations.allStatuses')
                  : t(`callbackReconciliations.statuses.${value}`),
              }))}
            />
        </label>
        <label className="min-w-0 space-y-1 text-xs text-muted-foreground">
          <span>{t('callbackReconciliations.from')}</span>
          <Input
            type="datetime-local"
            value={from}
            aria-invalid={!validRange}
            onChange={(event) => {
              setFrom(event.target.value)
              setPage(0)
            }}
          />
        </label>
        <label className="min-w-0 space-y-1 text-xs text-muted-foreground">
          <span>{t('callbackReconciliations.to')}</span>
          <Input
            type="datetime-local"
            value={to}
            aria-invalid={!validRange}
            onChange={(event) => {
              setTo(event.target.value)
              setPage(0)
            }}
          />
        </label>
      </div>

      {!validCallId && (
        <p className="mb-2 text-xs" role="alert" style={{ color: 'var(--state-breach)' }}>
          {t('callbackReconciliations.invalidCallId')}
        </p>
      )}
      {!validRange && (
        <p className="mb-2 text-xs" role="alert" style={{ color: 'var(--state-breach)' }}>
          {t('callbackReconciliations.invalidRange')}
        </p>
      )}

      <DataTable>
        <THead>
          <Th>{t('callbackReconciliations.createdAt')}</Th>
          <Th>{t('callbackReconciliations.callId')}</Th>
          <Th>{t('callbackReconciliations.status')}</Th>
          <Th align="right">{t('callbackReconciliations.attempts')}</Th>
          <Th>{t('callbackReconciliations.counts')}</Th>
          <Th>{t('callbackReconciliations.model')}</Th>
          <Th>{t('callbackReconciliations.lastError')}</Th>
        </THead>
        <TBody>
          {isPending && <TableMessage colSpan={7}>{t('common.loading')}</TableMessage>}
          {isError && <TableMessage colSpan={7}>{describeError(error, t)}</TableMessage>}
          {!isPending && !isError && rows.length === 0 && (
            <TableMessage colSpan={7}>{t('callbackReconciliations.noRows')}</TableMessage>
          )}
          {rows.map((row) => (
            <Tr
              key={row.callId}
              className="cursor-pointer"
              onClick={() => void navigate({
                to: '/admin/callback-reconciliations/$callId',
                params: { callId: row.callId },
              })}
            >
              <Td className="whitespace-nowrap tabular text-muted-foreground">
                {timeFormat.format(new Date(row.createdAt))}
              </Td>
              <Td className="font-mono text-xs">
                <CellText maxWidth="max-w-48">{row.callId}</CellText>
              </Td>
              <Td>
                <CellText maxWidth="max-w-28" pill>
                  {t(`callbackReconciliations.statuses.${row.status}`)}
                </CellText>
              </Td>
              <Td align="right" className="tabular">{row.attempts}</Td>
              <Td className="whitespace-nowrap tabular text-muted-foreground">
                {row.expectedCount} / {row.existingCount} / {row.createdCount}
              </Td>
              <Td>
                <CellText maxWidth="max-w-36">{row.model || '—'}</CellText>
              </Td>
              <Td className="text-xs text-muted-foreground">
                <CellText maxWidth="max-w-72">{row.lastError || '—'}</CellText>
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>

      {total > PAGE_SIZE && (
        <div className="mt-3 flex items-center justify-between text-xs text-muted-foreground">
          <span className="tabular">{t('common.pageOf', { page: page + 1, pages, total })}</span>
          <span className="flex gap-2">
            <Button size="sm" variant="ghost" disabled={page === 0} onClick={() => setPage(page - 1)}>
              {t('common.previous')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={page + 1 >= pages}
              onClick={() => setPage(page + 1)}
            >
              {t('common.next')}
            </Button>
          </span>
        </div>
      )}
    </>
  )
}
