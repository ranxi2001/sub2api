import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatPlazaPrice, plazaCustomerCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import {
  billingLabel, featuredOffer, offerMode, offerRate, plazaClock, summarizeOffer, tierLabel, tokenIntervals,
  tokenPriceColumns, type CatalogEntry
} from './plazaCatalog'

export interface CatalogResultsProps {
  entries: CatalogEntry[]
  showScores?: boolean
  performanceEnabled?: boolean
  priceDisplay?: PlazaPriceDisplay
  view: 'grid' | 'table'
  unit: '1K' | '1M'
}

// Grid and table share the same group, tier and time selection per model.
// Tier and period choices belong to an offer, not to the whole model.
export function useCatalogQuotes(props: CatalogResultsProps) {
  const { t } = useI18n()
  const selectedGroup = ref<Record<string, number>>({})
  const chosen = ref<Record<string, number>>({})
  const chosenPeriod = ref<Record<string, number>>({})
  const scale = computed(() => props.unit === '1K' ? 1_000 : 1_000_000)
  const currency = computed(() => plazaCustomerCurrency(props.priceDisplay))
  const hasBenchmarks = computed(() => props.showScores && props.entries.some(item => item.facts?.scores?.length))
  const rows = computed(() => props.entries.map(entry => {
    // Keep only an ID. On filters or a refresh, quote the current response
    // and never hold on to an offer the user can no longer see.
    const offer = entry.offers.find(o => o.group.id === selectedGroup.value[entry.key])
      ?? featuredOffer(entry.offers, scale.value, props.priceDisplay)
    const { model, group } = offer
    const mode = offerMode(offer)
    const key = JSON.stringify([entry.key, group.id])
    const tiers = mode === 'token' ? tokenIntervals(model).map(tierLabel) : []
    const index = chosen.value[key] < tiers.length ? chosen.value[key] : 0
    const schedule = mode === 'token' || model.tariff_mode === 'per_request' || mode === 'expression'
      ? model.time_pricing : undefined
    const periods = [undefined, ...(schedule?.periods ?? [])].map(period => {
      const all = summarizeOffer(offer, scale.value, props.priceDisplay, index, period)
      const prices = all.filter(price => !price.extraRate)
      const extras = all.filter(price => price.extraRate)
      const label = period
        ? t('modelPlaza.catalog.timeRange', { start: plazaClock(period.start_time), end: plazaClock(period.end_time) })
        : schedule?.periods?.length ? t('modelPlaza.catalog.normal') : ''
      return {
        rate: offerRate(offer) * (period?.multiplier ?? 1),
        label: period && mode === 'expression' ? label + ' · ' + period.multiplier + '×' : label,
        extras,
        mixed: prices.length > 0 && extras.length > 0,
        priced: all.length > 0,
        prices: mode === 'token' && !all.length
          ? tokenPriceColumns.map(({ label }) => ({ label, lines: [] })) : prices
      }
    })
    const periodIndex = chosenPeriod.value[key] < periods.length ? chosenPeriod.value[key] : 0
    const minimum = model.pricing?.image_minimum_charge
    return {
      entry, key, offer, model, tiers, index, periods,
      profile: model.profile, vendor: entry.facts?.vendor || model.provider || entry.vendor, stats: model.stats,
      expression: mode === 'expression',
      current: periods[periodIndex],
      tableRows: periods.length + periods.filter(p => p.mixed).length,
      rules: model.price_rules,
      periodIndex,
      tierHint: t(model.long_context_basis === 'marginal' ? 'modelPlaza.table.tierHintMarginal' : 'modelPlaza.table.tierHint'),
      zone: schedule?.weekdays_only
        ? t('modelPlaza.table.timePricingWeekdays') + ' · ' + schedule.timezone : schedule?.timezone,
      groupId: group.id,
      taskRate: group.user_rate_multiplier ?? group.rate_multiplier,
      more: entry.offers.length - 1,
      token: mode === 'token',
      task: mode === 'task',
      billing: t(billingLabel(mode, model)),
      unit: mode === 'expression' || mode === 'task' ? '' : !periods[0].priced ? t('modelPlaza.detail.noPricing') : mode === 'token'
        ? t('modelPlaza.catalog.tokenUnit', { unit: props.unit }) : '',
      minimum: mode === 'token' && minimum != null && minimum > 0
        ? t('modelPlaza.currency.minimumCharge', { amount: formatPlazaPrice(minimum, 1, 'credit', props.priceDisplay) })
        : ''
    }
  }))
  return { chosen, chosenPeriod, selectedGroup, scale, currency, hasBenchmarks, rows }
}
