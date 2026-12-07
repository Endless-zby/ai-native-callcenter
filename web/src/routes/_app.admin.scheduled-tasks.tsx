import { createFileRoute } from '@tanstack/react-router'
import { History, Pencil, Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { Field, Input, RecordDialog, Select, useRecordForm } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useDIDs, useQueues, type DID, type Queue } from '@/lib/catalog'
import { describeError, fieldErrorText } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import {
  useScheduledTaskDeliveries,
  useScheduledTaskMutations,
  useScheduledTasks,
  type ScheduledTask,
  type ScheduledTaskChannel,
  type ScheduledTaskWindow,
  type ScheduledTaskWrite,
} from '@/lib/scheduled-tasks'
import { formatDateTime } from '@/lib/utils'
import { ConfirmDelete } from '@/routes/_app.admin.extensions'

export const Route = createFileRoute('/_app/admin/scheduled-tasks')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: ScheduledTasksPage,
})

const channels: ScheduledTaskChannel[] = ['SMS', 'WEBHOOK']
const defaultWindow: ScheduledTaskWindow = {
  timezone: 'Asia/Shanghai',
  startTime: '09:00',
  endTime: '18:00',
}

type TaskDraft = Omit<ScheduledTaskWrite, 'type' | 'thresholdSec' | 'recipients'> & {
  taskId?: string
  thresholdMinutes: string
  recipients: string
}

function taskDraft(task?: ScheduledTask, channel: ScheduledTaskChannel = 'SMS'): TaskDraft {
  return {
    taskId: task?.taskId,
    name: task?.name ?? '',
    didId: task?.didId ?? '',
    queueId: task?.queueId ?? '',
    thresholdMinutes: String((task?.thresholdSec ?? 1800) / 60),
    isEnabled: task?.isEnabled ?? false,
    window: task?.window,
    channel: task?.channel ?? channel,
    recipients: task?.recipients.join(', ') ?? '',
  }
}

function ScheduledTasksPage() {
  const { t, i18n } = useTranslation()
  const tasks = useScheduledTasks()
  const dids = useDIDs()
  const queues = useQueues()
  const { save, remove } = useScheduledTaskMutations()
  const [editing, setEditing] = useRecordForm<TaskDraft>(save)
  const [formError, setFormError] = useState<string>()
  const [selectedId, setSelectedId] = useState<string>()
  const rows = tasks.data?.items ?? []
  const selected = rows.find((task) => task.taskId === selectedId)
  const availableChannels = tasks.data?.availableChannels ?? []
  const catalogError = dids.error ?? queues.error
  const canCreate = Boolean(tasks.data && dids.data && queues.data)
  const formatAt = (at: string) => formatDateTime(at, i18n.language)

  function edit(draft: TaskDraft | null) {
    setFormError(undefined)
    setEditing(draft)
  }

  function submit(draft: TaskDraft) {
    const { taskId, thresholdMinutes, recipients, ...fields } = draft
    const thresholdSec = Math.round(Number(thresholdMinutes) * 60)
    const destinations = recipients.split(/[,，\n]+/).map((value) => value.trim()).filter(Boolean)
    if (!fields.name.trim() || !fields.didId || !fields.queueId || destinations.length === 0) {
      setFormError(t('scheduledTasks.requiredFields'))
      return
    }
    if (fields.isEnabled && !availableChannels.includes(fields.channel)) {
      setFormError(t('scheduledTasks.channelUnavailable'))
      return
    }
    setFormError(undefined)
    save.mutate(
      { taskId, task: { ...fields, type: 'BOT_QUEUE_UNAVAILABLE', thresholdSec, recipients: destinations } },
      { onSuccess: () => edit(null) },
    )
  }

  return (
    <>
      <PageHeader
        title={t('nav.scheduledTasks')}
        description={t('scheduledTasks.description')}
        actions={
          <Button size="sm" disabled={!canCreate} onClick={() => edit(taskDraft(undefined, availableChannels[0]))}>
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
          <Th>{t('scheduledTasks.queue')}</Th>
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
            const did = dids.data?.items.find((number) => number.id === task.didId)
            const queue = queues.data?.items.find((entry) => entry.id === task.queueId)
            const window = task.window
            const state = task.isEnabled ? task.status : 'DISABLED'
            return (
              <Tr key={task.taskId}>
                <Td className="py-1 font-medium">
                  <CellText maxWidth="max-w-48" minWidth="min-w-upto-24">{task.name}</CellText>
                  <CellText maxWidth="max-w-36" className="tabular text-xs font-normal text-muted-foreground">
                    {did?.number ?? '—'}
                  </CellText>
                </Td>
                <Td><CellText maxWidth="max-w-44" minWidth="min-w-upto-20">{queue?.displayName ?? '—'}</CellText></Td>
                <Td className="py-1 tabular">
                  {task.thresholdSec % 60 === 0
                    ? t('scheduledTasks.durationMin', { count: task.thresholdSec / 60 })
                    : t('scheduledTasks.durationSec', { count: task.thresholdSec })}
                  <CellText maxWidth="max-w-44" className="text-xs text-muted-foreground">
                    {window ? `${window.startTime}–${window.endTime} · ${window.timezone}` : t('scheduledTasks.allDay')}
                  </CellText>
                </Td>
                <Td className="py-1">
                  <Badge>{t(`scheduledTasks.status.${state}`)}</Badge>
                  {task.availableAgentCount !== undefined && (
                    <p className="text-xs text-muted-foreground">
                      {t('scheduledTasks.availableAgents', { count: task.availableAgentCount })}
                    </p>
                  )}
                  {task.unavailableSinceAt && (
                    <CellText maxWidth="max-w-48" className="tabular text-xs text-muted-foreground">
                      {t('scheduledTasks.since', { at: formatAt(task.unavailableSinceAt) })}
                    </CellText>
                  )}
                </Td>
                <Td>{t(`scheduledTasks.channels.${task.channel}`)}</Td>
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
          isChannelAvailable={availableChannels.includes(selected.channel)}
        />
      )}
      {editing && (
        <TaskDialog
          draft={editing}
          dids={dids.data?.items ?? []}
          queues={queues.data?.items ?? []}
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
  draft, dids, queues, availableChannels, error, formError, isSaving, onChange, onClose, onSubmit,
}: {
  draft: TaskDraft
  dids: DID[]
  queues: Queue[]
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
  const eligibleDIDs = dids.filter((did) => did.id === draft.didId || (did.isEnabled && did.allowInbound && did.flowId))
  const eligibleQueues = queues.filter((queue) => queue.id === draft.queueId || queue.isEnabled)
  const window = draft.window
  const changeWindow = (fields: Partial<ScheduledTaskWindow>) =>
    onChange({ ...draft, window: { ...defaultWindow, ...draft.window, ...fields } })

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
      <div className="grid grid-cols-2 gap-3">
        <Field label={t('scheduledTasks.did')} error={field('didId')}>
          <Select
            value={draft.didId}
            onChange={(didId) => {
              const fallback = eligibleDIDs.find((did) => did.id === didId)?.fallbackQueueId
              onChange({ ...draft, didId, queueId: eligibleQueues.find((queue) => queue.id === fallback)?.id ?? '' })
            }}
            options={[
              { value: '', label: t('scheduledTasks.chooseDid') },
              ...(draft.didId && !eligibleDIDs.some((did) => did.id === draft.didId)
                ? [{ value: draft.didId, label: t('scheduledTasks.missingDid') }]
                : []),
              ...eligibleDIDs.map((did) => ({ value: did.id, label: did.number })),
            ]}
          />
        </Field>
        <Field label={t('scheduledTasks.queue')} error={field('queueId')}>
          <Select
            value={draft.queueId}
            onChange={(queueId) => onChange({ ...draft, queueId })}
            options={[
              { value: '', label: t('scheduledTasks.chooseQueue') },
              ...(draft.queueId && !eligibleQueues.some((queue) => queue.id === draft.queueId)
                ? [{ value: draft.queueId, label: t('scheduledTasks.missingQueue') }]
                : []),
              ...eligibleQueues.map((queue) => ({ value: queue.id, label: queue.displayName })),
            ]}
          />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label={t('scheduledTasks.threshold')} error={field('thresholdSec')}>
          <Input
            type="number" required min={1} max={1440} step="any"
            value={draft.thresholdMinutes}
            onChange={(event) => onChange({ ...draft, thresholdMinutes: event.target.value })}
          />
        </Field>
        <Field label={t('scheduledTasks.channel')} error={field('channel')}>
          <Select
            value={draft.channel}
            onChange={(channel) => {
              const next = channels.find((option) => option === channel)
              if (next) onChange({ ...draft, channel: next })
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
      <Field label={t('scheduledTasks.recipients')} hint={t(`scheduledTasks.recipientHints.${draft.channel}`)} error={field('recipients')}>
        <Input required value={draft.recipients} onChange={(event) => onChange({ ...draft, recipients: event.target.value })} />
      </Field>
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
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={Boolean(draft.isEnabled)} onChange={(event) => onChange({ ...draft, isEnabled: event.target.checked })} />
        {t('scheduledTasks.enable')}
      </label>
    </RecordDialog>
  )
}

function TaskDeliveries({ task, isChannelAvailable }: { task: ScheduledTask; isChannelAvailable: boolean }) {
  const { t, i18n } = useTranslation()
  const deliveries = useScheduledTaskDeliveries(task.taskId)
  const { test } = useScheduledTaskMutations()
  const rows = deliveries.data?.items ?? []
  return (
    <section className="mt-6 space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="wrap-anywhere text-sm font-medium">{t('scheduledTasks.historyFor', { name: task.name })}</h2>
          {task.lastCheckedAt && (
            <p className="tabular text-xs text-muted-foreground">
              {t('scheduledTasks.lastChecked', { at: formatDateTime(task.lastCheckedAt, i18n.language) })}
            </p>
          )}
        </div>
        <Button
          size="sm"
          variant="outline"
          disabled={!isChannelAvailable || test.isPending}
          title={!isChannelAvailable ? t('scheduledTasks.channelUnavailable') : undefined}
          onClick={() => test.mutate(task.taskId)}
        >
          {t('scheduledTasks.test')}
        </Button>
      </div>
      {test.isSuccess && <p role="status" className="text-xs text-muted-foreground">{t('scheduledTasks.testQueued')}</p>}
      {test.isError && <p role="alert" className="text-xs text-destructive">{describeError(test.error, t)}</p>}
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
              <Td className="tabular"><CellText maxWidth="max-w-40" minWidth="min-w-upto-24">{row.recipient}</CellText></Td>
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
    </section>
  )
}
