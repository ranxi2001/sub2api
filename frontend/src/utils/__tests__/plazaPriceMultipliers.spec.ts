import { describe, expect, it } from 'vitest'
import type { PlazaModel } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'
import { plazaPriceMultipliers } from '../plazaPriceMultipliers'

function fixture(): PlazaModel {
  return {
    name: 'example-model', platform: 'openai',
    pricing: { billing_mode: 'token', input_price: 0.5e-6, output_price: 3e-6,
      cache_read_price: 0.06e-6, cache_write_price: null, image_input_price: null,
      image_output_price: null, per_request_price: null, intervals: [] },
    official_pricing: { input_price: 0.1e-6, output_price: 0.5e-6,
      cache_read_price: 0.01e-6, cache_write_price: null }
  }
}
function tier(min: number, max: number | null, price: number): UserPricingInterval {
  return { min_tokens: min, max_tokens: max, input_price: price, output_price: null,
    cache_read_price: null, cache_write_price: null, per_request_price: null }
}

describe('plazaPriceMultipliers', () => {
  it('reports input, output and cache separately without modifying the price', () => {
    const model = fixture()
    const before = JSON.stringify(model)
    const ratios = plazaPriceMultipliers(model)
    expect(ratios.map(row => row.field)).toEqual(['input_price', 'output_price', 'cache_read_price'])
    for (const [index, expected] of [5, 6, 6].entries()) {
      expect(ratios[index].min).toBeCloseTo(expected, 10)
      expect(ratios[index].max).toBeCloseTo(expected, 10)
    }
    expect(JSON.stringify(model)).toBe(before)
  })

  it.each([
    [1, 1, []],
    [1, 0.5, []],
    [0.5, 3, [{ field: 'input_price', min: 0.5, max: 0.5 }]],
    [2, 6, [{ field: 'input_price', min: 2, max: 2 }]]
  ] as const)('uses only the lowest thresholds (base %s, long context %s)', (base, high, expected) => {
    const model = fixture()
    model.pricing!.intervals = [tier(100, null, high), tier(0, 100, base)]
    model.official_pricing!.intervals = [tier(200, null, 1), tier(0, 200, 1)]
    expect(plazaPriceMultipliers(model)).toEqual(expected)
  })

  it('resolves relative interval prices and retains independent cache TTLs', () => {
    const model = fixture()
    model.pricing!.cache_write_12h_price = 2e-6
    model.official_pricing!.cache_write_12h_price = 0.5e-6
    model.pricing!.intervals = [{ ...tier(0, null, 0), input_price: null, input_multiplier: 2 }]
    const ratios = plazaPriceMultipliers(model)
    expect(ratios).toContainEqual({ field: 'input_price', min: 10, max: 10 })
    expect(ratios).toContainEqual({ field: 'cache_write_12h_price', min: 4, max: 4 })
  })

  it('omits equal prices, absent or zero references and nonfinite values', () => {
    const model = fixture()
    model.pricing!.input_price = 0.1e-6
    model.official_pricing!.output_price = 0
    model.pricing!.cache_read_price = Infinity
    expect(plazaPriceMultipliers(model)).toEqual([])
    model.official_pricing = null
    expect(plazaPriceMultipliers(model)).toEqual([])
  })

  it('keeps a valid zero customer price and excludes incomparable billing modes', () => {
    const model = fixture()
    model.pricing!.input_price = 0
    expect(plazaPriceMultipliers(model)[0]).toEqual({ field: 'input_price', min: 0, max: 0 })
    model.long_context_basis = 'marginal'
    expect(plazaPriceMultipliers(model)).toEqual([])
    delete model.long_context_basis
    for (const mode of ['image', 'video', 'per_request']) {
      model.pricing!.billing_mode = mode as NonNullable<PlazaModel['pricing']>['billing_mode']
      expect(plazaPriceMultipliers(model)).toEqual([])
    }
  })
})
