import { X } from 'lucide-react'
import { Dialog } from 'radix-ui'
import { useTranslation } from 'react-i18next'

import { CellText, DataTable, TBody, THead, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { describeError } from '@/lib/errors'
import { useWorkOrderTasks } from '@/lib/workorders'

/**
 * The hotel task-platform rows for the call behind one work order. The
 * platform is resolved by the server from the work order snapshot, not from
 * anything this dialog sends.
 */
export function WorkOrderTasksDialog({
  workOrderId,
  onClose,
}: {
  workOrderId: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { data, isPending, isError, error } = useWorkOrderTasks(workOrderId)
  const tasks = data?.items ?? []

  return (
    <Dialog.Root
      open
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/20" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[80vh] w-[1000px] max-w-[96vw] -translate-x-1/2 -translate-y-1/2 flex-col rounded-md border bg-card shadow-md">
          <div className="flex items-start justify-between gap-3 border-b px-4 py-3">
            <div className="min-w-0">
              <Dialog.Title className="text-sm font-medium">{t('workOrders.tasksTitle')}</Dialog.Title>
              <Dialog.Description className="mt-0.5 text-xs text-muted-foreground">
                {t('workOrders.tasksHint')}
              </Dialog.Description>
            </div>
            <Dialog.Close asChild>
              <Button
                size="icon-sm"
                variant="ghost"
                title={t('common.close')}
                aria-label={t('common.close')}
              >
                <X />
              </Button>
            </Dialog.Close>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
            {isPending && <p className="text-xs text-muted-foreground">{t('common.loading')}</p>}
            {isError && <p className="text-xs text-muted-foreground">{describeError(error, t)}</p>}
            {!isPending && !isError && tasks.length === 0 && (
              <p className="text-xs text-muted-foreground">{t('workOrders.tasksEmpty')}</p>
            )}
            {!isPending && !isError && tasks.length > 0 && (
              <DataTable>
                <THead>
                  <Th>{t('workOrders.taskColumns.taskId')}</Th>
                  <Th>{t('workOrders.taskColumns.summary')}</Th>
                  <Th>{t('workOrders.taskColumns.status')}</Th>
                  <Th>{t('workOrders.taskColumns.users')}</Th>
                  <Th>{t('workOrders.taskColumns.createTime')}</Th>
                </THead>
                <TBody>
                  {tasks.map((task) => (
                    <Tr key={task.taskId}>
                      <Td className="tabular">{task.taskId}</Td>
                      <Td>
                        {task.summary ? (
                          <CellText maxWidth="max-w-md" wrap>{task.summary}</CellText>
                        ) : (
                          '—'
                        )}
                      </Td>
                      <Td className="whitespace-nowrap">
                        {task.status
                          ? t(`workOrders.taskStatuses.${task.status.trim().toUpperCase()}`, { defaultValue: task.status })
                          : '—'}
                      </Td>
                      <Td>
                        {task.users.length > 0 ? (
                          <CellText maxWidth="max-w-48" wrap>{task.users.join('、')}</CellText>
                        ) : (
                          '—'
                        )}
                      </Td>
                      <Td className="tabular whitespace-nowrap">{task.createTime || '—'}</Td>
                    </Tr>
                  ))}
                </TBody>
              </DataTable>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
