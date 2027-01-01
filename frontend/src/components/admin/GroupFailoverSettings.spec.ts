import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import GroupFailoverSettings from './GroupFailoverSettings.vue'

const render = (modelValue = false, multiGroupEnabled = true, locale = 'en') => mount(GroupFailoverSettings, {
  props: { modelValue, multiGroupEnabled },
  global: { plugins: [createPinia(), createI18n({ legacy: false, locale, messages: {} })] },
})

describe('GroupFailoverSettings', () => {
  it('shows the default-off immediate failover scope and emits the saved preference', async () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('Off by default')
    expect(wrapper.text()).toContain('HTTP POST /v1/responses and /v1/chat/completions text requests')
    expect(wrapper.text()).toContain('request body up to 32 MiB (still subject to the gateway entry limit and request-body memory budget), self-contained')
    expect(wrapper.text()).toContain('client-executed function declarations are allowed')
    expect(wrapper.text()).toContain('streaming or non-streaming')
    expect(wrapper.text()).toContain('an empty account pool or a retryable upstream error')
    expect(wrapper.text()).toContain('instead of exhausting in-group retries first')
    expect(wrapper.text()).toContain('each group is tried at most once')
    expect(wrapper.text()).toContain('the last group keeps the existing in-group retries')
    expect(wrapper.text()).toContain('30-second silence window')
    expect(wrapper.text()).toContain('with no heartbeats during it')
    expect(wrapper.text()).toContain('cut early only when another group is available and at least 5 seconds can be kept for both this group and the next')
    expect(wrapper.text()).toContain('other explicit retryable errors can still switch until the window ends')
    expect(wrapper.text()).not.toContain('At most three')
    const toggle = wrapper.get('[role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])
  })

  it('keeps the cost warning, terminal cases and success stickiness', () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('may be replayed in another group')
    expect(wrapper.text()).toContain('Timeouts (including early switches on silence)')
    expect(wrapper.text()).toContain('additional upstream charges')
    expect(wrapper.text()).toContain('No cross-group retry after client headers, SSE, keepalives or usage')
    expect(wrapper.text()).toContain('Existing header-timeout retry surcharges are preserved')
    expect(wrapper.text()).toContain('Client cancellation, auth, billing or safety rejection')
    expect(wrapper.text()).toContain('hosted tool execution, tool result submission')
    expect(wrapper.text()).toContain('never switch groups')
    expect(wrapper.text()).toContain('other endpoints and non-retryable errors keep the original flow')
    expect(wrapper.text()).toContain('Only groups bound to the current key and still authorized')
    expect(wrapper.text()).toContain('last successful group and account for one hour')
    expect(wrapper.text()).toContain('upstream cache hits are not guaranteed')
  })

  it('retains but disables the preference while multi-group binding is off', async () => {
    const wrapper = render(true, false)
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="status"]').text()).toContain('retained but inactive')
    await wrapper.get('[role="switch"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('describes the same immediate failover scope in Chinese', () => {
    const wrapper = render(false, true, 'zh-CN')
    expect(wrapper.text()).toContain('默认关闭')
    expect(wrapper.text()).toContain('/v1/responses、/v1/chat/completions 文本请求')
    expect(wrapper.text()).toContain('请求体 32 MiB 以内（仍受网关入口与请求体内存预算限制）、可独立处理')
    expect(wrapper.text()).toContain('允许声明由客户端执行的 function')
    expect(wrapper.text()).toContain('流式与非流式均可')
    expect(wrapper.text()).toContain('本组无可用账号或出现可重试的上游错误')
    expect(wrapper.text()).toContain('不再先耗尽组内重试')
    expect(wrapper.text()).toContain('每个分组至多尝试一次')
    expect(wrapper.text()).toContain('最后一个分组沿用原有的组内重试和账号轮换兜底')
    expect(wrapper.text()).toContain('30 秒静默窗口')
    expect(wrapper.text()).toContain('期间不发心跳')
    expect(wrapper.text()).toContain('仅当还有备选分组、且能为本组和下一组各保留至少 5 秒时，才会因静默提前换组')
    expect(wrapper.text()).toContain('其他明确的可重试错误在窗口结束前仍可换组')
    expect(wrapper.text()).not.toContain('三个不同分组')
    expect(wrapper.text()).not.toContain('先执行原有组内重试')
  })

  it('keeps the Chinese cost warning, terminal cases and success stickiness', () => {
    const wrapper = render(false, true, 'zh-CN')
    expect(wrapper.text()).toContain('超时（含因静默提前切组）或断线不代表上游未处理')
    expect(wrapper.text()).toContain('可能重复执行并产生额外上游费用')
    expect(wrapper.text()).toContain('不再跨组')
    expect(wrapper.text()).toContain('客户端取消、鉴权/计费/安全拒绝')
    expect(wrapper.text()).toContain('托管工具执行、工具结果回传')
    expect(wrapper.text()).toContain('不会跨组')
    expect(wrapper.text()).toContain('按原流程处理')
    expect(wrapper.text()).toContain('成功续期一小时')
    expect(wrapper.text()).toContain('原组恢复不主动切回')
    expect(wrapper.text()).toContain('不保证上游缓存命中')
  })
})
