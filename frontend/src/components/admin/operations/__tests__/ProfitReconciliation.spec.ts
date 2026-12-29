import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import ProfitReconciliation from '../ProfitReconciliation.vue'

const client = vi.hoisted(() => ({ request: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' } }) }))

it('enables the schedule, changes the day and shows independent wallet and price warnings', async () => {
  client.request.mockResolvedValueOnce({ data: { enabled: false, rows: [] } })
    .mockResolvedValue({ data: { enabled: true, rows: [] } })
  const page = mount(ProfitReconciliation)
  await flushPromises()
  expect(page.text()).toContain('开启自动对账')
  expect(page.find('table').exists()).toBe(false)
  await page.get('button').trigger('click')
  await flushPromises()
  expect(client.put).toHaveBeenCalledWith('/admin/profit-operations/reconciliation/settings', { enabled: true })
  await page.get('input').setValue('2024-02-29')
  await flushPromises()
  expect(client.request).toHaveBeenLastCalledWith(expect.objectContaining({ method: 'GET', params: { day: '2024-02-29' } }))
  client.request.mockResolvedValueOnce({ data: { enabled: true, rows: [
    { dimension: 'wallet', dimension_key: 'a', status: 'ok', price_status: 'price_suspect', declared_multiplier: 2.8, actual_multiplier: 2.85, price_deviation: 0.01786 },
    { dimension: 'group', dimension_key: 'g', status: 'negative' },
    { dimension: 'price', dimension_key: 'p', status: 'unavailable', segments: [{ expected: 0.000003, actual: null, token_ratio: null }] }
  ] } })
  await page.get('.btn-primary').trigger('click')
  await flushPromises()
  expect(client.request).toHaveBeenLastCalledWith(expect.objectContaining({ method: 'POST', params: { day: '2024-02-29' } }))
  const rows = page.findAll('tbody tr')
  expect(rows[0].text()).toContain('1.79%')
  expect(rows[0].classes().join(' ')).toContain('yellow')
  expect(rows[1].text()).toContain('3 / — / —')
  expect(rows[2].classes().join(' ')).toContain('red')
})
