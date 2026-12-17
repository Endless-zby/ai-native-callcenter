import { useQuery } from '@tanstack/react-query'
import { createFileRoute, Link } from '@tanstack/react-router'
import { Dialog } from 'radix-ui'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { Field, Input } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { deliveryOrders, hotels, type DeliveryStatus } from '@/lib/hotel-delivery'

export const Route = createFileRoute('/_app/admin/hotel-delivery-orders')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN', 'SUPERVISOR'),
  component: DeliveryOrdersPage,
})

const statuses: DeliveryStatus[] = [
  'PENDING', 'SUBMITTING', 'SUBMITTED', 'QUEUED', 'GOING_TO_PICKUP', 'AT_PICKUP', 'WAITING_FOR_DELIVERY',
  'DELIVERING', 'AT_ROOM', 'COMPLETED', 'FAILED', 'CANCELED', 'NEEDS_REVIEW', 'SKIPPED',
]
const selectClass = 'h-9 w-full rounded-md border bg-background px-2 text-sm'
const limit = 50

function dateBound(value: string, exclusiveEnd = false) {
  if (!value) return undefined
  const day = new Date(value + 'T00:00:00')
  if (!Number.isFinite(day.getTime())) return undefined
  if (exclusiveEnd) day.setDate(day.getDate() + 1)
  return day.toISOString()
}

function DeliveryOrdersPage() {
  const { t, i18n } = useTranslation()
  const [hotelId, setHotelId] = useState('')
  const [status, setStatus] = useState<DeliveryStatus | ''>('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [offset, setOffset] = useState(0)
  const [callId, setCallId] = useState<string>()
  const filters = { hotelId, status: status || undefined, from: dateBound(from), to: dateBound(to, true), limit, offset }
  const hotelList = useQuery({ queryKey: ['hotels'], queryFn: hotels.list })
  const orders = useQuery({ queryKey: ['hotel-delivery-orders', filters], queryFn: () => deliveryOrders.list(filters), refetchInterval: 10000 })
  const detail = useQuery({ queryKey: ['hotel-delivery-order', callId], queryFn: () => deliveryOrders.get(callId!), enabled: !!callId, refetchInterval: 5000 })
  const formatter = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'short' })
  const time = (value: string) => formatter.format(new Date(value))
  const error = orders.error ?? hotelList.error
  const total = orders.data?.total ?? 0
  const order = detail.data

  return (
    <div className="space-y-4">
      <PageHeader title={t('nav.hotelDeliveryOrders')} />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Field label={t('hotelDelivery.hotel')}>
          <select className={selectClass} value={hotelId} onChange={e => { setHotelId(e.target.value); setOffset(0) }}>
            <option value="">{t('hotelDelivery.allHotels')}</option>
            {hotelList.data?.items.map(hotel => <option value={hotel.hotelId} key={hotel.hotelId}>{hotel.name}</option>)}
          </select>
        </Field>
        <Field label={t('hotelDelivery.status')}>
          <select className={selectClass} value={status} onChange={e => { setStatus(e.target.value as DeliveryStatus | ''); setOffset(0) }}>
            <option value="">{t('hotelDelivery.allStatuses')}</option>
            {statuses.map(value => <option value={value} key={value}>{t('hotelDelivery.statuses.' + value)}</option>)}
          </select>
        </Field>
        <Field label={t('hotelDelivery.from')}><Input type="date" value={from} max={to || undefined}
          onChange={e => { setFrom(e.target.value); setOffset(0) }} /></Field>
        <Field label={t('hotelDelivery.to')}><Input type="date" value={to} min={from || undefined}
          onChange={e => { setTo(e.target.value); setOffset(0) }} /></Field>
      </div>
      {error && <p role="alert" className="text-sm text-destructive">{describeError(error, t)}</p>}
      <DataTable>
        <THead>
          <Th>{t('hotelDelivery.hotel')}</Th><Th>{t('hotelDelivery.roomNumber')}</Th>
          <Th>{t('hotelDelivery.status')}</Th><Th>{t('hotelDelivery.vendorOrderId')}</Th>
          <Th>{t('hotelDelivery.createdAt')}</Th><Th>{t('hotelDelivery.actions')}</Th>
        </THead>
        <TBody>
          {orders.isPending && <TableMessage colSpan={6}>{t('hotelDelivery.loading')}</TableMessage>}
          {orders.data?.items.length === 0 && <TableMessage colSpan={6}>{t('hotelDelivery.noOrders')}</TableMessage>}
          {orders.data?.items.map(row => <Tr key={row.callId}>
            <Td><CellText maxWidth="max-w-36">{row.hotelName}</CellText></Td>
            <Td><CellText maxWidth="max-w-24" className="tabular-nums">{row.roomNumber || '—'}</CellText></Td>
            <Td><Badge>
              {t('hotelDelivery.statuses.' + row.status)}
            </Badge></Td>
            <Td><CellText maxWidth="max-w-32" className="font-mono tabular-nums">{row.vendorOrderId || '—'}</CellText></Td>
            <Td>{time(row.createdAt)}</Td>
            <Td><Button variant="outline" size="sm" onClick={() => setCallId(row.callId)}>{t('hotelDelivery.details')}</Button></Td>
          </Tr>)}
        </TBody>
      </DataTable>
      <div className="flex items-center justify-end gap-2 text-sm">
        <span className="text-muted-foreground">{t('hotelDelivery.pagination', { from: total ? offset + 1 : 0, to: Math.min(offset + limit, total), total })}</span>
        <Button variant="outline" size="sm" disabled={!offset || orders.isPending} onClick={() => setOffset(offset - limit)}>{t('hotelDelivery.previous')}</Button>
        <Button variant="outline" size="sm" disabled={offset + limit >= total || orders.isPending} onClick={() => setOffset(offset + limit)}>{t('hotelDelivery.next')}</Button>
      </div>
      <Dialog.Root open={!!callId} onOpenChange={open => { if (!open) setCallId(undefined) }}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-40 bg-black/20" />
          <Dialog.Content aria-describedby={undefined} className="fixed left-1/2 top-1/2 z-50 max-h-[calc(100dvh-2rem)] w-[min(32rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 space-y-4 overflow-y-auto rounded-md border bg-card p-4 shadow-md">
            <Dialog.Title className="font-medium">{t('hotelDelivery.details')}</Dialog.Title>
            {detail.isPending && <p className="text-sm">{t('hotelDelivery.loading')}</p>}
            {detail.error && <p role="alert" className="text-sm text-destructive">{describeError(detail.error, t)}</p>}
            {order && <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
              {[
                ['hotel', order.hotelName], ['roomNumber', order.roomNumber], ['startPoint', order.startPointName || order.startPointId],
                ['vendorOrderId', order.vendorOrderId], ['status', t('hotelDelivery.statuses.' + order.status)],
                ['updatedAt', time(order.updatedAt)], ['reason', order.reason && t('hotelDelivery.reasons.' + order.reason, { defaultValue: order.reason })],
                ['remark', order.remark],
              ].map(([label, value]) => <div className="contents" key={label}>
                <dt className="text-muted-foreground">{t('hotelDelivery.' + label)}</dt>
                <dd className="whitespace-pre-wrap wrap-anywhere">{value || '—'}</dd>
              </div>)}
              <dt className="text-muted-foreground">{t('hotelDelivery.call')}</dt>
              <dd className="break-all"><Link to="/admin/cdr/$callId" params={{ callId: order.callId }} className="underline">{order.callId}</Link></dd>
            </dl>}
            <div className="flex justify-end">
              <Dialog.Close asChild><Button variant="outline" size="sm">{t('hotelDelivery.close')}</Button></Dialog.Close>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </div>
  )
}
