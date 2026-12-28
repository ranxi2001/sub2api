export function upstreamRoot(value: string): string {
  if (/[?#]/.test(value)) return ''
  try {
    const url = new URL(value)
    if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) return ''
    return url.origin + url.pathname.replace(/\/+$/, '').replace(/\/v1$/, '').replace(/\/+$/, '')
  } catch {
    return ''
  }
}

export function upstreamHost(address: string): string {
  const root = upstreamRoot(address)
  return root ? new URL(root).host : address
}

export function formatMoney(value: number | null | undefined, currency?: string): string {
  if (value == null) return '—'
  if (currency) {
    try { return new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(value) } catch { /* Use the upstream currency label. */ }
  }
  const amount = new Intl.NumberFormat(undefined, { maximumFractionDigits: 4 }).format(value)
  return currency ? `${amount} ${currency}` : amount
}
