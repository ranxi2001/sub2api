import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import type { AxiosAdapter } from 'axios'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ModelWhitelistSelector from '../ModelWhitelistSelector.vue'
import BulkEditAccountModal from '../BulkEditAccountModal.vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { i18n, loadLocaleMessages } from '@/i18n'

const adapter = apiClient.defaults.adapter
const calls: number[] = []
let checkRisk: (() => Promise<object>) | undefined
const bulkWrites: object[] = []
// Transport fixture only; this does not substitute for the existing PostgreSQL readback gate.
const savedMappings = new Map<number, Record<string, string>>()
const wrappers: { unmount(): void }[] = []
const start = '[data-testid="batch-upstream-start"]'
const row = (id: number) => `[data-sync-account="${id}"]`

function fixture(ids: number[], sync: (id: number) => Promise<object>, role = 'admin') {
  const pinia = createPinia()
  useAuthStore(pinia).user = { id: 17, role } as ReturnType<typeof useAuthStore>['user']
  apiClient.defaults.adapter = (async config => {
    let data = {}
    if (config.url === '/admin/accounts/check-mixed-channel') {
      data = await checkRisk!()
    } else if (config.url === '/admin/accounts/bulk-update') {
      const write = JSON.parse(config.data)
      bulkWrites.push(write)
      if (write.credentials?.model_mapping) {
        for (const id of write.account_ids ?? []) savedMappings.set(id, write.credentials.model_mapping)
      }
      data = { success: 2, failed: 0, results: [] }
    } else if (config.method === 'post') {
      const match = /^\/admin\/accounts\/(\d+)\/models\/sync-upstream$/.exec(config.url ?? '')
      expect(match).toBeTruthy()
      expect(JSON.parse(config.data)).toEqual({ apply: true, whitelist_only: true })
      const id = Number(match![1])
      calls.push(id)
      data = await sync(id)
      const result = data as { applied?: boolean; models?: string[] }
      if (result.applied && result.models?.length) savedMappings.set(id, Object.fromEntries(result.models.map(model => [model, model])))
    }
    return { data: { code: 0, data }, status: 200, statusText: 'OK', headers: {}, config }
  }) satisfies AxiosAdapter
  const wrapper = mount(BulkEditAccountModal, {
    props: { show: true, accountIds: ids, selectedPlatforms: ['anthropic'], selectedTypes: ['apikey'], proxies: [], groups: [] },
    global: { plugins: [pinia, i18n], stubs: { teleport: true, transition: false } }
  })
  wrappers.push(wrapper)
  return wrapper
}
const applied = (id: number) => ({ models: ['fixture-' + id], applied: true, changed: true })
beforeEach(async () => {
  calls.length = 0
  bulkWrites.length = 0
  savedMappings.clear()
  checkRisk = undefined
  localStorage.clear()
  await loadLocaleMessages('en')
  i18n.global.locale.value = 'en'
})
afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
  apiClient.defaults.adapter = adapter
})

describe('batch upstream whitelist', () => {
  const clearDialog = (w: ReturnType<typeof fixture>) => w.findAllComponents(ConfirmDialog)
    .find(dialog => dialog.props('confirmText') === 'Clear restrictions for all targets')!

  it('requires explicit full-batch confirmation after rechecking an empty shared draft', async () => {
    const w = fixture([41, 42], async id => applied(id))
    await w.get(start).trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="bulk-model-shared-draft-hint"]').text()).toContain('shared replacement draft')
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    expect(clearDialog(w).props('show')).toBe(true)
    expect(clearDialog(w).props('title')).toContain('2 accounts')
    expect(clearDialog(w).props('message')).toContain('empty mapping allows all models')
    clearDialog(w).vm.$emit('cancel')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    expect(savedMappings.get(41)).toEqual({ 'fixture-41': 'fixture-41' })
    expect(savedMappings.get(42)).toEqual({ 'fixture-42': 'fixture-42' })
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([{ account_ids: [41, 42], credentials: { model_mapping: {} } }])
  })

  it('saves a nonempty manual replacement without a clear confirmation', async () => {
    const w = fixture([41, 42], async id => applied(id))
    await w.get(start).trigger('click')
    await flushPromises()
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    const selector = w.getComponent(ModelWhitelistSelector)
    await selector.get('input[placeholder="Enter custom model name"]').setValue('manual-model')
    await selector.findAll('button').find(button => button.text() === i18n.global.t('admin.accounts.addModel'))!.trigger('click')
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(clearDialog(w).props('show')).toBe(false)
    expect(bulkWrites).toEqual([{ account_ids: [41, 42], credentials: { model_mapping: { 'manual-model': 'manual-model' } } }])
  })

  it('preserves distinct synced mappings when saving another selected field', async () => {
    const w = fixture([41, 42], async id => applied(id))
    savedMappings.set(73, { untouched: 'untouched' })
    await w.get(start).trigger('click')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    // No shared form changes are needed to persist sync results.
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    await w.get('#bulk-edit-priority-enabled').setValue(true)
    await w.get('#bulk-edit-priority').setValue(9)
    await w.get('#bulk-edit-base-url-enabled').setValue(true)
    await w.get('#bulk-edit-base-url').setValue('https://fixture.invalid/v1')
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(bulkWrites).toEqual([{ account_ids: [41, 42], priority: 9, credentials: { base_url: 'https://fixture.invalid/v1' } }])
    expect(savedMappings.get(41)).toEqual({ 'fixture-41': 'fixture-41' })
    expect(savedMappings.get(42)).toEqual({ 'fixture-42': 'fixture-42' })
    expect(savedMappings.get(73)).toEqual({ untouched: 'untouched' })
  })

  it('invalidates empty-draft approval when the target, form or administrator changes', async () => {
    const w = fixture([41, 42], async id => applied(id))
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await w.setProps({ accountIds: [77] })
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    expect(clearDialog(w).props('title')).toContain('1 accounts')
    await w.get('#bulk-edit-priority-enabled').setValue(true)
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    const auth = useAuthStore()
    auth.user = { id: 18, role: 'admin' } as typeof auth.user
    await flushPromises()
    expect(clearDialog(w).props('show')).toBe(false)
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([])
  })

  it('requires explicit clear confirmation for filtered targets and empty mapping mode', async () => {
    const w = fixture([41], async id => applied(id))
    await w.setProps({ target: { mode: 'filtered', filters: { platform: 'anthropic' }, previewCount: 12 } })
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await w.findAll('button').find(button => button.text() === i18n.global.t('admin.accounts.modelMapping'))!.trigger('click')
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    expect(clearDialog(w).props('title')).toContain('12 accounts')
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([{ filters: { platform: 'anthropic' }, credentials: { model_mapping: {} } }])
  })

  it('discards a pending clear confirmation after closing and reopening', async () => {
    const w = fixture([41, 42], async id => applied(id))
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    expect(clearDialog(w).props('show')).toBe(true)
    await w.setProps({ show: false })
    await w.setProps({ show: true, accountIds: [82] })
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(clearDialog(w).props('show')).toBe(false)
    expect(bulkWrites).toEqual([])
  })

  it('requires both clear and mixed-channel confirmation before saving selected fields', async () => {
    checkRisk = async () => ({ has_risk: true, message: 'Fixture group risk' })
    const w = fixture([41, 42], async id => applied(id))
    await w.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await w.get('#bulk-edit-groups-enabled').setValue(true)
    w.getComponent({ name: 'GroupSelector' }).vm.$emit('update:modelValue', [5])
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    clearDialog(w).vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([])
    const riskDialog = w.findAllComponents(ConfirmDialog).find(dialog => dialog.props('message') === 'Fixture group risk')!
    expect(riskDialog.props('show')).toBe(true)
    riskDialog.vm.$emit('confirm')
    await flushPromises()
    expect(bulkWrites).toEqual([{ account_ids: [41, 42], group_ids: [5], credentials: { model_mapping: {} }, confirm_mixed_channel_risk: true }])
  })

  it('submits each selected ID separately and reports each committed result', async () => {
    const w = fixture([41, 42], async id => applied(id))
    const checkbox = w.get<HTMLInputElement>('#bulk-edit-model-restriction-enabled')
    const action = w.get(start)
    expect(action.element.compareDocumentPosition(checkbox.element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(action.element.closest('section')?.contains(checkbox.element)).toBe(false)
    expect(checkbox.element.checked).toBe(false)
    await action.trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42])
    for (const id of calls) expect(w.get(row(id)).text()).toContain('Saved')
    expect(checkbox.element.checked).toBe(false)
    expect(bulkWrites).toEqual([])
  })

  it('bounds work to two, rejects reentry and stops only queued accounts', async () => {
    const releases: (() => void)[] = []
    const w = fixture([41, 42, 43, 44], async id => {
      await new Promise<void>(done => releases.push(done))
      return applied(id)
    })
    await w.get(start).trigger('click')
    await flushPromises()
    await w.get(start).trigger('click')
    expect(calls).toEqual([41, 42])
    expect(w.get('[type="submit"]').attributes('disabled')).toBeDefined()
    await w.get('[data-testid="batch-upstream-stop"]').trigger('click')
    expect(w.get(row(41)).text()).toContain('Submitted')
    expect(w.get(row(43)).text()).toContain('Not started')
    releases.forEach(done => done())
    await flushPromises()
    expect(calls).toEqual([41, 42])
    expect(w.get(row(42)).text()).toContain('Saved')
    expect(w.find('[data-testid="batch-upstream-retry"]').exists()).toBe(false)
  })

  it('serializes the ordinary form preflight with immediate whitelist writes', async () => {
    let release!: (value: object) => void
    checkRisk = () => new Promise(resolve => { release = resolve })
    const w = fixture([41,42], async id => applied(id))
    await w.get('#bulk-edit-groups-enabled').setValue(true)
    const groupSelector = w.findComponent({ name: 'GroupSelector' })
    groupSelector.vm.$emit('update:modelValue', [5])
    await flushPromises()
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(release).toBeTypeOf('function')
    expect(w.get(start).attributes('disabled'), 'preflight must own the write lock').toBeDefined()
    await w.get(start).trigger('click')
    expect(calls).toEqual([])
    release({has_risk:false})
    await flushPromises()
    expect(bulkWrites).toHaveLength(1)
  })

  it.each([false, true])('does not retain an old preflight after reopening (risk=%s)', async risk => {
    let release!: (value: object) => void
    checkRisk = () => new Promise(resolve => { release = resolve })
    const w = fixture([41,42], async id => applied(id))
    await w.get('#bulk-edit-groups-enabled').setValue(true)
    w.findComponent({ name: 'GroupSelector' }).vm.$emit('update:modelValue', [5])
    await flushPromises()
    await w.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    await w.setProps({show:false})
    await w.setProps({show:true,accountIds:[77]})
    release({has_risk:risk})
    await flushPromises()
    expect(w.findComponent({ name: 'ConfirmDialog' }).props('show'), 'old confirmation must not target the new selection').toBe(false)
    expect(bulkWrites, 'old preflight cannot target the new selection').toEqual([])
  })

  it('retains the frozen selection across a table refresh and retries only failures', async () => {
    const w = fixture([41, 42, 73, 74], async id => {
      if (id === 42 && calls.filter(n => n === id).length === 1) throw Error('unreachable')
      if (id === 73) return { models: [], skipped: 'empty' }
      return applied(id)
    })
    await w.setProps({ accountIds: [88] })
    await w.get(start).trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42, 73, 74])
    expect(w.get(row(73)).text()).toContain('empty')
    await w.get('[data-testid="batch-upstream-retry"]').trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42, 73, 74, 42, 73])
    expect(w.get(row(42)).text()).toContain('Saved')
    expect(w.get(row(74)).text()).toContain('Saved')
  })

  it('keeps syncing the original accounts after closing and reports the result without a form update', async () => {
    const releases = new Map<number, () => void>()
    const w = fixture([41, 42, 43], async id => {
      if (id < 50) await new Promise<void>(done => releases.set(id, done))
      return id === 43 ? { models: [], skipped: 'empty' } : applied(id)
    })
    await w.get(start).trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42])
    await w.get('button[aria-label="Close modal"]').trigger('click')
    expect(w.emitted('close')).toHaveLength(1)
    await w.setProps({ show: false, accountIds: [82] })
    releases.get(41)!()
    await flushPromises()
    expect(calls).toEqual([41, 42, 43])

    await w.setProps({ show: true })
    expect(w.get(start).attributes('disabled')).toBeDefined()
    expect(w.find(row(41)).exists()).toBe(false)
    await w.setProps({ show: false })
    releases.get(42)!()
    releases.get(43)!()
    await flushPromises()
    expect(w.emitted('whitelistsSaved')).toHaveLength(1)
    expect(useAppStore().toasts.at(-1)).toMatchObject({ type: 'warning', message: expect.stringContaining('Failed: 1') })
    expect(bulkWrites).toEqual([])

    await w.setProps({ accountIds: [41, 42, 43], show: true })
    expect(w.get(row(41)).text()).toContain('Saved')
    expect(w.get(row(43)).text()).toContain('Failed')
    expect(w.find('[data-testid="batch-upstream-retry"]').exists()).toBe(true)
    await w.setProps({ show: false })
    await w.setProps({ accountIds: [82], show: true })
    await w.get(start).trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42, 43, 82])
    expect(w.get(row(82)).text()).toContain('Saved')
  })

  it('does not launch queued accounts or publish results after the admin changes', async () => {
    const releases: (() => void)[] = []
    const w = fixture([41, 42, 43], async id => {
      await new Promise<void>(done => releases.push(done))
      return applied(id)
    })
    await w.get(start).trigger('click')
    await flushPromises()
    await w.setProps({ show: false })
    const auth = useAuthStore()
    auth.user = { id: 18, role: 'admin' } as typeof auth.user
    releases.forEach(done => done())
    await flushPromises()
    expect(calls).toEqual([41, 42])
    expect(w.emitted('whitelistsSaved')).toBeUndefined()
    expect(useAppStore().toasts).toEqual([])
  })

  it.each([[0],[-1],[1.5],[41,41],[]])('rejects invalid selected IDs (%j)', async (...ids) => {
    const w = fixture(ids, async id => applied(id))
    expect(w.get(start).attributes('disabled')).toBeDefined()
    expect(calls).toEqual([])
  })

  it('does not offer writes to observers or implicit filter previews', async () => {
    const w = fixture([41], async id => applied(id), 'observer')
    expect(w.find(start).exists()).toBe(false)
    const admin = fixture([41], async id => applied(id))
    await admin.setProps({ filteredPreview: true })
    expect(admin.find(start).exists()).toBe(false)
    expect(calls).toEqual([])
  })

  it('announces B independently and remembers dismissal when the same admin returns', async () => {
    const old = NEW_FEATURE_NOTICES.accountAutoRefreshUpstreamModels
    const id = 'account-batch-upstream-whitelist-v1'
    const key = 'sub2api:new-feature-notices:v1:17'
    localStorage.setItem(key, JSON.stringify([old]))
    const w = fixture([41], async n => applied(n))
    const badge = w.findComponent(NewFeatureBadge)
    expect(badge.exists(), 'batch sync needs its own dismissible announcement').toBe(true)
    expect(badge.props('noticeId')).toBe(id)
    await badge.get('button').trigger('click')
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual([old,id])
    const reopened = fixture([41], async n => applied(n))
    expect(reopened.getComponent(NewFeatureBadge).find('button').exists()).toBe(false)
    const pinia = createPinia()
    for (const [noticeId,visible] of [[old,false],[id,false],['future-C',true]] as const) {
      const b = mount(NewFeatureBadge,{props:{noticeId,userId:17},global:{plugins:[pinia,i18n]}})
      expect(b.find('button').exists()).toBe(visible)
      b.unmount()
    }
  })
})
