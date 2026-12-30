import { describe, expect, it } from 'vitest'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import { settlementSymbol, historicalAmountPrefix } from '../settlementCurrency'

describe('settlement currency labels', () => {
  it.each([en, zh])('keeps the wallet currency independent of the admin locale', (messages) => {
    const payment = messages.admin.settings.payment
    expect(payment.balanceRechargePreview).toContain('1 CNY = {amount} {settlement}')
    expect(payment.balanceRechargeMultiplierHint).not.toContain('USD')
  })

  it.each([[undefined, '$', '$'], ['USD', '$', '$'], ['CNY', '¥', ''], ['other', '$', '$']])(
    'uses safe labels for %s', (currency, balance, history) => {
      expect(settlementSymbol(currency)).toBe(balance)
      expect(historicalAmountPrefix(currency)).toBe(history)
    }
  )
})
