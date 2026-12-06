// Synthetic canonical HTTP responses for the real built App/router/stores.
// Never import application components, alias stores, or replace the layout here.
export function customerFlowFixture() {
  const created = '2026-12-06T02:00:00Z'
  const user = { id: 1177, role: 'user', status: 'active', email: 'customer@example.invalid', username: 'Fixture customer', balance: 25.5, frozen_balance: 2, concurrency: 10, run_mode: 'standard', created_at: created }
  const group = { id: 101, name: 'Fixture OpenAI', status: 'active', platform: 'openai', rate_multiplier: 1, subscription_type: 'standard', allow_messages_dispatch: false, allow_batch_image_generation: false }
  const key = { id: 201, user_id: user.id, name: 'Fixture Codex Key', key: 'sk-fixture-not-a-real-key-1177', status: 'active', group, group_id: group.id, group_ids: [group.id], quota: 0, quota_used: 0, created_at: created, updated_at: created }
  const metrics = { requests: 4, input_tokens: 1000, output_tokens: 200, cache_creation_tokens: 0, cache_read_tokens: 500, total_tokens: 1700, cost: 2.5, actual_cost: 1.25 }
  const stats = { total_api_keys: 1, active_api_keys: 1, total_requests: 4, total_input_tokens: 1000, total_output_tokens: 200, total_cache_creation_tokens: 0, total_cache_read_tokens: 500, total_cache_tokens: 500, total_tokens: 1700, total_cost: 2.5, total_actual_cost: 1.25, today_requests: 4, today_input_tokens: 1000, today_output_tokens: 200, today_cache_creation_tokens: 0, today_cache_read_tokens: 500, today_tokens: 1700, today_cost: 2.5, today_actual_cost: 1.25, average_duration_ms: 1200, rpm: 2, tpm: 340, by_platform: [{ platform: 'openai', total_requests: 4, total_tokens: 1700, total_actual_cost: 1.25, today_requests: 4, today_tokens: 1700, today_actual_cost: 1.25 }], endpoints: [] }
  const error = { id: 42, request_id: 'req-fixture-1177-499', created_at: created, model: 'fixture-model-long-name-for-mobile', inbound_endpoint: '/v1/responses', status_code: 499, category: 'upstream', platform: 'openai', message: 'context canceled', key_name: key.name, key_deleted: false, group_name: group.name, request_type: 2, stream: true, error_body: '{"error":{"message":"context canceled"}}' }
  const usage = { id: 11, user_id: user.id, api_key_id: key.id, api_key: key, group_id: group.id, group, request_id: 'req-fixture-1177-usage', model: error.model, requested_model: error.model, upstream_model: error.model, platform: 'openai', request_type: 'stream', stream: true, input_tokens: 1000, output_tokens: 200, cache_creation_tokens: 0, cache_read_tokens: 500, input_cost: 1, output_cost: 1, cache_creation_cost: 0, cache_read_cost: 0.5, total_cost: 2.5, actual_cost: 1.25, rate_multiplier: 0.5, duration_ms: 1200, first_token_ms: 250, created_at: created, billing_type: 0, inbound_endpoint: '/v1/responses', upstream_endpoint: '/v1/responses' }
  const order = { id: 301, out_trade_no: 'FIXTURE-ORDER-1177', amount: 20, pay_amount: 140, currency: 'CNY', fee_rate: 0, payment_type: 'alipay', order_type: 'balance', status: 'PENDING', created_at: created }
  const publicSettings = { site_name: 'Fixture customer console', site_logo: '', site_version: '2.27.1', api_base_url: 'https://api.example.invalid', doc_url: 'https://docs.example.invalid', contact_info: '', registration_enabled: false, subscription_enabled: true, payment_enabled: true, payment_balance_disabled: false, channel_monitor_enabled: true, available_channels_enabled: true, model_plaza_enabled: false, pelican_showcase_enabled: false, lottery_enabled: false, affiliate_enabled: false, support_ticket_enabled: true, support_ticket_categories: ['Technical support'], support_ticket_max_open: 5, allow_user_view_error_requests: true, risk_control_enabled: false, custom_menu_items: [], custom_endpoints: [], hide_ccs_import_button: false, backend_mode_enabled: false, server_timezone: 'Asia/Shanghai', server_utc_offset: '+08:00', theme_primary: 'teal', theme_neutral: 'slate', theme_color_mode: 'light' }
  const state = { user, publicSettings, redeemCount: 0, statsCount: 0, requests: [] }
  const paged = (items, url) => ({ items, total: items.length, page: Number(url.searchParams.get('page')) || 1, page_size: Number(url.searchParams.get('page_size')) || 20, pages: items.length ? 1 : 0 })
  state.handle = async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname.replace(/^\/api\/v1/, ''), method = request.method()
    state.requests.push({ method, path }) // No credentials, bodies or query strings in the evidence log.
    const ok = data => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ code: 0, message: 'success', data }) })
    if (method === 'GET') {
      if (path === '/setup/status') return ok({ needs_setup: false, step: 'complete' })
      if (path === '/settings/public') return ok(publicSettings)
      if (path === '/auth/me' || path === '/user/profile') return ok(user)
      if (path === '/announcements' || path === '/subscriptions' || path === '/subscriptions/active' || path === '/subscriptions/progress') return ok([])
      if (path === '/support-tickets/summary') return ok({ unread_count: 0, open_count: 0 })
      if (path === '/user/platform-quotas') return ok({ platform_quotas: [] })
      if (path === '/user/auto-credit') return ok({ enabled: false, outstanding: '0', entries: [], has_more: false, next_before_id: 0 })
      if (path === '/keys') return ok(paged([key], url))
      if (path === '/keys/201') return ok(key)
      if (path === '/groups/available') return ok([group])
      if (path === '/usage/dashboard/stats') { state.statsCount++; return ok(stats) }
      if (path === '/usage/stats') return ok(stats)
      if (path === '/usage/dashboard/trend') return ok({ trend: [{ date: url.searchParams.get('start_date') || '2026-12-06', ...metrics }], start_date: url.searchParams.get('start_date'), end_date: url.searchParams.get('end_date'), granularity: url.searchParams.get('granularity') || 'day' })
      if (path === '/usage/dashboard/models') return ok({ models: [{ model: error.model, ...metrics }] })
      if (path === '/usage/dashboard/snapshot-v2') return ok({ generated_at: created, trend: [{ date: url.searchParams.get('start_date') || '2026-12-06', ...metrics }], groups: [{ group_id: group.id, group_name: group.name, ...metrics }], models: [] })
      if (path === '/usage') return ok(paged([usage], url))
      if (path === '/usage/errors') return ok(paged([error], url))
      if (path === '/usage/errors/42') return ok(error)
      if (path === '/payment/orders/my') return ok(paged([order], url))
      if (path === '/payment/orders/refund-eligible-providers') return ok({ provider_instance_ids: [] })
      if (path === '/redeem/history') return ok(paged(state.redeemCount ? [{ id: 401, code: 'FIXTURE-REDEEM-1177', type: 'balance', value: 10, status: 'used', used_at: created, created_at: created }] : [], url))
    }
    if (method === 'POST' && path === '/redeem') {
      const body = request.postDataJSON()
      if (body.code !== 'FIXTURE-REDEEM-1177' || state.redeemCount) throw Error('Unexpected or duplicate synthetic redemption')
      state.redeemCount++; user.balance += 10
      return ok({ type: 'balance', value: 10, new_balance: user.balance, message: 'Synthetic redemption completed' })
    }
    throw Error(`Unmapped or forbidden API: ${method} ${path}`)
  }
  return state
}
