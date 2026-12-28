import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/en/common'
import companySites from '@/i18n/locales/en/companySites'
import CollaborationView from '../CollaborationView.vue'

const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
const app = vi.hoisted(() => ({ fetchPublicSettings: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { id: 1 } }), useAppStore: () => app }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/admin/operations/SmartOpsPageHeader.vue', () => ({ default: { template: '<header />' } }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { template: '<div />' } }))

const teamPath = '/admin/collaboration/settings'
const sitePath = '/admin/subsites/settings'
const groupPath = '/admin/subsites/7/groups'
const initial = {
  subsites_enabled: true, subsite_opening_fee: 25,
  commission_freeze_days: 10, commission_platform_percent: 3,
  subsite_platform_prefix_min_length: 6,
  subsite_platform_domain_suffixes: ['example.org', 'example.net'],
  subsite_platform_reserved_prefixes: ['admin', 'api']
}
let data: Record<string, unknown>

beforeEach(() => {
  vi.resetAllMocks()
  const usage = { today: { requests: 2, amount: 0.25 }, last_7_days: { requests: 8, amount: 1.75 } }
  data = {
    '/admin/collaboration/overview': { total_sites: 1, active_sites: 1, pending_sites: 0, ...usage },
    '/admin/subsites/7/ops-groups': [{ group_id: 8, group_name: 'Original', display_name: 'Local group', sell_multiplier: 1.5, ...usage }],
    [teamPath]: { teams_enabled: false },
    [sitePath]: { ...initial },
    '/admin/subsites': [{ id: 7, site_name: 'Local', owner_user_id: 1, status: 'active' }],
    '/admin/groups': { items: [{ id: 8, name: 'Original' }, { id: 9, name: 'Another' }] },
    [groupPath]: [{ group_id: 8, group_name: 'Original', display_name: 'Local group' }]
  }
  client.get.mockImplementation(async path => {
    if (!(path in data)) throw new Error(`Unexpected GET ${path}`)
    if (data[path] instanceof Error) throw data[path]
    return { data: data[path] }
  })
  client.put.mockImplementation(async (path, payload) => {
    if (path === groupPath) return { data: { added: 1 } }
    if (path === teamPath) data[path] = { teams_enabled: payload.teams_enabled }
    if (path === sitePath) {
      data[path] = Object.fromEntries(Object.keys(initial).map(key => [key, payload[key]]))
    }
    return { data: data[path] }
  })
})

async function render() {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, companySites } } })
  const wrapper = mount(CollaborationView, { global: { plugins: [i18n], stubs: { CommissionPanel: true } } })
  await flushPromises()
  return wrapper
}

describe('admin collaboration settings', () => {
  it('loads usage on entry and group details only on expansion', async () => {
    const wrapper = await render()
    expect(wrapper.get('section').text()).toContain('2 requests · Spend 0.25')
    expect(client.get).not.toHaveBeenCalledWith('/admin/subsites/7/ops-groups')
    const button = wrapper.findAll('button').find(b => b.text() === companySites.dashboard.expand)!
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('tbody td').map(cell => cell.text())).toEqual([
      'Original', 'Local group', '1.5', '2 requests · Spend 0.25', '8 requests · Spend 1.75'
    ])
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.find('tbody').exists()).toBe(false)
    wrapper.unmount()
  })

  it('loads the subsite endpoint and keeps the fee and domains when toggling the feature', async () => {
    const wrapper = await render()
    const [team, site] = wrapper.findAll<HTMLInputElement>('input[type="checkbox"]')
    expect(team.element.checked).toBe(false)
    expect(site.element.checked).toBe(true)
    const numbers = wrapper.findAll<HTMLInputElement>('input[type="number"]')
    expect(numbers.map(input => input.element.value)).toEqual(['10', '3', '25', '6'])
    expect(wrapper.findAll('textarea').map(input => input.element.value)).toEqual(['example.org\nexample.net', 'admin\napi'])
    await site.setValue(false)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(data[sitePath]).toEqual({ ...initial, subsites_enabled: false })
    expect(client.put).toHaveBeenCalledWith(teamPath, { teams_enabled: false })
    expect(app.fetchPublicSettings).toHaveBeenCalledWith(true)
    wrapper.unmount()

    const reloaded = await render()
    const toggle = reloaded.findAll<HTMLInputElement>('input[type="checkbox"]')[1]
    expect(toggle.element.checked).toBe(false)
    await toggle.setValue(true)
    await reloaded.get('form').trigger('submit')
    await flushPromises()
    reloaded.unmount()
    const enabled = await render()
    expect(enabled.findAll<HTMLInputElement>('input[type="checkbox"]')[1].element.checked).toBe(true)
    expect(data[sitePath]).toEqual(initial)
  })

  it('persists normalized suffixes, reserved prefixes and fee from the second form', async () => {
    const wrapper = await render()
    const form = wrapper.findAll('form')[1]
    await form.get('input[step="0.01"]').setValue('12.5')
    await form.findAll('textarea')[0].setValue(' example.com \n\n')
    await form.findAll('textarea')[1].setValue(' WWW\nAdmin ')
    await form.trigger('submit')
    await flushPromises()
    expect(data[sitePath]).toEqual({
      ...initial, subsite_opening_fee: 12.5,
      subsite_platform_domain_suffixes: ['example.com'],
      subsite_platform_reserved_prefixes: ['www', 'admin']
    })
  })

  it('blocks default writes after a failed settings read and supports retry', async () => {
    data[sitePath] = new Error('Unavailable')
    const wrapper = await render()
    expect(wrapper.get('[role="alert"]').text()).toContain('Unavailable')
    expect(wrapper.find('form').exists()).toBe(false)
    data[sitePath] = initial
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[step="0.01"]').element.value).toBe('25')
    expect(client.put).not.toHaveBeenCalled()
  })

  it('does not report a successful refresh when the subsite write fails', async () => {
    const wrapper = await render()
    client.put.mockResolvedValueOnce({ data: {} }).mockRejectedValueOnce(new Error('Save failed'))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('Save failed')
    expect(app.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it('submits the selected group ID without overriding any price or existing authorization', async () => {
    const wrapper = await render()
    const button = wrapper.findAll('button').find(b => b.text() === companySites.pricing)
    await button!.trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLOptionElement>('option[value="8"]').element.disabled).toBe(true)
    await wrapper.get('select').setValue('9')
    await wrapper.findAll('form')[2].trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenCalledTimes(1)
    expect(client.put).toHaveBeenCalledWith(groupPath, { group_ids: [9] })
  })

  it('uses the full group list when the first page is full and reports a no-op', async () => {
    data['/admin/groups'] = {
      items: Array.from({ length: 100 }, (_, i) => ({ id: i + 1, name: String(i + 1) }))
    }
    data['/admin/groups/all'] = [{ id: 101, name: 'Later group' }]
    const wrapper = await render()
    const button = wrapper.findAll('button').find(b => b.text() === companySites.pricing)
    await button!.trigger('click')
    await flushPromises()
    await wrapper.get('select').setValue('101')
    client.put.mockResolvedValueOnce({ data: { added: 0 } })
    await wrapper.findAll('form')[2].trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(groupPath, { group_ids: [101] })
    expect(wrapper.get('[role="alert"]').text()).toBe(companySites.groupNotAdded)
    expect(app.showSuccess).not.toHaveBeenCalled()
  })
})
