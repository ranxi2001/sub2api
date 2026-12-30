export type TaskPriceFieldType = 'number' | 'boolean' | 'enum'
export type TaskPriceUnit = 'second' | 'count' | 'token' | 'credit'
export type TaskPriceValue = number | string | boolean
export type TaskPriceCurrency = 'USD' | 'CNY'

export interface TaskPriceField {
  key: string
  type: TaskPriceFieldType
  unit?: TaskPriceUnit
  values?: string[]
  request_path?: string
  response_path?: string
  default?: TaskPriceValue
  divide?: number
  request_divide?: number
  max_seconds?: number
  unit_label?: string
}

export interface TaskPriceProfile {
  models: string[]
  expression: string
  fields: TaskPriceField[]
  currency?: TaskPriceCurrency
}

/** Sample facts and the amount in the configured currency, before the group multiplier. */
export interface TaskPriceReading {
  amount: number
  tier?: string
  facts: Record<string, TaskPriceValue>
  profile?: TaskPriceProfile
  settlement_rate?: number
}
