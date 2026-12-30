import type { PriceCard, PriceEdit, PriceRow } from '@/api/admin/priceCatalog'
import type { BillingCurrency, SettlementSettings } from '@/api/admin/settlementSettings'

export const rates = ['input', 'output', 'read', 'write'] as const
export type CatalogRate = typeof rates[number]
export const rateFields = {
  input: 'input_cost_per_token',
  output: 'output_cost_per_token',
  read: 'cache_read_input_token_cost',
  write: 'cache_creation_input_token_cost',
} as const

export const catalogSources = ['builtin', 'synced', 'manual', 'file'] as const
export const priceModes = ['token', 'per_request', 'rules', 'expression', 'image'] as const
export const modeLabels = {
  token: 'tokenMode',
  per_request: 'requestMode',
  rules: 'rulesMode',
  expression: 'expressionMode',
  image: 'workbench.imageMode',
} as const
export type PriceMode = typeof priceModes[number]

export function modelCurrency(row: PriceCard): BillingCurrency {
  return row.currency ?? (row.domestic ? 'CNY' : 'USD')
}

export function modelMode(row: PriceRow): PriceMode {
  return row.tariff?.mode ?? (row.image_only ? 'image' : 'token')
}

export function perMillion(row: PriceCard, rate: CatalogRate): number {
  return Number((row[rateFields[rate]] * 1e6).toPrecision(15))
}

export function settlementPrice(value: number, source: BillingCurrency, settlement?: SettlementSettings): number | undefined {
  if (settlement?.currency !== 'CNY') return undefined
  if (source === 'CNY') return value
  if (settlement.usdToCnyRate <= 0 || !Number.isFinite(settlement.usdToCnyRate)) return undefined
  return value * settlement.usdToCnyRate
}

// Legacy catalogs omitted specifications entirely.
export const missingFacts = (row: PriceRow) =>
  !!row.facts && ![row.profile, row.facts].some(facts => facts?.context_tokens || facts?.output?.length)

export function buildCatalogIndex(rows: PriceRow[]) {
  return rows.map(row => ({
    row,
    search: [row.model, row.litellm_provider, row.facts?.vendor, row.profile?.provider, row.profile?.display_name,
      ...(row.profile?.tags ?? []), ...(row.profile?.endpoints ?? [])].filter(Boolean).join(' ').toLowerCase(),
    mode: modelMode(row),
    currency: modelCurrency(row),
    missing: missingFacts(row),
  }))
}

export function copyPrice(source: PriceRow, target: PriceRow): PriceEdit {
  return {
    model: target.model,
    provider: target.litellm_provider,
    input: perMillion(source, 'input'),
    output: perMillion(source, 'output'),
    read: perMillion(source, 'read'),
    write: perMillion(source, 'write'),
    currency: modelCurrency(source),
    ...(source.tariff ? { tariff: source.tariff } : { clear_tariff: true }),
  }
}

export type BatchPriceAction =
  | { action: 'copy'; source: PriceRow; targets: PriceRow[]; revision: number }
  | { action: 'reset'; targets: PriceRow[]; revision: number }

interface BatchPriceWriter {
  edit: (revision: number, edit: PriceEdit) => Promise<unknown>
  reset: (revision: number, model: string) => Promise<unknown>
}

/** Each catalog write advances the server's compare-and-swap revision exactly once. */
export async function runPriceBatch(writer: BatchPriceWriter, batch: BatchPriceAction) {
  let revision = batch.revision
  const completed: string[] = []
  for (const target of batch.targets) {
    try {
      if (batch.action === 'copy') await writer.edit(revision, copyPrice(batch.source, target))
      else await writer.reset(revision, target.model)
    } catch (error) {
      return { completed, remaining: batch.targets.slice(completed.length).map(row => row.model), error }
    }
    completed.push(target.model)
    revision++
  }
  return { completed, remaining: [], error: undefined }
}
