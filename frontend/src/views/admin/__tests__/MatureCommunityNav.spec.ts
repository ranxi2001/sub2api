import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it } from 'vitest'
import QQCommunityNav from '@/components/admin/qqbot/QQCommunityNav.vue'
import zh from '@/i18n/locales/zh'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'

it('keeps the QQ entry selected above the local tabs across all QQ workspaces', async () => {
  const pinia = createPinia(); setActivePinia(pinia)
  useAuthStore().user = { id: 1, role: 'admin' } as User
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }] })
  await router.push('/admin/qqbot/overview'); await router.isReady()
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  const w = mount(QQCommunityNav, { global: { plugins: [pinia, router, i18n] } })
  expect(w.findAll('h1')).toHaveLength(1)
  expect(w.get('h1').text()).toBe(zh.qqbot.title)
  expect(w.get('header p').text()).toBe(zh.qqbot.adminDescription)
  const main = w.get('nav[aria-label="智能运维"]')
  const sub = w.get('nav[aria-label="QQ 机器人"]')
  expect(w.get('header').element.nextElementSibling).toBe(main.element)
  expect(main.element.compareDocumentPosition(sub.element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  for (const name of ['overview', 'setup', 'groups', 'config', 'activities', 'bindings', 'records']) {
    const path = '/admin/qqbot/' + name
    await router.push(path + '?tab=test')
    expect(main.findAll('a[aria-current="page"]')).toHaveLength(1)
    expect(main.get('a[aria-current="page"]').attributes('href')).toBe('/admin/qqbot/overview')
    expect(sub.get('a[aria-current="page"]').attributes('href')).toBe(path)
  }
  w.unmount()
})
