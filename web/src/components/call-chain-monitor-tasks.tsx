import { History, Pencil, Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Field, Input, RecordDialog, Select, useRecordForm } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  useCallChainMonitorDeliveries,
  useCallChainMonitorMutations,
  useCallChainMonitorTasks,
  type CallChainMonitorChannel,
  type CallChainMonitorDshNotification,
  type CallChainMonitorTask,
  type CallChainMonitorTaskWrite,
} from '@/lib/call-chain-monitor'
import { describeError, fieldErrorText } from '@/lib/errors'
import { formatDateTime } from '@/lib/utils'
import { ConfirmDelete } from '@/routes/_app.admin.extensions'

const allChannels: CallChainMonitorChannel[] = ['SMS', 'DSH_WORKBENCH']

type MonitorDraft = {
  taskId?: string
  name: string
  scanIntervalMinutes: string
  isEnabled: boolean
  channels: CallChainMonitorChannel[]
  anomalyCodes: string[]
  smsRecipients: string
  dshRecipients: string
  dshNotification: CallChainMonitorDshNotification
}

function monitorDraft(task?: CallChainMonitorTask, channel?: CallChainMonitorChannel): MonitorDraft {
  return {
    taskId: task?.taskId,
    name: task?.name ?? '',
    scanIntervalMinutes: String((task?.scanIntervalSec ?? 300) / 60),
    isEnabled: task?.isEnabled ?? false,
    channels: task?.channels ?? (channel ? [channel] : []),
    anomalyCodes: task?.anomalyCodes ?? [],
    smsRecipients: task?.smsRecipients.join(', ') ?? '',
    dshRecipients: task?.dshRecipients.join(', ') ?? '',
    dshNotification: task?.dshNotification ?? { targetType: 'USER', channelCode: '' },
  }
}

function splitRecipients(value: string) {
  return value.split(/[,，\n]+/).map((entry) => entry.trim()).filter(Boolean)
}

export function CallChainMonitorSection() {
  const { t, i18n } = useTranslation()
  const tasks = useCallChainMonitorTasks()
  const { save, remove } = useCallChainMonitorMutations()
  const [editing, setEditing] = useRecordForm<MonitorDraft>(save)
  const [formError, setFormError] = useState<string>()
  const [selectedId, setSelectedId] = useState<string>()
  const rows = tasks.data?.items ?? []
  const availableChannels = tasks.data?.availableChannels ?? []
  const availableAnomalyCodes = tasks.data?.availableAnomalyCodes ?? []
  const selected = rows.find((task) => task.taskId === selectedId)
  const canCreate = Boolean(tasks.data)
  const defaultChannel = availableChannels.includes('SMS') ? 'SMS' : availableChannels[0]
  const formatAt = (at: string) => formatDateTime(at, i18n.language)

  function edit(draft: MonitorDraft | null) {
    setFormError(undefined)
    setEditing(draft)
  }

  function submit(draft: MonitorDraft) {
    const name = draft.name.trim()
    const interval = Number(draft.scanIntervalMinutes)
    const channels = allChannels.filter((channel) => draft.channels.includes(channel))
    const smsRecipients = splitRecipients(draft.smsRecipients)
    const dshRecipients = draft.dshNotification.targetType === 'ALL'
      ? ['ALL']
      : splitRecipients(draft.dshRecipients)
    if (!name) {
      setFormError(t('callChainMonitor.requiredFields'))
      return
    }
    if (channels.length === 0) {
      setFormError(t('callChainMonitor.channelsRequired'))
      return
    }
    if (!Number.isFinite(interval) || interval < 1 || interval > 1440) {
      setFormError(t('callChainMonitor.invalidInterval'))
      return
    }
    if (channels.includes('SMS') && smsRecipients.length === 0) {
      setFormError(t('callChainMonitor.requiredFields'))
      return
    }
    if (channels.includes('DSH_WORKBENCH')) {
      if (!/^[0-9]{1,40}$/.test(draft.dshNotification.channelCode.trim())) {
        setFormError(t('errors.rules.INVALID_DSH_CHANNEL'))
        return
      }
      if (dshRecipients.length === 0) {
        setFormError(t('callChainMonitor.requiredFields'))
        return
      }
      if (draft.dshNotification.targetType === 'USER' && dshRecipients.some((uid) => !/^[0-9]{1,60}$/.test(uid))) {
        setFormError(t('errors.rules.INVALID_DSH_UID'))
        return
      }
    }
    if (draft.isEnabled && channels.some((channel) => !availableChannels.includes(channel))) {
      setFormError(t('callChainMonitor.channelUnavailable'))
      return
    }
    setFormError(undefined)
    const task: CallChainMonitorTaskWrite = {
      name,
      scanIntervalSec: Math.round(interval * 60),
      isEnabled: draft.isEnabled,
      channels,
      anomalyCodes: draft.anomalyCodes,
      smsRecipients: channels.includes('SMS') ? smsRecipients : [],
      dshRecipients: channels.includes('DSH_WORKBENCH') ? dshRecipients : [],
      ...(channels.includes('DSH_WORKBENCH')
        ? {
            dshNotification: {
              targetType: draft.dshNotification.targetType,
              channelCode: draft.dshNotification.channelCode.trim(),
            },
          }
        : {}),
    }
    save.mutate({ taskId: draft.taskId, task }, { onSuccess: () => edit(null) })
  }

  return (
    <section className="mt-10 space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-base font-medium">{t('callChainMonitor.title')}</h2>
          <p className="text-xs text-muted-foreground">{t('callChainMonitor.description')}</p>
        </div>
        <Button size="sm" disabled={!canCreate} onClick={() => edit(monitorDraft(undefined, defaultChannel))}>
          <Plus />
          {t('callChainMonitor.add')}
        </Button>
      </div>
      {remove.error && (
        <p role="alert" className="text-sm text-destructive">{describeError(remove.error, t)}</p>
      )}
      <DataTable>
        <THead>
          <Th>{t('callChainMonitor.name')}</Th>
          <Th>{t('callChainMonitor.scanInterval')}</Th>
          <Th>{t('callChainMonitor.channel')}</Th>
          <Th>{t('callChainMonitor.anomalyTypes')}</Th>
          <Th>{t('callChainMonitor.recipients')}</Th>
          <Th>{t('callChainMonitor.state')}</Th>
          <Th align="right">{t('supervisor.actions')}</Th>
        </THead>
        <TBody>
          {tasks.isPending && <TableMessage colSpan={7}>{t('common.loading')}</TableMessage>}
          {tasks.isError && <TableMessage colSpan={7}>{describeError(tasks.error, t)}</TableMessage>}
          {tasks.isSuccess && rows.length === 0 && (
            <TableMessage colSpan={7}>{t('callChainMonitor.noTasks')}</TableMessage>
          )}
          {rows.map((task) => {
            const status = task.isEnabled ? task.status : 'DISABLED'
            const recipients = [
              ...(task.channels.includes('SMS')
                ? [t('callChainMonitor.smsCount', { total: task.smsRecipients.length })]
                : []),
              ...(task.channels.includes('DSH_WORKBENCH')
                ? [task.dshNotification?.targetType === 'ALL'
                    ? t('callChainMonitor.dshAll')
                    : t('callChainMonitor.dshCount', { total: task.dshRecipients.length })]
                : []),
            ]
            return (
              <Tr key={task.taskId}>
                <Td className="py-1 font-medium">
                  <CellText maxWidth="max-w-48" minWidth="min-w-upto-24">{task.name}</CellText>
                </Td>
                <Td className="tabular">
                  {task.scanIntervalSec % 60 === 0
                    ? t('scheduledTasks.durationMin', { count: task.scanIntervalSec / 60 })
                    : t('scheduledTasks.durationSec', { count: task.scanIntervalSec })}
                </Td>
                <Td>
                  <CellText maxWidth="max-w-40">
                    {task.channels.map((channel) => t(`callChainMonitor.channels.${channel}`)).join(', ')}
                  </CellText>
                </Td>
                <Td>
                  <CellText maxWidth="max-w-44">
                    {task.anomalyCodes.length === 0
                      ? t('callChainMonitor.allAnomalyTypes')
                      : task.anomalyCodes.map((code) => t(`callChain.codes.${code}`, { defaultValue: code })).join(', ')}
                  </CellText>
                </Td>
                <Td><CellText maxWidth="max-w-40">{recipients.join(' · ') || '—'}</CellText></Td>
                <Td className="py-1">
                  <Badge>{t(`callChainMonitor.status.${status}`)}</Badge>
                  {task.lastScannedAt && (
                    <CellText maxWidth="max-w-48" className="tabular text-xs text-muted-foreground">
                      {t('callChainMonitor.lastScanned', { at: formatAt(task.lastScannedAt) })}
                    </CellText>
                  )}
                </Td>
                <Td align="right">
                  <div className="flex justify-end gap-1">
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      title={t('callChainMonitor.history')}
                      aria-label={t('callChainMonitor.history')}
                      aria-expanded={selectedId === task.taskId}
                      onClick={() => setSelectedId(selectedId === task.taskId ? undefined : task.taskId)}
                    >
                      <History />
                    </Button>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      title={t('common.edit')}
                      aria-label={t('callChainMonitor.edit')}
                      disabled={!canCreate}
                      onClick={() => edit(monitorDraft(task))}
                    >
                      <Pencil />
                    </Button>
                    <ConfirmDelete
                      label={t('callChainMonitor.confirmDelete', { name: task.name })}
                      onConfirm={() => remove.mutate(task.taskId)}
                    />
                  </div>
                </Td>
              </Tr>
            )
          })}
        </TBody>
      </DataTable>
      {selected && (
        <MonitorDeliveries
          key={selected.taskId}
          task={selected}
          availableChannels={availableChannels}
        />
      )}
      {editing && (
        <MonitorDialog
          draft={editing}
          availableChannels={availableChannels}
          availableAnomalyCodes={availableAnomalyCodes}
          error={save.error}
          formError={formError}
          isSaving={save.isPending}
          onChange={setEditing}
          onClose={() => edit(null)}
          onSubmit={() => submit(editing)}
        />
      )}
    </section>
  )
}

function MonitorDialog({
  draft, availableChannels, availableAnomalyCodes, error, formError, isSaving, onChange, onClose, onSubmit,
}: {
  draft: MonitorDraft
  availableChannels: CallChainMonitorChannel[]
  availableAnomalyCodes: string[]
  error: unknown
  formError?: string
  isSaving: boolean
  onChange: (next: MonitorDraft) => void
  onClose: () => void
  onSubmit: () => void
}) {
  const { t } = useTranslation()
  const field = (name: string) => fieldErrorText(error, name, t)
  const usesSMS = draft.channels.includes('SMS')
  const usesDSH = draft.channels.includes('DSH_WORKBENCH')
  const anomalyOptions = [...new Set([...availableAnomalyCodes, ...draft.anomalyCodes])].toSorted()

  const toggleChannel = (channel: CallChainMonitorChannel) => {
    const next = draft.channels.includes(channel)
      ? draft.channels.filter((entry) => entry !== channel)
      : [...draft.channels, channel]
    const ordered = allChannels.filter((entry) => next.includes(entry))
    onChange({
      ...draft,
      channels: ordered,
      smsRecipients: ordered.includes('SMS') ? draft.smsRecipients : '',
      dshRecipients: ordered.includes('DSH_WORKBENCH') ? draft.dshRecipients : '',
    })
  }

  const toggleAnomalyCode = (code: string) => {
    const anomalyCodes = draft.anomalyCodes.includes(code)
      ? draft.anomalyCodes.filter((entry) => entry !== code)
      : [...draft.anomalyCodes, code]
    onChange({ ...draft, anomalyCodes })
  }

  return (
    <RecordDialog
      open
      onOpenChange={(isOpen) => { if (!isOpen) onClose() }}
      title={t(draft.taskId ? 'callChainMonitor.edit' : 'callChainMonitor.add')}
      error={formError ?? (error ? describeError(error, t) : undefined)}
      isSaving={isSaving}
      onSubmit={onSubmit}
    >
      <Field label={t('callChainMonitor.name')} error={field('name')}>
        <Input required maxLength={80} value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value })} />
      </Field>
      <Field label={t('callChainMonitor.scanInterval')} error={field('scanIntervalSec')} hint={t('callChainMonitor.scanIntervalHint')}>
        <Input
          type="number" required min={1} max={1440} step="any"
          value={draft.scanIntervalMinutes}
          onChange={(event) => onChange({ ...draft, scanIntervalMinutes: event.target.value })}
        />
      </Field>
      <fieldset className="space-y-1">
        <legend className="text-sm font-medium">{t('callChainMonitor.channel')}</legend>
        <div className="flex flex-wrap gap-3">
          {allChannels.map((channel) => (
            <label key={channel} className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={draft.channels.includes(channel)} onChange={() => toggleChannel(channel)} />
              {t(`callChainMonitor.channels.${channel}`)}
            </label>
          ))}
        </div>
        {field('channels') ? (
          <p role="alert" className="text-xs" style={{ color: 'var(--state-breach)' }}>{field('channels')}</p>
        ) : null}
        {draft.channels.some((channel) => !availableChannels.includes(channel)) && (
          <p className="text-xs text-muted-foreground">{t('callChainMonitor.channelUnavailable')}</p>
        )}
      </fieldset>
      <fieldset className="space-y-1">
        <legend className="text-sm font-medium">{t('callChainMonitor.anomalyTypes')}</legend>
        <p className="text-xs text-muted-foreground">{t('callChainMonitor.anomalyTypesHint')}</p>
        <div className="max-h-40 space-y-1 overflow-y-auto rounded-md border bg-card px-2 py-1.5">
          <label className="flex items-center gap-2 text-sm font-medium">
            <input
              type="checkbox"
              checked={draft.anomalyCodes.length === 0}
              onChange={() => onChange({ ...draft, anomalyCodes: [] })}
            />
            {t('callChainMonitor.allAnomalyTypes')}
          </label>
          {anomalyOptions.map((code) => (
            <label key={code} className="flex items-start gap-2 text-sm">
              <input
                type="checkbox"
                className="mt-1"
                checked={draft.anomalyCodes.includes(code)}
                onChange={() => toggleAnomalyCode(code)}
              />
              <span className="wrap-anywhere">{t(`callChain.codes.${code}`, { defaultValue: code })}</span>
            </label>
          ))}
        </div>
        {field('anomalyCodes') ? (
          <p role="alert" className="text-xs" style={{ color: 'var(--state-breach)' }}>{field('anomalyCodes')}</p>
        ) : null}
      </fieldset>
      {usesSMS && (
        <Field label={t('callChainMonitor.smsRecipients')} hint={t('callChainMonitor.smsHint')} error={field('smsRecipients')}>
          <Input required value={draft.smsRecipients} onChange={(event) => onChange({ ...draft, smsRecipients: event.target.value })} />
        </Field>
      )}
      {usesDSH && (
        <>
          <Field label={t('callChainMonitor.dshChannelCode')} hint={t('callChainMonitor.dshChannelHint')} error={field('dshNotification')}>
            <Input
              required
              value={draft.dshNotification.channelCode}
              onChange={(event) => onChange({
                ...draft,
                dshNotification: { ...draft.dshNotification, channelCode: event.target.value },
              })}
            />
          </Field>
          <Field label={t('callChainMonitor.dshTargetType')} error={field('dshNotification')}>
            <Select
              value={draft.dshNotification.targetType}
              onChange={(targetType) => {
                if (targetType === 'USER' || targetType === 'DEPARTMENT' || targetType === 'ALL') {
                  onChange({
                    ...draft,
                    dshRecipients: '',
                    dshNotification: { ...draft.dshNotification, targetType },
                  })
                }
              }}
              options={(['USER', 'DEPARTMENT', 'ALL'] as const).map((targetType) => ({
                value: targetType, label: t(`callChainMonitor.dshTargets.${targetType}`),
              }))}
            />
          </Field>
          {draft.dshNotification.targetType === 'ALL' ? (
            <p className="text-xs text-muted-foreground">{t('callChainMonitor.dshAllHint')}</p>
          ) : (
            <Field
              label={t(draft.dshNotification.targetType === 'DEPARTMENT'
                ? 'callChainMonitor.dshDepartments' : 'callChainMonitor.dshUserUids')}
              hint={t(draft.dshNotification.targetType === 'DEPARTMENT'
                ? 'callChainMonitor.dshDepartmentHint' : 'callChainMonitor.dshUserHint')}
              error={field('dshRecipients')}
            >
              <Input
                required
                value={draft.dshRecipients}
                onChange={(event) => onChange({ ...draft, dshRecipients: event.target.value })}
              />
            </Field>
          )}
        </>
      )}
      <p className="text-xs text-muted-foreground">{t('callChainMonitor.contentHint')}</p>
      <div>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={draft.isEnabled} onChange={(event) => onChange({ ...draft, isEnabled: event.target.checked })} />
          {t('callChainMonitor.enable')}
        </label>
        <p className="mt-1 pl-5 text-xs text-muted-foreground">{t('callChainMonitor.enableHint')}</p>
      </div>
    </RecordDialog>
  )
}

function MonitorDeliveries({
  task, availableChannels,
}: {
  task: CallChainMonitorTask
  availableChannels: CallChainMonitorChannel[]
}) {
  const { t, i18n } = useTranslation()
  const deliveries = useCallChainMonitorDeliveries(task.taskId)
  const { test } = useCallChainMonitorMutations()
  const rows = deliveries.data?.items ?? []
  const isChannelAvailable = task.channels.every((channel) => availableChannels.includes(channel))
  const needsDSH = task.channels.includes('DSH_WORKBENCH')
  const isTargetConfigured = !needsDSH || /^[0-9]{1,40}$/.test(task.dshNotification?.channelCode ?? '')

  return (
    <section className="mt-4 space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="wrap-anywhere text-sm font-medium">{t('callChainMonitor.historyFor', { name: task.name })}</h3>
          {task.lastScannedAt && (
            <p className="tabular text-xs text-muted-foreground">
              {t('callChainMonitor.lastScanned', { at: formatDateTime(task.lastScannedAt, i18n.language) })}
            </p>
          )}
        </div>
        <Button
          size="sm"
          variant="outline"
          disabled={!isChannelAvailable || !isTargetConfigured || test.isPending}
          title={!isChannelAvailable
            ? t('callChainMonitor.channelUnavailable')
            : !isTargetConfigured ? t('callChainMonitor.dshChannelRequired') : undefined}
          onClick={() => test.mutate(task.taskId)}
        >
          {t('callChainMonitor.test')}
        </Button>
      </div>
      {test.isSuccess && <p role="status" className="text-xs text-muted-foreground">{t('callChainMonitor.testQueued')}</p>}
      {!isTargetConfigured && <p role="status" className="text-xs text-muted-foreground">{t('callChainMonitor.dshChannelRequired')}</p>}
      {test.isError && <p role="alert" className="text-xs text-destructive">{describeError(test.error, t)}</p>}
      <DataTable>
        <THead>
          <Th>{t('callChainMonitor.sentAt')}</Th>
          <Th>{t('callChainMonitor.channel')}</Th>
          <Th>{t('callChainMonitor.call')}</Th>
          <Th>{t('callChainMonitor.issue')}</Th>
          <Th>{t('callChainMonitor.state')}</Th>
        </THead>
        <TBody>
          {deliveries.isPending && <TableMessage colSpan={5}>{t('common.loading')}</TableMessage>}
          {deliveries.isError && <TableMessage colSpan={5}>{describeError(deliveries.error, t)}</TableMessage>}
          {deliveries.isSuccess && rows.length === 0 && (
            <TableMessage colSpan={5}>{t('callChainMonitor.noDeliveries')}</TableMessage>
          )}
          {rows.map((row) => (
            <Tr key={row.deliveryId}>
              <Td className="tabular text-xs">{formatDateTime(row.updatedAt, i18n.language)}</Td>
              <Td className="py-1">
                {t(`callChainMonitor.channels.${row.channel}`)}
                {row.isTest && <p className="text-xs text-muted-foreground">{t('callChainMonitor.testBadge')}</p>}
                <CellText maxWidth="max-w-40" minWidth="min-w-upto-20" className="tabular text-xs text-muted-foreground">
                  {row.channel === 'DSH_WORKBENCH' && row.recipient === 'ALL'
                    ? t('callChainMonitor.dshTargets.ALL') : row.recipient}
                </CellText>
              </Td>
              <Td className="py-1">
                <CellText maxWidth="max-w-40" minWidth="min-w-upto-24" className="tabular">
                  {t('callChainMonitor.callDirection', {
                    caller: row.fromNumber || '—',
                    callee: row.toNumber || '—',
                  })}
                </CellText>
                <CellText maxWidth="max-w-48" className="tabular text-xs text-muted-foreground">
                  {row.callId ?? '—'}
                </CellText>
              </Td>
              <Td className="py-1">
                {row.anomalySeverity && (
                  <Badge>{t(`callChainMonitor.severity.${row.anomalySeverity}`)}</Badge>
                )}
                <CellText maxWidth="max-w-48" className="font-medium">{row.anomalyTitle || '—'}</CellText>
                <CellText maxWidth="max-w-64" className="text-xs text-muted-foreground">{row.anomalySummary || '—'}</CellText>
              </Td>
              <Td className="py-1">
                <Badge>{t(`callChainMonitor.deliveryStatus.${row.status}`)}</Badge>
                {row.attempts > 0 && (
                  <p className="tabular text-xs text-muted-foreground">{t('callChainMonitor.attempts', { count: row.attempts })}</p>
                )}
                {row.lastError && (
                  <CellText maxWidth="max-w-48" className="text-xs text-muted-foreground">{row.lastError}</CellText>
                )}
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
    </section>
  )
}
