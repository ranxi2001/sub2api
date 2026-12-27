/** Price rules as the gateway stores them. The plaza returns the same shape. */
export interface PriceCondition {
  field: string
  op?: string
  key?: string
  value?: number
  values?: string[]
  from?: string
  to?: string
}
export interface PriceTier {
  name: string
  when: PriceCondition[]
  prices: Record<string, number>
}
export interface PriceAdjustment {
  name: string
  when?: PriceCondition[]
  multiplier?: number
  fee?: number
}
export interface PriceRules {
  tiers?: PriceTier[]
  adjustments?: PriceAdjustment[]
  combine?: string
  min_charge?: number
}

type Translate = (key: string, values?: Record<string, unknown>) => string

export const comparisons: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤' }
export const weekdays = ['1', '2', '3', '4', '5', '6', '0'] as const

/** 200000 reads as 200K, other numbers keep their digits. */
export function shortCount(value: number, locale?: string): string {
  if (value >= 1e6 && value % 1e4 === 0) return `${value / 1e6}M`
  if (value >= 1e3 && value % 100 === 0) return `${value / 1e3}K`
  return value.toLocaleString(locale)
}

/** One condition in words, for example "上下文 > 200K". */
export function describeCondition(condition: PriceCondition, t: Translate, locale?: string): string {
  const text = (key: string, values?: Record<string, unknown>) => t('modelPlaza.rules.' + key, values)
  const { field, op = '', key = '', value = 0, values = [], from = '', to = '' } = condition
  switch (field) {
    case 'context':
    case 'output':
      return `${text(field)} ${comparisons[op] ?? op} ${shortCount(value, locale)}`
    case 'time':
      return `${from}–${to}`
    case 'date':
      return from && to ? text('dateRange', { from, to }) : from ? text('dateFrom', { from }) : text('dateTo', { to })
    case 'weekday': {
      const days = weekdays.filter(day => values.includes(day))
      if (days.join() === '6,0') return text('weekend')
      if (days.join() === '1,2,3,4,5') return text('workdays')
      if (days.length === 7) return text('everyDay')
      return days.map(day => text('days.' + day)).join(text('daySeparator'))
    }
    case 'service_tier':
      return text('tierIs', { value: values.map(item => text('serviceTiers.' + item)).join(text('or')) })
    case 'effort':
      return text('effortIs', { value: values.join(text('or')) })
    case 'param':
    case 'header': {
      if (!key) return text('privateHeader')
      const name = field === 'param' ? key : text('headerNamed', { key })
      if (comparisons[op]) return `${name} ${comparisons[op]} ${value}`
      return text('ops.' + op, { key: name, value: values.join(text('or')) })
    }
  }
  return field
}

export function describeConditions(when: PriceCondition[] | undefined, t: Translate, locale?: string): string {
  if (!when?.length) return t('modelPlaza.rules.always')
  return when.map(item => describeCondition(item, t, locale)).join(t('modelPlaza.rules.and'))
}
