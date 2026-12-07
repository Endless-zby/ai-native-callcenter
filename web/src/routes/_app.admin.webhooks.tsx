import { createFileRoute } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useMemo, useState } from 'react'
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
                  {describeFilter(sub.filter, t('webhooks.everyCall'))}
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
            {PAYLOAD_FIELDS.map((field) => <li key={field}>{field}</li>)}
          </ul>
        </div>
      </section>
    </div>
  )
}

const PAYLOAD_FIELDS = [
  'deliveryId', 'subscriptionId', 'revision', 'attempt',
  'cdr.callId', 'cdr.startedAt', 'cdr.answeredAt', 'cdr.endedAt',
  'cdr.callType', 'cdr.language', 'cdr.fromNumber', 'cdr.toNumber', 'cdr.did',
  'cdr.flowId', 'cdr.queueId', 'cdr.agentIds', 'cdr.primaryAgentId',
  'cdr.ringSec', 'cdr.botSec', 'cdr.queueWaitSec', 'cdr.talkSec', 'cdr.billSec', 'cdr.totalSec',
  'cdr.status', 'cdr.hangupCause', 'cdr.missedReason', 'cdr.disposition',
  'cdr.isContained', 'cdr.hasRecording', 'cdr.unbackedClaims', 'cdr.userData', 'cdr.tech',
  'cdr.legs', 'cdr.wrapUp', 'cdr.campaignId',
]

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
  const body: WebhookSubscriptionWrite = { name: draft.name.trim(), url: draft.url.trim(), filter, isEnabled: draft.isEnabled }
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
  const set = <K extends keyof SubscriptionDraft>(key: K, value: SubscriptionDraft[K]) =>
    setDraft((current) => ({ ...current, [key]: value }))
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
        onSubmit={(event) => { event.preventDefault(); onSubmit(draft) }}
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
        <fieldset className="md:col-span-2">
          <legend className="text-xs font-medium">{t('webhooks.callType')}</legend>
          <div className="mt-1 flex flex-wrap gap-3 text-xs">
            {CALL_TYPES.map((value) => (
              <label key={value} className="flex items-center gap-1">
                <input type="checkbox" checked={draft.callTypes.includes(value)}
                  onChange={() => toggle('callTypes', value)} />
                {value}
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
                {value}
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
function describeFilter(filter: WebhookFilter, everyCall: string): string {
  const parts: string[] = []
  const add = (key: string, values: readonly (string | boolean)[] | undefined) => {
    if (values && values.length > 0) parts.push(`${key}=${values.join(',')}`)
  }
  add('callType', filter.callType)
  add('did', filter.did)
  add('status', filter.status)
  add('queueId', filter.queueId?.map(shortId))
  add('isContained', filter.isContained)
  return parts.length > 0 ? parts.join(' · ') : everyCall
}

/** Ids are for recognising a row again, not for reading aloud. */
function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id
}
