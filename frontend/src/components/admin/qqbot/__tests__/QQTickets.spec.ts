import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import QQTickets from '../QQTickets.vue'

const getSettings = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin/settings', () => ({ getSettings }))

it.each(['zh', 'en'])('%s refreshes read-only limits and keeps recall options independent', async locale => {
  const config = { min_total_recharge: 501, min_account_age_days: 8, max_open_per_user: 4 }
  getSettings.mockResolvedValue({ support_ticket_config: config })
  const modelValue = {
    enabled: true, create: true, reply: true, list: true, sensitive: true,
    guide: true, recall: true, recall_created: true
  }
  const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
  const wrapper = mount(QQTickets, {
    props: { modelValue, busy: false }, global: { plugins: [i18n] }
  })
  await flushPromises()
  expect(wrapper.findAll('input')).toHaveLength(8)
  expect(wrapper.findAll('dd').map(field => field.text())).toEqual(['501', '8', '4', '10'])
  expect(wrapper.text()).not.toContain('qqbot.tickets.')
  config.min_total_recharge = 600
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(wrapper.get('dd').text()).toBe('600')
  const sensitive = wrapper.findAll('label').find(label => label.text() === i18n.global.t('qqbot.tickets.sensitive'))!
  await sensitive.get('input').setValue(false)
  expect(wrapper.emitted('update:modelValue')).toEqual([[{ ...modelValue, sensitive: false, recall: false }]])
})
