import { createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { ApiError } from '@/lib/api'
import { useCallAudit } from '@/lib/call-audits'
import { formatMs } from '@/lib/call-chain'
import { useNameThisPage } from '@/lib/breadcrumb'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'

export const Route = createFileRoute('/_app/admin/call-audits/$callId')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: CallAuditDetailPage,
})

const QUESTIONS = [
  'work_order_accuracy', 'service_promise_compliance', 'transfer_outcome',
  'call_closure', 'ai_dialogue_defect', 'customer_emotion',
]

function CallAuditDetailPage() {
  const { callId } = Route.useParams()
  const { t, i18n } = useTranslation()
  const { data, isPending, error } = useCallAudit(callId)
  useNameThisPage(callId)

  if (isPending) return <p className="text-xs text-muted-foreground">{t('common.loading')}</p>
  if (error instanceof ApiError && error.status === 404) {
    return (
      <div role="status" className="max-w-md rounded-md border bg-card p-4 text-sm">
        <div className="font-medium">{t('callAudits.notFound')}</div>
        <p className="mt-1 text-xs text-muted-foreground">{t('callAudits.notFoundHint')}</p>
      </div>
    )
  }
  if (!data) return <p className="text-xs text-muted-foreground">{describeError(error, t)}</p>

  const answers = data.answers ?? {}
  const issues = data.issues ?? []
  const questions = [
    ...QUESTIONS.filter((question) => question in answers),
    ...Object.keys(answers).filter((question) => !QUESTIONS.includes(question)),
  ]
  const questionLabel = (question: string) => t(`callAudits.questions.${question}`, { defaultValue: question })
  const choiceLabel = (question: string, choice: string) =>
    t(`callAudits.choices.${question}.${choice}`, { defaultValue: choice || '—' })
  const { business_rules: rules, dialogue_with_tools: dialogue, ...rest } = data.modelInput ?? {}
  const scores = modelScores(data.modelOutput)
  const timeFormat = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'medium', timeStyle: 'short' })

  return (
    <div>
      <PageHeader title={t('callAudits.detailTitle')} description={data.callId} />
      <dl className="mb-4 grid gap-3 rounded-md border bg-card p-4 text-sm sm:grid-cols-2">
        <Item label={t('callAudits.status')} value={t(`callAudits.statuses.${data.status}`, { defaultValue: data.status })} />
        <Item label={t('callAudits.nextAction')} value={data.nextActionLabel || '—'} />
        <Item label={t('callAudits.hotel')} value={data.flowName || '—'} />
        <Item label={t('callAudits.caller')} value={data.fromNumber || '—'} />
        <Item label={t('callAudits.callTime')} value={data.startedAtCall ? timeFormat.format(new Date(data.startedAtCall)) : '—'} />
        <Item label={t('callAudits.notify')} value={data.notifyStatus ? t(`callAudits.notifyStatus.${data.notifyStatus}`, { defaultValue: data.notifyStatus }) : '—'} />
        <Item label={t('callAudits.duration')} value={formatMs(data.durationMs)} />
        <Item label={t('callAudits.priority')} value={data.priority ? t(`callAudits.priorities.${data.priority}`, { defaultValue: data.priority }) : '—'} />
        <Item label={t('callAudits.emotion')} value={data.emotion ? choiceLabel('customer_emotion', data.emotion) : '—'} />
        {data.skipReason && <Item label={t('callAudits.skipReason')} value={t(`callAudits.skipReasons.${data.skipReason}`, { defaultValue: data.skipReason })} />}
        {data.lastError && <Item label={t('callAudits.lastError')} value={data.lastError} />}
        {data.notifyError && <Item label={t('callAudits.notifyError')} value={data.notifyError} />}
      </dl>
      {data.notifyText && (
        <section className="mb-4">
          <h2 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">{t('callAudits.notice')}</h2>
          <div className="rounded-md border bg-card p-4 text-sm wrap-anywhere">
            <p className="font-medium">{data.notifyTitle}</p>
            <p className="mt-1 whitespace-pre-wrap">{data.notifyText}</p>
          </div>
        </section>
      )}
      <h2 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">{t('callAudits.answers')}</h2>
      <DataTable>
        <THead>
          <Th>{t('callAudits.question')}</Th>
          <Th>{t('callAudits.choice')}</Th>
          <Th>{t('callAudits.confidence')}</Th>
          <Th>{t('callAudits.explanation')}</Th>
        </THead>
        <TBody>
          {questions.length === 0 ? (
            <TableMessage colSpan={4}>{t('callAudits.noAnswers')}</TableMessage>
          ) : questions.map((question) => {
            const choice = answers[question]
            const issue = issues.find((item) => item.question === question)
            const score = scores[question]
            return (
              <Tr key={question}>
                <Td><CellText maxWidth="max-w-56" wrap>{questionLabel(question)}</CellText></Td>
                <Td><CellText maxWidth="max-w-32" wrap>{choiceLabel(question, choice)}</CellText></Td>
                <Td className="whitespace-nowrap tabular">{score?.confidence === undefined ? '—' : share(score.confidence)}</Td>
                <Td>
                  <CellText maxWidth="max-w-96" wrap>
                    {issue?.reason ?? t(`callAudits.explanations.${question}.${choice}`, { defaultValue: '—' })}
                  </CellText>
                  {score && score.probabilities.length > 0 && (
                    <CellText maxWidth="max-w-96" wrap className="mt-1 text-xs text-muted-foreground tabular">
                      {t('callAudits.probabilities', {
                        items: score.probabilities.map(([option, value]) => `${choiceLabel(question, option)} ${share(value)}`).join(t('callAudits.listSeparator')),
                      })}
                    </CellText>
                  )}
                </Td>
              </Tr>
            )
          })}
        </TBody>
      </DataTable>
      <h2 className="mb-2 mt-4 text-xs font-medium uppercase tracking-wide text-muted-foreground">{t('callAudits.issueList')}</h2>
      <DataTable>
        <THead>
          <Th>{t('callAudits.issueCode')}</Th>
          <Th>{t('callAudits.reason')}</Th>
          <Th>{t('callAudits.suggestion')}</Th>
        </THead>
        <TBody>
          {issues.length === 0 ? (
            <TableMessage colSpan={3}>{t('callAudits.noIssues')}</TableMessage>
          ) : issues.map((issue, index) => (
            <Tr key={`${issue.errorCode}-${index}`}>
              <Td><CellText maxWidth="max-w-40" wrap>{t(`callAudits.issueNames.${issue.errorCode}`, { defaultValue: issue.errorCode })}</CellText></Td>
              <Td><CellText maxWidth="max-w-72" wrap>{issue.reason}</CellText></Td>
              <Td><CellText maxWidth="max-w-72" wrap>{issue.suggestion || '—'}</CellText></Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
      <TextBlock isCollapsed title={t('callAudits.modelInput')} text={data.modelInput ? JSON.stringify(rest, null, 2) : '—'} />
      {Array.isArray(dialogue) && <TextBlock title={t('callAudits.dialogue')} text={dialogue.map(String).join('\n') || '—'} />}
      {typeof rules === 'string' && <TextBlock title={t('callAudits.businessRules')} text={rules || '—'} />}
      <TextBlock isCollapsed title={t('callAudits.modelOutput')} text={data.modelOutput ? JSON.stringify(data.modelOutput, null, 2) : '—'} />
    </div>
  )
}

function Item({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 wrap-anywhere">{value}</dd>
    </div>
  )
}

function TextBlock({ title, text, isCollapsed = false }: { title: string; text: string; isCollapsed?: boolean }) {
  const heading = 'text-xs font-medium uppercase tracking-wide text-muted-foreground'
  const body = <pre className="mt-2 max-h-96 overflow-y-auto whitespace-pre-wrap wrap-anywhere rounded-md border bg-card p-4 text-xs">{text}</pre>
  if (isCollapsed) {
    return (
      <details className="mt-4">
        <summary className={`cursor-pointer ${heading}`}>{title}</summary>
        {body}
      </details>
    )
  }
  return (
    <section className="mt-4">
      <h2 className={heading}>{title}</h2>
      {body}
    </section>
  )
}

type Score = { confidence?: number; probabilities: Array<[string, number]> }

/** Reads the confidence and option probabilities out of the raw model output. */
function modelScores(output: Record<string, unknown> | undefined): Record<string, Score> {
  const scores: Record<string, Score> = {}
  const answers = output?.answers
  if (!isRecord(answers)) return scores
  for (const [question, answer] of Object.entries(answers)) {
    if (!isRecord(answer)) continue
    const probabilities = isRecord(answer.probabilities)
      ? Object.entries(answer.probabilities).filter((entry): entry is [string, number] => isShare(entry[1]))
      : []
    scores[question] = {
      confidence: isShare(answer.confidence) ? answer.confidence : undefined,
      probabilities: probabilities.toSorted((a, b) => b[1] - a[1]),
    }
  }
  return scores
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isShare(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

function share(value: number): string {
  const percent = value * 100
  if (percent > 0 && percent < 1) return '<1%'
  return `${Math.round(percent)}%`
}
