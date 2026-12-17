import type { components, operations } from '@/generated/api'
import { request } from './api'

type Schema = components['schemas']
export type Hotel = Schema['Hotel']
export type HotelEdit = Schema['HotelEdit']
export type HotelCreate = Schema['HotelCreate']
export type HotelUpdate = Schema['HotelUpdate']
export type DeliveryStatus = Schema['HotelDeliveryStatus']
export type DeliveryFilters = NonNullable<operations['listHotelDeliveryOrders']['parameters']['query']>

function query(values: Record<string, string | number | undefined>) {
  const params = new URLSearchParams()
  for (const [name, value] of Object.entries(values)) {
    if (value !== undefined && value !== '') params.set(name, String(value))
  }
  return params.size ? '?' + params.toString() : ''
}

export const hotels = {
  list: () => request<Schema['HotelList']>('/hotels'),
  edit: (id: string) => request<HotelEdit>('/hotels/' + id, { cache: 'no-store' }),
  create: (data: HotelCreate) => request<Hotel>('/hotels', { method: 'POST', body: JSON.stringify(data) }),
  update: (id: string, data: HotelUpdate) =>
    request<Hotel>('/hotels/' + id, { method: 'PUT', body: JSON.stringify(data) }),
  stores: (id: string) => request<Schema['KeenonStoreList']>('/hotels/' + id + '/keenon/stores'),
  scenes: (id: string, storeId: string) =>
    request<Schema['KeenonSceneList']>('/hotels/' + id + '/keenon/scenes' + query({ storeId })),
  caseTypes: (id: string, storeId: string, sceneCode: string) =>
    request<Schema['KeenonCaseTypeList']>('/hotels/' + id + '/keenon/case-types' + query({ storeId, sceneCode })),
  points: (id: string, storeId: string, sceneCode: string, caseType: string) =>
    request<Schema['KeenonPointList']>('/hotels/' + id + '/keenon/points' + query({ storeId, sceneCode, caseType })),
}

export const deliveryOrders = {
  list: (filters: DeliveryFilters) => request<Schema['HotelDeliveryOrderList']>('/hotel-delivery-orders' + query(filters)),
  get: (callId: string) => request<Schema['HotelDeliveryOrder']>('/hotel-delivery-orders/' + callId),
}
