import { createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useEffect, useRef, useState } from 'react'
import { Pencil, PlugZap, Plus, Trash2 } from 'lucide-react'
import { CartesianGrid, Legend, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'

import { PageHeader } from '@/components/page-header'
import { Field, Input, RecordDialog } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { describeError, fieldErrorText } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { useEventListener } from '@/lib/use-event-stream'
import { DEFAULT_MODEL_ID, MODEL_VENDORS, voicesFor } from '@/lib/model-catalog'
import {
  useModelAccounts,
  useModelConfigMutations,
  useModelSettings,
  useModelTpmEvents,
  useModelUsageHistory,
  type ModelAccount,
  type ModelAccountTestResult,
  type ModelAccountUsageHistory,
  type ModelSettings,
} from '@/lib/model-config'

export const Route = createFileRoute('/_app/admin/model-accounts')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: ModelAccountsPage,
})

// Usage is sampled by the server every two seconds. Keep two hours of
// samples, then downsample for the chart so the live page stays responsive.
const USAGE_WINDOW_MS = 2 * 60 * 60 * 1000
const MAX_USAGE_SAMPLES = 3600
const MAX_CHART_POINTS = 360

interface AccountDraft {
  id?: string
  name: string
  apiKey: string
  endpoint: string
  isEnabled: boolean
  weight: number
  priority: number
  tpmLimit: number
  sessionLimit: number
}

interface SettingsDraft {
  model: string
  voice: string
  turnType: 'server_vad' | 'smart_turn' | 'smart_turn_v2'
  threshold: string
  silenceMs: string
  enableSearch: boolean
  strategy: string
  temperature: string
}

const emptyAccount: AccountDraft = {
  name: '',
  apiKey: '',
  endpoint: '',
  isEnabled: true,
  weight: 1,
  priority: 0,
  tpmLimit: 100000,
  sessionLimit: 60,
}

function ModelAccountsPage() {
  const { t, i18n } = useTranslation()
  const accounts = useModelAccounts()
  const settings = useModelSettings()
  const mutations = useModelConfigMutations()
  const [editing, setEditing] = useState<AccountDraft | null>(null)
  const [deleting, setDeleting] = useState<ModelAccount | null>(null)
  const [testResult, setTestResult] = useState<{ name: string; result: ModelAccountTestResult } | null>(null)
  const [draft, setDraft] = useState<SettingsDraft | null>(null)
  const [samples, setSamples] = useState<UsageSample[]>([])
  const [eventPage, setEventPage] = useState(1)
  const tpmEvents = useModelTpmEvents(eventPage)
  const usageHistory = useModelUsageHistory()
  const seeded = useRef(false)

  useEffect(() => {
    if (!settings.data) return
    setDraft(settingsDraftFrom(settings.data))
  }, [settings.data])

  const rows = accounts.data?.items ?? []
  useEffect(() => {
    if (!accounts.data || seeded.current) return
    seeded.current = true
    setSamples((previous) => previous.length > 0 ? previous : [{
      at: Date.now(),
      accounts: accounts.data.items.map((account) => usageFromAccount(account)),
    }])
  }, [accounts.data])

  useEventListener('MODEL_ACCOUNT_USAGE', (event) => {
    const payload = event.payload as UsagePayload | undefined
    if (!payload?.accounts) return
    const now = payload.sampledAt ? Date.parse(payload.sampledAt) : Date.now()
    setSamples((previous) =>
      [...previous, { at: now, accounts: payload.accounts ?? [] }]
        .filter((sample) => sample.at >= now - USAGE_WINDOW_MS)
        .slice(-MAX_USAGE_SAMPLES),
    )
  })

  useEffect(() => {
    if (!usageHistory.data) return
    setSamples(usageSamplesFromHistory(usageHistory.data))
  }, [usageHistory.data])

  const chartAccounts = samples.at(-1)?.accounts ?? []
  const liveUsage = new Map(chartAccounts.map((account) => [account.accountId, account]))
  const saving = mutations.createAccount.isPending || mutations.updateAccount.isPending
  const saveError = mutations.createAccount.isError
    ? mutations.createAccount.error
    : mutations.updateAccount.isError
      ? mutations.updateAccount.error
      : null
  const timeFormat = new Intl.DateTimeFormat(i18n.language, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })

  const saveAccount = () => {
    if (!editing || !draftAccountValid(editing)) return
    if (editing.id) {
      mutations.updateAccount.mutate(
        {
          id: editing.id,
          name: editing.name.trim(),
          apiKey: editing.apiKey.trim() || undefined,
          endpoint: editing.endpoint.trim(),
          isEnabled: editing.isEnabled,
          weight: editing.weight,
          priority: editing.priority,
          tpmLimit: editing.tpmLimit,
          sessionLimit: editing.sessionLimit,
        },
        { onSuccess: () => setEditing(null) },
      )
    } else {
      mutations.createAccount.mutate(
        {
          name: editing.name.trim(),
          apiKey: editing.apiKey.trim(),
          endpoint: editing.endpoint.trim(),
          isEnabled: editing.isEnabled,
          weight: editing.weight,
          priority: editing.priority,
          tpmLimit: editing.tpmLimit,
          sessionLimit: editing.sessionLimit,
        },
        { onSuccess: () => setEditing(null) },
      )
    }
  }

  const saveSettings = () => {
    if (!draft) return
    mutations.updateSettings.mutate(
      {
        provider: 'qwen',
        model: draft.model,
        voice: draft.voice,
        turnDetection: {
          type: draft.turnType,
          threshold: draft.threshold === '' ? undefined : Number(draft.threshold),
          silenceMs: draft.turnType === 'server_vad' && draft.silenceMs !== '' ? Number(draft.silenceMs) : undefined,
        },
        enableSearch: draft.enableSearch,
        strategy: draft.strategy as 'round_robin' | 'least_tpm',
        temperature: draft.temperature === '' ? undefined : Number(draft.temperature),
      },
    )
  }

  const test = (account: ModelAccount) => {
    setTestResult(null)
    mutations.testAccount.mutate(account.id, {
      onSuccess: (result) => setTestResult({ name: account.name, result }),
    })
  }

  return (
    <>
      <PageHeader
        title={t('modelAccounts.title')}
        description={t('modelAccounts.description')}
        actions={
          <Button size="sm" onClick={() => setEditing({ ...emptyAccount })}>
            <Plus className="mr-1 size-4" />
            {t('modelAccounts.add')}
          </Button>
        }
      />

      {testResult && (
        <p className={`mb-3 text-xs ${testResult.result.ok ? 'text-muted-foreground' : 'text-destructive'}`}>
          {testResult.name}: {testResult.result.ok
            ? t('modelAccounts.testOk', { ms: testResult.result.latencyMs })
            : testResult.result.message || t('modelAccounts.testFailed')}
        </p>
      )}
      {mutations.testAccount.isError && (
        <p className="mb-3 text-xs text-destructive">{describeError(mutations.testAccount.error, t)}</p>
      )}

      <UsageCharts accounts={chartAccounts} samples={samples} />

      <DataTable>
        <THead>
          <Th>{t('modelAccounts.name')}</Th>
          <Th>{t('modelAccounts.key')}</Th>
          <Th>{t('modelAccounts.status')}</Th>
          <Th>{t('modelAccounts.weight')}</Th>
          <Th>{t('modelAccounts.limits')}</Th>
          <Th>{t('modelAccounts.lastTest')}</Th>
          <Th align="right">{t('supervisor.actions')}</Th>
        </THead>
        <TBody>
          {accounts.isPending && <TableMessage colSpan={7}>{t('common.loading')}</TableMessage>}
          {accounts.isError && <TableMessage colSpan={7}>{describeError(accounts.error, t)}</TableMessage>}
          {!accounts.isPending && !accounts.isError && rows.length === 0 && (
            <TableMessage colSpan={7}>{t('modelAccounts.none')}</TableMessage>
          )}
          {rows.map((account) => (
            <Tr key={account.id}>
              <Td className="font-medium">
                <CellText maxWidth="max-w-56" minWidth="min-w-upto-24">{account.name}</CellText>
              </Td>
              <Td className="font-mono text-xs text-muted-foreground">{account.keyHint}</Td>
              <Td>
                {account.isEnabled ? t('modelAccounts.enabled') : t('modelAccounts.disabled')}
              </Td>
              <Td className="tabular">{account.weight}</Td>
              <Td className="text-xs text-muted-foreground">
                TPM {(liveUsage.get(account.id)?.tpmUsed ?? account.tpmUsed ?? 0).toLocaleString()} / {account.tpmLimit.toLocaleString()}
                {' · '}{liveUsage.get(account.id)?.sessionStarts ?? account.sessionStarts ?? 0} / {account.sessionLimit} {t('modelAccounts.perMin')}
                <span className="block">
                  {t('modelAccounts.active', { count: liveUsage.get(account.id)?.activeSessions ?? account.activeSessions ?? 0 })}
                </span>
                {(account.detectedTpmLimit ?? 0) > 0 ? (
                  <span className="block">{t('modelAccounts.detected', { tpm: (account.detectedTpmLimit ?? 0).toLocaleString(), sessions: account.detectedSessionLimit ?? 0 })}</span>
                ) : (
                  <span className="block text-destructive">{t('modelAccounts.detectedMissing')}</span>
                )}
              </Td>
              <Td className="text-xs text-muted-foreground">
                {account.lastTestAt
                  ? `${account.lastTestOk ? 'OK' : 'FAIL'} · ${timeFormat.format(new Date(account.lastTestAt))}`
                  : t('modelAccounts.neverTested')}
              </Td>
              <Td align="right">
                <div className="flex justify-end gap-1">
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title={t('modelAccounts.test')}
                    disabled={mutations.testAccount.isPending}
                    onClick={() => test(account)}
                  >
                    <PlugZap className="size-4" />
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title={t('common.edit')}
                    onClick={() => setEditing({
                      id: account.id,
                      name: account.name,
                      apiKey: '',
                      endpoint: account.endpoint ?? '',
                      isEnabled: account.isEnabled,
                      weight: account.weight,
                      priority: account.priority,
                      tpmLimit: account.tpmLimit,
                      sessionLimit: account.sessionLimit,
                    })}
                  >
                    <Pencil className="size-4" />
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title={t('common.delete')}
                    onClick={() => setDeleting(account)}
                  >
                    <Trash2 className="size-4" />
                  </Button>
                </div>
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>

      <section className="mt-6 w-full rounded-md border bg-card p-4">
        <h2 className="text-sm font-medium">{t('modelAccounts.defaultsTitle')}</h2>
        <p className="mt-1 text-xs text-muted-foreground">{t('modelAccounts.defaultsHint')}</p>
        {settings.isPending && <p className="mt-3 text-xs text-muted-foreground">{t('common.loading')}</p>}
        {settings.isError && <p className="mt-3 text-xs text-muted-foreground">{describeError(settings.error, t)}</p>}
        {draft && (
          <div className="mt-4 grid gap-3 md:grid-cols-2">
            <Field label={t('modelAccounts.model')}>
              <select
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={draft.model}
                onChange={(event) => {
                  const model = event.target.value
                  const voices = voicesFor(model || DEFAULT_MODEL_ID)
                  setDraft({
                    ...draft,
                    model,
                    voice: voices.some((voice) => voice.id === draft.voice) ? draft.voice : '',
                  })
                }}
              >
                <option value="">{MODEL_VENDORS[0].models[0].displayName}</option>
                {MODEL_VENDORS[0].models.map((model) => (
                  <option key={model.id} value={model.id}>{model.displayName}</option>
                ))}
              </select>
            </Field>
            <Field label={t('modelAccounts.voice')}>
              <select
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={draft.voice}
                onChange={(event) => setDraft({ ...draft, voice: event.target.value })}
              >
                <option value="">—</option>
                {voicesFor(draft.model || DEFAULT_MODEL_ID).map((voice) => (
                  <option key={voice.id} value={voice.id}>{voice.name} · {voice.id}</option>
                ))}
              </select>
            </Field>
            <Field label={t('modelAccounts.turnDetection')}>
              <select
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={draft.turnType}
                onChange={(event) => setDraft({ ...draft, turnType: event.target.value as SettingsDraft['turnType'] })}
              >
                <option value="server_vad">server_vad</option>
                <option value="smart_turn">smart_turn</option>
                <option value="smart_turn_v2">smart_turn_v2</option>
              </select>
            </Field>
            <Field label={t('modelAccounts.temperature')}>
              <Input
                type="number" min={0} max={1.99} step={0.1}
                value={draft.temperature}
                onChange={(event) => setDraft({ ...draft, temperature: event.target.value })}
              />
            </Field>
            {draft.turnType === 'server_vad' && (
              <>
                <Field label={t('modelAccounts.threshold')}>
                  <Input
                    type="number" min={-1} max={1} step={0.05}
                    value={draft.threshold}
                    onChange={(event) => setDraft({ ...draft, threshold: event.target.value })}
                  />
                </Field>
                <Field label={t('modelAccounts.silenceMs')}>
                  <Input
                    type="number" min={200} max={6000} step={50}
                    value={draft.silenceMs}
                    onChange={(event) => setDraft({ ...draft, silenceMs: event.target.value })}
                  />
                </Field>
              </>
            )}
            <Field label={t('modelAccounts.search')}>
              <select
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={draft.enableSearch ? 'on' : 'off'}
                onChange={(event) => setDraft({ ...draft, enableSearch: event.target.value === 'on' })}
              >
                <option value="on">{t('modelAccounts.on')}</option>
                <option value="off">{t('modelAccounts.off')}</option>
              </select>
            </Field>
            <Field label={t('modelAccounts.strategy')}>
              <select
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={draft.strategy}
                onChange={(event) => setDraft({ ...draft, strategy: event.target.value })}
              >
                <option value="round_robin">{t('modelAccounts.roundRobin')}</option>
                <option value="weighted_round_robin" disabled>{t('modelAccounts.unimplemented', { name: t('modelAccounts.weightedRoundRobin') })}</option>
                <option value="least_active" disabled>{t('modelAccounts.unimplemented', { name: t('modelAccounts.leastActive') })}</option>
                <option value="least_tpm">{t('modelAccounts.leastTpm')}</option>
                <option value="priority_failover" disabled>{t('modelAccounts.unimplemented', { name: t('modelAccounts.priorityFailover') })}</option>
              </select>
            </Field>
          </div>
        )}
        <div className="mt-4">
          <Button size="sm" onClick={saveSettings} disabled={!draft || mutations.updateSettings.isPending}>
            {mutations.updateSettings.isPending ? t('common.saving') : t('common.save')}
          </Button>
          {mutations.updateSettings.isError && (
            <p className="mt-2 text-xs text-destructive">{describeError(mutations.updateSettings.error, t)}</p>
          )}
        </div>
      </section>

      <section className="mt-6 w-full rounded-md border bg-card p-4">
        <div className="flex items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-medium">{t('modelAccounts.tpmEventsTitle')}</h2>
            <p className="mt-1 text-xs text-muted-foreground">{t('modelAccounts.tpmEventsHint')}</p>
          </div>
          <Button size="sm" variant="ghost" onClick={() => void tpmEvents.refetch()}>
            {t('modelAccounts.refresh')}
          </Button>
        </div>
        <DataTable>
          <THead>
            <Th>{t('modelAccounts.occurredAt')}</Th>
            <Th>{t('modelAccounts.account')}</Th>
            <Th>{t('modelAccounts.reason')}</Th>
            <Th>{t('modelAccounts.call')}</Th>
            <Th>{t('modelAccounts.tpm')}</Th>
            <Th>{t('modelAccounts.tokens')}</Th>
          </THead>
          <TBody>
            {tpmEvents.isPending && <TableMessage colSpan={6}>{t('common.loading')}</TableMessage>}
            {tpmEvents.isError && <TableMessage colSpan={6}>{describeError(tpmEvents.error, t)}</TableMessage>}
            {!tpmEvents.isPending && !tpmEvents.isError && (tpmEvents.data?.items.length ?? 0) === 0 && (
              <TableMessage colSpan={6}>{t('modelAccounts.tpmEventsEmpty')}</TableMessage>
            )}
            {tpmEvents.data?.items.map((event) => (
              <Tr key={event.id}>
                <Td className="text-xs text-muted-foreground">{timeFormat.format(new Date(event.occurredAt))}</Td>
                <Td>
                  <div className="font-medium">{event.accountName || event.accountId || '—'}</div>
                  <div className="font-mono text-xs text-muted-foreground">{event.keyHint || '—'}</div>
                </Td>
                <Td className="text-xs">
                  {event.reason === 'PROVIDER_QUOTA_EXCEEDED'
                    ? t('modelAccounts.reasonProviderQuota')
                    : event.reason === 'NO_ACCOUNT_QUOTA'
                      ? t('modelAccounts.reasonNoQuota')
                      : t('modelAccounts.reasonAccountLimit')}
                </Td>
                <Td className="text-xs text-muted-foreground">
                  <div className="font-mono">{event.callId || '—'}</div>
                  <div>{event.flowSlug || '—'} · {event.did || '—'}</div>
                </Td>
                <Td className="tabular text-xs">
                  {event.reason === 'PROVIDER_QUOTA_EXCEEDED'
                    ? '—'
                    : `${event.tpmUsed.toLocaleString()} / ${event.tpmLimit.toLocaleString()}`}
                </Td>
                <Td className="tabular text-xs">
                  {event.reason === 'PROVIDER_QUOTA_EXCEEDED' ? '—' : event.tokens.toLocaleString()}
                </Td>
              </Tr>
            ))}
          </TBody>
        </DataTable>
        <div className="mt-3 flex items-center justify-between gap-2 text-xs text-muted-foreground">
          <span>{t('modelAccounts.pageOf', { page: tpmEvents.data?.page ?? eventPage, pages: Math.max(1, Math.ceil((tpmEvents.data?.total ?? 0) / 10)) })}</span>
          <div className="flex gap-2">
            <Button size="sm" variant="outline" disabled={eventPage <= 1} onClick={() => setEventPage((page) => Math.max(1, page - 1))}>
              {t('common.previous')}
            </Button>
            <Button size="sm" variant="outline" disabled={eventPage >= Math.max(1, Math.ceil((tpmEvents.data?.total ?? 0) / 10))} onClick={() => setEventPage((page) => page + 1)}>
              {t('common.next')}
            </Button>
          </div>
        </div>
      </section>

      <RecordDialog
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open) {
            setEditing(null)
            mutations.createAccount.reset()
            mutations.updateAccount.reset()
          }
        }}
        title={editing?.id ? t('modelAccounts.edit') : t('modelAccounts.add')}
        submitLabel={t('common.save')}
        isSaving={saving}
        error={saveError ? <p className="text-xs text-destructive">{describeError(saveError, t)}</p> : undefined}
        onSubmit={saveAccount}
      >
        {editing && (
          <div className="grid gap-3">
            <Field label={t('modelAccounts.name')} error={fieldErrorText(saveError, 'name', t)}>
              <Input value={editing.name} onChange={(event) => setEditing({ ...editing, name: event.target.value })} maxLength={120} />
            </Field>
            <Field label={t('modelAccounts.apiKey')} error={fieldErrorText(saveError, 'apiKey', t)}>
              <Input
                type="password"
                autoComplete="new-password"
                value={editing.apiKey}
                placeholder={editing.id ? t('modelAccounts.keyKeep') : 'sk-...'}
                onChange={(event) => setEditing({ ...editing, apiKey: event.target.value })}
              />
            </Field>
            <Field label={t('modelAccounts.endpoint')}>
              <Input value={editing.endpoint} placeholder={t('modelAccounts.endpointHint')} onChange={(event) => setEditing({ ...editing, endpoint: event.target.value })} />
            </Field>
            <p className="text-xs text-muted-foreground">{t('modelAccounts.limitHint')}</p>
            <div className="grid grid-cols-2 gap-3">
              <Field label={t('modelAccounts.weight')}>
                <Input type="number" min={0} value={editing.weight} onChange={(event) => setEditing({ ...editing, weight: Number(event.target.value) })} />
              </Field>
              <Field label={t('modelAccounts.priority')}>
                <Input type="number" value={editing.priority} onChange={(event) => setEditing({ ...editing, priority: Number(event.target.value) })} />
              </Field>
              <Field label={t('modelAccounts.tpm')}>
                <Input type="number" min={0} value={editing.tpmLimit} onChange={(event) => setEditing({ ...editing, tpmLimit: Number(event.target.value) })} />
              </Field>
              <Field label={t('modelAccounts.sessionLimit')}>
                <Input type="number" min={0} value={editing.sessionLimit} onChange={(event) => setEditing({ ...editing, sessionLimit: Number(event.target.value) })} />
              </Field>
            </div>
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={editing.isEnabled} onChange={(event) => setEditing({ ...editing, isEnabled: event.target.checked })} />
              {t('modelAccounts.enabled')}
            </label>
          </div>
        )}
      </RecordDialog>

      <RecordDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t('modelAccounts.deleteTitle', { name: deleting?.name ?? '' })}
        submitLabel={t('common.delete')}
        isSaving={mutations.deleteAccount.isPending}
        error={mutations.deleteAccount.isError ? <p className="text-xs text-destructive">{describeError(mutations.deleteAccount.error, t)}</p> : undefined}
        onSubmit={() => {
          if (deleting) mutations.deleteAccount.mutate(deleting.id, { onSuccess: () => setDeleting(null) })
        }}
      >
        <p className="text-sm text-muted-foreground">{t('modelAccounts.deleteHint')}</p>
      </RecordDialog>
    </>
  )
}

interface UsageAccount {
  accountId: string
  name: string
  keyHint: string
  tpmUsed: number
  tpmLimit: number
  activeSessions: number
  sessionStarts: number
}

interface UsageSample {
  at: number
  accounts: UsageAccount[]
}

interface UsagePayload {
  sampledAt?: string
  accounts?: UsageAccount[]
}

function usageSamplesFromHistory(history: ModelAccountUsageHistory): UsageSample[] {
  return history.samples.map((sample) => ({
    at: Date.parse(sample.sampledAt),
    accounts: sample.accounts.map((account) => ({
      accountId: account.accountId,
      name: account.name,
      keyHint: account.keyHint,
      tpmUsed: account.tpmUsed,
      tpmLimit: account.tpmLimit,
      activeSessions: account.activeSessions,
      sessionStarts: account.sessionStarts,
    })),
  }))
}

function usageFromAccount(account: ModelAccount): UsageAccount {
  return {
    accountId: account.id,
    name: account.name,
    keyHint: account.keyHint,
    tpmUsed: account.tpmUsed ?? 0,
    tpmLimit: account.tpmLimit,
    activeSessions: account.activeSessions ?? 0,
    sessionStarts: account.sessionStarts ?? 0,
  }
}

const USAGE_COLORS = ['#2563eb', '#f97316', '#16a34a', '#dc2626', '#7c3aed', '#0891b2', '#db2777', '#65a30d', '#b45309', '#475569']

function chartSamples(samples: UsageSample[]): UsageSample[] {
  if (samples.length <= MAX_CHART_POINTS) return samples
  const stride = Math.ceil(samples.length / MAX_CHART_POINTS)
  const sampled = samples.filter((_, index) => index % stride === 0)
  const last = samples.at(-1)
  if (last && sampled.at(-1) !== last) sampled.push(last)
  return sampled
}

function UsageCharts({ accounts, samples }: { accounts: UsageAccount[]; samples: UsageSample[] }) {
  const { t } = useTranslation()
  if (samples.length === 0) {
    return <p className="mb-4 text-xs text-muted-foreground">{t('modelAccounts.usageEmpty')}</p>
  }
  const data = chartSamples(samples).map((sample) => {
    const row: Record<string, number> = { at: sample.at }
    for (const account of sample.accounts) {
      row[account.accountId] = account.tpmUsed
      row[`${account.accountId}:rpm`] = account.activeSessions
    }
    return row
  })
  const time = (value: number) => new Date(value).toLocaleTimeString()
  return (
    <div className="mb-4 grid gap-4 lg:grid-cols-2">
      <UsageChart
        title={t('modelAccounts.tpmChart')}
        data={data}
        accounts={accounts}
        dataKeySuffix=""
        time={time}
        formatValue={(value) => value.toLocaleString()}
      />
      <UsageChart
        title={t('modelAccounts.rpmChart')}
        data={data}
        accounts={accounts}
        dataKeySuffix=":rpm"
        time={time}
        formatValue={(value) => String(value)}
      />
    </div>
  )
}

function UsageChart({
  title,
  data,
  accounts,
  dataKeySuffix,
  time,
  formatValue,
}: {
  title: string
  data: Array<Record<string, number>>
  accounts: UsageAccount[]
  dataKeySuffix: string
  time: (value: number) => string
  formatValue: (value: number) => string
}) {
  return (
    <section className="rounded-md border bg-card p-4">
      <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">{title}</h2>
      <div className="h-56 w-full">
        <ResponsiveContainer width="100%" height="100%">
          <LineChart data={data} margin={{ top: 4, right: 12, bottom: 0, left: 0 }}>
            <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" />
            <XAxis dataKey="at" tickFormatter={time} minTickGap={32} tick={{ fontSize: 11 }} />
            <YAxis tick={{ fontSize: 11 }} tickFormatter={formatValue} width={72} />
            <Tooltip
              labelFormatter={(value) => time(Number(value))}
              formatter={(value, name) => [formatValue(Number(value)), accounts.find((account) => account.accountId === name)?.name ?? String(name)]}
            />
            <Legend formatter={(value) => accounts.find((account) => account.accountId === value)?.name ?? String(value)} />
            {accounts.map((account, index) => (
              <Line
                key={account.accountId}
                type="monotoneX"
                dataKey={`${account.accountId}${dataKeySuffix}`}
                name={account.accountId}
                stroke={USAGE_COLORS[index % USAGE_COLORS.length]}
                strokeWidth={2.5}
                dot={false}
                isAnimationActive
                animationDuration={1200}
                animationEasing="ease-in-out"
                connectNulls
              />
            ))}
          </LineChart>
        </ResponsiveContainer>
      </div>
    </section>
  )
}

function draftAccountValid(draft: AccountDraft): boolean {
  return draft.name.trim().length > 0 && (draft.id !== undefined || draft.apiKey.trim().length > 0)
}

function settingsDraftFrom(settings: ModelSettings): SettingsDraft {
  return {
    model: settings.model,
    voice: settings.voice,
    turnType: settings.turnDetection.type,
    threshold: settings.turnDetection.threshold == null ? '' : String(settings.turnDetection.threshold),
    silenceMs: settings.turnDetection.silenceMs == null ? '' : String(settings.turnDetection.silenceMs),
    enableSearch: settings.enableSearch,
    strategy: settings.strategy,
    temperature: settings.temperature == null ? '' : String(settings.temperature),
  }
}
