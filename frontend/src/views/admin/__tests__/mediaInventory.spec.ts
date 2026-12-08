import { describe, expect, it, vi } from 'vitest'
import type { AccountListItem, AdminGroup } from '@/types'
import type { Channel, ChannelModelPricing } from '@/api/admin/channels'
import { accountMediaKinds, collectMediaInventoryPages, groupMediaKinds, mediaPricePatch, mediaPriceRows, modelMediaKinds } from '../mediaInventory'

const rule = (overrides: Partial<ChannelModelPricing> = {}): ChannelModelPricing => ({
  platform: 'openai', models: ['seedance-2.5'], billing_mode: 'video',
  input_price: null, output_price: null, cache_write_price: null, cache_read_price: null,
  image_input_price: null, image_output_price: null, per_request_price: 0.3,
  intervals: [], time_pricing: null, ...overrides
})
const group = (overrides: Partial<AdminGroup> = {}) => ({
  id: 1, name: 'Video fixture', platform: 'openai', model_pricing: [], video_model_prices: {},
  image_price_1k: null, image_price_2k: null, image_price_4k: null,
  video_price_480p: null, video_price_720p: null, video_price_1080p: null,
  ...overrides
} as AdminGroup)
const account = (overrides: Partial<AccountListItem> = {}) => ({
  id: 1, platform: 'openai', type: 'apikey', status: 'inactive', schedulable: false,
  credentials: {}, ...overrides
} as AccountListItem)
const channel = (overrides: Partial<Channel> = {}) => ({
  id: 3, name: 'Fixture channel', group_ids: [1], model_pricing: [rule()], ...overrides
} as Channel)

describe('media inventory classification', () => {
  it('includes inactive video accounts without changing their protocol or scheduling', () => {
    const fixture = account({ credentials: { openai_capabilities: ['videos'] } })
    expect(accountMediaKinds(fixture)).toEqual(['video'])
    expect(fixture).toMatchObject({ platform: 'openai', status: 'inactive', schedulable: false })
  })
  it('recognizes mapped upstream names, Ark, H3 and explicitly categorized custom images', () => {
    expect(accountMediaKinds(account({ credentials: { model_mapping: { custom: 'seedance-2.0-mini' } } }))).toEqual(['video'])
    for (const capability of ['seedance', 'minimax_h3']) expect(accountMediaKinds(account({ credentials: { openai_capabilities: [capability] } }))).toEqual(['video'])
    expect(accountMediaKinds(account({ extra: { media_generation_kind: 'image' } }))).toEqual(['image'])
    expect(accountMediaKinds(account())).toEqual([])
    expect(modelMediaKinds(['not-a-video-text-model', 'image-description-helper'])).toEqual([])
  })
  it('includes groups priced only through their bound channel and keeps mixed groups', () => {
    expect(groupMediaKinds(group(), [], [channel()])).toEqual(['video'])
    const fixture = group({ model_pricing: [rule({ models: ['gpt-image-2.6'], billing_mode: 'image' })] })
    expect(groupMediaKinds(fixture, [account({ group_ids: [1], credentials: { openai_capabilities: ['videos'] } })])).toEqual(['image', 'video'])
  })
})

describe('media price units and updates', () => {
  it('keeps channel and group layers, fixed tasks, token pricing and H3 units separate', () => {
    const fixture = group({
      model_pricing: [rule(), rule({ billing_mode: 'per_request' }), rule({ billing_mode: 'token' })],
      video_model_prices: { 'minimax-h3': { per_second: 0.05, request_5s: 0.2 } }
    })
    const rows = mediaPriceRows([fixture], [channel()])
    expect(rows.map(row => row.mode)).toEqual(['video', 'per_request', 'token', 'video', 'per_request', 'video'])
    expect(rows.at(-1)?.source).toBe('channel')
    expect(() => mediaPricePatch(fixture, rows[2], 1)).toThrow('token pricing editor')
  })
  it('changes one tier while preserving text rules, model selectors, minimum charges and all other fields', () => {
    const text = rule({ models: ['text-fixture'], billing_mode: 'token', input_price: 0.000001 })
    const media = rule({ models: ['seedance-2.5', 'custom-alias'], image_minimum_charge: 0.01, intervals: [
      { tier_label: '720p', per_request_price: 0.3, min_tokens: 0, max_tokens: null, sort_order: 0 },
      { tier_label: '1080p', per_request_price: 0.6, min_tokens: 0, max_tokens: null, sort_order: 1 }
    ] as ChannelModelPricing['intervals'] })
    const fixture = group({ model_pricing: [text, media] })
    const original = JSON.stringify(fixture)
    const target = mediaPriceRows([fixture], [])[0]
    const patch = mediaPricePatch(fixture, target, 0.4)
    expect(patch).toEqual({ model_pricing: [text, { ...media, intervals: [{ ...media.intervals[0], per_request_price: 0.4 }, media.intervals[1]] }] })
    expect(JSON.stringify(fixture)).toBe(original)
  })
  it('preserves unrelated model maps and does not multiply the stored base price', () => {
    const fixture = group({ rate_multiplier: 2, video_model_prices: { 'seedance-2.5': { '720p': 0.3, '1080p': 0.6 }, other: { '720p': 0.1 } } })
    expect(mediaPricePatch(fixture, mediaPriceRows([fixture], [])[0], 0.4)).toEqual({
      video_model_prices: { 'seedance-2.5': { '720p': 0.4, '1080p': 0.6 }, other: { '720p': 0.1 } }
    })
    for (const price of [-1, NaN, Infinity]) expect(() => mediaPricePatch(fixture, mediaPriceRows([fixture], [])[0], price)).toThrow()
  })
})

describe('complete, cancellable inventory reads', () => {
  it('loads a later page instead of classifying only the first page', async () => {
    const fetch = vi.fn().mockResolvedValueOnce({ items: [{ id: 1 }], total: 2 }).mockResolvedValueOnce({ items: [{ id: 2 }], total: 2 })
    expect(await collectMediaInventoryPages(fetch, new AbortController().signal)).toEqual([{ id: 1 }, { id: 2 }])
    expect(fetch).toHaveBeenCalledTimes(2)
  })
  it('reports missing pages, repeated pages, page limits and transport failure', async () => {
    const signal = new AbortController().signal
    await expect(collectMediaInventoryPages(vi.fn().mockResolvedValue({ items: [], total: 1 }), signal)).rejects.toThrow('Incomplete')
    await expect(collectMediaInventoryPages(vi.fn().mockResolvedValue({ items: [{ id: 1 }], total: 2 }), signal)).rejects.toThrow('Incomplete')
    await expect(collectMediaInventoryPages(vi.fn().mockResolvedValue({ items: [{ id: 1 }], total: 2 }), signal, 1)).rejects.toThrow('page limit')
    await expect(collectMediaInventoryPages(vi.fn().mockRejectedValue(new Error('offline')), signal)).rejects.toThrow('offline')
  })
  it('does not fetch after cancellation or publish a response received after cancellation', async () => {
    const abort = new AbortController()
    const fetch = vi.fn(async () => { abort.abort(); return { items: [{ id: 1 }], total: 1 } })
    await expect(collectMediaInventoryPages(fetch, abort.signal)).rejects.toThrow('Aborted')
    fetch.mockClear()
    await expect(collectMediaInventoryPages(fetch, abort.signal)).rejects.toThrow('Aborted')
    expect(fetch).not.toHaveBeenCalled()
  })
})
