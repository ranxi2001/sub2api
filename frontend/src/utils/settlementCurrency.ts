// Amounts without a historical currency tag must not be relabelled after a switch.
export function settlementSymbol(currency: string | undefined): string {
  return currency === 'CNY' ? '¥' : '$'
}

export function historicalAmountPrefix(currency: string | undefined): string {
  return currency === 'CNY' ? '' : '$'
}
