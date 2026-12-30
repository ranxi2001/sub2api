import { describeConditions, type PriceRules } from '@/utils/priceRules'
import { fromDraft, rateLabels } from '../priceRules/rulesDraft'
import type { Snapshot } from './catalogDraftRecovery'

type Translate = Parameters<typeof describeConditions>[1]

export function describeDraftRules(prices: Snapshot['prices'], t: Translate, locale: string) {
  const p = (key: string) => t('priceCatalog.' + key)
  let rules: PriceRules
  try {
    rules = fromDraft(prices.rules)
  } catch {
    // A reset can conflict even when the draft is incomplete. Keep every input visible.
    return JSON.stringify(prices.rules, (key, value) => key === 'id' ? undefined : value, 2)
  }
  const parts: string[] = []
  const unit = prices.priceUnit ? t('customUpstream.units.' + prices.priceUnit) : p('requestUnit')
  const labels: Record<string, string> = rateLabels
  for (const tier of rules.tiers ?? []) {
    const amounts = Object.entries(tier.prices).map(([key, amount]) =>
      `${p(labels[key] ?? key)} ${amount} ${prices.currency} · ${key === 'per_request' ? unit : p('tokenUnit')}`)
    parts.push([tier.name, describeConditions(tier.when, t, locale), ...amounts].join('\n'))
  }
  for (const extra of rules.adjustments ?? []) {
    const amounts = []
    if (extra.multiplier != null) amounts.push('× ' + extra.multiplier)
    if (extra.fee != null) amounts.push(`+ ${extra.fee} ${prices.currency}`)
    parts.push([extra.name, describeConditions(extra.when, t, locale), amounts.join(' ')].join('\n'))
  }
  if (rules.adjustments?.length) parts.push(p('rules.combineWays.' + (rules.combine || 'all')))
  if (rules.min_charge != null) parts.push(`${p('rules.minCharge')} ${rules.min_charge} ${prices.currency}`)
  return parts.join('\n\n')
}
