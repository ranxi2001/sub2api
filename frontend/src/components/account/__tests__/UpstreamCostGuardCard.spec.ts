import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import UpstreamCostGuardCard from '../UpstreamCostGuardCard.vue'
import { getCostGuard, saveCostGuard } from '@/api/admin/costGuard'
import zh from '@/i18n/locales/zh/admin/accounts'
vi.mock('@/api/admin/costGuard', () => ({ getCostGuard: vi.fn(), saveCostGuard: vi.fn() }))
const result = () => ({ config: { enabled: false, auto_resume: true, max_rate_multiplier: 2, max_age_seconds: 900, hysteresis_percent: 5 }, revision: '2026-12-06T12:00:00Z', evaluation: { status: 'inconclusive', reason: 'stale_quote', source: 'sub2api.effective_rate_multiplier', held: false, checked_at: '2026-12-06T12:00:00Z' } })
const render = () => mount(UpstreamCostGuardCard, { props: { accountId: 7, userId: 41 }, global: { plugins: [createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: zh } } })], stubs: { NewFeatureBadge: true } } })
describe('upstream declared rate guard', () => {
  beforeEach(() => { vi.clearAllMocks(); vi.mocked(getCostGuard).mockResolvedValue(result()); vi.mocked(saveCostGuard).mockResolvedValue(result()) })
  it('shows explicit comparison boundary and unknown state, saves only config with revision', async () => {
    const w = render(); await flushPromises()
    expect(w.text()).toContain('这不是利润或统一单价保护')
    expect(w.text()).toContain('报价过期或时间无效')
    await w.get('[data-testid="cost-guard-enable"]').setValue(true)
    await w.get('[data-testid="cost-guard-save"]').trigger('click'); await flushPromises()
    expect(saveCostGuard).toHaveBeenCalledWith(7, { ...result().config, enabled: true }, result().revision, expect.any(AbortSignal))
    w.unmount()
  })
  it('reports incomplete responses without rendering partial state or throwing', async () => {
    vi.mocked(getCostGuard).mockResolvedValue({} as Awaited<ReturnType<typeof getCostGuard>>)
    const w = render(); await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('重新读取')
    expect(w.find('[data-testid="cost-guard-save"]').exists()).toBe(false)
    w.unmount()
  })
  it('rejects zero ceiling and leaves failed saves visible for explicit reload', async () => {
    const w = render(); await flushPromises()
    await w.get('[data-testid="cost-guard-enable"]').setValue(true)
    await w.get('[data-testid="cost-guard-threshold"]').setValue(0)
    expect(w.get('[data-testid="cost-guard-save"]').attributes('disabled')).toBeDefined()
    await w.get('[data-testid="cost-guard-threshold"]').setValue(2)
    vi.mocked(saveCostGuard).mockRejectedValue(new Error('stale'))
    await w.get('[data-testid="cost-guard-save"]').trigger('click'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('重新读取')
    w.unmount()
  })
  it('does not let an old account response replace the new account', async () => {
    let finish!: (v: ReturnType<typeof result>) => void
    vi.mocked(getCostGuard).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const w = render(); await w.setProps({ accountId: 8 }); await flushPromises()
    finish({ ...result(), revision: 'old' }); await flushPromises()
    await w.get('[data-testid="cost-guard-save"]').trigger('click'); await flushPromises()
    expect(saveCostGuard).toHaveBeenCalledWith(8, result().config, result().revision, expect.any(AbortSignal))
    w.unmount()
  })
})
