import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, KeepAlive, reactive, ref } from 'vue'
import UsageTroubleshooting from '../UsageTroubleshooting.vue'
import { usageSupportSummary, usageErrorGuidance } from '@/utils/usageTroubleshooting'
import type { UserErrorRequestDetail } from '@/types'

const mocks = vi.hoisted(() => ({ copy: vi.fn(), summary: vi.fn(), create: vi.fn(), error: vi.fn() }))
const auth = reactive({ user: { id: 41 } })
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
const settings = reactive({ support_ticket_enabled: true })
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: settings, showError: mocks.error, showSuccess: vi.fn() }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: mocks.copy }) }))
vi.mock('@/api/supportTickets', async () => ({ ...await vi.importActual('@/api/supportTickets'), getMySummary: mocks.summary, createTicket: mocks.create }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual('vue-i18n'), useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
const detail: UserErrorRequestDetail = {
  id: 42, request_id: 'req-demo-499', created_at: '2026-12-06T03:00:00Z',
  model: 'demo-model', inbound_endpoint: '/v1/responses', status_code: 499,
  category: 'upstream', platform: 'openai', message: 'private message',
  key_name: 'private key name', key_deleted: false, group_name: 'Demo group',
  client_ip: '203.0.113.42', user_agent: 'private agent', error_body: 'private body',
}
const dialog = { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' }
function render(value = detail) { return mount(UsageTroubleshooting, { props: { detail: value }, global: { stubs: { BaseDialog: dialog, Select: true } } }) }
beforeEach(() => { vi.clearAllMocks(); auth.user = { id: 41 }; settings.support_ticket_enabled = true; mocks.summary.mockResolvedValue({ open_count: 0, max_open: 5, categories: [], notice: '' }); mocks.create.mockResolvedValue({ ticket: { id: 1 }, messages: [] }) })

describe('usage troubleshooting', () => {
  it('copies the complete request ID and an explicit summary allowlist', async () => {
    const wrapper = render()
    await wrapper.get('[data-testid="copy-error-request-id"]').trigger('click')
    expect(mocks.copy).toHaveBeenCalledWith('req-demo-499')
    await wrapper.get('[data-testid="copy-error-summary"]').trigger('click')
    const summary = mocks.copy.mock.calls[1][0]
    expect(summary).toContain('Time: 2026-12-06T03:00:00Z')
    expect(summary).toContain('Category: upstream')
    for (const secret of ['private', '203.0.113', '/v1/responses']) expect(summary).not.toContain(secret)
  })
  it('keeps the original category and describes 499 without inferring who caused it', () => {
    expect(usageErrorGuidance(detail)).toBe('usage.troubleshooting.disconnected')
    expect(usageSupportSummary(detail)).toContain('Category: upstream')
    expect(usageErrorGuidance({ ...detail, status_code: 200, category: 'transport_error' })).toBe('usage.troubleshooting.transport')
  })
  it('hides missing ID copy and keeps the record reference usable', () => {
    const wrapper = render({ ...detail, request_id: undefined })
    expect(wrapper.find('[data-testid="copy-error-request-id"]').exists()).toBe(false)
    expect(usageSupportSummary({ ...detail, request_id: undefined })).toContain('Error record: 42')
  })
  it('prefills the real form but only submits after an explicit submit event', async () => {
    const wrapper = render()
    await wrapper.get('[data-testid="error-create-ticket"]').trigger('click'); await flushPromises()
    expect(mocks.create).not.toHaveBeenCalled()
    expect((wrapper.get('[data-testid="ticket-body"]').element as HTMLTextAreaElement).value).toBe(usageSupportSummary(detail))
    await wrapper.get('[data-testid="ticket-create-form"]').trigger('submit'); await flushPromises()
    expect(mocks.create).toHaveBeenCalledWith({ category: '', title: 'usage.troubleshooting.ticketTitle', body: usageSupportSummary(detail), attachment_ids: [] })
  })
  it('keeps the support feature switch and ticket limit enforced', async () => {
    settings.support_ticket_enabled = false
    const wrapper = render()
    expect(wrapper.find('[data-testid="error-create-ticket"]').exists()).toBe(false)
    expect(mocks.summary).not.toHaveBeenCalled()
    settings.support_ticket_enabled = true; await flushPromises()
    mocks.summary.mockResolvedValueOnce({ open_count: 5, max_open: 5, categories: [], notice: '' })
    await wrapper.get('[data-testid="error-create-ticket"]').trigger('click'); await flushPromises()
    expect(wrapper.get('[data-testid="ticket-submit"]').attributes('disabled')).toBeDefined()
  })
  it('does not open a stale draft when the selected error changes', async () => {
    let resolve!: (value: unknown) => void
    mocks.summary.mockReturnValueOnce(new Promise(r => { resolve = r }))
    const wrapper = render()
    await wrapper.get('[data-testid="error-create-ticket"]').trigger('click')
    await wrapper.setProps({ detail: { ...detail, id: 43, request_id: 'new-request' } })
    resolve({ open_count: 0, max_open: 5, categories: [], notice: '' }); await flushPromises()
    expect(wrapper.find('[data-testid="ticket-create-form"]').exists()).toBe(false)
  })
  it('ignores late errors after unmount without showing a toast', async () => {
    let reject!: (error: Error) => void
    mocks.summary.mockReturnValueOnce(new Promise((_, r) => { reject = r }))
    const wrapper = render()
    await wrapper.get('[data-testid="error-create-ticket"]').trigger('click')
    wrapper.unmount()
    reject(new Error('late failure')); await flushPromises()
    expect(mocks.error).not.toHaveBeenCalled()
  })
  it('hides the old user detail and discards the pending ticket response on account switch', async () => {
    let resolve!: (value: unknown) => void
    mocks.summary.mockReturnValueOnce(new Promise(r => { resolve = r }))
    const wrapper = render()
    await wrapper.get('[data-testid="error-create-ticket"]').trigger('click')
    auth.user = { id: 99 }; await flushPromises()
    resolve({ open_count: 0, max_open: 5, categories: [], notice: '' }); await flushPromises()
    expect(wrapper.find('[data-testid="usage-troubleshooting"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="ticket-create-form"]').exists()).toBe(false)
    expect(mocks.create).not.toHaveBeenCalled()
  })

  it('invalidates a pending draft while a KeepAlive view is deactivated', async () => {
    let resolve!: (value: unknown) => void
    mocks.summary.mockReturnValueOnce(new Promise(r => { resolve = r }))
    const visible = ref(true)
    const host = mount(defineComponent({ setup: () => () => h(KeepAlive, null, { default: () => visible.value ? h(UsageTroubleshooting, { detail }) : null }) }), {
      global: { stubs: { BaseDialog: dialog, Select: true } },
    })
    await host.get('[data-testid="error-create-ticket"]').trigger('click')
    visible.value = false; await flushPromises()
    resolve({ open_count: 0, max_open: 5, categories: [], notice: '' }); await flushPromises()
    visible.value = true; await flushPromises()
    expect(host.find('[data-testid="ticket-create-form"]').exists()).toBe(false)
    expect(host.get('[data-testid="error-create-ticket"]').attributes('disabled')).toBeUndefined()
  })

})
