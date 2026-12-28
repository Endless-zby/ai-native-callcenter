import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Field, RecordDialog, Select } from '@/components/record-dialog'
import { Input } from '@/components/ui/input'
import {
  useCallAuditSettings, useSaveCallAuditSettings,
  type CallAuditSettings, type CallAuditSettingsWrite,
} from '@/lib/call-audits'
import { describeError } from '@/lib/errors'

/** The call-audit settings, edited over the audit list. Mount it to open it. */
export function CallAuditSettingsDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const settings = useCallAuditSettings()
  const save = useSaveCallAuditSettings()
  const [edits, setEdits] = useState<Draft | null>(null)
  const draft = edits ?? (settings.data ? draftOf(settings.data) : null)
  const change = (next: Partial<Draft>) => {
    if (draft) setEdits({ ...draft, ...next })
  }

  const submit = () => {
    if (!draft) return
    const { recipientText, ...body } = draft
    save.mutate({
      ...body,
      recipients: body.targetType === 'ALL' ? [] : recipientText.split(/\n|,/).map((value) => value.trim()).filter(Boolean),
    }, { onSuccess: onClose })
  }

  const error = settings.isError ? settings.error : save.error

  return (
    <RecordDialog
      open
      onOpenChange={(open) => { if (!open) onClose() }}
      title={t('callAuditSettings.title')}
      error={error ? describeError(error, t) : undefined}
      isSaving={save.isPending || !draft}
      onSubmit={submit}
    >
      <p className="text-xs text-muted-foreground">{t('callAuditSettings.description')}</p>
      {!draft ? (settings.isPending && <p className="text-xs text-muted-foreground">{t('common.loading')}</p>) : (
        <>
          <div>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={draft.isAuditEnabled ?? true}
                onChange={(event) => change({ isAuditEnabled: event.target.checked })}
              />
              {t('callAuditSettings.enableAudit')}
            </label>
            <p className="mt-1 text-xs text-muted-foreground">{t('callAuditSettings.enableAuditHint')}</p>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={draft.isNotifyEnabled}
              onChange={(event) => change({ isNotifyEnabled: event.target.checked })}
            />
            {t('callAuditSettings.enable')}
          </label>
          <Field label={t('callAuditSettings.channelCode')} hint={t('callAuditSettings.channelHint')}>
            <Input value={draft.channelCode} onChange={(event) => change({ channelCode: event.target.value.trim() })} />
          </Field>
          <Field label={t('callAuditSettings.targetType')}>
            <Select
              value={draft.targetType}
              ariaLabel={t('callAuditSettings.targetType')}
              onChange={(value) => change({ targetType: value as CallAuditSettingsWrite['targetType'] })}
              options={[
                { value: 'USER', label: t('callAuditSettings.targets.USER') },
                { value: 'DEPARTMENT', label: t('callAuditSettings.targets.DEPARTMENT') },
                { value: 'ALL', label: t('callAuditSettings.targets.ALL') },
              ]}
            />
          </Field>
          {draft.targetType !== 'ALL' && (
            <Field
              label={t('callAuditSettings.recipients')}
              hint={draft.targetType === 'USER' ? t('callAuditSettings.userHint') : t('callAuditSettings.departmentHint')}
            >
              <textarea
                className="min-h-24 w-full rounded-md border bg-card px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
                value={draft.recipientText}
                onChange={(event) => change({ recipientText: event.target.value })}
              />
            </Field>
          )}
        </>
      )}
    </RecordDialog>
  )
}

type Draft = Omit<CallAuditSettingsWrite, 'recipients'> & { recipientText: string }

function draftOf(settings: CallAuditSettings): Draft {
  return {
    isAuditEnabled: settings.isAuditEnabled,
    isNotifyEnabled: settings.isNotifyEnabled,
    channelCode: settings.channelCode,
    targetType: settings.targetType,
    recipientText: settings.recipients.join('\n'),
  }
}
