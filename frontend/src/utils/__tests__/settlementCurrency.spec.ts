import { describe, expect, it } from 'vitest'
import { settlementSymbol, historicalAmountPrefix } from '../settlementCurrency'

describe('settlement currency labels', () => {
  it.each([[undefined, '$', '$'], ['USD', '$', '$'], ['CNY', '¥', ''], ['other', '$', '$']])(
    'uses safe labels for %s', (currency, balance, history) => {
      expect(settlementSymbol(currency)).toBe(balance)
      expect(historicalAmountPrefix(currency)).toBe(history)
    }
  )
})
