import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import UsageDetailModal from '../UsageDetailModal.vue'
import enDashboard from '@/i18n/locales/en/dashboard'
import zhDashboard from '@/i18n/locales/zh/dashboard'
import enAdminResources from '@/i18n/locales/en/admin/resources'
import zhAdminResources from '@/i18n/locales/zh/admin/resources'
import type { AdminUsageLog } from '@/types'

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() })
}))

const wrappers: ReturnType<typeof mount>[] = []
afterEach(() => {
  wrappers.splice(0).forEach((w) => w.unmount())
  document.body.innerHTML = ''
})

function makeI18n(locale: 'zh' | 'en') {
  return createI18n({
    legacy: false,
    locale,
    messages: {
      zh: {
        usage: zhDashboard.usage,
        admin: { usage: zhAdminResources.usage },
        keys: { copied: '已复制', copyToClipboard: '复制' },
        common: { copyFailed: '复制失败' },
        empty: { noData: '暂无数据' }
      },
      en: {
        usage: enDashboard.usage,
        admin: { usage: enAdminResources.usage },
        keys: { copied: 'Copied', copyToClipboard: 'Copy' },
        common: { copyFailed: 'Copy failed' },
        empty: { noData: 'No data' }
      }
    }
  })
}

const sampleRecord: AdminUsageLog = {
  id: 1001,
  user_id: 61,
  api_key_id: 9,
  account_id: 1009,
  request_id: 'req_hk_transport_01',
  upstream_request_id: 'up_req_9911',
  model: 'gpt-5.4',
  upstream_model: 'gpt-5.4-2026-03',
  inbound_host: 'hk.example.com',
  inbound_endpoint: '/v1/responses',
  upstream_endpoint: '/v1/responses',
  group_id: 1,
  subscription_id: null,
  input_tokens: 337,
  output_tokens: 648,
  cache_creation_tokens: 0,
  cache_read_tokens: 33300,
  cache_creation_5m_tokens: 0,
  cache_creation_1h_tokens: 0,
  input_cost: 0.0005,
  output_cost: 0.001,
  cache_creation_cost: 0,
  cache_read_cost: 0.000118,
  total_cost: 0.001618,
  actual_cost: 0.001618,
  rate_multiplier: 1,
  account_rate_multiplier: 0.666,
  long_context_billing_applied: false,
  billing_type: 0,
  request_type: 'stream',
  stream: true,
  native_compaction_v2: false,
  duration_ms: 10240,
  first_token_ms: 5790,
  queue_wait_ms: 12,
  transport_timing: {
    version: 1,
    edge_to_origin_ms: 36,
    client_rtt_ms: 22,
    client_body_read_ms: 14,
    site_dispatch_ms: 9,
    site_to_client_ms: 19,
    request_bytes: 51200,
    response_bytes: 8192,
    upstream_host: 'upstream.example.com',
    upstream_transport: 'http',
    upstream_attempts: 1,
    upstream_reused: false,
    upstream_connect_ms: 48,
    upstream_dns_ms: 4,
    upstream_tcp_ms: 16,
    upstream_tls_ms: 28,
    upstream_write_ms: 6,
    upstream_ttfb_ms: 5650,
    upstream_duration_ms: 10110
  },
  image_count: 0,
  image_size: null,
  image_input_size: null,
  image_output_size: null,
  image_size_source: null,
  image_size_breakdown: null,
  image_input_tokens: 0,
  image_input_cost: 0,
  image_output_tokens: 0,
  image_output_cost: 0,
  user_agent: 'Codex Desktop/0.180.0-alpha',
  ip_address: '198.51.100.24',
  cache_ttl_overridden: false,
  created_at: '2026-12-31T07:29:08Z',
  user: { id: 61, email: 'alice@example.com' } as AdminUsageLog['user'],
  account: { id: 1009, name: 'ChatGPT Plus' }
}

describe('UsageDetailModal', () => {
  it('renders ingress domain, upstream host, client-to-site and site-to-upstream breakdown with interactive charts', async () => {
    const wrapper = mount(UsageDetailModal, {
      attachTo: document.body,
      props: { show: true, record: sampleRecord, showAccountBilling: true },
      global: { plugins: [makeI18n('zh')] }
    })
    wrappers.push(wrapper)

    const bodyText = document.body.textContent ?? ''
    expect(document.body.querySelector('[data-testid="usage-detail-inbound-host"]')?.textContent?.trim()).toBe('hk.example.com')
    expect(document.body.querySelector('[data-testid="usage-detail-upstream-host"]')?.textContent?.trim()).toBe('upstream.example.com')
    expect(document.body.querySelector('[data-testid="usage-detail-conn-badge"]')?.textContent?.trim()).toBe('新建连接')
    expect(document.body.querySelector('[data-testid="usage-detail-client-to-site"]')?.textContent).toContain('50ms')
    expect(document.body.querySelector('[data-testid="usage-detail-site-to-upstream"]')?.textContent).toContain('10.11s')
    expect(document.body.querySelector('[data-testid="usage-detail-site-to-upstream"]')?.textContent).toContain('DNS 4ms · TCP 16ms · TLS 28ms')
    expect(document.body.querySelector('[data-testid="usage-detail-waterfall"]')).not.toBeNull()
    expect(document.body.querySelector('[data-testid="usage-detail-barchart"]')).not.toBeNull()
    expect(document.body.querySelector('[data-testid="usage-detail-donut"]')).not.toBeNull()
    expect(bodyText).toContain('50.0 KB')
    expect(bodyText).toContain('8.0 KB')

    // Switch left chart from Bar Chart to Waterfall and right chart from Latency to Tokens
    const waterfallBtn = document.body.querySelector('[data-testid="usage-detail-tab-waterfall"]') as HTMLButtonElement | null
    expect(waterfallBtn).not.toBeNull()
    waterfallBtn?.click()
    await wrapper.vm.$nextTick()
    expect(document.body.querySelector('[data-testid="usage-detail-gantt"]')).not.toBeNull()

    const tokenBtn = document.body.querySelector('[data-testid="usage-detail-tab-tokens"]') as HTMLButtonElement | null
    expect(tokenBtn).not.toBeNull()
    tokenBtn?.click()
    await wrapper.vm.$nextTick()
    expect(document.body.querySelector('[data-testid="usage-detail-donut"]')?.textContent).toContain('33,300')
  })

  it('shows graceful fallback hint for historical records without transport_timing', () => {
    const legacy: AdminUsageLog = { ...sampleRecord, inbound_host: null, transport_timing: null }
    const wrapper = mount(UsageDetailModal, {
      attachTo: document.body,
      props: { show: true, record: legacy, showAccountBilling: true },
      global: { plugins: [makeI18n('en')] }
    })
    wrappers.push(wrapper)

    expect(document.body.querySelector('[data-testid="usage-detail-inbound-host"]')?.textContent?.trim()).toBe('—')
    expect(document.body.querySelector('[data-testid="usage-detail-legacy-notice"]')).not.toBeNull()
    expect(document.body.querySelector('[data-testid="usage-detail-waterfall"]')).toBeNull()
  })
})
