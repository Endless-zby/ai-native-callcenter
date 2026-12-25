import { createFileRoute } from '@tanstack/react-router'
import { History, Pencil, Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { Field, Input, RecordDialog, Select, useRecordForm } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useDIDs, useQueues, type Queue } from '@/lib/catalog'
import { describeError, fieldErrorText } from '@/lib/errors'
import { useFlows, type Flow } from '@/lib/flows'
import { requireRole } from '@/lib/guards'
import {
  useScheduledTaskDeliveries,
  useScheduledTaskMutations,
  useScheduledTasks,
  type ScheduledTask,
  type ScheduledTaskChannel,
  type ScheduledTaskDshNotification,
  type ScheduledTaskType,
  type ScheduledTaskWindow,
} from '@/lib/scheduled-tasks'
import { formatDateTime } from '@/lib/utils'
import { ConfirmDelete } from '@/routes/_app.admin.extensions'

export const Route = createFileRoute('/_app/admin/scheduled-tasks')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: ScheduledTasksPage,
})

const channels: ScheduledTaskChannel[] = ['SMS', 'DSH_WORKBENCH', 'WEBHOOK']
const callChainChannels: ScheduledTaskChannel[] = ['SMS', 'DSH_WORKBENCH']
const MAX_SMS_CONTENT_LENGTH = 300
const defaultWindow: ScheduledTaskWindow = {
  timezone: 'Asia/Shanghai',
  startTime: '09:00',
  endTime: '18:00',
}

type TaskDraft = {
  taskId?: string
  name: string
  type: ScheduledTaskType
  flowId: string
  thresholdMinutes: string
  scanIntervalMinutes: string
  isEnabled: boolean
  window?: ScheduledTaskWindow
  channel: ScheduledTaskChannel
  channels: ScheduledTaskChannel[]
  recipients: string
  dshRecipients: string
  smsContent: string
  dshNotification: ScheduledTaskDshNotification
}

type FlowTarget = { flow: Flow; queues: Queue[] }

function taskDraft(task?: ScheduledTask, channel: ScheduledTaskChannel = 'SMS'): TaskDraft {
  const selected = task?.channels?.length ? task.channels : [task?.channel ?? channel]
  return {
    taskId: task?.taskId,
    name: task?.name ?? '',
    type: task?.type ?? 'BOT_QUEUE_UNAVAILABLE',
    flowId: task?.flowId ?? '',
    thresholdMinutes: String((task?.thresholdSec ?? 1800) / 60),
    scanIntervalMinutes: String((task?.scanIntervalSec ?? 300) / 60),
    isEnabled: task?.isEnabled ?? false,
    window: task?.window,
    channel: task?.channel ?? selected[0] ?? channel,
    channels: selected,
    recipients: task?.recipients.join(', ') ?? '',
    dshRecipients: task?.dshRecipients?.join(', ') ?? '',
    smsContent: task?.smsContent ?? '',
    dshNotification: task?.dshNotification ?? { targetType: 'USER' },
  }
}

function splitRecipients(value: string) {
  return value.split(/[,，\n]+/).map((entry) => entry.trim()).filter(Boolean)
}

function withTaskType(draft: TaskDraft, type: ScheduledTaskType): TaskDraft {
  if (draft.type === type) return draft
  if (type === 'CALL_CHAIN_MONITOR') {
    const selected = draft.channels.filter((channel) => channel === 'SMS' || channel === 'DSH_WORKBENCH')
    const nextChannels: ScheduledTaskChannel[] = selected.length > 0
      ? selected
      : [draft.channel === 'DSH_WORKBENCH' ? 'DSH_WORKBENCH' : 'SMS']
    const fromDSH = draft.type === 'BOT_QUEUE_UNAVAILABLE' && draft.channel === 'DSH_WORKBENCH'
    return {
      ...draft,
      type,
      channel: nextChannels[0],
      channels: nextChannels,
      window: undefined,
      recipients: fromDSH || draft.channel === 'WEBHOOK' ? '' : draft.recipients,
      dshRecipients: fromDSH && !draft.dshRecipients ? draft.recipients : draft.dshRecipients,
    }
  }
  const channel = draft.channels.includes(draft.channel) ? draft.channel : draft.channels[0] ?? 'SMS'
  return {
    ...draft,
    type,
    channel,
    channels: [channel],
    window: undefined,
    recipients: channel === 'DSH_WORKBENCH' ? draft.dshRecipients : draft.recipients,
  }
}

function ScheduledTasksPage() {
  const { t, i18n } = useTranslation()
  const tasks = useScheduledTasks()
  const flows = useFlows()
  const dids = useDIDs()
  const queues = useQueues()
  const { save, remove } = useScheduledTaskMutations()
  const [editing, setEditing] = useRecordForm<TaskDraft>(save)
  const [formError, setFormError] = useState<string>()
  const [selectedId, setSelectedId] = useState<string>()
  const rows = tasks.data?.items ?? []
  const selected = rows.find((task) => task.taskId === selectedId)
  const availableChannels = tasks.data?.availableChannels ?? []
  const catalogError = flows.error ?? dids.error ?? queues.error
  const canCreate = Boolean(tasks.data)
  const defaultChannel = availableChannels.includes('SMS')
    ? 'SMS'
    : availableChannels.find((channel) => channel !== 'WEBHOOK') ?? 'SMS'
  const queuesById = new Map(queues.data?.items.map((queue) => [queue.id, queue]))
  const queuesByFlow = new Map<string, Map<string, Queue>>()
  for (const did of dids.data?.items ?? []) {
    if (!did.isEnabled || !did.allowInbound || !did.flowId || !did.fallbackQueueId) continue
    const queue = queuesById.get(did.fallbackQueueId)
    if (!queue?.isEnabled) continue
    const flowQueues = queuesByFlow.get(did.flowId) ?? new Map<string, Queue>()
    flowQueues.set(queue.id, queue)
    queuesByFlow.set(did.flowId, flowQueues)
  }
  const eligibleTargets: FlowTarget[] = (flows.data?.items ?? []).flatMap((flow) => {
    const flowQueues = queuesByFlow.get(flow.flowId)
    if (!flowQueues) return []
    const targetQueues = [...flowQueues.values()].toSorted(
      (first, second) => first.displayName.localeCompare(second.displayName, i18n.language),
    )
    return [{ flow, queues: targetQueues }]
  })
  const formatAt = (at: string) => formatDateTime(at, i18n.language)

  function edit(draft: TaskDraft | null) {
    setFormError(undefined)
    setEditing(draft)
  }

  function submit(draft: TaskDraft) {
    const {
      taskId, thresholdMinutes, scanIntervalMinutes, recipients, dshRecipients,
      smsContent, dshNotification, ...fields
    } = draft
    const name = fields.name.trim()
    if (fields.type === 'CALL_CHAIN_MONITOR') {
      const selected = callChainChannels.filter((channel) => fields.channels.includes(channel))
      const destinations = splitRecipients(recipients)
      const dshDestinations = dshNotification.targetType === 'ALL' ? ['ALL'] : splitRecipients(dshRecipients)
      const intervalMinutes = Number(scanIntervalMinutes)
      if (selected.length === 0) {
        setFormError(t('scheduledTasks.channelsRequired'))
        return
      }
      if (!name || !Number.isFinite(intervalMinutes) || intervalMinutes < 1 || intervalMinutes > 1440) {
        setFormError(t('scheduledTasks.invalidCallChainTask'))
        return
      }
      if (selected.includes('SMS') && destinations.length === 0) {
        setFormError(t('scheduledTasks.requiredFieldsCallChain'))
        return
      }
      if (selected.includes('DSH_WORKBENCH')) {
        if (!/^[0-9]{1,40}$/.test(dshNotification.channelCode?.trim() ?? '')) {
          setFormError(t('errors.rules.INVALID_DSH_CHANNEL'))
          return
        }
        if (dshDestinations.length === 0) {
          setFormError(t('scheduledTasks.requiredFieldsCallChain'))
          return
        }
        if (dshNotification.targetType === 'USER' && dshDestinations.some((uid) => !/^[0-9]{1,60}$/.test(uid))) {
          setFormError(t('errors.rules.INVALID_DSH_UID'))
          return
        }
      }
      if (fields.isEnabled && selected.some((channel) => !availableChannels.includes(channel))) {
        setFormError(t('scheduledTasks.channelUnavailable'))
        return
      }
      setFormError(undefined)
      save.mutate(
        {
          taskId,
          task: {
            name,
            type: 'CALL_CHAIN_MONITOR',
            isEnabled: fields.isEnabled,
            channel: selected[0],
            channels: selected,
            scanIntervalSec: Math.round(intervalMinutes * 60),
            recipients: selected.includes('SMS') ? destinations : [],
            dshRecipients: selected.includes('DSH_WORKBENCH') ? dshDestinations : [],
            ...(selected.includes('DSH_WORKBENCH')
              ? {
                  dshNotification: {
                    targetType: dshNotification.targetType,
                    channelCode: dshNotification.channelCode?.trim(),
                  },
                }
              : {}),
          },
        },
        { onSuccess: () => edit(null) },
      )
      return
    }
    const thresholdSec = Math.round(Number(thresholdMinutes) * 60)
    const destinations = fields.channel === 'DSH_WORKBENCH' && dshNotification.targetType === 'ALL'
      ? ['ALL']
      : splitRecipients(recipients)
    if (!name || !fields.flowId || destinations.length === 0) {
      setFormError(t('scheduledTasks.requiredFields'))
      return
    }
    if (!eligibleTargets.some(({ flow }) => flow.flowId === fields.flowId)) {
      setFormError(t('scheduledTasks.eligibleFlowRequired'))
      return
    }
    if (fields.isEnabled && !availableChannels.includes(fields.channel)) {
      setFormError(t('scheduledTasks.channelUnavailable'))
      return
    }
    if (fields.channel === 'DSH_WORKBENCH') {
      if (!/^[0-9]{1,40}$/.test(dshNotification.channelCode?.trim() ?? '')) {
        setFormError(t('errors.rules.INVALID_DSH_CHANNEL'))
        return
      }
      if (dshNotification.targetType === 'USER' && destinations.some((uid) => !/^[0-9]{1,60}$/.test(uid))) {
        setFormError(t('errors.rules.INVALID_DSH_UID'))
        return
      }
    }
    const customContent = fields.channel === 'SMS' ? smsContent.trim() : ''
    if (Array.from(customContent).length > MAX_SMS_CONTENT_LENGTH) {
      setFormError(t('errors.rules.SMS_CONTENT_TOO_LONG'))
      return
    }
    setFormError(undefined)
    save.mutate(
      {
        taskId,
        task: {
          name,
          type: 'BOT_QUEUE_UNAVAILABLE',
          flowId: fields.flowId,
          thresholdSec,
          recipients: destinations,
          channel: fields.channel,
          isEnabled: fields.isEnabled,
          window: fields.window,
          ...(customContent ? { smsContent: customContent } : {}),
          ...(fields.channel === 'DSH_WORKBENCH'
            ? {
                dshNotification: {
                  ...dshNotification,
                  targetType: dshNotification.targetType,
                  channelCode: dshNotification.channelCode?.trim(),
                },
              }
            : {}),
        },
      },
      { onSuccess: () => edit(null) },
    )
  }

  return (
    <>
      <PageHeader
        title={t('nav.scheduledTasks')}
        description={t('scheduledTasks.description')}
        actions={
          <Button size="sm" disabled={!canCreate} onClick={() => edit(taskDraft(undefined, defaultChannel))}>
            <Plus />
            {t('scheduledTasks.add')}
          </Button>
        }
      />
      {(catalogError || remove.error) && (
        <p role="alert" className="mb-3 text-sm text-destructive">{describeError(catalogError ?? remove.error, t)}</p>
      )}
      <DataTable>
        <THead>
          <Th>{t('scheduledTasks.name')}</Th>
          <Th>{t('scheduledTasks.target')}</Th>
          <Th>{t('scheduledTasks.schedule')}</Th>
          <Th>{t('scheduledTasks.state')}</Th>
          <Th>{t('scheduledTasks.channel')}</Th>
          <Th align="right">{t('supervisor.actions')}</Th>
        </THead>
        <TBody>
          {tasks.isPending && <TableMessage colSpan={6}>{t('common.loading')}</TableMessage>}
          {tasks.isError && <TableMessage colSpan={6}>{describeError(tasks.error, t)}</TableMessage>}
          {tasks.isSuccess && rows.length === 0 && (
            <TableMessage colSpan={6}>{t('scheduledTasks.none')}</TableMessage>
          )}
          {rows.map((task) => {
            const flow = flows.data?.items.find((entry) => entry.flowId === task.flowId)
            const queueNames = task.queueIds.map((queueId) =>
              queuesById.get(queueId)?.displayName ?? t('scheduledTasks.missingQueue'),
            )
            const isCallChain = task.type === 'CALL_CHAIN_MONITOR'
            const taskChannels = task.channels.length ? task.channels : [task.channel]
            const scanIntervalSec = task.scanIntervalSec ?? 0
            const window = task.window
            const state = task.isEnabled ? task.status : 'DISABLED'
            return (
              <Tr key={task.taskId}>
                <Td className="py-1 font-medium">
                  <CellText maxWidth="max-w-48" minWidth="min-w-upto-24">{task.name}</CellText>
                  <CellText maxWidth="max-w-36" className="tabular text-xs font-normal text-muted-foreground">
                    {isCallChain ? t('scheduledTasks.types.CALL_CHAIN_MONITOR') : flow?.name ?? '—'}
                  </CellText>
                </Td>
                <Td>
                  <CellText maxWidth="max-w-44" minWidth="min-w-upto-20">
                    {isCallChain ? t('scheduledTasks.allCalls') : queueNames.join(', ') || '—'}
                  </CellText>
                </Td>
                <Td className="py-1 tabular">
                  {isCallChain ? (
                    <>
                      {scanIntervalSec > 0
                        ? (scanIntervalSec % 60 === 0
                            ? t('scheduledTasks.durationMin', { count: scanIntervalSec / 60 })
                            : t('scheduledTasks.durationSec', { count: scanIntervalSec }))
                        : '—'}
                      <CellText maxWidth="max-w-44" className="text-xs text-muted-foreground">
                        {t('scheduledTasks.incrementalScan')}
                      </CellText>
                    </>
                  ) : (
                    <>
                      {(task.thresholdSec ?? 0) % 60 === 0
                        ? t('scheduledTasks.durationMin', { count: (task.thresholdSec ?? 0) / 60 })
                        : t('scheduledTasks.durationSec', { count: task.thresholdSec ?? 0 })}
                      <CellText maxWidth="max-w-44" className="text-xs text-muted-foreground">
                        {window ? `${window.startTime}–${window.endTime} · ${window.timezone}` : t('scheduledTasks.allDay')}
                      </CellText>
                    </>
                  )}
                </Td>
                <Td className="py-1">
                  <Badge>{t(`scheduledTasks.status.${state}`)}</Badge>
                  {isCallChain && task.lastCheckedAt && (
                    <CellText maxWidth="max-w-48" className="tabular text-xs text-muted-foreground">
                      {t('scheduledTasks.lastScanned', { at: formatAt(task.lastCheckedAt) })}
                    </CellText>
                  )}
                  {!isCallChain && task.availableAgentCount !== undefined && (
                    <p className="text-xs text-muted-foreground">
                      {t('scheduledTasks.availableAgents', { count: task.availableAgentCount })}
                    </p>
                  )}
                  {!isCallChain && task.unavailableSinceAt && (
                    <CellText maxWidth="max-w-48" className="tabular text-xs text-muted-foreground">
                      {t('scheduledTasks.since', { at: formatAt(task.unavailableSinceAt) })}
                    </CellText>
                  )}
                </Td>
                <Td>
                  <CellText maxWidth="max-w-44" minWidth="min-w-upto-16">
                    {taskChannels.map((channel) => t(`scheduledTasks.channels.${channel}`)).join(', ')}
                  </CellText>
                </Td>
                <Td align="right">
                  <div className="flex justify-end gap-1">
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      title={t('scheduledTasks.history')}
                      aria-label={t('scheduledTasks.history')}
                      aria-expanded={selectedId === task.taskId}
                      onClick={() => setSelectedId(selectedId === task.taskId ? undefined : task.taskId)}
                    >
                      <History />
                    </Button>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      title={t('common.edit')}
                      aria-label={t('common.edit')}
                      disabled={!canCreate}
                      onClick={() => edit(taskDraft(task))}
                    >
                      <Pencil />
                    </Button>
                    <ConfirmDelete
                      label={t('scheduledTasks.confirmDelete', { name: task.name })}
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
        <TaskDeliveries
          key={selected.taskId}
          task={selected}
          availableChannels={availableChannels}
        />
      )}
      {editing && (
        <TaskDialog
          draft={editing}
          eligibleTargets={eligibleTargets}
          currentFlow={flows.data?.items.find((flow) => flow.flowId === editing.flowId)}
          availableChannels={availableChannels}
          error={save.error}
          formError={formError}
          isSaving={save.isPending}
          onChange={setEditing}
          onClose={() => edit(null)}
          onSubmit={() => submit(editing)}
        />
      )}
    </>
  )
}

function TaskDialog({
  draft, eligibleTargets, currentFlow, availableChannels, error, formError, isSaving, onChange, onClose, onSubmit,
}: {
  draft: TaskDraft
  eligibleTargets: FlowTarget[]
  currentFlow?: Flow
  availableChannels: ScheduledTaskChannel[]
  error: unknown
  formError?: string
  isSaving: boolean
  onChange: (next: TaskDraft) => void
  onClose: () => void
  onSubmit: () => void
}) {
  const { t } = useTranslation()
  const field = (name: string) => fieldErrorText(error, name, t)
  const target = eligibleTargets.find(({ flow }) => flow.flowId === draft.flowId)
  const window = draft.window
  const isCallChain = draft.type === 'CALL_CHAIN_MONITOR'
  const selectedChannels = draft.channels.length ? draft.channels : [draft.channel]
  const usesSMS = isCallChain ? selectedChannels.includes('SMS') : draft.channel === 'SMS'
  const usesDSH = isCallChain ? selectedChannels.includes('DSH_WORKBENCH') : draft.channel === 'DSH_WORKBENCH'
  const changeWindow = (fields: Partial<ScheduledTaskWindow>) =>
    onChange({ ...draft, window: { ...defaultWindow, ...draft.window, ...fields } })
  const toggleChannel = (channel: ScheduledTaskChannel) => {
    const next = draft.channels.includes(channel)
      ? draft.channels.filter((entry) => entry !== channel)
      : [...draft.channels, channel]
    const ordered = callChainChannels.filter((entry) => next.includes(entry))
    onChange({
      ...draft,
      channel: ordered[0] ?? 'SMS',
      channels: ordered,
      recipients: ordered.includes('SMS') ? draft.recipients : '',
      dshRecipients: ordered.includes('DSH_WORKBENCH') ? draft.dshRecipients : '',
    })
  }

  return (
    <RecordDialog
      open
      onOpenChange={(isOpen) => { if (!isOpen) onClose() }}
      title={t(draft.taskId ? 'scheduledTasks.edit' : 'scheduledTasks.add')}
      error={formError ?? (error ? describeError(error, t) : undefined)}
      isSaving={isSaving}
      onSubmit={onSubmit}
    >
      <Field label={t('scheduledTasks.name')} error={field('name')}>
        <Input required maxLength={80} value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value })} />
      </Field>
      <Field label={t('scheduledTasks.type')} error={field('type')}>
        <Select
          value={draft.type}
          disabled={Boolean(draft.taskId)}
          onChange={(type) => {
            if (type === 'BOT_QUEUE_UNAVAILABLE' || type === 'CALL_CHAIN_MONITOR') {
              onChange(withTaskType(draft, type))
            }
          }}
          options={(['BOT_QUEUE_UNAVAILABLE', 'CALL_CHAIN_MONITOR'] as const).map((type) => ({
            value: type, label: t(`scheduledTasks.types.${type}`),
          }))}
        />
      </Field>
      {!isCallChain && (
        <>
          <div className="grid grid-cols-2 gap-3">
            <Field label={t('scheduledTasks.threshold')} error={field('thresholdSec')}>
              <Input
                type="number" required min={1} max={1440} step="any"
                value={draft.thresholdMinutes}
                onChange={(event) => onChange({ ...draft, thresholdMinutes: event.target.value })}
              />
            </Field>
            <Field
              label={t('scheduledTasks.channel')}
              error={field('channel')}
              hint={!availableChannels.includes(draft.channel) ? t(`scheduledTasks.channelSetup.${draft.channel}`) : undefined}
            >
              <Select
                value={draft.channel}
                onChange={(channel) => {
                  const next = channels.find((option) => option === channel)
                  if (next) onChange({
                    ...draft, channel: next,
                    recipients: next === 'DSH_WORKBENCH' || draft.channel === 'DSH_WORKBENCH' ? '' : draft.recipients,
                  })
                }}
                options={channels.map((channel) => ({
                  value: channel,
                  label: availableChannels.includes(channel)
                    ? t(`scheduledTasks.channels.${channel}`)
                    : t('scheduledTasks.unconfiguredChannel', { channel: t(`scheduledTasks.channels.${channel}`) }),
                }))}
              />
            </Field>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <Field
              label={t('scheduledTasks.flow')}
              error={field('flowId')}
              hint={eligibleTargets.length === 0 || (draft.flowId && !target) ? t('scheduledTasks.eligibleFlowRequired') : undefined}
            >
              <Select
                value={draft.flowId}
                onChange={(flowId) => onChange({ ...draft, flowId })}
                options={[
                  { value: '', label: t('scheduledTasks.chooseFlow') },
                  ...(draft.flowId && !target
                    ? [{
                        value: draft.flowId,
                        label: currentFlow
                          ? t('scheduledTasks.unavailableFlow', { name: currentFlow.name })
                          : t('scheduledTasks.missingFlow'),
                        disabled: true,
                      }]
                    : []),
                  ...eligibleTargets.map(({ flow }) => ({ value: flow.flowId, label: flow.name })),
                ]}
              />
            </Field>
            <div className="min-w-0 space-y-1">
              <p className="text-sm font-medium">{t('scheduledTasks.fallbackQueues')}</p>
              <ul
                aria-label={t('scheduledTasks.fallbackQueues')}
                className="max-h-14 overflow-y-auto rounded-md border bg-card px-2 py-1 text-sm"
              >
                {target
                  ? target.queues.map((queue) => (
                    <li className="truncate" key={queue.id} title={queue.displayName}>{queue.displayName}</li>
                  ))
                  : <li className="text-muted-foreground">{t('scheduledTasks.noFallbackQueues')}</li>}
              </ul>
              <p className="text-xs text-muted-foreground">{t('scheduledTasks.fallbackQueuesHint')}</p>
            </div>
          </div>
        </>
      )}
      {isCallChain && (
        <>
          <Field label={t('scheduledTasks.scanInterval')} error={field('scanIntervalSec')} hint={t('scheduledTasks.scanIntervalHint')}>
            <Input
              type="number" required min={1} max={1440} step="any"
              value={draft.scanIntervalMinutes}
              onChange={(event) => onChange({ ...draft, scanIntervalMinutes: event.target.value })}
            />
          </Field>
          <fieldset className="space-y-1">
            <legend className="text-sm font-medium">{t('scheduledTasks.channel')}</legend>
            <div className="flex flex-wrap gap-3">
              {callChainChannels.map((channel) => (
                <label key={channel} className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={draft.channels.includes(channel)} onChange={() => toggleChannel(channel)} />
                  {t(`scheduledTasks.channels.${channel}`)}
                </label>
              ))}
            </div>
            {field('channels') || field('channel') ? (
              <p role="alert" className="text-xs" style={{ color: 'var(--state-breach)' }}>
                {field('channels') ?? field('channel')}
              </p>
            ) : null}
            {selectedChannels.some((channel) => !availableChannels.includes(channel)) && (
              <p className="text-xs text-muted-foreground">{t('scheduledTasks.channelUnavailable')}</p>
            )}
          </fieldset>
        </>
      )}
      {usesDSH && (
        <Field label={t('scheduledTasks.dshChannelCode')} hint={t('scheduledTasks.dshChannelHint')} error={field('dshNotification')}>
          <Input
            required inputMode="numeric" pattern="[0-9]{1,40}" maxLength={40}
            value={draft.dshNotification?.channelCode ?? ''}
            onChange={(event) => onChange({
              ...draft, dshNotification: { ...draft.dshNotification, channelCode: event.target.value },
            })}
          />
        </Field>
      )}
      {usesDSH && (
        <Field label={t('scheduledTasks.dshTargetType')} error={field('dshNotification')}>
          <Select
            value={draft.dshNotification?.targetType ?? 'USER'}
            onChange={(targetType) => {
              if (targetType === 'USER' || targetType === 'DEPARTMENT' || targetType === 'ALL') {
                onChange({
                  ...draft,
                  recipients: isCallChain ? draft.recipients : '',
                  dshRecipients: isCallChain ? '' : draft.dshRecipients,
                  dshNotification: { ...draft.dshNotification, targetType },
                })
              }
            }}
            options={(['USER', 'DEPARTMENT', 'ALL'] as const).map((targetType) => ({
              value: targetType, label: t(`scheduledTasks.dshTargets.${targetType}`),
            }))}
          />
        </Field>
      )}
      {usesDSH && draft.dshNotification?.targetType === 'ALL' ? (
        <p className="text-xs text-muted-foreground">{t('scheduledTasks.dshAllHint')}</p>
      ) : usesDSH ? (
        <Field
          label={t(draft.dshNotification?.targetType === 'DEPARTMENT'
            ? 'scheduledTasks.dshDepartments' : 'scheduledTasks.dshUserUids')}
          hint={t(`scheduledTasks.dshRecipientHints.${draft.dshNotification?.targetType ?? 'USER'}`)}
          error={field(isCallChain ? 'dshRecipients' : 'recipients')}
        >
          <Input
            required
            value={isCallChain ? draft.dshRecipients : draft.recipients}
            onChange={(event) => onChange(isCallChain
              ? { ...draft, dshRecipients: event.target.value }
              : { ...draft, recipients: event.target.value })}
          />
        </Field>
      ) : null}
      {usesDSH && !isCallChain && (
        <>
          <Field label={t('scheduledTasks.dshTitle')} error={field('dshNotification')}>
            <Input maxLength={200} value={draft.dshNotification?.title ?? ''} onChange={(event) => onChange({
              ...draft, dshNotification: { ...draft.dshNotification, title: event.target.value },
            })} />
          </Field>
          <Field label={t('scheduledTasks.dshText')} hint={t('scheduledTasks.dshContentHint')} error={field('dshNotification')}>
            <textarea
              rows={3}
              maxLength={2000}
              className="block w-full resize-none rounded-md border bg-card px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
              value={draft.dshNotification?.text ?? ''}
              onChange={(event) => onChange({
                ...draft, dshNotification: { ...draft.dshNotification, text: event.target.value },
              })}
            />
          </Field>
        </>
      )}
      {!isCallChain && !usesDSH && (
        <Field
          label={t('scheduledTasks.recipients')}
          hint={t(`scheduledTasks.recipientHints.${draft.channel}`)}
          error={field('recipients')}
        >
          <Input required value={draft.recipients} onChange={(event) => onChange({ ...draft, recipients: event.target.value })} />
        </Field>
      )}
      {isCallChain && usesSMS && (
        <Field
          label={t('scheduledTasks.smsRecipients')}
          hint={t('scheduledTasks.recipientHints.SMS')}
          error={field('recipients')}
        >
          <Input required value={draft.recipients} onChange={(event) => onChange({ ...draft, recipients: event.target.value })} />
        </Field>
      )}
      {isCallChain && usesDSH && (
        <p className="text-xs text-muted-foreground">{t('scheduledTasks.callChainContentHint')}</p>
      )}
      {!isCallChain && usesSMS && (
        <Field
          label={t('scheduledTasks.smsContent')}
          hint={t('scheduledTasks.smsContentHint', {
            used: Array.from(draft.smsContent.trim()).length,
            limit: MAX_SMS_CONTENT_LENGTH,
          })}
          error={field('smsContent')}
        >
          <textarea
            rows={2}
            className="block w-full resize-none rounded-md border bg-card px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
            value={draft.smsContent}
            onChange={(event) => onChange({ ...draft, smsContent: event.target.value })}
          />
        </Field>
      )}
      {!isCallChain && (
        <>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={Boolean(window)} onChange={(event) => onChange({ ...draft, window: event.target.checked ? defaultWindow : undefined })} />
            {t('scheduledTasks.limitHours')}
          </label>
          {window && (
            <div className="grid grid-cols-2 gap-3">
              <Field label={t('scheduledTasks.startTime')}>
                <Input type="time" required value={window.startTime} onChange={(event) => changeWindow({ startTime: event.target.value })} />
              </Field>
              <Field label={t('scheduledTasks.endTime')}>
                <Input type="time" required value={window.endTime} onChange={(event) => changeWindow({ endTime: event.target.value })} />
              </Field>
              <div className="col-span-2">
                <Field label={t('scheduledTasks.timezone')} error={field('window')} hint={t('scheduledTasks.windowHint')}>
                  <Input required maxLength={80} value={window.timezone} onChange={(event) => changeWindow({ timezone: event.target.value })} />
                </Field>
              </div>
            </div>
          )}
        </>
      )}
      <div>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={Boolean(draft.isEnabled)} onChange={(event) => onChange({ ...draft, isEnabled: event.target.checked })} />
          {t(isCallChain ? 'scheduledTasks.enableCallChain' : 'scheduledTasks.enable')}
        </label>
        <p className="mt-1 pl-5 text-xs text-muted-foreground">
          {t(isCallChain ? 'scheduledTasks.enableHintCallChain' : 'scheduledTasks.enableHint')}
        </p>
      </div>
    </RecordDialog>
  )
}

function TaskDeliveries({ task, availableChannels }: { task: ScheduledTask; availableChannels: ScheduledTaskChannel[] }) {
  const { t, i18n } = useTranslation()
  const deliveries = useScheduledTaskDeliveries(task.taskId)
  const { test } = useScheduledTaskMutations()
  const rows = deliveries.data?.items ?? []
  const isCallChain = task.type === 'CALL_CHAIN_MONITOR'
  const taskChannels = task.channels.length ? task.channels : [task.channel]
  const isChannelAvailable = taskChannels.every((channel) => availableChannels.includes(channel))
  const needsDSH = taskChannels.includes('DSH_WORKBENCH')
  const isTargetConfigured = !needsDSH || /^[0-9]{1,40}$/.test(task.dshNotification?.channelCode ?? '')
  return (
    <section className="mt-6 space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="wrap-anywhere text-sm font-medium">{t('scheduledTasks.historyFor', { name: task.name })}</h2>
          {task.lastCheckedAt && (
            <p className="tabular text-xs text-muted-foreground">
              {t(isCallChain ? 'scheduledTasks.lastScanned' : 'scheduledTasks.lastChecked', {
                at: formatDateTime(task.lastCheckedAt, i18n.language),
              })}
            </p>
          )}
        </div>
        <Button
          size="sm"
          variant="outline"
          disabled={!isChannelAvailable || !isTargetConfigured || test.isPending}
          title={!isChannelAvailable ? t('scheduledTasks.channelUnavailable') : !isTargetConfigured ? t('scheduledTasks.dshChannelRequired') : undefined}
          onClick={() => test.mutate(task.taskId)}
        >
          {t('scheduledTasks.test')}
        </Button>
      </div>
      {test.isSuccess && <p role="status" className="text-xs text-muted-foreground">{t('scheduledTasks.testQueued')}</p>}
      {!isTargetConfigured && <p role="status" className="text-xs text-muted-foreground">{t('scheduledTasks.dshChannelRequired')}</p>}
      {test.isError && <p role="alert" className="text-xs text-destructive">{describeError(test.error, t)}</p>}
      {isCallChain ? (
        <DataTable>
          <THead>
            <Th>{t('scheduledTasks.sentAt')}</Th>
            <Th>{t('scheduledTasks.channel')}</Th>
            <Th>{t('scheduledTasks.call')}</Th>
            <Th>{t('scheduledTasks.issue')}</Th>
            <Th>{t('scheduledTasks.state')}</Th>
          </THead>
          <TBody>
            {deliveries.isPending && <TableMessage colSpan={5}>{t('common.loading')}</TableMessage>}
            {deliveries.isError && <TableMessage colSpan={5}>{describeError(deliveries.error, t)}</TableMessage>}
            {deliveries.isSuccess && rows.length === 0 && (
              <TableMessage colSpan={5}>{t('scheduledTasks.noDeliveries')}</TableMessage>
            )}
            {rows.map((row) => (
              <Tr key={row.deliveryId}>
                <Td className="tabular text-xs">{formatDateTime(row.updatedAt, i18n.language)}</Td>
                <Td className="py-1">
                  {t(`scheduledTasks.channels.${row.channel}`)}
                  {row.isTest && <p className="text-xs text-muted-foreground">{t('scheduledTasks.testBadge')}</p>}
                  <CellText maxWidth="max-w-40" minWidth="min-w-upto-20" className="tabular text-xs text-muted-foreground">
                    {row.channel === 'DSH_WORKBENCH' && row.recipient === 'ALL'
                      ? t('scheduledTasks.dshTargets.ALL') : row.recipient}
                  </CellText>
                </Td>
                <Td className="py-1">
                  <CellText maxWidth="max-w-40" minWidth="min-w-upto-24" className="tabular">
                    {t('scheduledTasks.callDirection', {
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
                    <Badge>{t(`scheduledTasks.severity.${row.anomalySeverity}`)}</Badge>
                  )}
                  <CellText maxWidth="max-w-48" className="font-medium">{row.anomalyTitle || '—'}</CellText>
                  <CellText maxWidth="max-w-64" className="text-xs text-muted-foreground">{row.anomalySummary || '—'}</CellText>
                </Td>
                <Td className="py-1">
                  <Badge>{t(`scheduledTasks.deliveryStatus.${row.status}`)}</Badge>
                  {row.attempts > 0 && (
                    <p className="tabular text-xs text-muted-foreground">{t('scheduledTasks.attempts', { count: row.attempts })}</p>
                  )}
                  {row.lastError && (
                    <CellText maxWidth="max-w-48" className="text-xs text-muted-foreground">{row.lastError}</CellText>
                  )}
                </Td>
              </Tr>
            ))}
          </TBody>
        </DataTable>
      ) : (
        <DataTable>
          <THead>
            <Th>{t('scheduledTasks.sentAt')}</Th>
            <Th>{t('scheduledTasks.channel')}</Th>
            <Th>{t('scheduledTasks.recipients')}</Th>
            <Th>{t('scheduledTasks.state')}</Th>
            <Th>{t('scheduledTasks.lastError')}</Th>
          </THead>
          <TBody>
            {deliveries.isPending && <TableMessage colSpan={5}>{t('common.loading')}</TableMessage>}
            {deliveries.isError && <TableMessage colSpan={5}>{describeError(deliveries.error, t)}</TableMessage>}
            {deliveries.isSuccess && rows.length === 0 && (
              <TableMessage colSpan={5}>{t('scheduledTasks.noDeliveries')}</TableMessage>
            )}
            {rows.map((row) => (
              <Tr key={row.deliveryId}>
                <Td className="tabular text-xs">{formatDateTime(row.updatedAt, i18n.language)}</Td>
                <Td className="py-1">
                  {t(`scheduledTasks.channels.${row.channel}`)}
                  {row.isTest && <p className="text-xs text-muted-foreground">{t('scheduledTasks.testBadge')}</p>}
                </Td>
                <Td className="tabular"><CellText maxWidth="max-w-40" minWidth="min-w-upto-24">{
                  row.channel === 'DSH_WORKBENCH' && row.recipient === 'ALL'
                    ? t('scheduledTasks.dshTargets.ALL') : row.recipient
                }</CellText></Td>
                <Td className="py-1">
                  <Badge>{t(`scheduledTasks.deliveryStatus.${row.status}`)}</Badge>
                  {row.attempts > 0 && (
                    <p className="tabular text-xs text-muted-foreground">{t('scheduledTasks.attempts', { count: row.attempts })}</p>
                  )}
                </Td>
                <Td><CellText maxWidth="max-w-56">{row.lastError || '—'}</CellText></Td>
              </Tr>
            ))}
          </TBody>
        </DataTable>
      )}
    </section>
  )
}
