import type { components } from '@/generated/api'
import { renderApp, waitForRows } from '@/test/app'
import { asciiRun } from '@/test/hostile'
import { expectLayout, layoutTest, restoreLanguage } from '@/test/layout'

const id = '0199f3a2-7c41-7d22-9b1e-000000000001'
const at = '2026-12-08T11:40:51Z'
const hotel: components['schemas']['Hotel'] = {
  hotelId: id, platformId: asciiRun(128, 1), name: asciiRun(120, 2), clientId: 'test',
  hasClientSecret: true, isDeliveryEnabled: true, storeId: 'store', sceneCode: 'scene',
  caseType: '', startPointId: '1', startPointName: asciiRun(128, 3), updatedAt: at,
}

restoreLanguage()

layoutTest('hotel configuration with long names and IDs', async (ctx) => {
  renderApp('/admin/hotels', {
    handle: ({ path, method }) => method === 'GET' && path === '/hotels' ? { items: [hotel] } : undefined,
  })
  await waitForRows(1)
  await expectLayout(ctx)
})

layoutTest('hotel delivery orders with long names and IDs', async (ctx) => {
  const order: components['schemas']['HotelDeliveryOrder'] = {
    callId: id, hotelId: id, hotelName: hotel.name, roomNumber: '0801', startPointName: hotel.startPointName,
    remark: 'Two bottles of water', startPointId: '1', endPointId: '2', vendorOrderId: asciiRun(128, 4),
    status: 'WAITING_FOR_DELIVERY', reason: '', createdAt: at, updatedAt: at,
  }
  renderApp('/admin/hotel-delivery-orders', {
    handle: ({ path, method }) => {
      if (method !== 'GET') return undefined
      if (path === '/hotels') return { items: [hotel] }
      if (path.startsWith('/hotel-delivery-orders?')) return { items: [order], total: 1 }
    },
  })
  await waitForRows(1)
  await expectLayout(ctx)
})
