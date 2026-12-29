import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it } from 'vitest'
import QQBotWorkspaceLayout from '@/components/admin/qqbot/QQBotWorkspaceLayout.vue'
import zh from '@/i18n/locales/zh'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'

it('shows the QQ workspace sidebar and preserves route selection across pages', async () => {
  const pinia = createPinia(); setActivePinia(pinia)
  useAuthStore().user = { id: 1, role: 'admin' } as User
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }] })
  await router.push('/admin/qqbot/overview'); await router.isReady()
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  const w = mount(QQBotWorkspaceLayout, { global: { plugins: [pinia, router, i18n] }, props: { selectedChild: 'overview' } })
  expect(w.get('h1').text()).toBe(zh.qqbot.title)
  expect(w.get('header p').text()).toBe(zh.qqbot.adminDescription)
  expect(w.findAll('nav a')).toHaveLength(8)
  for (const name of ['overview', 'setup', 'groups', 'config', 'activities', 'bindings', 'records']) {
    const path = '/admin/qqbot/' + name
    await router.push(path)
    expect(w.findAll('a[aria-current="page"]')).toHaveLength(1)
    expect(w.get('a[aria-current="page"]').attributes('href')).toBe(path)
  }
  await router.push('/admin/qqbot/activities?tab=lottery')
  await w.setProps({ selectedChild: 'lottery' })
  expect(w.get('button[aria-current="page"]').text()).toBe(zh.qqbot.lotteryTitle)
  expect(w.get('a[href="/admin/orders/coupons"]').exists()).toBe(true)
  w.unmount()
})
