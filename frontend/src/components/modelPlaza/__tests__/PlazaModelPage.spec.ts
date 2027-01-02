import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import type { ModelPlazaGroup, ModelPlazaResponse, PlazaModel } from '@/api/modelPlaza'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import zh from '@/i18n/locales/zh/dashboard'
import en from '@/i18n/locales/en/dashboard'
import zhCore from '@/i18n/locales/zh/core'
import enCore from '@/i18n/locales/en/core'
import ModelPlazaContent from '../ModelPlazaContent.vue'
import PlazaCatalog from '../PlazaCatalog.vue'
import type { PlazaQuery } from '../plazaQuery'

enableAutoUnmount(afterEach)
vi.mock('@vueuse/core', async importOriginal => {
  const { ref } = await import('vue')
  return { ...await importOriginal<typeof import('@vueuse/core')>(), useMediaQuery: () => ref(true) }
})
const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))

function model(name: string, extra: Partial<PlazaModel> = {}): PlazaModel {
  return {
    name, platform: 'openai', official_pricing: null, apis: ['responses', 'chat'],
    pricing: {
      billing_mode: 'token', input_price: 4e-6, output_price: 8e-6, cache_read_price: 0, cache_write_price: null,
      image_input_price: null, image_output_price: null, per_request_price: null, intervals: []
    },
    ...extra
  }
}
function group(id: number, models: PlazaModel[], extra: Partial<ModelPlazaGroup> = {}): ModelPlazaGroup {
  return {
    id, name: `Group ${id}`, description: '', platform: 'openai', subscription_type: 'standard', rate_multiplier: id,
    peak_rate_enabled: false, peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
    image_rate_independent: false, image_rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1,
    long_context_pricing_enabled: true, models, ...extra
  }
}
const response = (): ModelPlazaResponse => ({
  mode: 'v2', description: '',
  groups: [
    group(1, [model('alpha', { stats: { success_rate: 99.96, avg_ttft_ms: 1240, avg_latency_ms: null } }), model('beta', { apis: undefined })]),
    group(2, [model('alpha', { apis: ['chat'] })], { stream_only: true }),
    group(3, [model('alpha')], { client: 'codex' })
  ],
  facts: {
    alpha: {
      vendor: 'Acme', context_tokens: 400_000, max_output_tokens: 128_000, input: ['text', 'image'], output: ['text'],
      capabilities: ['reasoning', 'tools'], strengths: ['coding'],
      scores: [{ effort: 'low', intelligence: 40.1 }, { effort: 'max', intelligence: 57.6, tokens_per_second: 94.95 }]
    },
    beta: { vendor: 'Other', context_tokens: 128_000 }
  },
  score_source: { name: 'Artificial Analysis', url: 'https://artificialanalysis.ai', version: '4.3', updated: '2026-10-20' },
  popular: [{ platform: 'openai', name: 'beta' }]
})

let pinia: ReturnType<typeof createPinia>
beforeEach(() => {
  copy.mockReset()
  pinia = createPinia()
  setActivePinia(pinia)
  useAppStore().cachedPublicSettings = { api_base_url: 'https://api.test/v1' } as never
})
async function render(query: PlazaQuery = {}, data = response(), locale = 'zh') {
  const wrapper = mount(ModelPlazaContent, {
    props: {
      mode: 'v2', loading: false, response: data, query,
      'onUpdate:query': (next: PlazaQuery) => wrapper.setProps({ query: next })
    },
    global: {
      plugins: [pinia, createI18n({ legacy: false, locale, messages: { zh: { ...zhCore, ...zh }, en: { ...enCore, ...en } } })],
      stubs: { teleport: true, Icon: true, PlatformIcon: true, RouterLink: RouterLinkStub }
    }
  })
  await vi.waitFor(() => expect(wrapper.findComponent(PlazaCatalog).exists()).toBe(true))
  await flushPromises()
  return wrapper
}
type Wrapper = Awaited<ReturnType<typeof render>>
const cards = (wrapper: Wrapper) => wrapper.findAll('[data-model-card] h2').map(title => title.text())
const pick = (wrapper: Wrapper, filter: string, label: string) =>
  wrapper.findAll(`[data-filter="${filter}"]`).find(button => button.text().includes(label))!.trigger('click')

describe('plaza model facts', () => {
  it.each([['ByteDance Seed', 'doubao'], ['SpaceXAI', 'grok'], ['Z AI', 'zhipu']])(
    'uses the maker %s in table and detail, without changing the route', async (vendor, icon) => {
      const data = response()
      data.facts!.alpha.vendor = vendor
      const wrapper = await render({ view: 'table', model: 'openai/alpha' }, data)
      const row = wrapper.get('tbody tr')
      expect(row.get('platform-icon-stub').attributes('platform')).toBe(icon)
      expect(row.get('td[data-benchmarks] [data-score-summary]').text()).toContain('57.6')
      expect(wrapper.get('[data-plaza-tab="prices"]').attributes('aria-selected')).toBe('true')
      const scores = wrapper.get('[role=tabpanel] [data-plaza-scores]')
      const credit = scores.get('a')
      expect(credit.attributes('href')).toBe('https://artificialanalysis.ai')
      expect(credit.text()).toBe('Artificial Analysis')
      expect(scores.text()).toContain('4.3')
      expect(scores.text()).toContain('2026-10-20')
    }
  )

  it('keeps the original ID, profile and all offers in one overview for a named model', async () => {
    const data = response()
    data.groups[0].models[0].profile = {
      display_name: 'Friendly', description: 'Model description', status: 'preview',
      tags: ['analysis'], endpoints: ['/v1/responses']
    }
    const dialog = (await render({ model: 'openai/alpha' }, data)).get('[role=dialog]')
    expect(dialog.get('h3').text()).toBe('Friendly')
    await dialog.get('[data-copy-model]').trigger('click')
    expect(copy.mock.calls[0][0]).toBe('alpha')
    const page = dialog.get('[data-plaza-scroll]')
    for (const item of ['Model description', 'analysis', '/v1/responses', 'Group 3', '128K (128,000)']) {
      expect(page.text()).toContain(item)
    }
    expect(page.get('[data-score-summary]').text()).toContain('57.6')
    expect(page.findAll('[data-plaza-offer]')).toHaveLength(3)
  })

  it('keeps measured throughput distinct from third-party output speed', async () => {
    const data = response()
    data.groups[0].models[0].stats!.output_tokens_per_second = 46.38
    const wrapper = await render({ model: 'openai/alpha' }, data)
    for (const target of [wrapper.get('[data-model-card]'), wrapper.get('[data-plaza-scroll]')]) {
      expect(target.get('[data-measured-tps]').text()).toContain('46.4')
      expect(target.get('[data-score-summary]').text()).toContain('95')
    }
    expect(wrapper.findAll('[data-plaza-offer]')[1].find('[data-measured-tps]').exists()).toBe(false)
  })

  it('keeps partial metrics aligned, including zero, and hides unattributed scores', async () => {
    const data = response()
    data.facts!.alpha.scores = [{ coding: 0 }]
    const card = (await render({}, data)).get('[data-model-card] [data-score-summary]')
    expect(card.findAll('dd').map(cell => cell.text())).toEqual(['—', '0.0', '—', '—'])
    delete data.score_source
    const wrapper = await render({ model: 'openai/alpha' }, data)
    expect(wrapper.find('[data-score-summary], [data-plaza-scores]').exists()).toBe(false)
    expect(wrapper.get('[data-plaza-scroll]').text()).toContain('400K (400,000)')
    expect(wrapper.findAll('[data-plaza-offer]')).toHaveLength(3)
  })

  it('keeps explicit icons and never uses a gateway logo for an unknown maker', async () => {
    const data = response()
    data.groups[0].models[0].profile = { icon: 'gemini', status: 'active' }
    const cards = (await render({}, data)).findAll('[data-model-card]')
    expect(cards[0].get('platform-icon-stub').attributes('platform')).toBe('gemini')
    expect(cards[1].find('platform-icon-stub').exists()).toBe(false)
  })

  it('opens old facts links with every price period and shares the combined view', async () => {
    const data = response()
    data.groups[1].models[0].stats = { success_rate: 92, avg_ttft_ms: 500, avg_latency_ms: null }
    data.groups[0].models[0].time_pricing = {
      timezone: 'UTC', periods: [{ start_time: '09:00', end_time: '11:00', multiplier: 2 }]
    }
    const wrapper = await render({ model: 'openai/alpha', tab: 'facts' }, data, 'en')
    expect(wrapper.find('[data-plaza-tab="facts"]').exists()).toBe(false)
    expect(wrapper.get('[data-plaza-tab="prices"]').attributes('aria-selected')).toBe('true')
    const page = wrapper.get('[role=tabpanel]:not([hidden]) [data-plaza-scroll]')
    expect(page.get('[data-plaza-scores]').findAll('tbody tr')).toHaveLength(2)
    expect(page.text()).toContain('400K (400,000)')
    const offers = page.findAll('[data-plaza-offer]')
    expect(offers).toHaveLength(3)
    expect(offers[0].text()).toContain('09:00 to 11:00')
    expect(offers[0].text()).toContain('2×')
    expect(offers[0].text()).toContain('$16.00')
    expect(offers[1].text()).toContain('92%')
    expect(offers[2].find('[data-plaza-facts]').exists()).toBe(false)
    await wrapper.get('[data-plaza-share]').trigger('click')
    expect(copy.mock.calls[0][0]).toBe(`${window.location.origin}${window.location.pathname}?model=openai%2Falpha`)
  })

  it('identifies the manufacturer and shows benchmarks alongside default pricing', async () => {
    const data = response()
    data.facts!.alpha.vendor = 'Google'
    const wrapper = await render({ model: 'openai/alpha' }, data)
    const card = wrapper.findAll('[data-model-card]').find(item => item.text().includes('alpha'))!
    expect(card.get('platform-icon-stub').attributes('platform')).toBe('gemini')
    expect(card.find('[data-score-summary]').exists()).toBe(true)
    expect(wrapper.get('[data-plaza-scroll]').find('[data-plaza-scores]').exists()).toBe(true)
    expect(wrapper.find('[data-plaza-default]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows specifications on the card and credits scores in the details', async () => {
    const wrapper = await render({ model: 'openai/alpha' })
    const card = wrapper.findAll('[data-model-card]').find(item => item.text().includes('alpha'))!
    expect(card.get('[data-score-summary]').text()).toContain('57.6')
    expect(card.get('[data-score-summary]').text()).toContain('95')
    expect(card.find('[data-measured-tps]').exists()).toBe(false)
    expect(card.text()).toContain('Acme')
    expect(card.get('[data-plaza-facts]').text()).toContain('400K 上下文')
    expect(card.get('[data-plaza-facts]').text()).toContain('推理、工具调用')
    // A rate below 100 is never rounded up to a perfect one.
    expect(card.text()).toContain('成功率 99.9% · 首字 1.24 秒')
    const panel = wrapper.get('[role=tabpanel]:not([hidden])')
    expect(panel.findAll('[data-plaza-scroll]')).toHaveLength(1)
    expect(panel.get('[data-plaza-offer]').text()).toContain('成功率 99.9% · 首字 1.24 秒')
    expect(panel.get('[data-plaza-offer]').text()).toContain('输入')
    expect(panel.text()).toContain('400K (400,000)')
    expect(panel.text()).toContain('128K (128,000)')
    expect(panel.get('[data-plaza-scores]').text()).toContain('57.6')
    expect(panel.get('[data-plaza-scores]').text()).toContain('最高')
    expect(panel.get('[data-plaza-scores] a').attributes('href')).toBe('https://artificialanalysis.ai')
  })

  it('works with an older backend that sends no facts or APIs', async () => {
    const { groups } = response()
    const old = groups.map(item => ({ ...item, models: item.models.map(({ apis: _apis, stats: _stats, ...rest }) => rest) }))
    const wrapper = await render({ sort: 'intelligence', model: 'openai/alpha', tab: 'usage' }, { description: '', groups: old })
    expect(wrapper.find('[data-plaza-facts]').exists()).toBe(false)
    expect(wrapper.findAll('aside h3').map(title => title.text())).toEqual(['分组', '平台', '计费方式'])
    expect(wrapper.get<HTMLSelectElement>('[data-plaza-sort]').element.value).toBe('default')
    expect(wrapper.findAll('[data-plaza-sort] option').map(option => option.attributes('value'))).toEqual([
      'default', 'name', 'groups', 'input-asc', 'input-desc', 'output-asc', 'output-desc'
    ])
    expect(wrapper.get('[role=tabpanel]:not([hidden])').text()).toContain('暂时没有可用的调用示例')
  })
})

describe('plaza filters and address', () => {
  it('reports an empty result only when nothing matches', async () => {
    const wrapper = await render()
    expect(cards(wrapper)).toHaveLength(2)
    expect(wrapper.text()).not.toContain('没有匹配')
    await wrapper.get('input[type=search]').setValue('nothing like this')
    await flushPromises()
    expect(cards(wrapper)).toHaveLength(0)
    expect(wrapper.text()).toContain('没有匹配')
  })

  it('leaves the vendor filter out where it repeats the platforms', async () => {
    const data = response()
    data.facts!.beta.vendor = 'Acme'
    expect((await render({}, data)).find('[data-filter=vendor]').exists()).toBe(false)
    // An address that filters by vendor still shows what is active.
    expect((await render({ vendor: 'Acme' }, data)).find('[data-filter=vendor]').exists()).toBe(true)
    expect((await render()).findAll('[data-filter=vendor]')).toHaveLength(2)
  })

  it('filters by facts, writes the address and restores it', async () => {
    const wrapper = await render()
    await pick(wrapper, 'vendor', 'Acme')
    await pick(wrapper, 'abilities', '推理')
    await pick(wrapper, 'abilities', '工具调用')
    expect(cards(wrapper)).toEqual(['alpha'])
    await wrapper.get('[data-plaza-sort]').setValue('intelligence')
    expect(wrapper.get('[data-score-credit]').text()).toContain('Artificial Analysis')
    await wrapper.get('input[type=search]').setValue('alp')
    await flushPromises()
    const query = wrapper.props('query')!
    expect(query).toEqual({ q: 'alp', vendor: 'Acme', can: 'reasoning,tools', sort: 'intelligence' })

    const restored = await render(query)
    expect(cards(restored)).toEqual(['alpha'])
    expect(restored.get<HTMLInputElement>('input[type=search]').element.value).toBe('alp')
    expect(restored.findAll('[data-filter="abilities"][aria-pressed="true"]')).toHaveLength(2)
    // Back leads to the address before the filters.
    await restored.setProps({ query: {} })
    await flushPromises()
    expect(cards(restored)).toEqual(['alpha', 'beta'])
    expect(restored.get<HTMLInputElement>('input[type=search]').element.value).toBe('')
  })

  it('does not let a late address undo newer input', async () => {
    const late: PlazaQuery[] = []
    const wrapper = await render()
    await wrapper.setProps({ 'onUpdate:query': (next: PlazaQuery) => { late.push(next) } })
    const input = wrapper.get<HTMLInputElement>('input[type=search]')
    await input.setValue('a')
    await input.setValue('al')
    expect(late).toEqual([{ q: 'a' }, { q: 'al' }])
    await wrapper.setProps({ query: late[0] })
    expect(input.element.value).toBe('al')
    await wrapper.setProps({ query: late[1] })
    expect(input.element.value).toBe('al')
    expect(late).toHaveLength(2)
  })

  it('drops filters the visitor cannot use and explains a missing model', async () => {
    const wrapper = await render({ group: '99', vendor: 'Nobody', can: 'magic', model: 'openai/secret' })
    expect(cards(wrapper)).toEqual(['alpha', 'beta'])
    expect(wrapper.get('[data-plaza-missing]').text()).toContain('secret')
    await wrapper.get('[data-plaza-missing] button').trigger('click')
    expect(wrapper.find('[data-plaza-missing]').exists()).toBe(false)
  })

  it('shares the list and a single model without the visitor’s filters', async () => {
    const wrapper = await render({ group: '1', model: 'openai/alpha', tab: 'usage', embedded: '1' })
    await wrapper.get('[data-plaza-share]').trigger('click')
    expect(copy.mock.calls[0][0]).toBe(`${window.location.origin}${window.location.pathname}?model=openai%2Falpha&tab=usage`)
    await wrapper.get('[data-plaza-share-list]').trigger('click')
    expect(copy.mock.calls[1][0]).toBe(`${window.location.origin}${window.location.pathname}?group=1`)
    await wrapper.get('button[aria-label="Close modal"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
    expect(wrapper.props('query')).toEqual({ group: '1' })
  })
})

describe('plaza request guide', () => {
  const code = (wrapper: Wrapper) => wrapper.get('[data-usage-code]').text()

  it('builds a request for the chosen group, API and language', async () => {
    const wrapper = await render({ model: 'openai/alpha', tab: 'usage' })
    expect(wrapper.get('[data-usage-url]').text()).toBe('https://api.test/v1/responses')
    expect(wrapper.findAll('[data-usage-api]').map(button => button.text())).toEqual(['Responses', 'Chat Completions'])
    await wrapper.findAll('[data-usage-api]')[1].trigger('click')
    expect(code(wrapper)).toContain('https://api.test/v1/chat/completions')
    expect(code(wrapper)).not.toContain('"stream"')
    await wrapper.get('[data-usage-stream]').setValue(true)
    expect(code(wrapper)).toContain('"stream": true')
    await wrapper.findAll('[data-usage-language]')[1].trigger('click')
    expect(code(wrapper)).toContain('client.chat.completions.create(')
    expect(wrapper.text()).toContain('pip install openai')
    await wrapper.get('[data-usage-copy]').trigger('click')
    expect(copy).toHaveBeenCalledWith(wrapper.get('[data-usage-code]').element.textContent)
  })

  it('follows group limits: forced streaming and client-only groups', async () => {
    const wrapper = await render({ model: 'openai/alpha', tab: 'usage' })
    await wrapper.get('[data-usage-group]').setValue(2)
    expect(wrapper.get('[data-usage-stream]').attributes('disabled')).toBeDefined()
    expect(code(wrapper)).toContain('"stream": true')
    expect(wrapper.findAll('[data-usage-api]')).toHaveLength(1)
    await wrapper.get('[data-usage-group]').setValue(3)
    expect(wrapper.get('[data-usage-client]').text()).toContain('Codex')
    expect(wrapper.find('[data-usage-code]').exists()).toBe(false)
  })

  it('leads visitors to sign in and members to their keys', async () => {
    const wrapper = await render({ model: 'openai/alpha', tab: 'usage' })
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toEqual({ path: '/login', query: { redirect: '/keys' } })
    const auth = useAuthStore()
    auth.token = 't'
    auth.user = { id: 1 } as never
    await flushPromises()
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toBe('/keys')
  })

  it('explains when a visible model has no callable API and keeps the next action visible', async () => {
    const data = response()
    for (const entry of data.groups) {
      entry.models = entry.models.map(item => item.name === 'alpha' ? { ...item, apis: [] } : item)
    }
    const wrapper = await render({ model: 'openai/alpha', tab: 'usage' }, data)
    expect(wrapper.get('[data-usage-unavailable]').text()).toContain('暂时没有可用的调用示例')
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toEqual({ path: '/login', query: { redirect: '/keys' } })
  })

  it('has complete English texts', async () => {
    const wrapper = await render({ model: 'openai/alpha', tab: 'usage' }, response(), 'en')
    for (const tab of ['prices', 'usage']) {
      await wrapper.get(`[data-plaza-tab="${tab}"]`).trigger('click')
      expect(wrapper.text()).not.toMatch(/modelPlaza\.|[\u4e00-\u9fff]/)
    }
  })
})
