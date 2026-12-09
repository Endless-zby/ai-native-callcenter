import { createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useState } from 'react'
import { Trash2, Upload } from 'lucide-react'

import { PageHeader } from '@/components/page-header'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { useAlertPromptMutations, useAlertPrompts, type AlertPrompt } from '@/lib/alert-prompts'

export const Route = createFileRoute('/_app/admin/alert-prompts')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: AlertPromptsPage,
})

function AlertPromptsPage() {
  const { t, i18n } = useTranslation()
  const prompts = useAlertPrompts()
  const mutations = useAlertPromptMutations()
  const [key, setKey] = useState('default')
  const [file, setFile] = useState<File | null>(null)
  const [error, setError] = useState<unknown>(null)

  const update = async () => {
    if (!file) return
    setError(null)
    try {
      const audioBase64 = await fileBase64(file)
      await mutations.save.mutateAsync({ key: key.trim(), audioBase64 })
      setFile(null)
    } catch (e) {
      setError(e)
    }
  }

  const remove = (p: AlertPrompt) => mutations.remove.mutate(p.key)
  const rows = prompts.data?.items ?? []
  const time = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'medium', timeStyle: 'short' })

  return (
    <>
      <PageHeader
        title={t('alertPrompts.title')}
        description={t('alertPrompts.description')}
      />

      <div className="mb-6 grid gap-3 rounded-lg border bg-card p-4 md:grid-cols-[180px_1fr_auto] md:items-end">
        <label className="grid gap-1 text-sm">
          <span>{t('alertPrompts.key')}</span>
          <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="default / 8888" />
        </label>
        <label className="grid gap-1 text-sm">
          <span>{t('alertPrompts.file')}</span>
          <Input type="file" accept=".wav,audio/wav" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
        </label>
        <Button onClick={update} disabled={!file || mutations.save.isPending}>
          <Upload /> {t('alertPrompts.upload')}
        </Button>
        {error != null && <p className="text-xs text-destructive md:col-span-3">{describeError(error, t)}</p>}
        {mutations.save.isError && <p className="text-xs text-destructive md:col-span-3">{describeError(mutations.save.error, t)}</p>}
      </div>

      <DataTable>
        <THead>
          <Tr>
            <Th>{t('alertPrompts.key')}</Th>
            <Th>{t('alertPrompts.file')}</Th>
            <Th>{t('alertPrompts.format')}</Th>
            <Th>{t('alertPrompts.updated')}</Th>
            <Th align="right">{t('alertPrompts.actions')}</Th>
          </Tr>
        </THead>
        <TBody>
          {prompts.isPending ? (
            <TableMessage colSpan={5}>{t('common.loading')}</TableMessage>
          ) : prompts.isError ? (
            <TableMessage colSpan={5}>{describeError(prompts.error, t)}</TableMessage>
          ) : rows.length === 0 ? (
            <TableMessage colSpan={5}>{t('alertPrompts.empty')}</TableMessage>
          ) : rows.map((p) => (
            <Tr key={p.key}>
              <Td><CellText maxWidth="max-w-36" minWidth="min-w-20">{p.key === 'default' ? t('alertPrompts.default') : p.key}</CellText></Td>
              <Td>{p.fileName}</Td>
              <Td>{p.isValid ? `${p.sampleRateHz} Hz / ${p.channels} ch` : t('alertPrompts.invalid')}</Td>
              <Td>{time.format(new Date(p.updatedAt))}</Td>
              <Td align="right">
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={t('alertPrompts.delete')}
                  onClick={() => remove(p)}
                  disabled={mutations.remove.isPending}
                >
                  <Trash2 />
                </Button>
              </Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
    </>
  )
}

async function fileBase64(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer())
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(binary)
}
