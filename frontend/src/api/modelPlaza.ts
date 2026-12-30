/**
 * Model Plaza API（公开端点，可匿名访问）
 * 以分组为中心的模型价目：分组信息 + 模型渠道定价 + LiteLLM 官方参考价。
 * 带 token 请求时后端会额外返回专属分组与用户专属倍率。
 */

import type { PriceAdjustment, PriceRules } from '@/utils/priceRules'
import { apiClient } from './client'
import type { ModelPlazaMode } from '@/types'
import type { UserPricingInterval, UserSupportedModelPricing } from './channels'
import type { PlazaCurrency } from '@/utils/plazaCurrency'
import type { TaskPriceField, TaskPriceValue } from './admin/taskPrices'

/** 官方参考价（per token，与计费目录同源；字段缺失 = 目录未覆盖）。 */
export interface PlazaOfficialPricing {
  /** 数字本身的计价币种：国模人民币基准为 CNY，其余为 USD；缺失按 USD 处理。 */
  currency?: string
  input_price: number | null
  output_price: number | null
  /** 5m 缓存写入（= LiteLLM cache_creation）。 */
  cache_write_price: number | null
  /** 1h 缓存写入（LiteLLM cache_creation_above_1hr），多数模型缺失。 */
  cache_write_1h_price?: number | null
  cache_write_12h_price?: number | null
  cache_read_price: number | null
  /** 官方长上下文阶梯（多档模型才有），不受分组开关影响。 */
  intervals?: UserPricingInterval[]
}

/**
 * 多档时的计价基准：
 * - whole_request：整单按所在档单价计价（目录阶梯、渠道区间）；
 * - marginal：仅超出阈值的部分按该档单价计价（平台旧规则）。
 */
export type PlazaLongContextBasis = 'whole_request' | 'marginal'

/** 分时倍率时段：配置时区当天 [start_time, end_time) 内整单实付乘 multiplier。 */
export interface PlazaTimePricingPeriod {
  start_time: string
  end_time: string
  multiplier: number
}

/** 计费会生效的分时倍率（仅倍率 ≠ 1 的时段，已按开始时间升序）。 */
export interface PlazaTimePricing {
  /** IANA 时区名，如 Asia/Shanghai。 */
  timezone: string
  /** true 时时段仅周一至周五生效，周末整天按标准价计费。 */
  weekdays_only?: boolean
  periods: PlazaTimePricingPeriod[]
}

// Explicit rates are per token. An empty object means no duration-specific rate.
export interface PlazaTokenRates {
  write_5m?: number
  write_30m?: number
  write_1h?: number
  write_12h?: number
  image_cached?: number
  audio_input?: number
  audio_cached?: number
  audio_output?: number
  storage_per_hour?: number
}

/** Client APIs that the gateway admits for a model in a group. */
export type PlazaAPI = 'chat' | 'responses' | 'messages' | 'gemini' | 'images' | 'image_edits' | 'videos' | 'seedance' | 'embeddings' | 'systemone'

/** A publisher's specifications. They describe the model, not what a group allows. */
export interface ModelFacts {
  vendor?: string
  context_tokens?: number
  max_output_tokens?: number
  input?: string[]
  output?: string[]
  capabilities?: string[]
  strengths?: string[]
  open_weights?: boolean
  scores?: ModelScore[]
}

/** One independent measurement at a reasoning effort. */
export interface ModelScore {
  effort?: string
  intelligence?: number
  coding?: number
  agentic?: number
  tokens_per_second?: number
}

/** Must be credited wherever a score is shown. */
export interface ModelScoreSource {
  name: string
  url: string
  version: string
  updated: string
}

/** Price rules as customers see them. Prices are per token, before any group rate. */
export interface PlazaPriceRules extends PriceRules {
  timezone: string
  /** Prices of a request that no tier matches. */
  base: Record<string, number>
  adjustments?: (PriceAdjustment & {
    /** Set for rules about the clock only. */
    active?: boolean
    /** The listed prices already contain it. */
    included?: boolean
  })[]
}

type PlazaExpressionPredicate =
  | { all: PlazaExpressionPredicate[] }
  | { any: PlazaExpressionPredicate[] }
  | { not: PlazaExpressionPredicate }
  | { kind: 'clock' | 'context'; metric: string; timezone?: string; operator: string; value: number }

export interface PlazaExpressionTier {
  name: string
  when?: PlazaExpressionPredicate[]
  prices: Record<string, number>
  fixed_fee?: number
  active?: boolean
}

export interface PlazaExpressionPricing {
  observed_at?: string
  tiers?: PlazaExpressionTier[]
  remaining?: boolean
}

export interface PlazaTaskPricing {
  name: string
  currency: PlazaCurrency
  expression: string
  fields: Pick<TaskPriceField, 'key' | 'type' | 'unit' | 'unit_label' | 'values' | 'default'>[]
  estimate?: { amount: number; tier?: string; facts?: Record<string, TaskPriceValue> }
  /** One unit of the original amount in the settlement currency. */
  settlement_rate?: number
}

export interface PlazaModel {
  /** Preferred API first. Missing on an older backend. */
  apis?: PlazaAPI[]
  /** Measured on this site during the last 24 hours, omitted below 10 requests. */
  stats?: PlazaPerformanceMetrics
  token_rates?: PlazaTokenRates
  default_token_rates?: PlazaTokenRates
  profile?: { provider?: string; display_name?: string; icon?: string; tags?: string[]; endpoints?: string[]; status?: 'active'|'preview'|'hidden'; description?: string }
  provider?: string
  tariff_mode?: 'token'|'expression'|'per_request'|'rules'
  /** What a price per request pays for, when it is not one request. */
  price_unit?: 'second'|'minute'|'image'|'video'|'character'|'other'
  price_rules?: PlazaPriceRules
  default_price_rules?: PlazaPriceRules
  expression_pricing?: PlazaExpressionPricing
  default_expression_pricing?: PlazaExpressionPricing
  task_pricing?: PlazaTaskPricing[]
  name: string
  platform: string
  /** 实收口径的展示定价：档位可提供绝对单价或相对基础价倍率；均为标准时段价。 */
  pricing: UserSupportedModelPricing | null
  official_pricing: PlazaOfficialPricing | null
  /** V2 同名模型的全局默认价，不含分组、渠道或个人定价。 */
  default_pricing?: UserSupportedModelPricing | null
  /** The original currency of the model catalog, before billing FX. */
  default_price_currency?: PlazaCurrency
  default_price_unit?: PlazaModel['price_unit']
  default_long_context_basis?: PlazaLongContextBasis
  /** 仅多档模型返回。 */
  long_context_basis?: PlazaLongContextBasis
  /** 仅配置了分时倍率的模型返回。 */
  time_pricing?: PlazaTimePricing
}

export interface ModelPlazaGroup {
  id: number
  name: string
  description: string
  platform: string
  /** 'standard' | 'subscription' */
  subscription_type: string
  rate_multiplier: number
  /** 登录且管理员为该用户配了专属倍率时返回；生效倍率 = user_rate ?? rate_multiplier。 */
  user_rate_multiplier?: number
  peak_rate_enabled: boolean
  peak_start: string
  peak_end: string
  peak_rate_multiplier: number
  is_exclusive: boolean
  /** 生图独立倍率：true 时图片计费模型的实付倍率取 image_rate_multiplier，不取分组/专属倍率。 */
  image_rate_independent: boolean
  image_rate_multiplier: number
  /** 视频独立倍率开启时，覆盖视频模型的分组/用户专属倍率。 */
  video_rate_independent: boolean
  video_rate_multiplier: number
  /** 分组是否启用长上下文阶梯计费；false 时实付列只展示最低档，官方阶梯仅供参考。 */
  long_context_pricing_enabled: boolean
  /** The group rejects requests that do not stream. */
  stream_only?: boolean
  /** The only client that the group serves. */
  client?: 'claude_code' | 'codex'
  models: PlazaModel[]
}

export interface PlazaCurrencySettings {
  wallet_currency: 'CNY' | 'USD'
  wallet_unit_value: number
  customer_currency: 'CNY' | 'USD'
  official_currency: 'CNY' | 'USD'
  official_platform_currencies: Record<string, 'CNY' | 'USD'>
  official_model_currencies: Record<string, 'CNY' | 'USD'>
}

export interface ModelPlazaResponse {
  /** Rates used for billing. Published customer rates already use this currency. */
  billing_settlement?: PlazaBillingSettlement
  /** Returned with the prices so a cached site setting cannot select the wrong layout. */
  mode?: ModelPlazaMode
  performance_enabled?: boolean
  /** Display reference only: CNY per real USD, independent of wallet credits. */
  usd_to_cny_rate?: number
  /** Display-only wallet valuation and currency rules, independent of payments. */
  currency?: PlazaCurrencySettings
  /** 管理员配置的全局价格说明（Markdown）。 */
  description: string
  groups: ModelPlazaGroup[]
  /** Specifications by public model ID (V2). */
  facts?: Record<string, ModelFacts>
  score_source?: ModelScoreSource
  /** Models by requests in the last 24 hours, most first. The numbers are not disclosed. */
  popular?: { platform: string; name: string }[]
}

export interface PlazaBillingSettlement {
  currency: PlazaCurrency
  usd_to_cny_rate: number
}

/** 获取模型广场数据。开关未启用时后端返回 404。 */
export async function getModelPlaza(options?: { signal?: AbortSignal }): Promise<ModelPlazaResponse> {
  const { data } = await apiClient.get<ModelPlazaResponse>('/model-plaza', {
    signal: options?.signal
  })
  return data
}

export interface PlazaPerformanceMetrics {
  /** Percentage in [0, 100]. Missing measurements stay null. */
  success_rate: number | null
  avg_ttft_ms: number | null
  avg_latency_ms: number | null
  /** Successful output tokens / total response seconds, including time to first token. */
  output_tokens_per_second?: number | null
}

export interface PlazaPerformance {
  start: string
  bucket_seconds: number
  summary: PlazaPerformanceMetrics
  buckets: PlazaPerformanceMetrics[]
}

export async function getPlazaPerformance(
  groupId: number,
  model?: Pick<PlazaModel, 'name' | 'platform'>,
  signal?: AbortSignal
): Promise<PlazaPerformance> {
  const { data } = await apiClient.get<PlazaPerformance>('/model-plaza/performance', {
    params: { group_id: groupId, platform: model?.platform, model: model?.name },
    signal
  })
  return data
}

export const modelPlazaAPI = { getModelPlaza, getPlazaPerformance }

export default modelPlazaAPI
