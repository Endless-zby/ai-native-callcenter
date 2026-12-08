import { createFileRoute } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useMemo, useRef, useState } from 'react'
import { Pencil, Plus, Trash2 } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/page-header'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import {
  useWebhookDeliveries,
  useWebhookSubscriptions,
  webhookApi,
  type WebhookDelivery,
  type WebhookFilter,
  type WebhookSubscription,
  type WebhookSubscriptionWrite,
} from '@/lib/webhooks'

const CALL_TYPES = ['INBOUND', 'OUTBOUND', 'CONSULT', 'INTERNAL'] as const
const STATUSES = ['ANSWERED', 'NO_ANSWER', 'BUSY', 'FAILED'] as const

/**
 * Where finished calls are sent, and whether they arrived.
 *
 * The webhook subsystem is CDR-only (design 09): CALL_FINISHED is the one
 * trigger, and the body is the fixed WebhookCdrDelivery document rather than a
 * user-editable template. The page manages the subscription and shows the
 * payload fields a receiver can read, without pretending the platform supports
 * flow-node triggers or placeholder interpolation.
 */
export const Route = createFileRoute('/_app/admin/webhooks')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: Webhooks,
})

function Webhooks() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const { data, isPending, isError, error } = useWebhookSubscriptions()
  const [selected, setSelected] = useState<string | undefined>()
  const [editing, setEditing] = useState<WebhookSubscription | 'new' | null>(null)
  const [formError, setFormError] = useState<unknown>(null)

  const subscriptions = data?.items ?? []
  // A subscription that was being looked at and has since been deleted must not
  // leave the deliveries panel showing somebody else's history.
  const current = subscriptions.find((s) => s.subscriptionId === selected)

  const invalidate = () => void queryClient.invalidateQueries({ queryKey: ['webhook-subscriptions'] })
  const create = useMutation({
    mutationFn: (body: WebhookSubscriptionWrite) => webhookApi.create(body),
    onSuccess: () => { setEditing(null); setFormError(null); invalidate() },
    onError: setFormError,
  })
  const update = useMutation({
    mutationFn: ({ id, body }: { id: string; body: WebhookSubscriptionWrite }) => webhookApi.update(id, body),
    onSuccess: () => { setEditing(null); setFormError(null); invalidate() },
    onError: setFormError,
  })
  const remove = useMutation({
    mutationFn: (id: string) => webhookApi.remove(id),
    onSuccess: () => { setSelected(undefined); invalidate() },
  })

  const timeFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(i18n.language, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
      }),
    [i18n.language],
  )

  const submit = (draft: SubscriptionDraft) => {
    setFormError(null)
    const body = draftToWrite(draft)
    if (editing === 'new') create.mutate(body)
    else if (editing) update.mutate({ id: editing.subscriptionId, body })
  }

  return (
    <>
      <PageHeader
        title={t('webhooks.title')}
        description={t('webhooks.description')}
        actions={
          <Button size="sm" onClick={() => { setFormError(null); setEditing('new') }}>
            <Plus /> {t('webhooks.create')}
          </Button>
        }
      />

      <TriggerAndPayload />

      {editing && (
        <SubscriptionEditor
          key={editing === 'new' ? 'new' : editing.subscriptionId}
          initial={editing === 'new' ? undefined : editing}
          error={formError}
          isSaving={create.isPending || update.isPending}
          onCancel={() => { setEditing(null); setFormError(null) }}
          onSubmit={submit}
        />
      )}

      <DataTable>
        <THead>
          <Th>{t('webhooks.name')}</Th>
          <Th>{t('webhooks.url')}</Th>
          <Th>{t('webhooks.filter')}</Th>
          <Th>{t('webhooks.token')}</Th>
          <Th align="right">{t('webhooks.state')}</Th>
          <Th align="right">{t('webhooks.edit')}</Th>
        </THead>
        <TBody>
          {isPending && <TableMessage colSpan={6}>{t('common.loading')}</TableMessage>}
          {isError && <TableMessage colSpan={6}>{describeError(error, t)}</TableMessage>}
          {!isPending && !isError && subscriptions.length === 0 && (
            <TableMessage colSpan={6}>{t('webhooks.none')}</TableMessage>
          )}
          {subscriptions.map((sub) => (
            <Tr
              key={sub.subscriptionId}
              onClick={() =>
                setSelected(sub.subscriptionId === selected ? undefined : sub.subscriptionId)
              }
              className={sub.subscriptionId === selected ? 'bg-muted' : 'cursor-pointer'}
            >
              <Td className="font-medium">
                <CellText maxWidth="max-w-48" minWidth="min-w-upto-32">{sub.name}</CellText>
              </Td>
              <Td className="font-mono text-xs text-muted-foreground">
                <CellText maxWidth="max-w-96">{sub.url}</CellText>
              </Td>
              <Td className="text-xs text-muted-foreground">
                <CellText maxWidth="max-w-72" wrap>
                  {describeFilter(sub.filter, t('webhooks.everyCall'), t)}
                </CellText>
              </Td>
              <Td className="text-xs text-muted-foreground">
                {sub.hasAuthToken ? t('webhooks.tokenSet') : t('webhooks.tokenNone')}
              </Td>
              <Td align="right">
                <StateBadge sub={sub} enabled={t('webhooks.enabled')} paused={t('webhooks.paused')} />
              </Td>
              <Td align="right">
                <span className="flex justify-end gap-1">
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title={t('webhooks.edit')}
                    onClick={(event) => { event.stopPropagation(); setFormError(null); setEditing(sub) }}
                  >
                    <Pencil />
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title={t('webhooks.delete')}
                    onClick={(event) => {
                      event.stopPropagation()
                      if (window.confirm(t('webhooks.deleteConfirm', { name: sub.name }))) remove.mutate(sub.subscriptionId)
                    }}
                  >
                    <Trash2 />
                  </Button>
                </span>
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>

      {current && (
        <Deliveries
          subscription={current}
          formatTime={(at) => timeFormat.format(new Date(at))}
        />
      )}
    </>
  )
}

/**
 * The one trigger and the payload fields, stated as they are.
 *
 * No flow-node trigger exists in this release and no field is a template
 * placeholder: the receiver gets the fixed WebhookCdrDelivery object below.
 */
function TriggerAndPayload() {
  const { t } = useTranslation()
  return (
    <div className="mb-4 grid gap-4 lg:grid-cols-2">
      <section className="rounded-md border bg-card p-4">
        <h2 className="text-sm font-medium">{t('webhooks.triggersTitle')}</h2>
        <p className="mt-1 text-xs text-muted-foreground">{t('webhooks.triggersHint')}</p>
        <div className="mt-3 rounded-md border border-border p-3">
          <code className="text-xs font-semibold">CALL_FINISHED</code>
          <p className="mt-1 text-xs text-muted-foreground">{t('webhooks.triggerFinished')}</p>
        </div>
        <p className="mt-3 text-xs text-muted-foreground">{t('webhooks.noNodeTriggers')}</p>
      </section>
      <section className="rounded-md border bg-card p-4">
        <h2 className="text-sm font-medium">{t('webhooks.payloadTitle')}</h2>
        <p className="mt-1 text-xs text-muted-foreground">{t('webhooks.payloadHint')}</p>
        <div className="mt-3 max-h-56 overflow-y-auto rounded-md border border-border p-3">
          <ul className="grid grid-cols-1 gap-x-4 gap-y-1 font-mono text-xs text-muted-foreground sm:grid-cols-2">
            {PAYLOAD_FIELDS.map((field) => <li key={field.path}><code>{`{${field.path}}`}</code> <span className="font-sans">— {field.label}</span></li>)}
          </ul>
        </div>
      </section>
    </div>
  )
}

const PAYLOAD_FIELDS = [
  { path: 'deliveryId', label: '本次投递 ID，重试不变' },
  { path: 'subscriptionId', label: 'Webhook 订阅 ID' },
  { path: 'revision', label: 'CDR 版本号，修正记录递增' },
  { path: 'attempt', label: '第几次投递尝试' },
  { path: 'cdr.callId', label: '通话唯一 ID' },
  { path: 'cdr.startedAt', label: '通话开始时间' },
  { path: 'cdr.answeredAt', label: '接通时间' },
  { path: 'cdr.endedAt', label: '结束时间' },
  { path: 'cdr.callType', label: '通话类型' },
  { path: 'cdr.language', label: '通话语言' },
  { path: 'cdr.fromNumber', label: '主叫号码' },
  { path: 'cdr.toNumber', label: '被叫号码' },
  { path: 'cdr.did', label: '呼入 DID' },
  { path: 'cdr.flowId', label: '使用的 Flow ID' },
  { path: 'cdr.queueId', label: '首个队列 ID' },
  { path: 'cdr.agentIds', label: '参与坐席 ID 列表' },
  { path: 'cdr.primaryAgentId', label: '主要坐席 ID' },
  { path: 'cdr.ringSec', label: '振铃秒数' },
  { path: 'cdr.botSec', label: '机器人服务秒数' },
  { path: 'cdr.queueWaitSec', label: '排队等待秒数' },
  { path: 'cdr.talkSec', label: '人工通话秒数' },
  { path: 'cdr.billSec', label: '计费秒数' },
  { path: 'cdr.totalSec', label: '通话总秒数' },
  { path: 'cdr.status', label: 'CDR 状态' },
  { path: 'cdr.hangupCause', label: '挂断原因' },
  { path: 'cdr.missedReason', label: '未接原因' },
  { path: 'cdr.disposition', label: '坐席处置结果' },
  { path: 'cdr.isContained', label: '是否机器人独立完成' },
  { path: 'cdr.hasRecording', label: '是否有录音' },
  { path: 'cdr.unbackedClaims', label: '无工具依据的声明' },
  { path: 'cdr.userData', label: '通话中收集的业务数据' },
  { path: 'cdr.tech', label: '底层技术信息' },
  { path: 'cdr.legs', label: '通话经过的所有 leg' },
  { path: 'cdr.wrapUp', label: '坐席通话小结' },
  { path: 'cdr.campaignId', label: '外呼任务 ID' },
  { path: 'tasks', label: 'AI 在通话中记录的回访任务' },
  { path: 'tasks.0.id', label: '第一条任务的 ID' },
  { path: 'tasks.0.phoneNumber', label: '第一条任务的回拨号码' },
  { path: 'tasks.0.message', label: '第一条任务的留言内容' },
  { path: 'tasks.0.status', label: '第一条任务的状态' },
  { path: 'tasks.0.createdAt', label: '第一条任务的记录时间' },
] as const



function validateBodyTemplate(template: string): string | null {
  if (!template.trim()) return null
  let out = ''
  let inString = false
  let escaped = false
  for (let i = 0; i < template.length; i += 1) {
    const char = template[i]
    if (escaped) { out += char; escaped = false; continue }
    if (inString && char === '\\') { out += char; escaped = true; continue }
    if (char === '"') { inString = !inString; out += char; continue }
    if (char !== '{') { out += char; continue }
    const end = template.indexOf('}', i + 1)
    const name = end === -1 ? '' : template.slice(i + 1, end).trim()
    if (!name || !/^[A-Za-z0-9_.-]+$/.test(name)) { out += char; continue }
    const root = name.split('.')[0]
    if (!['cdr', 'tasks', 'deliveryId', 'subscriptionId', 'revision', 'attempt'].includes(root)) {
      return `未知占位符 {${name}}`
    }
    out += inString ? 'x' : 'null'
    i = end
  }
  try { JSON.parse(out) } catch { return 'JSON 格式不正确（占位符替换后仍需是合法 JSON）' }
  return null
}

interface SubscriptionDraft {
  name: string
  url: string
  token: string
  clearToken: boolean
  isEnabled: boolean
  callTypes: (typeof CALL_TYPES)[number][]
  statuses: (typeof STATUSES)[number][]
  dids: string
  queueIds: string
  campaignIds: string
  containment: 'all' | 'true' | 'false'
  bodyTemplate: string
}

function draftFrom(subscription?: WebhookSubscription): SubscriptionDraft {
  const filter = subscription?.filter ?? {}
  return {
    name: subscription?.name ?? '',
    url: subscription?.url ?? '',
    token: '',
    clearToken: false,
    isEnabled: subscription?.isEnabled ?? true,
    callTypes: (filter.callType ?? []).filter((item): item is SubscriptionDraft['callTypes'][number] => (CALL_TYPES as readonly string[]).includes(item)),
    statuses: (filter.status ?? []).filter((item): item is SubscriptionDraft['statuses'][number] => (STATUSES as readonly string[]).includes(item)),
    dids: (filter.did ?? []).join(', '),
    queueIds: (filter.queueId ?? []).join(', '),
    campaignIds: (filter.campaignId ?? []).join(', '),
    containment: filter.isContained?.includes(true) ? 'true' : filter.isContained?.includes(false) ? 'false' : 'all',
    bodyTemplate: subscription?.bodyTemplate ?? '',
  }
}

function splitValues(value: string): string[] {
  return [...new Set(value.split(',').map((item) => item.trim()).filter(Boolean))]
}

function draftToWrite(draft: SubscriptionDraft): WebhookSubscriptionWrite {
  const filter: WebhookFilter = {}
  if (draft.callTypes.length > 0) filter.callType = draft.callTypes
  if (draft.statuses.length > 0) filter.status = draft.statuses
  const dids = splitValues(draft.dids)
  if (dids.length > 0) filter.did = dids
  const queueIds = splitValues(draft.queueIds)
  if (queueIds.length > 0) filter.queueId = queueIds
  const campaignIds = splitValues(draft.campaignIds)
  if (campaignIds.length > 0) filter.campaignId = campaignIds
  if (draft.containment !== 'all') filter.isContained = [draft.containment === 'true']
  const body: WebhookSubscriptionWrite = { name: draft.name.trim(), url: draft.url.trim(), filter, isEnabled: draft.isEnabled, bodyTemplate: draft.bodyTemplate }
  if (draft.clearToken) body.authToken = ''
  else if (draft.token.trim()) body.authToken = draft.token.trim()
  return body
}

function SubscriptionEditor({
  initial,
  error,
  isSaving,
  onCancel,
  onSubmit,
}: {
  initial?: WebhookSubscription
  error: unknown
  isSaving: boolean
  onCancel: () => void
  onSubmit: (draft: SubscriptionDraft) => void
}) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<SubscriptionDraft>(() => draftFrom(initial))
  const bodyRef = useRef<HTMLTextAreaElement>(null)
  const templateError = validateBodyTemplate(draft.bodyTemplate)
  const set = <K extends keyof SubscriptionDraft>(key: K, value: SubscriptionDraft[K]) =>
    setDraft((current) => ({ ...current, [key]: value }))
  const insertPlaceholder = (path: string) => {
    const element = bodyRef.current
    const placeholder = `{${path}}`
    if (!element) { set('bodyTemplate', `${draft.bodyTemplate}${placeholder}`); return }
    const start = element.selectionStart ?? draft.bodyTemplate.length
    const end = element.selectionEnd ?? start
    const next = `${draft.bodyTemplate.slice(0, start)}${placeholder}${draft.bodyTemplate.slice(end)}`
    set('bodyTemplate', next)
    requestAnimationFrame(() => {
      element.focus()
      element.setSelectionRange(start + placeholder.length, start + placeholder.length)
    })
  }
  const toggle = (key: 'callTypes' | 'statuses', value: string) =>
    setDraft((current) => {
      const list = current[key] as string[]
      const next = list.includes(value) ? list.filter((item) => item !== value) : [...list, value]
      return { ...current, [key]: next } as SubscriptionDraft
    })

  return (
    <section className="mb-4 rounded-md border bg-card p-4">
      <h2 className="mb-3 text-sm font-medium">{initial ? t('webhooks.editTitle') : t('webhooks.createTitle')}</h2>
      <form
        className="grid gap-3 md:grid-cols-2"
        onSubmit={(event) => { event.preventDefault(); if (!templateError) onSubmit(draft) }}
      >
        <label className="text-xs font-medium">
          {t('webhooks.name')}
          <Input className="mt-1" value={draft.name} maxLength={120} required
            onChange={(event) => set('name', event.target.value)} />
        </label>
        <label className="text-xs font-medium">
          {t('webhooks.url')}
          <Input className="mt-1 font-mono" type="url" value={draft.url} maxLength={2048} required
            placeholder="https://example.com/aicc/cdr"
            onChange={(event) => set('url', event.target.value)} />
        </label>
        <label className="text-xs font-medium md:col-span-2">
          {t('webhooks.authToken')}
          <Input className="mt-1 font-mono" type="password" value={draft.token}
            placeholder={initial?.hasAuthToken ? t('webhooks.tokenKeep') : t('webhooks.tokenOptional')}
            onChange={(event) => set('token', event.target.value)} />
          {initial?.hasAuthToken && (
            <span className="mt-1 flex items-center gap-2 font-normal text-muted-foreground">
              <input type="checkbox" checked={draft.clearToken}
                onChange={(event) => set('clearToken', event.target.checked)} />
              {t('webhooks.clearToken')}
            </span>
          )}
        </label>
        <div className="md:col-span-2">
          <label className="text-xs font-medium">
            {t('webhooks.bodyTemplate')}
            <textarea
              ref={bodyRef}
              className="mt-1 min-h-36 w-full rounded-md border border-input bg-background p-2 font-mono text-xs"
              value={draft.bodyTemplate}
              maxLength={65536}
              spellCheck={false}
              placeholder='留空使用固定 WebhookCdrDelivery。示例：{"callId":"{cdr.callId}","duration":{cdr.totalSec}}'
              onChange={(event) => set('bodyTemplate', event.target.value)}
            />
          </label>
          <p className="mt-1 text-xs text-muted-foreground">{t('webhooks.bodyTemplateHint')}</p>
          {templateError && <p className="mt-1 text-xs text-destructive">{templateError}</p>}
          <p className="mt-2 text-xs font-medium">{t('webhooks.insertPlaceholder')}</p>
          <div className="mt-1 max-h-32 overflow-y-auto rounded-md border border-border p-2">
            <div className="flex flex-wrap gap-1">
              {PAYLOAD_FIELDS.map((field) => (
                <button key={field.path} type="button"
                  className="rounded border border-border px-1.5 py-0.5 text-left font-mono text-[11px] hover:bg-muted"
                  title={field.label}
                  onClick={() => insertPlaceholder(field.path)}>
                  {`{${field.path}}`}
                </button>
              ))}
            </div>
          </div>
        </div>
        <fieldset className="md:col-span-2">
          <legend className="text-xs font-medium">{t('webhooks.callType')}</legend>
          <div className="mt-1 flex flex-wrap gap-3 text-xs">
            {CALL_TYPES.map((value) => (
              <label key={value} className="flex items-center gap-1">
                <input type="checkbox" checked={draft.callTypes.includes(value)}
                  onChange={() => toggle('callTypes', value)} />
                {t(`callTypes.${value}`)}
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset>
          <legend className="text-xs font-medium">{t('webhooks.status')}</legend>
          <div className="mt-1 flex flex-wrap gap-3 text-xs">
            {STATUSES.map((value) => (
              <label key={value} className="flex items-center gap-1">
                <input type="checkbox" checked={draft.statuses.includes(value)}
                  onChange={() => toggle('statuses', value)} />
                {t(`webhooks.cdrStatuses.${value}`)}
              </label>
            ))}
          </div>
        </fieldset>
        <label className="text-xs font-medium">
          {t('webhooks.containment')}
          <select className="mt-1 h-8 w-full rounded-md border border-input bg-background px-2 text-sm"
            value={draft.containment} onChange={(event) => set('containment', event.target.value as SubscriptionDraft['containment'])}>
            <option value="all">{t('webhooks.containmentAll')}</option>
            <option value="true">{t('webhooks.containmentTrue')}</option>
            <option value="false">{t('webhooks.containmentFalse')}</option>
          </select>
        </label>
        <label className="text-xs font-medium">
          {t('webhooks.dids')}
          <Input className="mt-1" value={draft.dids} placeholder="95001, 95002"
            onChange={(event) => set('dids', event.target.value)} />
        </label>
        <label className="text-xs font-medium">
          {t('webhooks.queueIds')}
          <Input className="mt-1 font-mono text-xs" value={draft.queueIds} placeholder={t('webhooks.idsHint')}
            onChange={(event) => set('queueIds', event.target.value)} />
        </label>
        <label className="text-xs font-medium">
          {t('webhooks.campaignIds')}
          <Input className="mt-1 font-mono text-xs" value={draft.campaignIds} placeholder={t('webhooks.idsHint')}
            onChange={(event) => set('campaignIds', event.target.value)} />
        </label>
        <label className="flex items-center gap-2 text-xs font-medium md:col-span-2">
          <input type="checkbox" checked={draft.isEnabled}
            onChange={(event) => set('isEnabled', event.target.checked)} />
          {t('webhooks.enabled')}
        </label>
        {error !== null && <p className="text-xs text-destructive md:col-span-2">{describeError(error, t)}</p>}
        <div className="flex gap-2 md:col-span-2">
          <Button type="submit" size="sm" disabled={isSaving}>{t('common.save')}</Button>
          <Button type="button" size="sm" variant="outline" onClick={onCancel}>{t('common.cancel')}</Button>
        </div>
      </form>
    </section>
  )
}

/** A subscription's recent attempts, newest first. */
function Deliveries({
  subscription,
  formatTime,
}: {
  subscription: WebhookSubscription
  formatTime: (at: string) => string
}) {
  const { t } = useTranslation()
  const { data, isPending, isError, error } = useWebhookDeliveries(subscription.subscriptionId)
  const rows = data?.items ?? []

  return (
    <section className="mt-6">
      <h2 className="mb-2 text-sm font-medium">
        {t('webhooks.deliveriesFor', { name: subscription.name })}
      </h2>
      <DataTable>
        <THead>
          <Th>{t('webhooks.at')}</Th>
          <Th>{t('webhooks.call')}</Th>
          <Th align="right">{t('webhooks.revision')}</Th>
          <Th>{t('webhooks.status')}</Th>
          <Th align="right">{t('webhooks.attempts')}</Th>
          <Th align="right">{t('webhooks.code')}</Th>
          <Th>{t('webhooks.lastError')}</Th>
        </THead>
        <TBody>
          {isPending && <TableMessage colSpan={7}>{t('common.loading')}</TableMessage>}
          {isError && <TableMessage colSpan={7}>{describeError(error, t)}</TableMessage>}
          {!isPending && !isError && rows.length === 0 && (
            <TableMessage colSpan={7}>{t('webhooks.noDeliveries')}</TableMessage>
          )}
          {rows.map((row) => (
            <Tr key={row.deliveryId}>
              <Td className="tabular text-muted-foreground">{formatTime(row.createdAt)}</Td>
              <Td className="font-mono text-xs">{shortId(row.callId)}</Td>
              <Td align="right" className="tabular">
                {row.revision}
              </Td>
              <Td>
                <DeliveryStatus row={row} />
              </Td>
              <Td align="right" className="tabular">
                {row.attemptCount}
              </Td>
              <Td align="right" className="tabular text-muted-foreground">
                {row.lastStatusCode ?? '—'}
              </Td>
              <Td className="text-xs text-muted-foreground">
                <CellText maxWidth="max-w-md" title={row.lastError || undefined}>
                  {row.lastError || '—'}
                </CellText>
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
    </section>
  )
}

/**
 * A dot and a word, which is how every other status on this platform reads
 * (the ledger's StatusCell). Colour lives in the state tokens rather than in a
 * palette class, so a status here and the same status on the CDR screen cannot
 * drift apart.
 */
const DELIVERY_COLOR: Record<string, string> = {
  DELIVERED: 'var(--state-available)',
  PENDING: 'var(--state-ringing)',
  FAILED: 'var(--state-breach)',
}

function Dot({ color }: { color: string }) {
  return <span className="size-2 rounded-full" style={{ backgroundColor: color }} />
}

function StateBadge({
  sub,
  enabled,
  paused,
}: {
  sub: WebhookSubscription
  enabled: string
  paused: string
}) {
  return (
    <span className="flex items-center justify-end gap-1.5 text-xs">
      <Dot color={sub.isEnabled ? 'var(--state-available)' : 'var(--state-offline)'} />
      {sub.isEnabled ? enabled : paused}
    </span>
  )
}

/**
 * FAILED is the one an operator is looking for: the retry schedule ran out and
 * that call was never told to this subscriber.
 */
function DeliveryStatus({ row }: { row: WebhookDelivery }) {
  const { t } = useTranslation()
  return (
    <span className="flex items-center gap-1.5 text-xs">
      <Dot color={DELIVERY_COLOR[row.status] ?? 'var(--state-offline)'} />
      {t(`webhooks.statuses.${row.status}`)}
    </span>
  )
}

/**
 * A filter in one line.
 *
 * The empty filter is every call, and saying so beats an empty cell: a blank
 * there reads as "misconfigured" when it is the commonest and most deliberate
 * setting there is.
 */
function describeFilter(filter: WebhookFilter, everyCall: string, translate: (key: string) => string): string {
  const parts: string[] = []
  const add = (key: string, values: readonly (string | boolean)[] | undefined) => {
    if (values && values.length > 0) parts.push(`${key}=${values.join(',')}`)
  }
  add('callType', filter.callType?.map((value) => translate(`callTypes.${value}`)))
  add('did', filter.did)
  add('status', filter.status?.map((value) => translate(`webhooks.cdrStatuses.${value}`)))
  add('queueId', filter.queueId?.map(shortId))
  add('isContained', filter.isContained?.map((value) => translate(value ? 'webhooks.containmentTrue' : 'webhooks.containmentFalse')))
  return parts.length > 0 ? parts.join(' · ') : everyCall
}

/** Ids are for recognising a row again, not for reading aloud. */
function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id
}
