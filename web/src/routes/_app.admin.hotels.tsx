import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PageHeader } from '@/components/page-header'
import { Field, Input, RecordDialog } from '@/components/record-dialog'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import { hotels, type HotelCreate, type HotelEdit } from '@/lib/hotel-delivery'

export const Route = createFileRoute('/_app/admin/hotels')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: HotelsPage,
})

const listKey = ['hotels']
const emptyHotel: HotelCreate = { platformId: '', name: '', clientId: '', clientSecret: '' }
const selectClass = 'h-9 w-full rounded-md border bg-background px-2 text-sm'

function HotelsPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const listing = useQuery({ queryKey: listKey, queryFn: hotels.list })
  const [newHotel, setNewHotel] = useState<HotelCreate | null>(null)
  const [editing, setEditing] = useState<HotelEdit | null>(null)
  const openEdit = useMutation({ mutationFn: hotels.edit, onSuccess: setEditing, gcTime: 0 })
  const create = useMutation({
    mutationFn: hotels.create,
    gcTime: 0,
    onSuccess: (hotel) => {
      void queryClient.invalidateQueries({ queryKey: listKey })
      setNewHotel(null)
      create.reset()
      openEdit.mutate(hotel.hotelId)
    },
  })
  const creationFields = ['name', 'platformId', 'clientId', 'clientSecret'] as const
  const error = listing.error ?? openEdit.error
  return (
    <div className="space-y-4">
      <PageHeader title={t('nav.hotels')} actions={<Button onClick={() => {
        create.reset()
        setNewHotel(emptyHotel)
      }}>{t('hotelDelivery.addHotel')}</Button>} />
      {error && <p role="alert" className="text-sm text-destructive">{describeError(error, t)}</p>}
      <DataTable>
        <THead>
          <Th>{t('hotelDelivery.name')}</Th><Th>{t('hotelDelivery.platformId')}</Th>
          <Th>{t('hotelDelivery.startPoint')}</Th><Th>{t('hotelDelivery.credential')}</Th>
          <Th>{t('hotelDelivery.status')}</Th><Th>{t('hotelDelivery.actions')}</Th>
        </THead>
        <TBody>
          {listing.isPending && <TableMessage colSpan={6}>{t('hotelDelivery.loading')}</TableMessage>}
          {listing.data?.items.length === 0 && <TableMessage colSpan={6}>{t('hotelDelivery.noHotels')}</TableMessage>}
          {listing.data?.items.map(hotel => <Tr key={hotel.hotelId}>
            <Td><CellText maxWidth="max-w-36">{hotel.name}</CellText></Td>
            <Td><CellText maxWidth="max-w-28" className="font-mono">{hotel.platformId}</CellText></Td>
            <Td><CellText maxWidth="max-w-32">{hotel.startPointName || '—'}</CellText></Td>
            <Td>{t(hotel.hasClientSecret ? 'hotelDelivery.configured' : 'hotelDelivery.unconfigured')}</Td>
            <Td><Badge>
              {t(hotel.isDeliveryEnabled ? 'hotelDelivery.enabled' : 'hotelDelivery.disabled')}
            </Badge></Td>
            <Td><Button size="sm" variant="outline" disabled={openEdit.isPending} onClick={() => openEdit.mutate(hotel.hotelId)}>
              {t('hotelDelivery.editHotel')}
            </Button></Td>
          </Tr>)}
        </TBody>
      </DataTable>
      {newHotel && <RecordDialog open onOpenChange={open => { if (!open && !create.isPending) { create.reset(); setNewHotel(null) } }}
        title={t('hotelDelivery.addHotel')} isSaving={create.isPending} error={create.error && describeError(create.error, t)}
        onSubmit={() => create.mutate(newHotel)}>
        {creationFields.map(field => <Field key={field} label={t('hotelDelivery.' + field)}>
          <Input required autoComplete="off" value={newHotel[field]}
            onChange={e => setNewHotel({ ...newHotel, [field]: e.target.value })} />
        </Field>)}
      </RecordDialog>}
      {editing && <HotelEditor key={editing.hotelId} hotel={editing} close={() => {
        setEditing(null)
        openEdit.reset()
      }} />}
    </div>
  )
}

function HotelEditor({ hotel, close }: { hotel: HotelEdit; close: () => void }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(hotel)
  const change = (fields: Partial<HotelEdit>) => setDraft(previous => ({ ...previous, ...fields }))
  const id = hotel.hotelId
  const key = ['keenon', id, hotel.updatedAt]
  const { storeId, sceneCode, caseType, startPointId } = draft
  const hasRequiredDeliverySettings = [draft.name, draft.clientId, draft.clientSecret, storeId, sceneCode, startPointId]
    .every(value => value.trim() !== '')
  const canSave = !draft.isDeliveryEnabled || hasRequiredDeliverySettings
  const stores = useQuery({ queryKey: [...key, 'stores'], queryFn: () => hotels.stores(id), retry: false })
  const scenes = useQuery({ queryKey: [...key, 'scenes', storeId], queryFn: () => hotels.scenes(id, storeId), enabled: !!storeId, retry: false })
  const types = useQuery({ queryKey: [...key, 'types', storeId, sceneCode], queryFn: () => hotels.caseTypes(id, storeId, sceneCode), enabled: !!storeId && !!sceneCode, retry: false })
  const points = useQuery({ queryKey: [...key, 'points', storeId, sceneCode, caseType], queryFn: () => hotels.points(id, storeId, sceneCode, caseType),
    enabled: !!storeId && !!sceneCode, retry: false })
  const save = useMutation({
    mutationFn: () => hotels.update(id, {
      name: draft.name, clientId: draft.clientId, clientSecret: draft.clientSecret,
      storeId, sceneCode, caseType, startPointId, isDeliveryEnabled: draft.isDeliveryEnabled,
    }),
    gcTime: 0,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: listKey })
      close()
    },
  })
  const setupError = stores.error ?? scenes.error ?? types.error ?? points.error
  const error = save.error ?? setupError
  return (
    <RecordDialog open onOpenChange={open => { if (!open && !save.isPending) close() }} title={t('hotelDelivery.editHotel')}
      isSaving={save.isPending || !canSave} error={error && describeError(error, t)}
      onSubmit={() => { if (canSave) save.mutate() }}>
      <Field label={t('hotelDelivery.name')}><Input required value={draft.name} onChange={e => change({ name: e.target.value })} /></Field>
      <Field label={t('hotelDelivery.platformId')}><Input readOnly value={hotel.platformId} /></Field>
      <Field label={t('hotelDelivery.clientId')}><Input required autoComplete="off" value={draft.clientId}
        onChange={e => change({ clientId: e.target.value })} /></Field>
      <Field label={t('hotelDelivery.clientSecret')}><Input required autoComplete="off" value={draft.clientSecret}
        onChange={e => change({ clientSecret: e.target.value })} /></Field>
      <Field label={t('hotelDelivery.store')}>
        <select required={draft.isDeliveryEnabled} className={selectClass} value={storeId}
          onChange={e => change({ storeId: e.target.value, sceneCode: '', caseType: '', startPointId: '' })}>
          <option value="">{t('hotelDelivery.select')}</option>
          {storeId && !stores.data?.items.some(v => v.storeId === storeId) && <option value={storeId}>{storeId}</option>}
          {stores.data?.items.map(v => <option key={v.storeId} value={v.storeId}>{v.storeName} ({v.storeId})</option>)}
        </select>
      </Field>
      <Field label={t('hotelDelivery.scene')}>
        <select required={draft.isDeliveryEnabled} className={selectClass} disabled={!storeId} value={sceneCode}
          onChange={e => change({ sceneCode: e.target.value, caseType: '', startPointId: '' })}>
          <option value="">{t('hotelDelivery.select')}</option>
          {sceneCode && !scenes.data?.items.some(v => v.sceneCode === sceneCode) && <option value={sceneCode}>{sceneCode}</option>}
          {scenes.data?.items.map(v => <option key={v.sceneCode} value={v.sceneCode}>{v.sceneName} ({v.sceneCode})</option>)}
        </select>
      </Field>
      <Field label={t('hotelDelivery.caseType')}>
        <select className={selectClass} disabled={!sceneCode} value={caseType} onChange={e => change({ caseType: e.target.value, startPointId: '' })}>
          <option value="">{t('hotelDelivery.allCaseTypes')}</option>
          {caseType && !types.data?.items.some(v => v.caseType === caseType) && <option value={caseType}>{caseType}</option>}
          {types.data?.items.map(v => <option key={v.caseType} value={v.caseType}>{v.caseDesc} ({v.caseType})</option>)}
        </select>
      </Field>
      <Field label={t('hotelDelivery.startPoint')}>
        <select required={draft.isDeliveryEnabled} className={selectClass} disabled={!sceneCode} value={startPointId}
          onChange={e => change({ startPointId: e.target.value })}>
          <option value="">{t('hotelDelivery.select')}</option>
          {startPointId && !points.data?.items.some(v => v.pointId === startPointId) && <option value={startPointId}>
            {startPointId === hotel.startPointId ? hotel.startPointName || startPointId : startPointId}
          </option>}
          {points.data?.items.map(v => <option key={v.uuid + ':' + v.pointId} value={v.pointId}>
            {[v.pointName, v.area, v.pointId].filter(Boolean).join(' · ')}
          </option>)}
        </select>
      </Field>
      <Field label={t('hotelDelivery.webhook')}><Input readOnly className="font-mono text-xs" value={window.location.origin + hotel.webhookPath} /></Field>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={draft.isDeliveryEnabled} disabled={!hasRequiredDeliverySettings && !draft.isDeliveryEnabled}
          onChange={e => change({ isDeliveryEnabled: e.target.checked })} />
        {t('hotelDelivery.enableDelivery')}
      </label>
      {!hasRequiredDeliverySettings && <p className="text-xs text-muted-foreground">{t('hotelDelivery.enableRequirements')}</p>}
    </RecordDialog>
  )
}
