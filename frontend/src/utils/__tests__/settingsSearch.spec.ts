import { describe, expect, it } from 'vitest'
import { parse } from 'vue/compiler-sfc'
import source from '@/views/admin/SettingsView.vue?raw'
import errorSettingsSource from '@/components/settings/ErrorRequestSettings.vue?raw'
import smartOpsSource from '@/components/settings/SmartOpsSidebarSettings.vue?raw'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import fields from '../settingsFields'
import { buildFeatureSearchEntries, searchFeatures } from '../featureSearch'
import { SETTINGS_SECTIONS, settingsLocation, withSettingsSearch } from '../settingsSearch'

function translate(messages: unknown, key: string): string {
  const value = key.split('.').reduce<unknown>((node, part) => (node as Record<string, unknown>)?.[part], messages)
  expect(typeof value, key).toBe('string')
  return value as string
}

describe('settings feature search', () => {
  it('keeps a unique destination for each field and includes list-based controls', () => {
    const ids = fields.map(field => field.id).filter(Boolean)
    expect(new Set(ids).size).toBe(ids.length)
    expect(ids).not.toContain('features.affiliate.batchModal.title')
    expect(ids).not.toContain('webSearchEmulation.testResultTitle')
    expect(ids).toEqual(expect.arrayContaining([
      'theme_primary', 'emailCodeProtection.ip_max', 'qualityOps.title',
      'openai_advanced_scheduler_weight_priority', 'admin.settings.openaiWebSocketIngress.modes.auto.title',
      'gatewayForwarding.openaiPreserveReasoningID'
    ]))
  })

  it('indexes rendered labels, hints and child panels in both languages, without form values', () => {
    for (const [locale, messages, queries] of [
      ['zh', zh, ['SMTP 端口', '显示在邮件和页面标题中', '发件人邮箱', '存储桶', '邀请返利比例']],
      ['en', en, ['SMTP Port', 'Displayed in emails and page titles', 'From Email', 'Bucket', 'Affiliate Rebate Rate']]
    ] as const) {
      const entries = buildFeatureSearchEntries(withSettingsSearch([
        { path: '/admin/settings', label: 'Settings' }
      ], key => translate(messages, key), locale, 'v1', fields))
      for (const [index, field] of ['smtp.port', 'site.siteName', 'smtp.fromEmail', 'admin.backup.s3.bucket', 'features.affiliate.rebateRate'].entries()) {
        expect(searchFeatures(entries, queries[index]!).some(item => item.path.includes('&field=' + field)), field).toBe(true)
      }
      expect(searchFeatures(entries, '').some(item => item.path.includes('&field='))).toBe(false)
      expect(entries.some(item => item.path.includes('&field=features.modelPlaza.performance'))).toBe(false)
      expect(entries.find(item => item.path.includes('&field=admin.backup.s3.bucket'))?.group).toContain('S3')
      expect(entries.some(item => item.keywords.includes('smtp.example.com'))).toBe(false)
      const customer = withSettingsSearch([{ path: '/dashboard', label: 'Home' }], () => '', locale, 'v2', fields)
      expect(buildFeatureSearchEntries(customer)).toHaveLength(1)
    }
  })

  it('prioritizes a field hint over the same words copied into a section keyword', () => {
    const entries = buildFeatureSearchEntries(withSettingsSearch([
      { path: '/admin/settings', label: '系统设置' }
    ], key => translate(zh, key), 'zh', 'v2', fields))
    expect(searchFeatures(entries, '仅在模型广场 V2 生效')[0]?.path).toContain('&field=features.modelPlaza.performance')
  })

  it('indexes model plaza group performance only for V2 in both languages', () => {
    for (const [locale, messages, query] of [
      ['zh', zh, '展示分组性能'],
      ['en', en, 'group performance'],
    ] as const) {
      const matches = (mode?: 'v1' | 'v2') => searchFeatures(buildFeatureSearchEntries(withSettingsSearch([
        { path: '/admin/settings', label: 'Settings' }
      ], key => translate(messages, key), locale, mode)), query)
        .some(item => item.path === '/admin/settings?tab=features#settings-section-features-model-plaza')
      expect(matches()).toBe(false)
      expect(matches('v1')).toBe(false)
      expect(matches('v2')).toBe(true)
    }
  })

  it('finds QQ configuration labels in both languages without reading setting values', () => {
    for (const [locale, messages, queries] of [
      ['zh', zh, ['QQ', '腾讯', 'QQ 互联', 'AppID', 'AppKey', '应用密钥', '回调地址']],
      ['en', en, ['QQ', 'Tencent', 'QQ Connect', 'AppID', 'AppKey', 'App Key', 'callback']]
    ] as const) {
      const entries = buildFeatureSearchEntries(withSettingsSearch([
        { path: '/admin/settings', label: 'Settings' }
      ], key => translate(messages, key), locale))
      for (const query of queries) {
        expect(searchFeatures(entries, query).some(item => item.path === '/admin/settings?tab=security#settings-section-qq-connect'), query).toBe(true)
      }
    }
    expect(settingsLocation('general', '#settings-section-qq-connect')).toEqual({
      tab: 'security', anchor: 'settings-section-qq-connect', linked: true
    })
  })

  it('finds risk switches in both languages even when the business page is absent', () => {
    for (const [locale, messages, queries] of [
      ['zh', zh, ['风控', 'cyber', '会话自动屏蔽', '屏蔽时长', '严格要求明确会话身份']],
      ['en', en, ['risk', 'cyber']]
    ] as const) {
      const entries = buildFeatureSearchEntries(withSettingsSearch([
        { path: '/admin/settings', label: '系统设置' }
      ], key => translate(messages, key), locale))
      for (const query of queries) {
        expect(searchFeatures(entries, query).some(item => item.path === '/admin/settings?tab=features#settings-section-features-risk-control'), query).toBe(true)
      }
      expect(entries.some(item => item.path === '/admin/risk-control')).toBe(false)
      expect(withSettingsSearch([{ path: '/admin/users', label: '用户' }], key => translate(messages, key), locale)[0]?.children).toBeUndefined()
    }
  })

  it('keeps every indexed heading in its actual settings tab with a unique anchor', () => {
    const root = parse(source).descriptor.template!.ast!
    type Node = typeof root.children[number]
    const anchors = new Map<string, string>()
    function visit(node: Node, tab = '') {
      if (node.type !== 1) return
      const show = node.props.find(prop => prop.type === 7 && (prop.name === 'show' || prop.name === 'if'))
      if (show?.type === 7 && show.exp?.type === 4) tab = show.exp.content.match(/activeTab === '([^']+)'/)?.[1] ?? tab
      const id = node.props.find(prop => prop.type === 6 && prop.name === 'id')
      if (id?.type === 6 && id.value?.content.startsWith('settings-section-')) {
        expect(anchors.has(id.value.content)).toBe(false)
        anchors.set(id.value.content, tab)
      }
      if (node.tag === 'SmartOpsSidebarSettings' || node.tag === 'ErrorRequestSettings') {
        const childRoot = parse(node.tag === 'ErrorRequestSettings' ? errorSettingsSource : smartOpsSource).descriptor.template!.ast!
        for (const child of childRoot.children) visit(child, tab)
      }
      for (const child of node.children) visit(child, tab)
    }
    for (const child of root.children) visit(child)
    expect(anchors.size).toBe(SETTINGS_SECTIONS.length)
    for (const section of SETTINGS_SECTIONS) expect(anchors.get(`settings-section-${section.id}`), section.id).toBe(section.tab)
  })

  it('finds the usage cache rate switches from the usage records card', () => {
    for (const [locale, messages, query] of [
      ['zh', zh, '缓存率'],
      ['en', en, 'cache rate'],
    ] as const) {
      const entries = buildFeatureSearchEntries(withSettingsSearch([
        { path: '/admin/settings', label: 'Settings' }
      ], key => translate(messages, key), locale))
      expect(searchFeatures(entries, query).some(item => item.path === '/admin/settings?tab=gateway#settings-section-usage-records'), query).toBe(true)
    }
  })

  it('validates locations and prefers the target card tab over a conflicting query', () => {
    expect(settingsLocation('security', '#settings-section-features-risk-control').tab).toBe('features')
    expect(settingsLocation(['features'], '#unknown')).toEqual({ tab: 'general', anchor: undefined, linked: false })
    expect(settingsLocation('email', '')).toEqual({ tab: 'email', anchor: undefined, linked: true })
  })
})
