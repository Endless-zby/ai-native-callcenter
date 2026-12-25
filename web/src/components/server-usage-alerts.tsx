import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Field, Input, Select } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { describeError, fieldErrorText } from '@/lib/errors'
import {
  useServerUsageAlertConfig,
  useServerUsageAlertDeliveries,
  useServerUsageAlertMutations,
  type ServerUsageAlertChannel,
  type ServerUsageAlertConfig,
  type ServerUsageAlertConfigWrite,
  type ServerUsageAlertDshNotification,
} from '@/lib/server-usage'
import { formatDateTime } from '@/lib/utils'

const allChannels: ServerUsageAlertChannel[] = ['SMS', 'DSH_WORKBENCH']

type AlertDraft = {
  revision: number
  isEnabled: boolean
  cpuThresholdPct: string
  memoryThresholdPct: string
  diskThresholdPct: string
  channels: ServerUsageAlertChannel[]
  smsRecipients: string
  dshRecipients: string
  dshNotification: ServerUsageAlertDshNotification
}

function alertDraft(config: ServerUsageAlertConfig): AlertDraft {
  return {
    revision: config.revision,
    isEnabled: config.isEnabled,
    cpuThresholdPct: String(config.cpuThresholdPct),
    memoryThresholdPct: String(config.memoryThresholdPct),
    diskThresholdPct: String(config.diskThresholdPct),
    channels: config.channels,
    smsRecipients: config.smsRecipients.join(', '),
    dshRecipients: config.dshRecipients.join(', '),
    dshNotification: {
      targetType: config.dshNotification?.targetType ?? 'USER',
      channelCode: config.dshNotification?.channelCode ?? '',
    },
  }
}

function splitRecipients(value: string) {
  return value.split(/[,，\n]+/).map((entry) => entry.trim()).filter(Boolean)
}

function validThreshold(value: number): boolean {
  return Number.isInteger(value) && value >= 0 && value <= 100
}

/**
 * Server resource alert settings: per-metric thresholds, SMS and DSH
 * destinations, a test button and the recent delivery history.
 */
export function ServerUsageAlerts() {
  const { t, i18n } = useTranslation()
  const config = useServerUsageAlertConfig()
  const deliveries = useServerUsageAlertDeliveries()
  const { save, test } = useServerUsageAlertMutations()
  const [draft, setDraft] = useState<AlertDraft>()
  const [formError, setFormError] = useState<string>()
  const saved = config.data

  useEffect(() => {
    if (!saved) return
    setDraft((current) => (current && current.revision === saved.revision ? current : alertDraft(saved)))
  }, [saved])

  const availableChannels = saved?.availableChannels ?? []
  const deliveryRows = deliveries.data?.items ?? []
  const isSavedChannelReady = Boolean(
    saved
    && saved.channels.length > 0
    && saved.channels.every((channel) => availableChannels.includes(channel))
    && (!saved.channels.includes('DSH_WORKBENCH') || /^[0-9]{1,40}$/.test(saved.dshNotification?.channelCode ?? '')),
  )
  const field = (name: string) => fieldErrorText(save.error, name, t)

  function changeChannels(channels: ServerUsageAlertChannel[]) {
    if (!draft) return
    const ordered = allChannels.filter((channel) => channels.includes(channel))
    setDraft({
      ...draft,
      channels: ordered,
      smsRecipients: ordered.includes('SMS') ? draft.smsRecipients : '',
      dshRecipients: ordered.includes('DSH_WORKBENCH') ? draft.dshRecipients : '',
    })
  }

  function toggleChannel(channel: ServerUsageAlertChannel) {
    if (!draft) return
    changeChannels(draft.channels.includes(channel)
      ? draft.channels.filter((entry) => entry !== channel)
      : [...draft.channels, channel])
  }

  function submit() {
    if (!draft) return
    const cpu = Number(draft.cpuThresholdPct)
    const memory = Number(draft.memoryThresholdPct)
    const disk = Number(draft.diskThresholdPct)
    if (!validThreshold(cpu) || !validThreshold(memory) || !validThreshold(disk)) {
      setFormError(t('serverUsageAlerts.invalidThreshold'))
      return
    }
    const channels = allChannels.filter((channel) => draft.channels.includes(channel))
    if (channels.length === 0) {
      setFormError(t('errors.rules.INVALID_CHANNEL'))
      return
    }
    if (draft.isEnabled && cpu === 0 && memory === 0 && disk === 0) {
      setFormError(t('serverUsageAlerts.thresholdRequired'))
      return
    }
    const smsRecipients = splitRecipients(draft.smsRecipients)
    const dshRecipients = draft.dshNotification.targetType === 'ALL'
      ? ['ALL']
      : splitRecipients(draft.dshRecipients)
    if (channels.includes('SMS') && smsRecipients.length === 0) {
      setFormError(t('serverUsageAlerts.recipientsRequired'))
      return
    }
    if (channels.includes('DSH_WORKBENCH')) {
      if (!/^[0-9]{1,40}$/.test(draft.dshNotification.channelCode.trim())) {
        setFormError(t('errors.rules.INVALID_DSH_CHANNEL'))
        return
      }
      if (dshRecipients.length === 0) {
        setFormError(t('serverUsageAlerts.recipientsRequired'))
        return
      }
      if (draft.dshNotification.targetType === 'USER'
        && dshRecipients.some((uid) => !/^[0-9]{1,60}$/.test(uid))) {
        setFormError(t('errors.rules.INVALID_DSH_UID'))
        return
      }
    }
    if (draft.isEnabled && channels.some((channel) => !availableChannels.includes(channel))) {
      setFormError(t('serverUsageAlerts.channelUnavailable'))
      return
    }
    setFormError(undefined)
    const write: ServerUsageAlertConfigWrite = {
      revision: draft.revision,
      isEnabled: draft.isEnabled,
      cpuThresholdPct: cpu,
      memoryThresholdPct: memory,
      diskThresholdPct: disk,
      channels,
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
    save.mutate(write)
  }

  return (
    <section className="mt-8 space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-base font-medium">{t('serverUsageAlerts.title')}</h2>
          <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.description')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {saved && (
            <Badge>
              {t(saved.isEnabled ? 'serverUsageAlerts.enabled' : 'serverUsageAlerts.disabled')}
            </Badge>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={!isSavedChannelReady || test.isPending}
            title={!isSavedChannelReady ? t('serverUsageAlerts.channelUnavailable') : undefined}
            onClick={() => test.mutate()}
          >
            {t('serverUsageAlerts.test')}
          </Button>
          <Button size="sm" disabled={!draft || save.isPending} onClick={submit}>
            {save.isPending ? t('common.saving') : t('serverUsageAlerts.save')}
          </Button>
        </div>
      </div>
      {config.isError && (
        <p role="alert" className="text-sm text-destructive">{describeError(config.error, t)}</p>
      )}
      {config.isPending && (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
      {saved && saved.breachedMetrics.length > 0 && (
        <p role="status" className="text-xs" style={{ color: 'var(--state-breach)' }}>
          {t('serverUsageAlerts.breached', {
            metrics: saved.breachedMetrics
              .map((metric) => t(`serverUsageAlerts.metrics.${metric}`))
              .join(t('serverUsageAlerts.listSeparator')),
          })}
        </p>
      )}
      {test.isSuccess && (
        <p role="status" className="text-xs text-muted-foreground">{t('serverUsageAlerts.testQueued')}</p>
      )}
      {test.isError && (
        <p role="alert" className="text-xs text-destructive">{describeError(test.error, t)}</p>
      )}
      {formError && <p role="alert" className="text-sm text-destructive">{formError}</p>}
      {save.error && !formError && !field('channels') && !field('thresholds') && (
        <p role="alert" className="text-sm text-destructive">{describeError(save.error, t)}</p>
      )}
      {draft && saved && (
        <div className="space-y-4 rounded-md border bg-card p-4">
          <div className="space-y-1">
            <div className="grid gap-3 md:grid-cols-3">
              <Field label={t('serverUsageAlerts.cpuThreshold')} error={field('cpuThresholdPct')}>
                <Input
                  type="number" min={0} max={100} step={1}
                  value={draft.cpuThresholdPct}
                  onChange={(event) => setDraft({ ...draft, cpuThresholdPct: event.target.value })}
                />
              </Field>
              <Field label={t('serverUsageAlerts.memoryThreshold')} error={field('memoryThresholdPct')}>
                <Input
                  type="number" min={0} max={100} step={1}
                  value={draft.memoryThresholdPct}
                  onChange={(event) => setDraft({ ...draft, memoryThresholdPct: event.target.value })}
                />
              </Field>
              <Field label={t('serverUsageAlerts.diskThreshold')} error={field('diskThresholdPct')}>
                <Input
                  type="number" min={0} max={100} step={1}
                  value={draft.diskThresholdPct}
                  onChange={(event) => setDraft({ ...draft, diskThresholdPct: event.target.value })}
                />
              </Field>
            </div>
            <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.thresholdHint')}</p>
            {field('thresholds') && (
              <p role="alert" className="text-xs" style={{ color: 'var(--state-breach)' }}>
                {field('thresholds')}
              </p>
            )}
          </div>
          <fieldset className="space-y-1">
            <legend className="text-sm font-medium">{t('serverUsageAlerts.channel')}</legend>
            <div className="flex flex-wrap gap-3">
              {allChannels.map((channel) => (
                <label key={channel} className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={draft.channels.includes(channel)}
                    onChange={() => toggleChannel(channel)}
                  />
                  {t(`serverUsageAlerts.channels.${channel}`)}
                </label>
              ))}
            </div>
            {field('channels') && (
              <p role="alert" className="text-xs" style={{ color: 'var(--state-breach)' }}>{field('channels')}</p>
            )}
            {draft.channels.some((channel) => !availableChannels.includes(channel)) && (
              <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.channelUnavailable')}</p>
            )}
          </fieldset>
          {draft.channels.includes('SMS') && (
            <Field
              label={t('serverUsageAlerts.smsRecipients')}
              hint={t('serverUsageAlerts.smsHint')}
              error={field('smsRecipients')}
            >
              <Input
                value={draft.smsRecipients}
                onChange={(event) => setDraft({ ...draft, smsRecipients: event.target.value })}
              />
            </Field>
          )}
          {draft.channels.includes('DSH_WORKBENCH') && (
            <>
              <Field
                label={t('serverUsageAlerts.dshChannelCode')}
                hint={t('serverUsageAlerts.dshChannelHint')}
                error={field('dshNotification')}
              >
                <Input
                  inputMode="numeric" pattern="[0-9]{1,40}" maxLength={40}
                  value={draft.dshNotification.channelCode}
                  onChange={(event) => setDraft({
                    ...draft,
                    dshNotification: { ...draft.dshNotification, channelCode: event.target.value },
                  })}
                />
              </Field>
              <Field label={t('serverUsageAlerts.dshTargetType')} error={field('dshNotification')}>
                <Select
                  value={draft.dshNotification.targetType}
                  onChange={(targetType) => {
                    if (targetType === 'USER' || targetType === 'DEPARTMENT' || targetType === 'ALL') {
                      setDraft({
                        ...draft,
                        dshRecipients: '',
                        dshNotification: { ...draft.dshNotification, targetType },
                      })
                    }
                  }}
                  options={(['USER', 'DEPARTMENT', 'ALL'] as const).map((targetType) => ({
                    value: targetType,
                    label: t(`serverUsageAlerts.dshTargets.${targetType}`),
                  }))}
                />
              </Field>
              {draft.dshNotification.targetType === 'ALL' ? (
                <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.dshAllHint')}</p>
              ) : (
                <Field
                  label={t(draft.dshNotification.targetType === 'DEPARTMENT'
                    ? 'serverUsageAlerts.dshDepartments' : 'serverUsageAlerts.dshUserUids')}
                  hint={t(draft.dshNotification.targetType === 'DEPARTMENT'
                    ? 'serverUsageAlerts.dshDepartmentHint' : 'serverUsageAlerts.dshUserHint')}
                  error={field('dshRecipients')}
                >
                  <Input
                    value={draft.dshRecipients}
                    onChange={(event) => setDraft({ ...draft, dshRecipients: event.target.value })}
                  />
                </Field>
              )}
            </>
          )}
          <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.contentHint')}</p>
          <div>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={draft.isEnabled}
                onChange={(event) => setDraft({ ...draft, isEnabled: event.target.checked })}
              />
              {t('serverUsageAlerts.enable')}
            </label>
            <p className="mt-1 pl-5 text-xs text-muted-foreground">{t('serverUsageAlerts.enableHint')}</p>
          </div>
        </div>
      )}
      <div className="space-y-2">
        <h3 className="text-sm font-medium">{t('serverUsageAlerts.history')}</h3>
        <DataTable>
          <THead>
            <Th>{t('serverUsageAlerts.sentAt')}</Th>
            <Th>{t('serverUsageAlerts.channel')}</Th>
            <Th>{t('serverUsageAlerts.recipient')}</Th>
            <Th>{t('serverUsageAlerts.metric')}</Th>
            <Th>{t('serverUsageAlerts.state')}</Th>
          </THead>
          <TBody>
            {deliveries.isPending && (
              <TableMessage colSpan={5}>{t('common.loading')}</TableMessage>
            )}
            {deliveries.isError && (
              <TableMessage colSpan={5}>{describeError(deliveries.error, t)}</TableMessage>
            )}
            {deliveries.isSuccess && deliveryRows.length === 0 && (
              <TableMessage colSpan={5}>{t('serverUsageAlerts.noDeliveries')}</TableMessage>
            )}
            {deliveryRows.map((row) => (
              <Tr key={row.deliveryId}>
                <Td className="tabular text-xs">{formatDateTime(row.updatedAt, i18n.language)}</Td>
                <Td className="py-1">
                  {t(`serverUsageAlerts.channels.${row.channel}`)}
                  {row.isTest && (
                    <p className="text-xs text-muted-foreground">{t('serverUsageAlerts.testBadge')}</p>
                  )}
                </Td>
                <Td>
                  <CellText maxWidth="max-w-40" minWidth="min-w-upto-20" className="tabular">
                    {row.channel === 'DSH_WORKBENCH' && row.recipient === 'ALL'
                      ? t('serverUsageAlerts.dshTargets.ALL') : row.recipient}
                  </CellText>
                </Td>
                <Td className="py-1">
                  {row.metric ? (
                    <>
                      <CellText maxWidth="max-w-40">
                        {t(`serverUsageAlerts.metrics.${row.metric}`)}
                      </CellText>
                      {row.usagePct !== undefined && row.thresholdPct !== undefined && (
                        <p className="tabular text-xs text-muted-foreground">
                          {t('serverUsageAlerts.metricValue', {
                            usage: row.usagePct.toFixed(2),
                            threshold: row.thresholdPct,
                          })}
                        </p>
                      )}
                    </>
                  ) : '—'}
                </Td>
                <Td className="py-1">
                  <Badge>{t(`serverUsageAlerts.deliveryStatus.${row.status}`)}</Badge>
                  {row.attempts > 0 && (
                    <p className="tabular text-xs text-muted-foreground">
                      {t('serverUsageAlerts.attempts', { count: row.attempts })}
                    </p>
                  )}
                  {row.lastError && (
                    <CellText maxWidth="max-w-48" className="text-xs text-muted-foreground">
                      {row.lastError}
                    </CellText>
                  )}
                </Td>
              </Tr>
            ))}
          </TBody>
        </DataTable>
      </div>
    </section>
  )
}
