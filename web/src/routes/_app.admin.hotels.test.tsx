import { screen, waitFor, within } from '@testing-library/react'
import { expect, it } from 'vitest'

import type { Hotel, HotelEdit } from '@/lib/hotel-delivery'
import { renderApp } from '@/test/app'

const hotel: Hotel = {
  hotelId: '0199f3a2-7c41-7d22-9b1e-000000000001',
  name: 'Test Hotel',
  platformId: 'hotel-1',
  clientId: 'test-client',
  hasClientSecret: true,
  isDeliveryEnabled: false,
  storeId: '',
  sceneCode: '',
  caseType: '',
  startPointId: '',
  startPointName: '',
  updatedAt: '2026-12-08T11:40:51Z',
}

it('requires a store, scene and pickup point before enabling hotel delivery', async () => {
  const hotelPath = '/hotels/' + hotel.hotelId
  const editable: HotelEdit = { ...hotel, clientSecret: 'plain-test-secret', webhookPath: '/callback' }
  const app = renderApp('/admin/hotels', {
    handle: ({ method, path }) => {
      if (method === 'PUT' && path === hotelPath) return { ...hotel, isDeliveryEnabled: true }
      if (path === '/hotels') return { items: [hotel] }
      if (path === hotelPath) return editable
      if (path === hotelPath + '/keenon/stores') return { items: [{ storeId: 'store', storeName: 'Store' }] }
      if (path.includes('/keenon/scenes?')) return { items: [{ sceneCode: 'scene', sceneName: 'Scene' }] }
      if (path.includes('/keenon/points?')) return { items: [{ pointId: 'desk', pointName: 'Front desk', uuid: 'point-1', area: '', caseType: '' }] }
      if (path.includes('/keenon/case-types?')) return { items: [] }
    },
  })
  await app.user.click(await screen.findByRole('button', { name: 'Edit hotel' }))
  const dialog = within(await screen.findByRole('dialog'))
  const enabled = dialog.getByRole('checkbox', { name: 'Enable automatic delivery' })
  const save = dialog.getByRole('button', { name: 'Save' })
  expect(dialog.getByLabelText('Keenon client secret')).toHaveValue('plain-test-secret')
  expect(enabled).toBeDisabled()

  await dialog.findByRole('option', { name: 'Store (store)' })
  await app.user.selectOptions(dialog.getByLabelText('Keenon store'), 'store')
  await dialog.findByRole('option', { name: 'Scene (scene)' })
  await app.user.selectOptions(dialog.getByLabelText('Scene', { exact: true }), 'scene')
  await dialog.findByRole('option', { name: /Front desk/ })
  expect(enabled).toBeDisabled()
  await app.user.selectOptions(dialog.getByLabelText('Front desk pickup point'), 'desk')
  await app.user.click(enabled)
  await app.user.selectOptions(dialog.getByLabelText('Front desk pickup point'), '')
  expect(save).toBeDisabled()
  expect(app.backend.requests.some(request => request.method === 'PUT')).toBe(false)

  await app.user.selectOptions(dialog.getByLabelText('Front desk pickup point'), 'desk')
  await app.user.click(save)
  await waitFor(() => expect(app.backend.requests.find(request => request.method === 'PUT')?.body).toMatchObject({
    isDeliveryEnabled: true, storeId: 'store', sceneCode: 'scene', startPointId: 'desk',
  }))
})
