import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Component } from 'vue'
import common from '@/i18n/locales/en/common'
import companySites from '@/i18n/locales/en/companySites'
import SubsiteConsoleView from '../SubsiteConsoleView.vue'
import SubsitePricingView from '../SubsitePricingView.vue'
import SubsiteCustomersView from '../SubsiteCustomersView.vue'
import SubsiteAnnouncementsView from '../SubsiteAnnouncementsView.vue'

const client = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
const app = vi.hoisted(() => ({ fetchPublicSettings: vi.fn(), cachedPublicSettings: {}, showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
vi.mock('@/stores', () => ({ useAppStore: () => app, useAuthStore: () => ({ user: { id: 41, balance: 25 } }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/CaptchaChallenge.vue', () => ({ default: { template: '<div />', methods: { reset: vi.fn() } } }))

const site = { id: 7, site_name: 'Demo', site_subtitle: '', logo_url: '', contact_url: '', footer_text: '', status: 'active' }
const config = {
  enabled: true, opening_fee: 2, platform_domain_suffixes: ['example.com'],
  platform_prefix_min_length: 4, platform_reserved_prefixes: ['admin']
}
const group = {
  group_id: 15, group_name: 'Channel One', floor: 1.2, effective_sell_multiplier: 1.56,
  markup_override: null, sell_multiplier: null, source: 'markup_rate'
}
let data: Record<string, unknown>

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  app.cachedPublicSettings = {}
  data = {
    '/my-sites': [site], '/my-sites/opening-config': config, '/my-sites/7/domains': [],
    '/my-sites/7/markup': { markup_rate: 0.3 }, '/my-sites/7/groups': [group],
    '/my-sites/7/customers': [], '/my-sites/7/ledger': { totals: { commission: 0, pending: 0, settled: 0 }, entries: [] }
  }
  client.get.mockImplementation(async path => {
    if (!(path in data)) throw new Error(`Unexpected GET: ${path}`)
    if (data[path] instanceof Error) throw data[path]
    return { data: data[path] }
  })
  client.put.mockResolvedValue({ data: { updated: true } })
  client.delete.mockResolvedValue({ data: { updated: true } })
})

async function render(view: Component) {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, companySites } } })
  const wrapper = mount(view, {
    global: { plugins: [i18n, createPinia()], stubs: { RouterLink: RouterLinkStub, SubsiteDomainGuidePanel: true, Teleport: true } }
  })
  await flushPromises()
  expect(wrapper.findAllComponents(RouterLinkStub).slice(0, 4).map(link => link.props('to')))
    .toEqual(['/my-sites', '/my-sites/pricing', '/my-sites/customers', '/my-sites/announcements'])
  return wrapper
}

describe('Subsite opening and settings', () => {
  it('allows deferring a domain without sending hidden fields', async () => {
    data['/my-sites'] = []
    data['/my-sites/opening-config'] = { ...config, platform_domain_suffixes: [] }
    client.post.mockResolvedValue({ data: { site } })
    const wrapper = await render(SubsiteConsoleView)
    expect(wrapper.find('[value="platform"]').exists()).toBe(false)
    await wrapper.get('#site-name').setValue('Demo')
    await wrapper.get('[name="custom_domain"]').setValue('invalid')
    await wrapper.get('[value="none"]').setValue()
    for (const check of wrapper.findAll('input[type="checkbox"]')) await check.setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(client.post).toHaveBeenCalledWith('/my-sites', { site_name: 'Demo', domain_mode: 'none' })
  })

  it('explains invalid fields and submits a password-free application with the selected prefix', async () => {
    data['/my-sites'] = []
    client.post.mockResolvedValue({ data: { site } })
    const wrapper = await render(SubsiteConsoleView)
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(wrapper.text()).toContain(companySites.opening.invalidName)
    expect(wrapper.text()).toContain(companySites.opening.agreeRequired)
    await wrapper.get('#site-name').setValue(' Demo ')
    await wrapper.get('#site-logo').setValue('http://example.com/logo.png')
    expect(wrapper.text()).toContain(companySites.opening.invalidLogo)
    await wrapper.get('#site-logo').setValue('')
    const prefix = wrapper.get('[name="platform_prefix"]')
    await prefix.setValue('abc')
    expect(wrapper.text()).toContain('at least 4')
    await prefix.setValue('admin')
    expect(wrapper.text()).toContain(companySites.opening.prefixReserved)
    await prefix.setValue('-bad')
    expect(wrapper.text()).toContain(companySites.opening.invalidPrefix)
    await wrapper.get('form').trigger('submit')
    expect(client.post).not.toHaveBeenCalled()
    await prefix.setValue('demo')
    for (const check of wrapper.findAll('input[type="checkbox"]')) await check.setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(client.post).toHaveBeenCalledWith('/my-sites', {
      site_name: 'Demo', domain_mode: 'platform', platform_prefix: 'demo', platform_suffix: 'example.com'
    })
    expect(wrapper.text()).toContain(companySites.brand)
  })

  it('shows invalid and taken domains inline, resets CAPTCHA and preserves the one-time TXT receipt', async () => {
    data['/my-sites'] = []
    app.cachedPublicSettings = { turnstile_enabled: true, turnstile_site_key: 'public' }
    const domain = { id: 3, domain: 'new.example.com', kind: 'custom', status: 'pending', verification_token: 'proof' }
    client.post.mockRejectedValueOnce({ metadata: { custom_domain: 'DOMAIN_TAKEN' } }).mockResolvedValue({ data: { site, domain } })
    const wrapper = await render(SubsiteConsoleView)
    await wrapper.get('#site-name').setValue('Demo')
    await wrapper.get('[value="custom"]').setValue()
    const input = wrapper.get('[name="custom_domain"]')
    await input.setValue('https://example.com')
    expect(wrapper.text()).toContain(companySites.opening.invalidDomain)
    for (const check of wrapper.findAll('input[type="checkbox"]')) await check.setValue(true)
    await input.setValue('old.example.com')
    const challenge = wrapper.getComponent({ name: 'CaptchaChallenge' })
    challenge.vm.$emit('verify', 'first')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(companySites.opening.domainUnavailable)
    expect(wrapper.text()).toContain(companySites.opening.captchaRequired)
    await input.setValue(domain.domain)
    challenge.vm.$emit('verify', 'second')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(client.post).toHaveBeenLastCalledWith('/my-sites', {
      site_name: 'Demo', domain_mode: 'custom', custom_domain: domain.domain, turnstile_token: 'second'
    })
    expect(wrapper.text()).toContain('_sub2api-verification.new.example.com TXT proof')
  })

  it('saves only branding fields and adds and verifies a domain without fetching prices', async () => {
    const wrapper = await render(SubsiteConsoleView)
    const [branding, domains] = wrapper.findAll('form')
    await branding.get('input').setValue('Updated')
    await branding.trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith('/my-sites/7/brand', {
      site_name: 'Updated', site_subtitle: '', logo_url: '', contact_url: '', footer_text: ''
    })
    const domain = { id: 2, domain: 'demo.example.com', status: 'pending', kind: 'custom' }
    data['/my-sites/7/domains'] = [domain]
    client.post.mockResolvedValue({ data: { ...domain, verification_token: 'txt-proof' } })
    await domains.get('input').setValue(domain.domain)
    await domains.trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('TXT txt-proof')
    await wrapper.get('li button').trigger('click')
    await flushPromises()
    expect(client.post).toHaveBeenLastCalledWith('/my-sites/7/domains/2/verify')
    expect(wrapper.text()).not.toContain('txt-proof')
    expect(client.get).not.toHaveBeenCalledWith('/my-sites/7/groups')
  })
})

describe('Subsite channel pricing', () => {
  it('directs unopened accounts to settings without requesting pricing', async () => {
    data['/my-sites'] = []
    const wrapper = await render(SubsitePricingView)
    expect(wrapper.text()).toContain(companySites.openFirst)
    expect(client.get).toHaveBeenCalledTimes(1)
  })

  it('shows the alias and the server price without reapplying the global markup', async () => {
    data['/my-sites/7/groups'] = [{
      ...group, display_name: 'Local channel', floor: 0.1, effective_sell_multiplier: 0.125,
      markup_override: 0.25, source: 'markup_override'
    }]
    const wrapper = await render(SubsitePricingView)
    const row = wrapper.get('tbody tr')
    expect(row.text()).toContain('Local channel')
    expect(row.text()).toContain('0.1×')
    expect(row.text()).toContain('0.125×')
    expect(row.text()).toContain('Override · 25%')
    expect(client.put).not.toHaveBeenCalled()
  })

  it('saves the customer-facing group name independently from pricing', async () => {
    const wrapper = await render(SubsitePricingView)
    const labelInput = wrapper.get('#subsite-display-name-15')
    await labelInput.setValue('Customer channel')
    await wrapper.get('tbody button').trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith('/my-sites/7/groups', { group_id: 15, display_name: 'Customer channel' })
  })

  it('uses server prices, converts percentages, supports a zero override and deletes it to inherit', async () => {
    const wrapper = await render(SubsitePricingView)
    const global = wrapper.get('form')
    const percent = global.get('input')
    expect(percent.element.value).toBe('30')
    expect(wrapper.text()).toContain('1.2×')
    expect(wrapper.text()).toContain('1.56×')
    for (const invalid of ['-1', '', '0.00001']) {
      await percent.setValue(invalid)
      expect(global.text()).toContain(companySites.invalidMarkup)
      await global.trigger('submit')
      expect(client.put).not.toHaveBeenCalled()
    }
    await percent.setValue('12.3456')
    await global.trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith('/my-sites/7/markup', { markup_rate: 0.123456 })
    await wrapper.get('tbody td:last-child button').trigger('click')
    await wrapper.get('tbody form input').setValue('0')
    data['/my-sites/7/groups'] = [{ ...group, markup_override: 0, effective_sell_multiplier: 1.2 }]
    await wrapper.get('tbody form').trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenLastCalledWith('/my-sites/7/groups', { group_id: 15, markup_override: 0 })
    expect(wrapper.text()).toContain('Override · 0%')
    data['/my-sites/7/groups'] = [group]
    await wrapper.findAll('tbody td:last-child button')[1].trigger('click')
    await flushPromises()
    expect(client.delete).toHaveBeenCalledWith('/my-sites/7/groups/15')
    expect(wrapper.get('tbody').text()).toContain(companySites.inherited)
  })

  it('distinguishes a pricing error from a genuine empty catalog and retries independently', async () => {
    data['/my-sites/7/groups'] = new Error('Unavailable')
    const wrapper = await render(SubsitePricingView)
    expect(wrapper.get('[role="alert"]').text()).toContain(companySites.groupsError)
    expect(wrapper.text()).not.toContain(companySites.noGroups)
    expect(wrapper.get('form input').element.value).toBe('30')
    data['/my-sites/7/groups'] = []
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(companySites.noGroupsHint)
  })

  it('shows inactive sites as read-only and recognizes fixed overrides', async () => {
    data['/my-sites'] = [{ ...site, status: 'pending' }]
    data['/my-sites/7/groups'] = [{ ...group, sell_multiplier: 2 }]
    const wrapper = await render(SubsitePricingView)
    expect(wrapper.text()).toContain(companySites.inactiveHint)
    expect(wrapper.text()).toContain(companySites.fixedPrice)
    expect(wrapper.get('form input').attributes('disabled')).toBeDefined()
    expect(wrapper.get('tbody button').attributes('disabled')).toBeDefined()
  })
})

describe('Subsite announcements', () => {
  const path = '/my-sites/7/announcements'
  const fields = { title: 'QQ support', content: 'Weekdays', status: 'active', notify_mode: 'popup', show_in_header: true }
  const item = { ...fields, id: 42, targeting: { subsite_id: 7 }, created_by: 41 }
  const list = { items: [item], total: 1, page: 1, pages: 1 }

  it('retains failed edits, publishes to the owner route and refreshes the list', async () => {
    data[path] = { ...list, items: [], total: 0 }
    const wrapper = await render(SubsiteAnnouncementsView)
    expect(wrapper.text()).toContain(companySites.notice.empty)
    expect(wrapper.get('nav [data-testid="new-feature-badge"]').exists()).toBe(true)
    await wrapper.get('section button.btn-primary').trigger('click')
    expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeDefined()
    const title = wrapper.get('input[name="title"]')
    await title.setValue('分'.repeat(67))
    expect(wrapper.text()).toContain(companySites.notice.titleLimit)
    await title.setValue(' QQ support ')
    await wrapper.get('textarea').setValue(' Weekdays ')
    for (const check of wrapper.findAll('input[type="checkbox"]')) await check.setValue(true)
    client.post.mockRejectedValueOnce(new Error('Offline')).mockResolvedValue({ data: item })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(app.showError).toHaveBeenCalledWith('Offline')
    expect(wrapper.get('textarea').element.value).toBe(' Weekdays ')
    data[path] = list
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(client.post).toHaveBeenLastCalledWith(path, fields)
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('li').text()).toContain(fields.title)
    expect(client.get).toHaveBeenLastCalledWith(path, { params: { page: 1, page_size: 10 } })
  })

  it('edits, withdraws and confirms deletion without copying server-owned fields', async () => {
    data[path] = list
    const wrapper = await render(SubsiteAnnouncementsView)
    const button = (text: string) => wrapper.findAll('li button').find(btn => btn.text() === text)!
    await button('Edit').trigger('click')
    await wrapper.get('textarea').setValue('Daily')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(path + '/42', { ...fields, content: 'Daily' })
    await button(companySites.notice.archive).trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenLastCalledWith(path + '/42', { ...fields, status: 'archived' })
    await button('Delete').trigger('click')
    expect(client.delete).not.toHaveBeenCalled()
    await wrapper.getComponent({ name: 'ConfirmDialog' }).vm.$emit('confirm')
    await flushPromises()
    expect(client.delete).toHaveBeenCalledWith(path + '/42')
  })

  it('saves a quiet draft and does not offer a second submission if the reload fails', async () => {
    data[path] = list
    const wrapper = await render(SubsiteAnnouncementsView)
    await wrapper.get('section button.btn-primary').trigger('click')
    await wrapper.get('input[name="title"]').setValue('Maintenance')
    await wrapper.get('textarea').setValue('Tonight')
    data[path] = new Error('Reload failed')
    client.post.mockResolvedValue({ data: item })
    await wrapper.findAll('form button').find(btn => btn.text() === companySites.notice.draft)!.trigger('click')
    await flushPromises()
    expect(client.post).toHaveBeenCalledWith(path, {
      title: 'Maintenance', content: 'Tonight', status: 'draft', notify_mode: 'silent', show_in_header: false
    })
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('Reload failed')
  })

  it('keeps inactive sites read-only', async () => {
    data['/my-sites'] = [{ ...site, status: 'suspended' }]
    data[path] = list
    const wrapper = await render(SubsiteAnnouncementsView)
    expect(wrapper.text()).toContain(companySites.notice.inactive)
    expect(wrapper.findAll('section button').map(btn => btn.text())).toEqual([companySites.notice.preview])
  })
})

describe('Subsite customers and settlements', () => {
  it('shows customer balances, all totals and ledger details', async () => {
    data['/my-sites/7/customers'] = [{ id: 9, username: 'Ava', email: 'ava@example.com', balance: 30, status: 'active' }]
    data['/my-sites/7/ledger'] = {
      totals: { commission: 15, pending: 5, settled: 10 },
      entries: [{ id: 1, user_id: 9, actual_cost: 24, purchase_amount: 19, commission_amount: 5, settlement_status: 'pending' }]
    }
    const wrapper = await render(SubsiteCustomersView)
    expect(wrapper.findAll('.stat-value').map(item => item.text())).toEqual(['$15.00', '$5.00', '$10.00'])
    for (const value of ['Ava', '$30.00', '$24.00', '$19.00', companySites.settlementHint]) expect(wrapper.text()).toContain(value)
    expect(wrapper.findAll('tbody')[1].text()).toContain(companySites.pending)
  })

  it('does not treat a failed request as an unopened site and retries to empty tables', async () => {
    client.get.mockRejectedValueOnce(new Error('Offline'))
    const wrapper = await render(SubsiteCustomersView)
    expect(wrapper.get('[role="alert"]').text()).toContain('Offline')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(companySites.noCustomers)
    expect(wrapper.text()).toContain(companySites.noEntries)
  })
})
