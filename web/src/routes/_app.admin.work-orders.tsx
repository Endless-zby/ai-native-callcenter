import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { Pager } from '@/components/pager'
import { Select } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { WorkOrderTasksDialog } from '@/components/work-order-tasks-dialog'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import {
  WORK_ORDER_PAGE_SIZE,
  useWorkOrders,
  type WorkOrderCategory,
  type WorkOrderTaskStatus,
} from '@/lib/workorders'

/**
 * Reconstructed work orders: what the model made of a finished call's
 * callbacks after reading the conversation. Read-only. The reserved callback
 * status is present and blank; taskStatus comes from the external callback.
 */
export const Route = createFileRoute('/_app/admin/work-orders')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: WorkOrdersPage,
})

const COLUMNS = 8

const CATEGORIES: Array<WorkOrderCategory | ''> = [
  '', 'DELIVERY', 'ROOM_SERVICE', 'FACILITY_REPAIR', 'COMPLAINT', 'BOOKING_INQUIRY', 'OTHER',
]

const TASK_STATUSES: Array<WorkOrderTaskStatus | ''> = [
  '', 'PENDING_RECEIPT', 'IN_PROGRESS', 'DONE', 'EXCEPTION',
]

function WorkOrdersPage() {
  const { t, i18n } = useTranslation()
  const [category, setCategory] = useState<WorkOrderCategory | ''>('')
  const [taskStatus, setTaskStatus] = useState<WorkOrderTaskStatus | ''>('')
  const [page, setPage] = useState(0)
  const [tasksFor, setTasksFor] = useState<string | null>(null)
  const { data, isPending, isError, error } = useWorkOrders({
    category: category || undefined,
    taskStatus: taskStatus || undefined,
    limit: WORK_ORDER_PAGE_SIZE,
    offset: page * WORK_ORDER_PAGE_SIZE,
  })
  const rows = data?.items ?? []
  const format = new Intl.DateTimeFormat(i18n.language, {
    month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
  })

  return (
    <>
      <PageHeader
        title={t('nav.workOrders')}
        description={t('workOrders.hint')}
        actions={
          <div className="flex items-center gap-2">
            <Select
              value={category}
              onChange={(next) => {
                setCategory(next as WorkOrderCategory | '')
                setPage(0)
              }}
              options={CATEGORIES.map((value) => ({
                value,
                label: value === '' ? t('workOrders.allCategories') : t(`workOrders.categories.${value}`),
              }))}
            />
            <Select
              value={taskStatus}
              onChange={(next) => {
                setTaskStatus(next as WorkOrderTaskStatus | '')
                setPage(0)
              }}
              options={TASK_STATUSES.map((value) => ({
                value,
                label: value === '' ? t('workOrders.allTaskStatuses') : t(`workOrders.taskStatuses.${value}`),
              }))}
            />
          </div>
        }
      />
      {/* The reserved callback status and the two active workflow statuses
          stay readable as columns. The unused handler field remains on the
          API but is not repeated as an always-empty table column. */}
      {/* Eight columns need the tighter cell padding at the 1024px layout. */}
      <div className="[&_th]:px-2 [&_td]:px-2">
        <DataTable>
          <THead>
            <Th>{t('workOrders.createdAt')}</Th>
            <Th>{t('workOrders.number')}</Th>
            <Th>{t('workOrders.message')}</Th>
            <Th>{t('workOrders.category')}</Th>
            <Th>{t('workOrders.taskStatus')}</Th>
            <Th>{t('workOrders.robotDeliveryStatus')}</Th>
            <Th>{t('workOrders.legacyStatus')}</Th>
            <Th>{t('workOrders.actionColumn')}</Th>
          </THead>
          <TBody>
            {isPending && <TableMessage colSpan={COLUMNS}>{t('common.loading')}</TableMessage>}
            {isError && <TableMessage colSpan={COLUMNS}>{describeError(error, t)}</TableMessage>}
            {!isPending && !isError && rows.length === 0 && (
              <TableMessage colSpan={COLUMNS}>{t('workOrders.empty')}</TableMessage>
            )}
            {rows.map((row) => (
              <Tr key={row.id}>
                <Td className="tabular whitespace-nowrap">{format.format(new Date(row.createdAt))}</Td>
                <Td className="tabular font-medium">
                  <CellText maxWidth="max-w-40" minWidth="min-w-upto-24 xl:min-w-upto-32">{row.phoneNumber}</CellText>
                </Td>
                <Td>
                  <CellText maxWidth="max-w-md" title={row.message}>
                    {row.message}
                  </CellText>
                </Td>
                <Td><Badge>{t(`workOrders.categories.${row.category}`)}</Badge></Td>
                <Td className="whitespace-nowrap">{t(`workOrders.taskStatuses.${row.taskStatus}`)}</Td>
                <Td className="whitespace-nowrap">
                  {row.robotDeliveryStatus ? t(`hotelDelivery.statuses.${row.robotDeliveryStatus}`) : '—'}
                </Td>
                <Td className="text-muted-foreground">{row.status ?? ''}</Td>
                <Td>
                  {row.platformId && (
                    <Button size="sm" variant="outline" onClick={() => setTasksFor(row.id)}>
                      {t('workOrders.tasksButton')}
                    </Button>
                  )}
                </Td>
              </Tr>
            ))}
          </TBody>
        </DataTable>
      </div>
      <Pager page={page} pageSize={WORK_ORDER_PAGE_SIZE} total={data?.total ?? 0} onPage={setPage} />
      <p className="mt-3 text-xs text-muted-foreground">{t('workOrders.note')}</p>

      {tasksFor !== null && (
        <WorkOrderTasksDialog workOrderId={tasksFor} onClose={() => setTasksFor(null)} />
      )}
    </>
  )
}
