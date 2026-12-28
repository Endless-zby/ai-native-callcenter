import { Link, createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useMemo } from 'react'

import { PageHeader } from '@/components/page-header'
import { Badge } from '@/components/ui/badge'
import { ApiError } from '@/lib/api'
import { useNameThisPage } from '@/lib/breadcrumb'
import { useCallbackReconciliation } from '@/lib/callback-reconciliations'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'

export const Route = createFileRoute('/_app/admin/callback-reconciliations/$callId')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: CallbackReconciliationDetailPage,
})

function CallbackReconciliationDetailPage() {
  const { callId } = Route.useParams()
  const { t, i18n } = useTranslation()
  const { data, isPending, isError, error } = useCallbackReconciliation(callId)
  useNameThisPage(callId)
  const dateFormat = useMemo(
    () => new Intl.DateTimeFormat(i18n.language, { dateStyle: 'medium', timeStyle: 'medium' }),
    [i18n.language],
  )

  if (isPending) return <p className="text-xs text-muted-foreground">{t('common.loading')}</p>
  if (error instanceof ApiError && error.status === 404) {
    return (
      <div role="status" className="max-w-md rounded-md border bg-card p-4 text-sm">
        <div className="font-medium">{t('callbackReconciliations.notFound')}</div>
        <p className="mt-1 text-xs text-muted-foreground">{t('callbackReconciliations.notFoundHint')}</p>
      </div>
    )
  }
  if (isError || !data) {
    return <p className="text-xs text-muted-foreground">{describeError(error, t)}</p>
  }

  const formatTime = (value?: string) => value ? dateFormat.format(new Date(value)) : '—'
  const modelInput = data.modelInput === undefined ? '—' : JSON.stringify(data.modelInput, null, 2)
  const modelOutput = data.modelOutput === undefined ? '—' : JSON.stringify(data.modelOutput, null, 2)
  const modelAttempts = data.modelAttempts ?? []

  return (
    <>
      <PageHeader
        title={t('callbackReconciliations.detailTitle')}
        description={data.callId}
        actions={<Badge>{t(`callbackReconciliations.statuses.${data.status}`)}</Badge>}
      />

      <div className="grid gap-4 xl:grid-cols-2">
        <Section title={t('callbackReconciliations.sections.result')}>
          <Facts>
            <Fact label={t('callbackReconciliations.callId')}>
              <Link className="font-mono text-primary hover:underline" to="/admin/cdr/$callId" params={{ callId: data.callId }}>
                {data.callId}
              </Link>
            </Fact>
            <Fact label={t('callbackReconciliations.status')}>{t(`callbackReconciliations.statuses.${data.status}`)}</Fact>
            <Fact label={t('callbackReconciliations.attempts')} value={data.attempts} />
            <Fact label={t('callbackReconciliations.expectedCount')} value={data.expectedCount} />
            <Fact label={t('callbackReconciliations.existingCount')} value={data.existingCount} />
            <Fact label={t('callbackReconciliations.createdCount')} value={data.createdCount} />
            <Fact label={t('callbackReconciliations.lastError')} className="sm:col-span-2">
              {data.lastError || '—'}
            </Fact>
          </Facts>
        </Section>

        <Section title={t('callbackReconciliations.sections.execution')}>
          <Facts>
            <Fact label={t('callbackReconciliations.model')}>{data.model || '—'}</Fact>
            <Fact label={t('callbackReconciliations.promptVersion')}>{data.promptVersion || '—'}</Fact>
            <Fact label={t('callbackReconciliations.flowRevisionId')} className="font-mono">{data.flowRevisionId || '—'}</Fact>
            <Fact label={t('callbackReconciliations.workerId')}>{data.workerId || '—'}</Fact>
            <Fact label={t('callbackReconciliations.claimToken')} className="font-mono">{data.claimToken || '—'}</Fact>
            <Fact label={t('callbackReconciliations.leaseUntil')}>{formatTime(data.leaseUntil)}</Fact>
          </Facts>
        </Section>

        <Section title={t('callbackReconciliations.sections.timeline')}>
          <Facts>
            <Fact label={t('callbackReconciliations.createdAt')}>{formatTime(data.createdAt)}</Fact>
            <Fact label={t('callbackReconciliations.startedAt')}>{formatTime(data.startedAt)}</Fact>
            <Fact label={t('callbackReconciliations.nextAttemptAt')}>{formatTime(data.nextAttemptAt)}</Fact>
            <Fact label={t('callbackReconciliations.completedAt')}>{formatTime(data.completedAt)}</Fact>
          </Facts>
        </Section>

        <Section title={t('callbackReconciliations.sections.callbacks')}>
          {data.createdCallbackIds.length === 0 ? (
            <p className="text-xs text-muted-foreground">{t('callbackReconciliations.noCreatedCallbacks')}</p>
          ) : (
            <ul className="space-y-2">
              {data.createdCallbackIds.map((id) => (
                <li key={id} className="font-mono text-xs wrap-anywhere">{id}</li>
              ))}
            </ul>
          )}
        </Section>
      </div>

      {modelAttempts.length > 0 ? (
        <Section title={t('callbackReconciliations.modelAttempts')} className="mt-4">
          <p className="mb-3 text-xs text-muted-foreground">
            {t('callbackReconciliations.modelAttemptsHint')}
          </p>
          {data.attempts > modelAttempts.length && (
            <p className="mb-3 text-xs text-muted-foreground">
              {t('callbackReconciliations.attemptHistoryPartial')}
            </p>
          )}
          <ol className="space-y-4">
            {modelAttempts.map((attempt) => (
              <li key={attempt.attempt} className="min-w-0 rounded-md border p-4">
                <div className="mb-3 flex flex-wrap items-center gap-2">
                  <h3 className="text-[13px] font-medium">
                    {t('callbackReconciliations.attemptLabel', { attempt: attempt.attempt })}
                  </h3>
                  <Badge>{t(`callbackReconciliations.attemptStatuses.${attempt.status}`)}</Badge>
                  <span className="tabular text-xs text-muted-foreground">
                    {formatTime(attempt.startedAt)} → {formatTime(attempt.completedAt)}
                  </span>
                </div>
                {attempt.error && (
                  <div className="mb-3">
                    <div className="text-xs text-muted-foreground">
                      {t('callbackReconciliations.attemptError')}
                    </div>
                    <p role="alert" className="mt-1 text-[13px] text-destructive wrap-anywhere">
                      {attempt.error}
                    </p>
                  </div>
                )}
                <div className="grid min-w-0 gap-4 xl:grid-cols-2">
                  <div className="min-w-0">
                    <div className="mb-1 text-xs text-muted-foreground">
                      {t('callbackReconciliations.attemptInput')}
                    </div>
                    <pre className="max-h-[32rem] overflow-auto whitespace-pre-wrap rounded-md border bg-muted p-3 font-mono text-xs wrap-anywhere">
                      {attempt.modelInput === undefined
                        ? '—'
                        : JSON.stringify(attempt.modelInput, null, 2)}
                    </pre>
                  </div>
                  <div className="min-w-0">
                    <div className="mb-1 text-xs text-muted-foreground">
                      {t('callbackReconciliations.attemptOutput')}
                    </div>
                    <pre className="max-h-[32rem] overflow-auto whitespace-pre-wrap rounded-md border bg-muted p-3 font-mono text-xs wrap-anywhere">
                      {attempt.rawOutput || '—'}
                    </pre>
                  </div>
                </div>
              </li>
            ))}
          </ol>
        </Section>
      ) : (
        <>
          <Section title={t('callbackReconciliations.modelInput')} className="mt-4">
            <pre className="max-h-[32rem] overflow-auto whitespace-pre-wrap rounded-md border bg-muted p-3 font-mono text-xs wrap-anywhere">
              {modelInput}
            </pre>
          </Section>

          <Section title={t('callbackReconciliations.modelOutput')} className="mt-4">
            <pre className="max-h-[32rem] overflow-auto whitespace-pre-wrap rounded-md border bg-muted p-3 font-mono text-xs wrap-anywhere">
              {modelOutput}
            </pre>
          </Section>
        </>
      )}
    </>
  )
}

function Section({ title, className = '', children }: { title: string; className?: string; children: React.ReactNode }) {
  return (
    <section className={`min-w-0 rounded-md border bg-card p-4 ${className}`}>
      <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">{title}</h2>
      {children}
    </section>
  )
}

function Facts({ children }: { children: React.ReactNode }) {
  return <dl className="grid gap-x-4 gap-y-3 sm:grid-cols-2">{children}</dl>
}

function Fact({ label, value, className = '', children }: {
  label: string
  value?: string | number
  className?: string
  children?: React.ReactNode
}) {
  return (
    <div className={`min-w-0 ${className}`}>
      <dt className="text-xs text-muted-foreground wrap-anywhere">{label}</dt>
      <dd className="mt-0.5 text-[13px] tabular wrap-anywhere">{children ?? value ?? '—'}</dd>
    </div>
  )
}
