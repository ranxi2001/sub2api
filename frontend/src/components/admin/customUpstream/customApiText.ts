import type { CustomApiMeter } from '@/api/admin/customUpstream'

type Translate = (key: string, values?: Record<string, unknown>) => string

interface ServerError {
  reason?: string
  message?: string
  metadata?: Record<string, string>
}

const translated = ['CUSTOM_API_IN_USE', 'CUSTOM_UPSTREAM_CHANGED', 'CUSTOM_API_TIMEOUT']

/** Turns the gateway's answer into the reader's language where the page can. */
export function upstreamErrorText(error: unknown, t: Translate): string {
  const { reason = '', message, metadata } = (typeof error === 'object' && error ? error : {}) as ServerError
  if (translated.includes(reason)) return t('customUpstream.errors.' + reason, metadata)
  if (reason === 'CUSTOM_API_ACCOUNT' && metadata?.kind) return t('customUpstream.errors.account.' + metadata.kind)
  return message || t('customUpstream.errors.unknown')
}

/** "5 seconds" or "1,200 input and 300 output tokens". Empty without any usage. */
export function meterText(meter: CustomApiMeter, t: Translate, locale?: string): string {
  const number = (value = 0) => value.toLocaleString(locale, { maximumFractionDigits: 4 })
  if (meter.kind === 'tokens') {
    if (!meter.input && !meter.output) return ''
    return t('customUpstream.usage.tokens', { input: number(meter.input), output: number(meter.output) })
      + (meter.cached ? t('customUpstream.usage.cached', { cached: number(meter.cached) }) : '')
  }
  if (!meter.units) return ''
  return t('customUpstream.usage.' + (meter.kind === 'request' ? 'request' : meter.unit || 'other'), { count: number(meter.units) })
}

export const moneyText = (amount: number, currency = 'USD', locale?: string) =>
  `${currency} ${amount.toLocaleString(locale, { maximumSignificantDigits: 8 })}`
