import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import GroupAPIFormatsField from '@/components/admin/group/GroupAPIFormatsField.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import UpstreamRoutesEditor from '../UpstreamRoutesEditor.vue'

const badge = '[data-testid="new-feature-badge"]'

// The account and group forms announce one feature, next to an older notice (A)
// and a later one (C).
const Page = defineComponent(() => () => h('div', [
  h('div', { id: 'a' }, h(NewFeatureBadge, { noticeId: NEW_FEATURE_NOTICES.modelPlazaDetails, userId: 7 })),
  h('div', { id: 'account' }, h(UpstreamRoutesEditor, { modelValue: [], userId: 7 })),
  h('div', { id: 'group' }, h(GroupAPIFormatsField, { modelValue: [], userId: 7 })),
  h('div', { id: 'c' }, h(NewFeatureBadge, { noticeId: 'a-later-feature', userId: 7 }))
]))

function open() {
  const pinia = createPinia() // A reload keeps only localStorage.
  setActivePinia(pinia)
  const wrapper = mount(Page, {
    global: { plugins: [pinia, createI18n({ legacy: false, locale: 'zh', messages: { zh: {} }, missingWarn: false, fallbackWarn: false })], stubs: { Icon: true } }
  })
  return { wrapper, shown: () => ['a', 'account', 'group', 'c'].filter(id => wrapper.find(`#${id} ${badge}`).exists()) }
}

describe('upstream routes notice', () => {
  beforeEach(() => localStorage.clear())

  it.each(['account', 'group'])('is dismissed everywhere from the %s form and stays dismissed', async (place) => {
    const first = open()
    useNewFeatureNoticeStore().dismiss(7, NEW_FEATURE_NOTICES.modelPlazaDetails)
    await first.wrapper.vm.$nextTick()
    expect(first.shown(), 'an older dismissal does not hide the new notice').toEqual(['account', 'group', 'c'])

    await first.wrapper.get(`#${place} ${badge}`).trigger('click')
    expect(first.shown()).toEqual(['c'])
    first.wrapper.unmount()
    expect(open().shown(), 'after a reload').toEqual(['c'])
  })
})
