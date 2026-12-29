import { mount, flushPromises, config } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import { createMemoryHistory, createRouter } from 'vue-router'
import QQBotCheckinSettings from '@/components/admin/qqbot/QQBotCheckinSettings.vue'
import QQBotGrowthSettings from '@/components/admin/qqbot/QQBotGrowthSettings.vue'
import QQBotLotterySettings from '@/components/admin/qqbot/QQBotLotterySettings.vue'
import QQBotInviteSettings from '@/components/admin/qqbot/QQBotInviteSettings.vue'
import QQBotTransferSettings from '@/components/admin/qqbot/QQBotTransferSettings.vue'
import QQActivityPreview from '@/components/admin/qqbot/QQActivityPreview.vue'
import QQBotActivitiesView from '../QQBotActivitiesView.vue'

const api = vi.hoisted(() => ({ activityPreview: vi.fn(), rankingConfig: vi.fn(), saveRankings: vi.fn(), rewardCodes: vi.fn(), checkinConfig: vi.fn(), saveCheckin: vi.fn(), inviteConfig: vi.fn(), saveInvite: vi.fn(), transferConfig: vi.fn(), saveTransfer: vi.fn(), lotteryConfig: vi.fn(), saveLottery: vi.fn(), lotteryDraws: vi.fn(), lotteryState: vi.fn() }))
vi.mock('@/components/admin/qqbot/QQBotWorkspaceLayout.vue', async () => {
  const { defineComponent, h } = await import('vue')
  const { useRoute, useRouter } = await import('vue-router')
  const { useI18n } = await import('vue-i18n')
  const keys = ['checkin', 'growth', 'rankings', 'lottery', 'invite', 'preview', 'templates', 'rewards']
  const labels = ['qqbot.checkinTitle', 'qqbot.growth.tab', 'qqbot.rankings.tab', 'qqbot.lotteryTitle', 'qqbot.inviteTitle', 'qqbot.workspace.preview', 'qqbot.simple.templates', 'qqbot.redemption.title']
  return { default: defineComponent({
    props: ['selectedChild'],
    setup(props, { slots }) {
      const route = useRoute(), router = useRouter(), { t } = useI18n()
      return () => {
        const buttons = keys.map((key, index) => h('button', {
          id: `qqbot-tab-${key}`, role: 'tab',
          'aria-selected': (route.query.tab && route.query.tab !== 'unknown' ? route.query.tab : props.selectedChild) === key,
          onClick: () => router.push({ query: { ...route.query, tab: key } }),
          onKeydown: (event: KeyboardEvent) => {
            const i = keys.indexOf(key)
            const next = event.key === 'Home' ? 0 : event.key === 'End' ? keys.length - 1 : event.key === 'ArrowRight' ? (i + 1) % keys.length : event.key === 'ArrowLeft' ? (i + keys.length - 1) % keys.length : -1
            if (next >= 0) void router.push({ query: { ...route.query, tab: keys[next] } })
          }
        }, t(labels[index]!)))
        return h('div', [h('nav', buttons), slots.default?.()])
      }
    }
  }) }
})
vi.mock('@/api/qqbot', () => ({ qqbotAPI: api }))
const couponApi = vi.hoisted(() => ({ templates: vi.fn() }))
vi.mock('@/api/coupons', () => ({ adminCouponAPI: couponApi }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
function i18n(locale: 'zh' | 'en') { return createI18n({ legacy: false, locale, messages: { zh, en } }) }
function rewardConfig(quantity = 0) { return { type: 'chances', amount: 0, quantity, prize_name: '', claim_instructions: '' } }
function growthConfig(chances = [0, 0, 0]) {
  return { binding_chances: 0, first_usage_chances: 0, checkin_30_chances: 0, periodic_tasks: [], tasks: [
    { id: 'binding', name: '完成账号绑定', kind: 'binding', target: 1, chances: chances[0], enabled: chances[0]! > 0 },
    { id: 'first_usage', name: '首次成功 API 调用', kind: 'usage_count', target: 1, chances: chances[1], enabled: chances[1]! > 0 },
    { id: 'explorer', name: '模型探险家', kind: 'model_count', target: 3, chances: chances[2], enabled: chances[2]! > 0 }
  ].map(task => ({ ...task, period: 'once', reward: rewardConfig(task.chances) })) }
}

describe('QQ activity pages with real translations', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    couponApi.templates.mockResolvedValue({ data: [{ id: 12, name: '满100减10', currency: 'CNY', enabled: true }] })
    config.global.stubs.RouterLink = { template: '<a><slot /></a>' }
    vi.spyOn(console, 'error').mockImplementation(() => {})
    api.rankingConfig.mockResolvedValue({ enabled: true, rewards_enabled: false, effective_day: '', token_rewards: [], amount_rewards: [] })
    api.saveRankings.mockImplementation(async c => c)
    api.rewardCodes.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20 })
    let checkin = { enabled: true, min_amount: 0.1, max_amount: 0.5, min_recharge_total: 0, min_recharge_30d: 0, milestones: [], growth: growthConfig() }
    api.checkinConfig.mockImplementation(async () => structuredClone(checkin))
    api.saveCheckin.mockImplementation(async c => { checkin = structuredClone(c); return structuredClone(checkin) })
    api.inviteConfig.mockResolvedValue({ enabled: true, invite_reward: 1, invite_daily_limit: 10, min_recharge_total: 0, min_recharge_30d: 0 })
    api.saveInvite.mockImplementation(async c => c)
    api.transferConfig.mockResolvedValue({ transfer_enabled: true, transfer_fee_percent: 1, transfer_min_amount: 0.1, transfer_max_amount: 100 })
    api.saveTransfer.mockImplementation(async c => c)
    api.lotteryConfig.mockResolvedValue({ enabled: false, title: 'Lottery', recharge_step: 10, chances_per_step: 1, prizes: [{ name: 'Win', amount: 1, probability_bps: 1000 }, { name: 'Thanks', amount: 0, probability_bps: 9000 }] })
    api.saveLottery.mockImplementation(async c => c)
    api.lotteryDraws.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20 })
    api.lotteryState.mockResolvedValue({ user_id: 7, recharge_total: 35, earned: 3, used: 1, remaining: 2, next_recharge: 5 })
  })
  afterEach(() => { try { expect(console.error).not.toHaveBeenCalled() } finally { delete config.global.stubs.RouterLink; vi.restoreAllMocks() } })
  it.each(['zh', 'en'] as const)('%s saves check-in range independently and rejects reversed endpoints', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotCheckinSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect(w.text()).toContain(translation.global.t('qqbot.checkinCommand'))
    await w.get('[data-testid="min-amount"]').setValue('0.7')
    await w.get('form').trigger('submit')
    expect(api.saveCheckin).not.toHaveBeenCalled()
    expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidRange'))
    await w.get('[data-testid="max-amount"]').setValue('0.9')
    await w.get('[data-testid="min-recharge-total"]').setValue('12.001')
    await w.get('form').trigger('submit')
    expect(api.saveCheckin).not.toHaveBeenCalled()
    expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidRechargeThreshold'))
    await w.get('[data-testid="min-recharge-total"]').setValue('12')
    await w.get('[data-testid="min-recharge-30d"]').setValue('5.25')
    await w.get('[data-testid="recharge-window-days"]').setValue('7')
    expect(w.find('[data-testid="streak-chances"]').exists()).toBe(true)
    expect(w.find('[data-testid="task-chances-0"]').exists()).toBe(false)
    expect(w.text()).toContain(translation.global.t('qqbot.minimumRecentRecharge', { days: 7 }))
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(api.saveCheckin).toHaveBeenCalledWith({ coupon_template_id: 0, coupon_quantity: 0, enabled: true, min_amount: 0.7, max_amount: 0.9, min_recharge_total: 12, min_recharge_30d: 5.25, recharge_window_days: 7, streak_days: 7, streak_chances: 0, streak_reward: rewardConfig(), reward_distribution: { lower_half_bps: 7000, next_quarter_bps: 2000, upper_quarter_bps: 1000 }, milestones: [], growth: growthConfig() })
    expect(w.get('[role="status"]').text()).toBe(translation.global.t('common.saved'))
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s validates, saves and reloads administrator reward probabilities', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotCheckinSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect((w.get('[data-testid="lower-half-percent"]').element as HTMLInputElement).value).toBe('70')
    expect((w.get('[data-testid="next-quarter-percent"]').element as HTMLInputElement).value).toBe('20')
    expect((w.get('[data-testid="upper-quarter-percent"]').element as HTMLInputElement).value).toBe('10')
    expect(w.text()).toContain(translation.global.t('qqbot.checkinDistributionTitle'))
    for (const invalid of ['', '-1', '100.01', '70.001', '69']) {
      await w.get('[data-testid="lower-half-percent"]').setValue(invalid)
      await w.get('form').trigger('submit')
      expect(api.saveCheckin).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidCheckinDistribution'))
    }
    await w.get('[data-testid="lower-half-percent"]').setValue('65.25')
    await w.get('[data-testid="next-quarter-percent"]').setValue('24.75')
    expect(w.get('[data-testid="probability-total"]').text()).toContain('100.00%')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).toHaveBeenCalledWith(expect.objectContaining({ reward_distribution: { lower_half_bps: 6525, next_quarter_bps: 2475, upper_quarter_bps: 1000 } }))
    w.unmount()
    const reloaded = mount(QQBotCheckinSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect((reloaded.get('[data-testid="lower-half-percent"]').element as HTMLInputElement).value).toBe('65.25')
    expect((reloaded.get('[data-testid="next-quarter-percent"]').element as HTMLInputElement).value).toBe('24.75')
    await reloaded.get('[data-testid="lower-half-percent"]').setValue('0')
    await reloaded.get('[data-testid="next-quarter-percent"]').setValue('0')
    await reloaded.get('[data-testid="upper-quarter-percent"]').setValue('100')
    await reloaded.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining({ reward_distribution: { lower_half_bps: 0, next_quarter_bps: 0, upper_quarter_bps: 10000 } }))
    reloaded.unmount()
  })
  it.each(['zh', 'en'] as const)('%s validates and saves growth rewards independently', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotGrowthSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect(w.text()).toContain(translation.global.t('qqbot.growth.commands'))
    expect(w.find('[data-testid="min-amount"]').exists()).toBe(false)
    for (const field of ['task-chances-0', 'task-chances-1', 'task-chances-2']) {
      const input = w.get('[data-testid="' + field + '"]')
      expect((input.element as HTMLInputElement).value).toBe('0')
      for (const invalid of ['', '-1', '1.5', '1001']) {
        await input.setValue(invalid)
        await w.get('form').trigger('submit')
        expect(api.saveCheckin).not.toHaveBeenCalled()
        expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.growth.invalidTask'))
      }
      await input.setValue('0')
    }
    await w.get('[data-testid="task-chances-0"]').setValue('1')
    await w.get('[data-testid="task-enabled-0"]').setValue(true)
    await w.get('[data-testid="task-chances-2"]').setValue('1000')
    await w.get('[data-testid="task-enabled-2"]').setValue(true)
    api.saveCheckin.mockRejectedValueOnce(new Error('Save failed'))
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toBe('Save failed')
    expect(w.find('[data-testid="streak-chances"]').exists()).toBe(false)
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).toHaveBeenLastCalledWith({ coupon_template_id: 0, coupon_quantity: 0, enabled: true, min_amount: 0.1, max_amount: 0.5, min_recharge_total: 0, min_recharge_30d: 0, recharge_window_days: 30, streak_days: 7, streak_chances: 0, streak_reward: rewardConfig(), reward_distribution: { lower_half_bps: 7000, next_quarter_bps: 2000, upper_quarter_bps: 1000 }, milestones: [], growth: growthConfig([1, 0, 1000]) })
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.get('[role="status"]').text()).toBe(translation.global.t('common.saved'))
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s adds configurable milestones with stable identities and disabled defaults', async locale => {
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    expect(w.findAll('[data-testid="growth-task"]')).toHaveLength(3)
    expect(w.find('[data-testid="streak-days"]').exists()).toBe(false)
    const kinds = ['binding', 'usage_count', 'usage_days', 'model_count', 'recharge_total']
    for (const [index, kind] of kinds.entries()) {
      await w.get('[data-testid="task-preset"]').setValue(kind)
      await w.get('[data-testid="add-growth-task"]').trigger('click')
      expect((w.get('[data-testid="task-enabled-' + (index + 3) + '"]').element as HTMLInputElement).checked).toBe(false)
    }
    await w.get('[data-testid="task-name-4"]').setValue('API milestone')
    await w.get('[data-testid="task-target-4"]').setValue('25')
    await w.get('[data-testid="task-chances-4"]').setValue('3')
    await w.get('[data-testid="task-enabled-4"]').setValue(true)
    await w.get('form').trigger('submit'); await flushPromises()
    const saved = api.saveCheckin.mock.calls.at(-1)![0]
    expect(saved.streak_days).toBe(7)
    expect(saved.growth.tasks).toHaveLength(8)
    expect(saved.growth.tasks[4]).toEqual(expect.objectContaining({ name: 'API milestone', kind: 'usage_count', target: 25, chances: 3, enabled: true }))
    const taskID = saved.growth.tasks[4].id
    await w.get('[data-testid="task-remove-0"]').trigger('click')
    await w.get('[data-testid="task-target-3"]').setValue('50')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.calls.at(-1)![0].growth.tasks[3]).toEqual(expect.objectContaining({ id: taskID, target: 50 }))
    expect(w.find('[role="alert"]').exists()).toBe(false)
    w.unmount()
  })
  it('validates task targets, limits task count, and preserves an empty list', async () => {
    const translation = i18n('zh')
    const w = mount(QQBotGrowthSettings, { global: { plugins: [translation] } })
    await flushPromises()
    for (const [kind, invalid, valid] of [
      ['usage_count', '1000001', '1000000'], ['usage_count', '1.5', '10'],
      ['usage_days', '3651', '30'], ['model_count', '0', '7'],
      ['recharge_total', '10.001', '10.01'], ['recharge_total', '1000000001', '1000000000'], ['usage_tokens', '1.5', '1000000'], ['usage_tokens', '1000000000000001', '1000000000000000'], ['usage_amount', '1.001', '1.01']
    ]) {
      await w.get('[data-testid="task-kind-1"]').setValue(kind)
      await w.get('[data-testid="task-target-1"]').setValue(invalid)
      await w.get('form').trigger('submit')
      expect(api.saveCheckin).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.growth.invalidTask'))
      await w.get('[data-testid="task-target-1"]').setValue(valid)
    }
    await w.get('[data-testid="task-name-1"]').setValue('   ')
    await w.get('form').trigger('submit')
    expect(api.saveCheckin).not.toHaveBeenCalled()
    await w.get('[data-testid="task-name-1"]').setValue('Recharge milestone')
    for (let i = 0; i < 9; i++) await w.get('[data-testid="add-growth-task"]').trigger('click')
    expect(w.findAll('[data-testid="growth-task"]')).toHaveLength(12)
    expect(w.get('[data-testid="add-growth-task"]').attributes('disabled')).toBeDefined()
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.calls.at(-1)![0].growth.tasks).toHaveLength(12)
    for (let i = 0; i < 12; i++) await w.get('[data-testid="task-remove-0"]').trigger('click')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.calls.at(-1)![0].growth.tasks).toEqual([])
    w.unmount()
    const reopened = mount(QQBotGrowthSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    expect(reopened.findAll('[data-testid="growth-task"]')).toHaveLength(0)
    expect(reopened.text()).toContain(translation.global.t('qqbot.growth.empty'))
    reopened.unmount()
  })
  it('retains enabled legacy rewards when loading old configuration', async () => {
    const old = await api.checkinConfig()
    api.checkinConfig.mockResolvedValueOnce({ ...old, milestones: [{ id: 'checkin_30', name: '累计签到30天', kind: 'checkin_total', days: 30, enabled: true, reward: rewardConfig(4) }], growth: { ...growthConfig([2, 0, 0]), binding_chances: 2 } })
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    expect((w.get('[data-testid="task-chances-0"]').element as HTMLInputElement).value).toBe('2')
    expect((w.get('[data-testid="task-enabled-0"]').element as HTMLInputElement).checked).toBe(true)
    expect((w.get('[data-testid="task-enabled-1"]').element as HTMLInputElement).checked).toBe(false)
    expect((w.get('[data-testid="task-enabled-2"]').element as HTMLInputElement).checked).toBe(false)
    expect(w.findAll('[data-testid="task-kind-0"] option').some(option => option.attributes('value') === 'checkin_total')).toBe(false)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s configures streak rewards in check-in and rejects invalid reward data', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotCheckinSettings, { global: { plugins: [translation] } })
    await flushPromises()
    for (const invalid of ['', '0', '-1', '1.5', '3651']) {
      await w.get('[data-testid="streak-days"]').setValue(invalid)
      await w.get('form').trigger('submit')
      expect(api.saveCheckin).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.growth.invalidStreakDays'))
    }
    await w.get('[data-testid="streak-days"]').setValue('7')
    await w.get('[data-testid="streak-reward-type"]').setValue('balance')
    for (const invalid of ['', '-1', '0.000000001', '1001']) {
      await w.get('[data-testid="streak-reward-amount"]').setValue(invalid)
      await w.get('form').trigger('submit')
      expect(api.saveCheckin).not.toHaveBeenCalled()
    }
    await w.get('[data-testid="streak-reward-amount"]').setValue('2.12345678')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining({ streak_days: 7, streak_chances: 0, streak_reward: expect.objectContaining({ type: 'balance', amount: 2.12345678, quantity: 0 }) }))
    for (const kind of ['physical', 'other']) {
      await w.get('[data-testid="streak-reward-type"]').setValue(kind)
      const before = api.saveCheckin.mock.calls.length
      await w.get('form').trigger('submit'); await flushPromises()
      expect(api.saveCheckin).toHaveBeenCalledTimes(before)
      await w.get('[data-testid="streak-prize-name"]').setValue('Reward item')
      await w.get('[data-testid="streak-instructions"]').setValue('Contact admin')
      await w.get('form').trigger('submit'); await flushPromises()
      expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining({ streak_reward: { type: kind, amount: 0, quantity: 1, prize_name: 'Reward item', claim_instructions: 'Contact admin' } }))
    }
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s saves token and spending milestones with different rewards', async locale => {
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    await w.get('[data-testid="task-kind-1"]').setValue('usage_tokens')
    await w.get('[data-testid="task-target-1"]').setValue('1000000')
    await w.get('[data-testid="task-reward-type-1"]').setValue('balance')
    await w.get('[data-testid="task-reward-amount-1"]').setValue('3.5')
    await w.get('[data-testid="task-enabled-1"]').setValue(true)
    await w.get('[data-testid="task-kind-2"]').setValue('usage_amount')
    await w.get('[data-testid="task-target-2"]').setValue('25.5')
    await w.get('[data-testid="task-reward-type-2"]').setValue('other')
    await w.get('[data-testid="task-prize-name-2"]').setValue('VIP service')
    await w.get('[data-testid="task-enabled-2"]').setValue(true)
    await w.get('form').trigger('submit'); await flushPromises()
    const saved = api.saveCheckin.mock.lastCall![0]
    expect(saved.growth.tasks[1]).toEqual(expect.objectContaining({ kind: 'usage_tokens', target: 1000000, chances: 0, reward: expect.objectContaining({ type: 'balance', amount: 3.5 }) }))
    expect(saved.growth.tasks[2]).toEqual(expect.objectContaining({ kind: 'usage_amount', target: 25.5, chances: 0, reward: expect.objectContaining({ type: 'other', quantity: 1, prize_name: 'VIP service' }) }))
    expect(w.find('[data-testid="streak-days"]').exists()).toBe(false)
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s configures repeating thresholds and preserves independent drafts', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotGrowthSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect(w.find('form form').exists()).toBe(false)
    expect(w.get('[data-testid="periodic-preset"]').findAll('option').map(option => option.attributes('value'))).toEqual(['usage_amount', 'usage_tokens', 'usage_count', 'recharge_total', 'usage_amount_days', 'usage_amount_streak', 'recharge_days', 'recharge_streak'])
    await w.get('[data-testid="add-periodic-task"]').trigger('click')
    expect((w.get('[data-testid="periodic-enabled-0"]').element as HTMLInputElement).checked).toBe(false)
    await w.get('[data-testid="periodic-name-0"]').setValue('Every USD 10')
    await w.get('[data-testid="periodic-target-0"]').setValue('10')
    await w.get('[data-testid="periodic-chances-0"]').setValue('2')
    await w.get('[data-testid="periodic-enabled-0"]').setValue(true)
    // An invalid one-time draft cannot block or be overwritten by periodic saves.
    await w.get('[data-testid="task-name-0"]').setValue('')
    await w.get('[data-testid="periodic-growth-form"]').trigger('submit'); await flushPromises()
    let saved = api.saveCheckin.mock.lastCall![0]
    expect(saved.growth.tasks[0].name).toBe('完成账号绑定')
    expect(saved.growth.periodic_tasks).toEqual([expect.objectContaining({ name: 'Every USD 10', kind: 'usage_amount', target: 10, chances: 2, enabled: true })])
    const taskID = saved.growth.periodic_tasks[0].id
    expect((w.get('[data-testid="task-name-0"]').element as HTMLInputElement).value).toBe('')
    await w.get('[data-testid="periodic-target-0"]').setValue('20')
    await w.get('[data-testid="task-name-0"]').setValue('Binding draft')
    await w.get('[data-testid="one-time-growth-form"]').trigger('submit'); await flushPromises()
    saved = api.saveCheckin.mock.lastCall![0]
    expect(saved.growth.tasks[0].name).toBe('Binding draft')
    expect(saved.growth.periodic_tasks[0].target).toBe(10)
    expect((w.get('[data-testid="periodic-target-0"]').element as HTMLInputElement).value).toBe('20')
    await w.get('[data-testid="periodic-reward-type-0"]').setValue('balance')
    await w.get('[data-testid="periodic-reward-amount-0"]').setValue('1.25')
    await w.get('[data-testid="periodic-growth-form"]').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.lastCall![0].growth.periodic_tasks[0]).toEqual(expect.objectContaining({ id: taskID, target: 20, chances: 0, reward: expect.objectContaining({ type: 'balance', amount: 1.25 }) }))
    expect(w.text()).toContain(translation.global.t('qqbot.growth.periodicIdentityHelp'))
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
    const reopened = mount(QQBotGrowthSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    expect((reopened.get('[data-testid="periodic-target-0"]').element as HTMLInputElement).value).toBe('20')
    await reopened.get('[data-testid="periodic-remove-0"]').trigger('click')
    await reopened.get('[data-testid="periodic-growth-form"]').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.lastCall![0].growth.periodic_tasks).toEqual([])
    reopened.unmount()
  })
  it('validates recurring intervals and limits without saving invalid tasks', async () => {
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    await w.get('[data-testid="add-periodic-task"]').trigger('click')
    for (const [kind, invalid, valid] of [
      ['usage_amount', '0', '10'], ['usage_amount', '10.001', '10.01'],
      ['usage_tokens', '1.5', '1000000'], ['usage_count', '1000001', '100'],
      ['recharge_total', '1000000001', '10']
    ]) {
      await w.get('[data-testid="periodic-kind-0"]').setValue(kind)
      await w.get('[data-testid="periodic-target-0"]').setValue(invalid)
      await w.get('[data-testid="periodic-growth-form"]').trigger('submit')
      expect(api.saveCheckin).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').exists()).toBe(true)
      await w.get('[data-testid="periodic-target-0"]').setValue(valid)
    }
    for (let i = 1; i < 12; i++) await w.get('[data-testid="add-periodic-task"]').trigger('click')
    expect(w.findAll('[data-testid="periodic-task"]')).toHaveLength(12)
    expect(w.get('[data-testid="add-periodic-task"]').attributes('disabled')).toBeDefined()
    await w.get('[data-testid="periodic-growth-form"]').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.lastCall![0].growth.periodic_tasks).toHaveLength(12)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s validates prize probability totals and saves the cumulative rule', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotLotterySettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect(w.text()).toContain(translation.global.t('qqbot.lotteryCommand'))
    expect(w.text()).toContain(translation.global.t('qqbot.historicalRechargeHelp'))
    const form = w.findAll('form')[0]!
    const save = () => form.get('button[type="submit"]')
    await w.get('[data-testid="probability-0"]').setValue('25.25')
    expect(save().attributes('disabled')).toBeDefined()
    await form.trigger('submit'); expect(api.saveLottery).not.toHaveBeenCalled()
    await w.get('[data-testid="probability-1"]').setValue('74.75')
    await w.get('[data-testid="recharge-step"]').setValue('20')
    await w.get('[data-testid="chances-per-step"]').setValue('2')
    expect(save().attributes('disabled')).toBeUndefined()
    await form.trigger('submit'); await flushPromises()
    expect(api.saveLottery).toHaveBeenCalledWith(expect.objectContaining({ recharge_step: 20, chances_per_step: 2, prizes: [{ name: 'Win', amount: 1, probability_bps: 2525 }, { name: 'Thanks', amount: 0, probability_bps: 7475 }] }))
    const lookup = w.findAll('form')[1]!
    await lookup.get('input').setValue('7'); await lookup.trigger('submit'); await flushPromises()
    expect(api.lotteryState).toHaveBeenCalledWith(7)
    expect(w.get('dd').text()).toBe('$35.00')
    api.lotteryState.mockRejectedValueOnce(new Error('User not found'))
    await lookup.trigger('submit'); await flushPromises()
    expect(w.text()).not.toContain('$35.00000000')
    expect(w.text()).toContain('User not found')
  })
  it.each(['zh', 'en'] as const)('%s configures an independent guaranteed pool and displays progress', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotLotterySettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect((w.get('[data-testid="guarantee-enabled"]').element as HTMLInputElement).checked).toBe(false)
    expect(w.find('[data-testid="guarantee-every"]').exists()).toBe(false)
    await w.get('[data-testid="guarantee-enabled"]').setValue(true)
    expect(w.text()).toContain(translation.global.t('qqbot.guaranteeHelp'))
    const form = w.findAll('form')[0]!
    for (const invalid of ['', '0', '-1', '1.5', '1000001']) {
      await w.get('[data-testid="guarantee-every"]').setValue(invalid)
      await form.trigger('submit')
      expect(api.saveLottery).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidGuaranteeEvery'))
    }
    await w.get('[data-testid="guarantee-every"]').setValue('5')
    await w.get('[data-testid="guarantee-name-0"]').setValue('Guaranteed credit')
    for (const invalid of ['', '0', '-1', '1001', '0.000000001']) {
      await w.get('[data-testid="guarantee-amount-0"]').setValue(invalid)
      await form.trigger('submit')
      expect(api.saveLottery).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidGuaranteePrizes'))
    }
    await w.get('[data-testid="guarantee-amount-0"]').setValue('2.12345678')
    await w.get('[data-testid="add-guarantee-prize"]').trigger('click')
    await w.get('[data-testid="guarantee-name-1"]').setValue('Big guarantee')
    await w.get('[data-testid="guarantee-1-add-reward"]').trigger('click')
    await w.get('[data-testid="guarantee-amount-1"]').setValue('10')
    await w.get('[data-testid="guarantee-probability-0"]').setValue('75.25')
    expect(form.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await form.trigger('submit')
    expect(api.saveLottery).not.toHaveBeenCalled()
    await w.get('[data-testid="guarantee-probability-1"]').setValue('24.75')
    expect(form.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    api.saveLottery.mockRejectedValueOnce(new Error('Save failed'))
    await form.trigger('submit'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toBe('Save failed')
    expect((w.get('[data-testid="guarantee-every"]').element as HTMLInputElement).value).toBe('5')
    await form.trigger('submit'); await flushPromises()
    expect(api.saveLottery).toHaveBeenLastCalledWith(expect.objectContaining({
      guarantee_enabled: true, guarantee_every: 5,
      guarantee_prizes: [{ name: 'Guaranteed credit', amount: 2.12345678, probability_bps: 7525 }, { name: 'Big guarantee', amount: 10, probability_bps: 2475 }],
      prizes: [{ name: 'Win', amount: 1, probability_bps: 1000 }, { name: 'Thanks', amount: 0, probability_bps: 9000 }]
    }))
    api.lotteryState.mockResolvedValueOnce({ user_id: 7, recharge_total: 100, earned: 10, used: 3, remaining: 7, next_recharge: 10, guarantee_every: 5, draws_until_guarantee: 2 })
    const lookup = w.findAll('form')[1]!
    await lookup.get('input').setValue('7'); await lookup.trigger('submit'); await flushPromises()
    expect(w.text()).toContain(translation.global.t('qqbot.guaranteeProgress', { every: 5, count: 2 }))
    await w.get('[data-testid="guarantee-enabled"]').setValue(false)
    await form.trigger('submit'); await flushPromises()
    expect(api.saveLottery).toHaveBeenLastCalledWith(expect.objectContaining({ guarantee_enabled: false, guarantee_every: 5 }))
    expect(w.find('[data-testid="guarantee-every"]').exists()).toBe(false)
    expect(w.text()).not.toContain(translation.global.t('qqbot.guaranteeProgress', { every: 5, count: 2 }))
    await w.get('[data-testid="guarantee-enabled"]').setValue(true)
    expect((w.get('[data-testid="guarantee-every"]').element as HTMLInputElement).value).toBe('5')
    w.unmount()
  })
  it.each([
    { enabled: false, invite_reward: 1, invite_daily_limit: 10, expected: false },
    { enabled: true, invite_reward: 0, invite_daily_limit: 10, expected: true },
    { invite_reward: 1, invite_daily_limit: 10, expected: true },
    { invite_reward: 0, invite_daily_limit: 10, expected: false },
    { invite_reward: 1, invite_daily_limit: 0, expected: false }
  ])('loads the explicit invitation switch and infers legacy settings: %j', async ({ expected, ...config }) => {
    api.inviteConfig.mockResolvedValue({ ...config, min_recharge_total: 0, min_recharge_30d: 0 })
    const w = mount(QQBotInviteSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    expect(w.get('[data-testid="invite-enabled"]').attributes('aria-checked')).toBe(String(expected))
    expect(w.text()).not.toContain(zh.qqbot.workspace.unsaved)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s keeps invitation rules and a disabled draft after a save failure', async locale => {
    const translation = i18n(locale)
    const rules = { coupon_template_id: 0, coupon_quantity: 0, _version: 'invite-1', enabled: true, invite_reward: 2.5, invite_daily_limit: 8, min_recharge_total: 20, min_recharge_30d: 10, recharge_window_days: 60 }
    api.inviteConfig.mockResolvedValue(rules)
    const w = mount(QQBotInviteSettings, { global: { plugins: [translation] } })
    await flushPromises()
    const toggle = w.get('[data-testid="invite-enabled"]')
    expect(toggle.attributes('role')).toBe('switch')
    expect(w.text()).toContain(translation.global.t('qqbot.enableInvite'))
    expect(w.text()).toContain(translation.global.t('qqbot.inviteEnabledHelp'))
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(w.text()).toContain(translation.global.t('qqbot.workspace.unsaved'))
    api.saveInvite.mockRejectedValueOnce(new Error('Configuration conflict'))
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveInvite).toHaveBeenLastCalledWith({ ...rules, enabled: false })
    expect(w.get('[role="alert"]').text()).toBe('Configuration conflict')
    expect(w.text()).toContain(translation.global.t('qqbot.workspace.unsaved'))
    expect(toggle.attributes('aria-checked')).toBe('false')
    for (const [field, expected] of [
      ['invite-reward', '2.5'], ['invite-daily-limit', '8'],
      ['invite-min-recharge-total', '20'], ['invite-min-recharge-30d', '10'],
      ['invite-recharge-window-days', '60']
    ]) expect((w.get(`[data-testid="${field}"]`).element as HTMLInputElement).value).toBe(expected)
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.text()).not.toContain(translation.global.t('qqbot.workspace.unsaved'))
    expect(w.get('[role="status"]').text()).toBe(translation.global.t('common.saved'))
    await toggle.trigger('click')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveInvite).toHaveBeenLastCalledWith(rules)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s preserves drafts while switching tabs and saves invitations independently', async locale => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n(locale), router], stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.findAll('[role="tab"]')).toHaveLength(8)
    expect(api.checkinConfig).toHaveBeenCalledTimes(1)
    expect(api.lotteryConfig).not.toHaveBeenCalled()
    expect(api.inviteConfig).not.toHaveBeenCalled()
    expect(api.transferConfig).not.toHaveBeenCalled()
    await w.get('[data-testid="min-amount"]').setValue('0.2')
    await w.get('#qqbot-tab-lottery').trigger('click'); await flushPromises()
    await w.get('[data-testid="recharge-step"]').setValue('25')
    await w.get('#qqbot-tab-invite').trigger('click'); await flushPromises()
    expect(router.currentRoute.value.query.tab).toBe('invite')
    await w.get('[data-testid="invite-reward"]').setValue('2.5')
    await w.get('[data-testid="invite-daily-limit"]').setValue('8')
    await w.get('[data-testid="invite-min-recharge-total"]').setValue('20')
    await w.get('[data-testid="invite-min-recharge-30d"]').setValue('10')
    await w.get('[data-testid="invite-recharge-window-days"]').setValue('60')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveInvite).toHaveBeenCalledWith({ coupon_template_id: 0, coupon_quantity: 0, enabled: true, invite_reward: 2.5, invite_daily_limit: 8, min_recharge_total: 20, min_recharge_30d: 10, recharge_window_days: 60 })
    expect(api.saveCheckin).not.toHaveBeenCalled()
    expect(api.saveLottery).not.toHaveBeenCalled()
    await w.get('#qqbot-tab-checkin').trigger('click'); await flushPromises()
    expect((w.get('[data-testid="min-amount"]').element as HTMLInputElement).value).toBe('0.2')
    await w.get('#qqbot-tab-checkin').trigger('keydown', { key: 'ArrowRight' }); await flushPromises()
    expect(w.get('#qqbot-tab-growth').attributes('aria-selected')).toBe('true')
    await w.get('[data-testid="task-chances-0"]').setValue('3')
    await w.get('#qqbot-tab-growth').trigger('keydown', { key: 'ArrowRight' }); await flushPromises()
    expect(w.get('#qqbot-tab-rankings').attributes('aria-selected')).toBe('true')
    await w.get('#qqbot-tab-rankings').trigger('keydown', { key: 'ArrowRight' }); await flushPromises()
    expect(w.get('#qqbot-tab-lottery').attributes('aria-selected')).toBe('true')
    expect((w.get('[data-testid="recharge-step"]').element as HTMLInputElement).value).toBe('25')
    expect(api.lotteryConfig).toHaveBeenCalledTimes(1)
    expect(api.checkinConfig).toHaveBeenCalledTimes(2)
    await w.get('#qqbot-tab-lottery').trigger('keydown', { key: 'ArrowLeft' }); await flushPromises()
    await w.get('#qqbot-tab-rankings').trigger('keydown', { key: 'ArrowLeft' }); await flushPromises()
    expect((w.get('[data-testid="task-chances-0"]').element as HTMLInputElement).value).toBe('3')
    expect(api.checkinConfig).toHaveBeenCalledTimes(2)
    expect(w.find('#qqbot-tab-transfer').exists()).toBe(false)
    await w.get('#qqbot-tab-rewards').trigger('click'); await flushPromises()
    expect(w.find('[data-testid="reward-generate"]').exists()).toBe(false)
    expect(api.rewardCodes).toHaveBeenCalledWith('', '', 1)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s validates transfer limits and saves transfer settings independently', async locale => {
    const translation = i18n(locale)
    const w = mount(QQBotTransferSettings, { global: { plugins: [translation] } })
    await flushPromises()
    expect(w.text()).toContain(translation.global.t('qqbot.transferCommand'))
    for (const [field, value, message] of [
      ['transfer-fee-percent', '101', 'invalidTransferFee'],
      ['transfer-min-amount', '-1', 'invalidTransferMin'],
      ['transfer-max-amount', '-1', 'invalidTransferMax'],
      ['transfer-max-amount', '0.05', 'invalidTransferRange']
    ]) {
      const input = w.get(`[data-testid="${field}"]`)
      const previous = (input.element as HTMLInputElement).value
      await input.setValue(value)
      await w.get('form').trigger('submit')
      expect(api.saveTransfer).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').text()).toBe(translation.global.t(`qqbot.${message}`))
      await input.setValue(previous)
    }
    await w.get('[data-testid="transfer-fee-percent"]').setValue('2.5')
    await w.get('[data-testid="transfer-max-amount"]').setValue('0')
    api.saveTransfer.mockRejectedValueOnce(new Error('Save failed'))
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toBe('Save failed')
    expect((w.get('[data-testid="transfer-fee-percent"]').element as HTMLInputElement).value).toBe('2.5')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveTransfer).toHaveBeenLastCalledWith({ transfer_enabled: true, transfer_fee_percent: 2.5, transfer_min_amount: 0.1, transfer_max_amount: 0 })
    expect(api.saveCheckin).not.toHaveBeenCalled()
    expect(api.saveInvite).not.toHaveBeenCalled()
    expect(api.saveLottery).not.toHaveBeenCalled()
    expect(w.get('[role="status"]').text()).toBe(translation.global.t('common.saved'))
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s validates custom windows and defaults old settings to 30 days', async locale => {
    for (const kind of ['checkin', 'invite'] as const) {
      const translation = i18n(locale)
      const isInvite = kind === 'invite'
      const save = isInvite ? api.saveInvite : api.saveCheckin
      const w = mount(isInvite ? QQBotInviteSettings : QQBotCheckinSettings, { global: { plugins: [translation] } })
      await flushPromises()
      const input = w.get(isInvite ? '[data-testid="invite-recharge-window-days"]' : '[data-testid="recharge-window-days"]')
      expect((input.element as HTMLInputElement).value).toBe('30')
      for (const invalid of ['', '0', '-1', '1.5', '3651']) {
        await input.setValue(invalid)
        await w.get('form').trigger('submit')
        expect(save).not.toHaveBeenCalled()
        expect(w.get('[role="alert"]').text()).toBe(translation.global.t('qqbot.invalidRechargeWindow'))
      }
      for (const days of [1, 3650]) {
        await input.setValue(String(days))
        await w.get('form').trigger('submit')
        await flushPromises()
        expect(save).toHaveBeenLastCalledWith(expect.objectContaining({ recharge_window_days: days }))
      }
      w.unmount()
    }
  })
  it('opens the linked tab and falls back to check-in for unknown tabs', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities?tab=invite')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n('zh'), router], stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.get('#qqbot-tab-invite').attributes('aria-selected')).toBe('true')
    expect(api.checkinConfig).not.toHaveBeenCalled()
    await router.push('/admin/qqbot/activities?tab=unknown'); await flushPromises()
    expect(w.get('#qqbot-tab-checkin').attributes('aria-selected')).toBe('true')
    w.unmount()
  })
  it('opens rankings directly and preserves its independent draft across tabs', async () => {
    api.rankingConfig.mockResolvedValue({ enabled: true, rewards_enabled: false, effective_day: '', token_rewards: [{ rank: 1, reward: rewardConfig() }], amount_rewards: [] })
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities?tab=rankings')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n('zh'), router], stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.find('#qqbot-tab-rankings').exists()).toBe(true)
    expect(w.find('[data-testid="periodic-growth-tasks"]').exists()).toBe(false)
    expect(w.find('form form').exists()).toBe(false)
    expect(w.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe('qqbot-subtab-rankings')
    expect(w.find('router-link-stub').exists()).toBe(false)
    await w.get('[data-testid="token_rewards-chances-0"]').setValue('6')
    await w.get('#qqbot-tab-checkin').trigger('click'); await flushPromises()
    await w.get('#qqbot-tab-rankings').trigger('click'); await flushPromises()
    expect((w.get('[data-testid="token_rewards-chances-0"]').element as HTMLInputElement).value).toBe('6')
    await w.get('[data-testid="ranking-settings-form"]').trigger('submit'); await flushPromises()
    expect(api.saveRankings).toHaveBeenCalledTimes(1)
    expect(api.saveCheckin).not.toHaveBeenCalled()
    w.unmount()
  })
  it('opens growth directly with accessible labels and no unsupported records link', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities?tab=growth')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n('zh'), router], stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.get('#qqbot-tab-growth').text()).toBe('成长任务')
    expect(w.get('#qqbot-tab-growth').attributes('aria-selected')).toBe('true')
    expect(w.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe('qqbot-subtab-growth')
    expect(w.find('router-link-stub').exists()).toBe(false)
    expect(w.find('[data-testid="task-chances-0"]').exists()).toBe(true)
    await w.get('#qqbot-tab-growth').trigger('keydown', { key: 'Home' }); await flushPromises()
    expect(w.get('#qqbot-tab-checkin').attributes('aria-selected')).toBe('true')
    expect(w.get('router-link-stub').exists()).toBe(true)
    await w.get('#qqbot-tab-checkin').trigger('keydown', { key: 'End' }); await flushPromises()
    expect(w.get('#qqbot-tab-rewards').attributes('aria-selected')).toBe('true')
    w.unmount()
  })
  it.each(['growth', 'checkin'] as const)('preserves both drafts and saves when %s is saved first', async first => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n('zh'), router], stubs: { RouterLink: true } } })
    await flushPromises()
    await w.get('[data-testid="min-amount"]').setValue('0.3')
    await w.get('[data-testid="streak-chances"]').setValue('2')
    await w.get('[data-testid="streak-days"]').setValue('5')
    await w.get('#qqbot-tab-growth').trigger('click'); await flushPromises()
    await w.get('[data-testid="task-chances-0"]').setValue('1')
    await w.get('[data-testid="task-enabled-0"]').setValue(true)
    await w.get('[data-testid="add-growth-task"]').trigger('click')
    await w.get('[data-testid="task-name-3"]').setValue('90-day milestone')
    await w.get('[data-testid="task-target-3"]').setValue('90')
    const order = first === 'growth' ? ['growth', 'checkin'] : ['checkin', 'growth']
    for (const [index, tab] of order.entries()) {
      await w.get('#qqbot-tab-' + tab).trigger('click'); await flushPromises()
      const field = tab === 'growth' ? 'task-chances-0' : 'min-amount'
      expect((w.get('[data-testid="' + field + '"]').element as HTMLInputElement).value).toBe(tab === 'growth' ? '1' : '0.3')
      await w.get('form').trigger('submit'); await flushPromises()
      expect(w.find('[role="alert"]').exists()).toBe(false)
      if (index === 0) {
        expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining(
          first === 'growth' ? { min_amount: 0.1 } : { streak_chances: 2, streak_reward: rewardConfig(2), growth: growthConfig() }
        ))
      }
    }
    expect(api.saveCheckin).toHaveBeenCalledTimes(2)
    expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining({
      min_amount: 0.3, streak_days: 5, streak_chances: 2,
      growth: expect.objectContaining({ tasks: expect.arrayContaining([
        expect.objectContaining({ id: 'binding', chances: 1, enabled: true }),
        expect.objectContaining({ name: '90-day milestone', kind: 'usage_count', target: 90, enabled: false })
      ]) })
    }))
    expect(api.saveCheckin.mock.lastCall![0].growth.tasks).toHaveLength(4)
    w.unmount()
  })
  it('queues overlapping saves across tabs before refreshing the other settings', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/qqbot/activities', component: QQBotActivitiesView }] })
    await router.push('/admin/qqbot/activities?tab=growth')
    const w = mount(QQBotActivitiesView, { global: { plugins: [i18n('zh'), router], stubs: { RouterLink: true } } })
    await flushPromises()
    const persist = api.saveCheckin.getMockImplementation()!
    let finishSave!: () => void
    api.saveCheckin.mockImplementationOnce(config => new Promise(resolve => {
      finishSave = () => resolve(persist(config))
    }))
    await w.get('[data-testid="task-chances-0"]').setValue('4')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await w.get('#qqbot-tab-checkin').trigger('click'); await flushPromises()
    await w.get('[data-testid="min-amount"]').setValue('0.2')
    await w.get('[data-testid="streak-chances"]').setValue('5')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).toHaveBeenCalledTimes(1)
    finishSave(); await flushPromises()
    expect(api.saveCheckin).toHaveBeenCalledTimes(2)
    expect(api.saveCheckin).toHaveBeenLastCalledWith(expect.objectContaining({ min_amount: 0.2, streak_chances: 5, growth: expect.objectContaining({ tasks: expect.arrayContaining([expect.objectContaining({ chances: 4 })]) }) }))
    expect(w.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    w.unmount()
  })
  it('shows growth load errors and preserves drafts when refreshing before saving fails', async () => {
    api.checkinConfig.mockRejectedValueOnce(new Error('Load failed'))
    const failed = mount(QQBotGrowthSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    expect(failed.get('[role="alert"]').text()).toBe('Load failed')
    expect(failed.find('[data-testid="one-time-growth-form"]').exists()).toBe(false)
    expect(failed.find('[data-testid="ranking-settings-form"]').exists()).toBe(false)
    failed.unmount()
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    await w.get('[data-testid="task-chances-0"]').setValue('3')
    api.checkinConfig.mockRejectedValueOnce(new Error('Refresh failed'))
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).not.toHaveBeenCalled()
    expect(w.get('[role="alert"]').text()).toBe('Refresh failed')
    expect((w.get('[data-testid="task-chances-0"]').element as HTMLInputElement).value).toBe('3')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('[role="status"]').exists()).toBe(true)
    w.unmount()
  })
  it('keeps invitation input after a save failure and allows retrying', async () => {
    const w = mount(QQBotInviteSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    await w.get('[data-testid="invite-reward"]').setValue('3')
    api.saveInvite.mockRejectedValueOnce(new Error('Save failed'))
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toBe('Save failed')
    expect((w.get('[data-testid="invite-reward"]').element as HTMLInputElement).value).toBe('3')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.get('[role="status"]').exists()).toBe(true)
  })
  it.each(['zh', 'en'] as const)('%s configures multiple cumulative check-in milestones and preserves them after reopening', async locale => {
    const w = mount(QQBotCheckinSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    await w.get('[data-testid="milestone-preset-7"]').trigger('click')
    await w.get('[data-testid="milestone-preset-30"]').trigger('click')
    expect(w.findAll('[data-testid="checkin-milestone"]')).toHaveLength(2)
    expect((w.get('[data-testid="milestone-enabled-0"]').element as HTMLInputElement).checked).toBe(false)
    await w.get('[data-testid="milestone-reward-type-0"]').setValue('balance')
    await w.get('[data-testid="milestone-reward-amount-0"]').setValue('0.7')
    await w.get('[data-testid="milestone-enabled-0"]').setValue(true)
    await w.get('[data-testid="milestone-chances-1"]').setValue('3')
    await w.get('[data-testid="milestone-enabled-1"]').setValue(true)
    await w.get('[data-testid="milestone-repeat-1"]').setValue(true)
    await w.get('[data-testid="milestone-kind-1"]').setValue('checkin_streak')
    await w.get('[data-testid="milestone-kind-1"]').setValue('checkin_total')
    expect((w.get('[data-testid="milestone-repeat-1"]').element as HTMLInputElement).checked).toBe(false)
    await w.get('[data-testid="milestone-repeat-1"]').setValue(true)
    await w.get('form').trigger('submit'); await flushPromises()
    const saved = api.saveCheckin.mock.lastCall![0]
    expect(saved.milestones).toEqual([
      expect.objectContaining({ kind: 'checkin_total', days: 7, enabled: true, reward: expect.objectContaining({ type: 'balance', amount: 0.7 }) }),
      expect.objectContaining({ kind: 'checkin_total', days: 30, repeat: true, enabled: true, reward: expect.objectContaining({ type: 'chances', quantity: 3 }) })
    ])
    expect(new Set(saved.milestones.map((m: { id: string }) => m.id)).size).toBe(2)
    w.unmount()
    const reopened = mount(QQBotCheckinSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    expect((reopened.get('[data-testid="milestone-days-1"]').element as HTMLInputElement).value).toBe('30')
    expect(reopened.get('[data-testid="milestone-repeat-1"]').attributes('disabled')).toBeDefined()
    expect(reopened.get('[data-testid="milestone-kind-1"]').attributes('disabled')).toBeDefined()
    reopened.unmount()
  })
  it('rejects invalid check-in milestones without losing the draft', async () => {
    const w = mount(QQBotCheckinSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    await w.get('[data-testid="add-checkin-milestone"]').trigger('click')
    for (const invalid of ['0', '1.5', '3651']) {
      await w.get('[data-testid="milestone-days-0"]').setValue(invalid)
      await w.get('form').trigger('submit'); await flushPromises()
      expect(api.saveCheckin).not.toHaveBeenCalled()
      expect(w.get('[role="alert"]').exists()).toBe(true)
    }
    await w.get('[data-testid="milestone-days-0"]').setValue('90')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveCheckin.mock.lastCall![0].milestones[0].days).toBe(90)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s adds daily and weekly playbooks once and validates their periods', async locale => {
    const w = mount(QQBotGrowthSettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    expect(w.get('[data-testid="task-preset"]').findAll('option').map(option => option.attributes('value'))).not.toContain('checkin_total')
    for (const preset of ['daily_sprint', 'weekly_regular', 'weekly_explorer', 'community_builder']) await w.get('[data-testid="challenge-preset-' + preset + '"]').trigger('click')
    expect(w.findAll('[data-testid="growth-task"]')).toHaveLength(7)
    expect(w.get('[data-testid="challenge-preset-daily_sprint"]').attributes('disabled')).toBeDefined()
    expect((w.get('[data-testid="task-enabled-3"]').element as HTMLInputElement).checked).toBe(false)
    expect(w.get('[data-testid="task-kind-3"]').findAll('option').map(option => option.attributes('value'))).not.toContain('binding')
    await w.get('[data-testid="task-kind-3"]').setValue('usage_days')
    expect((w.get('[data-testid="task-target-3"]').element as HTMLInputElement).value).toBe('1')
    expect(w.get('[data-testid="task-target-3"]').attributes('max')).toBe('1')
    await w.get('[data-testid="task-kind-3"]').setValue('usage_count')
    await w.get('[data-testid="task-target-3"]').setValue('3')
    expect(w.get('[data-testid="task-target-4"]').attributes('max')).toBe('7')
    await w.get('[data-testid="task-target-4"]').setValue('8')
    await w.get('[data-testid="one-time-growth-form"]').trigger('submit'); await flushPromises()
    expect(api.saveCheckin).not.toHaveBeenCalled()
    await w.get('[data-testid="task-target-4"]').setValue('3')
    await w.get('[data-testid="task-enabled-3"]').setValue(true)
    await w.get('[data-testid="one-time-growth-form"]').trigger('submit'); await flushPromises()
    const tasks = api.saveCheckin.mock.lastCall![0].growth.tasks
    expect(tasks).toEqual(expect.arrayContaining([
      expect.objectContaining({ id: 'challenge_daily_sprint', period: 'daily', kind: 'usage_count', target: 3, enabled: true }),
      expect.objectContaining({ id: 'challenge_weekly_regular', period: 'weekly', kind: 'usage_days', target: 3 }),
      expect.objectContaining({ id: 'challenge_weekly_explorer', period: 'weekly', kind: 'model_count', target: 3 }),
      expect.objectContaining({ id: 'challenge_community_builder', period: 'once', kind: 'invite_count', target: 3 })
    ]))
    expect(new Set(tasks.map((task: { id: string }) => task.id)).size).toBe(tasks.length)
    expect(w.get('[data-testid="task-period-3"]').attributes('disabled')).toBeDefined()
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
  })
  it.each(['zh', 'en'] as const)('%s saves try-again prizes and pure chance guarantees', async locale => {
    const w = mount(QQBotLotterySettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    await w.get('[data-testid="prize-0-add-reward"]').trigger('click')
    for (const invalid of ['', '-1', '1.5', '1001']) {
      await w.get('[data-testid="prize-chances-0"]').setValue(invalid)
      await w.get('form').trigger('submit'); await flushPromises()
      expect(api.saveLottery).not.toHaveBeenCalled()
    }
    await w.get('[data-testid="prize-chances-0"]').setValue('1')
    await w.get('[data-testid="guarantee-enabled"]').setValue(true)
    await w.get('[data-testid="guarantee-0-reward-type-0"]').setValue('chances')
    await w.get('[data-testid="guarantee-chances-0"]').setValue('2')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0]).toEqual(expect.objectContaining({
      prizes: expect.arrayContaining([expect.objectContaining({ chances: 1 })]),
      guarantee_prizes: [expect.objectContaining({ amount: 0, chances: 2 })]
    }))
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
  })

  it.each(['zh', 'en'] as const)('%s preserves every prize in existing bundles on save and reload', async locale => {
    const prizes = [
      { name: 'Bundle', amount: 1.12345678, chances: 2, coupon_template_id: 12, coupon_quantity: 3, probability_bps: 1000 },
      { name: 'Thanks', amount: 0, probability_bps: 9000 }
    ]
    api.lotteryConfig.mockResolvedValue({ enabled: true, title: 'Lottery', recharge_step: 10, chances_per_step: 1, prizes })
    const w = mount(QQBotLotterySettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    const types = () => w.findAll('[data-testid^="prize-0-reward-type-"]').map(select => (select.element as HTMLSelectElement).value)
    expect(types()).toEqual(['balance', 'chances', 'coupon'])
    expect(w.findAll('[data-testid^="prize-1-reward-type-"]')).toHaveLength(0)
    expect(w.get('[data-testid="prize-0-add-reward"]').attributes('disabled')).toBeDefined()
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].prizes).toEqual(prizes)
    expect(types()).toEqual(['balance', 'chances', 'coupon'])
    await w.get('[data-testid="prize-0-remove-reward-2"]').trigger('click')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].prizes[0]).toEqual({ ...prizes[0], coupon_template_id: 0, coupon_quantity: 0 })
    expect(types()).toEqual(['balance', 'chances'])
    expect(w.text()).not.toMatch(/qqbot\./)
    w.unmount()
  })

  it.each(['zh', 'en'] as const)('%s adds outcomes and clears removed or replaced prize types', async locale => {
    const w = mount(QQBotLotterySettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    await w.get('[data-testid="add-lottery-prize"]').trigger('click')
    expect(w.findAll('[data-testid^="prize-2-reward-type-"]')).toHaveLength(0)
    await w.get('[data-testid="prize-name-2"]').setValue('Coupon')
    await w.get('[data-testid="prize-2-add-reward"]').trigger('click')
    await w.get('[data-testid="prize-2-reward-type-0"]').setValue('coupon')
    await w.get('[data-testid="probability-1"]').setValue('89.99')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery).not.toHaveBeenCalled()
    await w.get('[data-testid="prize-2-rewards"] select[required]').setValue('12')
    await w.get('[data-testid="prize-2-coupon-quantity"]').setValue('2')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].prizes[2]).toEqual({ name: 'Coupon', amount: 0, probability_bps: 1, coupon_template_id: 12, coupon_quantity: 2 })
    await w.get('[data-testid="prize-2-reward-type-0"]').setValue('chances')
    expect(w.find('[data-testid="prize-2-coupon-quantity"]').exists()).toBe(false)
    await w.get('[data-testid="prize-chances-2"]').setValue('3')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].prizes[2]).toEqual({ name: 'Coupon', amount: 0, probability_bps: 1, coupon_template_id: 0, coupon_quantity: 0, chances: 3 })
    await w.get('[data-testid="prize-2-remove-reward-0"]').trigger('click')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].prizes[2].chances).toBe(0)
    w.unmount()
  })

  it.each(['zh', 'en'] as const)('%s saves coupon-only guarantees and rejects empty guarantees', async locale => {
    const w = mount(QQBotLotterySettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    await w.get('[data-testid="guarantee-enabled"]').setValue(true)
    await w.get('[data-testid="guarantee-0-reward-type-0"]').setValue('coupon')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery).not.toHaveBeenCalled()
    await w.get('[data-testid="guarantee-0-rewards"] select[required]').setValue('12')
    await w.get('[data-testid="guarantee-0-coupon-quantity"]').setValue('2')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery.mock.lastCall![0].guarantee_prizes).toEqual([
      expect.objectContaining({ amount: 0, coupon_template_id: 12, coupon_quantity: 2, probability_bps: 10000 })
    ])
    api.saveLottery.mockClear()
    await w.get('[data-testid="guarantee-0-remove-reward-0"]').trigger('click')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery).not.toHaveBeenCalled()
    expect(w.get('[role="alert"]').text()).toBe(i18n(locale).global.t('qqbot.invalidGuaranteePrizes'))
    w.unmount()
  })

  it.each(['zh', 'en'] as const)('%s rejects empty or over-precise lottery probabilities', async locale => {
    const w = mount(QQBotLotterySettings, { global: { plugins: [i18n(locale)] } })
    await flushPromises()
    for (const invalid of ['', '10.001']) {
      await w.get('[data-testid="probability-0"]').setValue(invalid)
      await w.get('form').trigger('submit'); await flushPromises()
      expect(api.saveLottery).not.toHaveBeenCalled()
    }
    await w.get('[data-testid="probability-0"]').setValue('10')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(api.saveLottery).toHaveBeenCalledOnce()
    w.unmount()
  })

  it.each(['checkin', 'invite'] as const)('%s adds coupon rewards and removes the old balance reward', async kind => {
    const w = mount(kind === 'checkin' ? QQBotCheckinSettings : QQBotInviteSettings, { global: { plugins: [i18n('zh')] } })
    await flushPromises()
    const prefix = '[data-testid="' + kind
    await w.get(prefix + '-reward-type-0"]').setValue('coupon')
    expect(w.find(prefix + '-rewards"]').findAll('option').map(option => option.attributes('value'))).not.toContain('chances')
    const saveAPI = kind === 'checkin' ? api.saveCheckin : api.saveInvite
    await w.get('form').trigger('submit'); await flushPromises()
    expect(saveAPI).not.toHaveBeenCalled()
    await w.get(prefix + '-rewards"] select[required]').setValue('12')
    await w.get(prefix + '-coupon-quantity"]').setValue('3')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(saveAPI.mock.lastCall![0]).toEqual(expect.objectContaining({ coupon_template_id: 12, coupon_quantity: 3, ...(kind === 'checkin' ? { min_amount: 0, max_amount: 0 } : { invite_reward: 0 }) }))
    expect(w.find(prefix + '-coupon-quantity"]').exists()).toBe(true)
    w.unmount()
  })

  it('previews check-in milestones separately from API challenges', async () => {
    api.activityPreview.mockResolvedValue({ bound: true, checkin_eligible: true, checkin_rule: '', checkin_done: false, checkin_total: 7, checkin_expected: 0.1, invite_eligible: true, invite_rule: '', lottery: { remaining: 2, draws_until_guarantee: 8 }, lottery_expected: 0, lottery_next_expected: 0,
      checkin_milestones: [{ id: 'seven', name: 'Seven check-ins', progress: '7/7', eligible: true, status: 'awarded', reward: '2 chances' }], tasks: [{ id: 'daily', name: 'Daily sprint', progress: '2/3', status: 'in progress', reward: '1 chance', eligible: false }] })
    const w = mount(QQActivityPreview, { global: { plugins: [i18n('zh')] } })
    await w.get('input').setValue('7')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(w.get('[data-testid="preview-checkin-milestones"]').text()).toContain('Seven check-ins')
    expect(w.get('[data-testid="preview-checkin-milestones"]').text()).not.toContain('Daily sprint')
    expect(w.text()).toContain('累计 7 天')
    expect(w.text()).toContain('Daily sprint')
    w.unmount()
  })

})
