<template>
  <div class="rounded-2xl border border-gray-200 px-3 pt-3 text-sm shadow-sm text-gray-900 dark:border-dark-700 dark:text-dark-50 sm:px-4 sm:pt-4" :class="{ tiered, 'column-headings': showTokenHeadings }">
    <div class="z-10 flow-root bg-white dark:bg-dark-800" :class="{ pinned: !base?.expanded }">
      <section data-plaza-default :class="{ 'has-base': base }" class="mb-2">
        <div class="base-title flex flex-wrap items-center gap-x-2 gap-y-1">
          <h3 class="inline-flex items-center gap-1.5 font-semibold">
            <Icon name="dollar" size="sm" />{{ t(base?.currency ? 'modelPlaza.catalog.originalCatalog' : base ? 'modelPlaza.catalog.defaultPrice' : 'modelPlaza.catalog.groupPrices') }}
          </h3>
          <span v-if="base" class="text-xs text-primary-700 dark:text-primary-300">{{ t('modelPlaza.catalog.unscaled') }}</span>
          <span v-else-if="!hasTaskOnly" class="muted">{{ t(hasExpression ? 'modelPlaza.catalog.rulePricing' : 'modelPlaza.catalog.defaultUnavailable') }}</span>
          <span class="muted ml-auto">{{ base?.currency ?? currency }}<template v-if="base ? base.token : allTokens"> · {{ t('modelPlaza.catalog.tokenUnit', { unit: tokenUnit }) }}</template></span>
        </div>
        <div v-if="base" class="base-body mt-2 flex items-center gap-3">
          <label v-if="base.tiers.length" class="flex min-w-0 shrink-0 items-center gap-2 text-xs md:flex-col md:items-start md:gap-0.5">
            <span class="muted">{{ t('modelPlaza.catalog.context') }}</span>
            <select v-model="tierIndex" class="max-w-full rounded-md border border-primary-200 bg-white px-2 py-1 dark:border-dark-600 dark:bg-dark-800">
              <option v-for="(tier, index) in base.tiers" :key="index" :value="index">{{ tier }}</option>
            </select>
            <span v-if="base.marginal" :title="t('modelPlaza.table.tierHintMarginal')">{{ t('modelPlaza.table.marginalBadge') }}</span>
          </label>
          <dl class="amounts min-w-0 flex-1">
            <div v-for="price in base.prices" :key="price.label" :class="{ 'col-span-full': price.suffix, 'extra-rate': price.extraRate }">
              <dt class="muted">{{ t(price.label) }}</dt>
              <dd class="mt-0.5"><PlazaPriceLines :price="price" /></dd>
            </div>
          </dl>
        </div>
      </section>
      <div aria-hidden="true" class="heading offer muted border-b border-gray-200 py-2 font-medium dark:border-dark-700">
        <span>{{ t('modelPlaza.catalog.groupPrices') }} · {{ currency }}</span>
        <div class="quote">
          <span>{{ t('modelPlaza.filters.rateLabel') }}</span>
          <span v-if="tiered">{{ t('modelPlaza.catalog.context') }}</span>
          <div v-if="showTokenHeadings" class="amounts">
            <span v-for="column in tokenPriceColumns" :key="column.label">{{ t(column.label) }}</span>
          </div>
          <span v-else>{{ t('modelPlaza.catalog.sitePrice') }}</span>
        </div>
      </div>
    </div>
    <article
      v-for="(row, rowIndex) in rows" :key="row.group.id" data-plaza-offer
      :aria-current="row.group.id === selectedGroup && offers.length > 1 ? 'true' : undefined"
      class="offer border-b border-gray-200 py-4 last:border-b-0 hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-700/25"
    >
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-1.5">
          <h4 class="break-all font-semibold">{{ row.group.name }}</h4>
          <span v-if="(!allTokens || (base && !base.token)) && row.method" data-offer-unit
            class="rounded-md px-2 py-0.5 text-xs font-medium"
            :class="row.token ? 'bg-blue-50 text-blue-800 dark:bg-blue-500/15 dark:text-blue-200' : 'bg-violet-50 text-violet-800 dark:bg-violet-500/15 dark:text-violet-200'"
          >{{ row.method }}</span>
          <span v-if="row.group.is_exclusive" class="badge">{{ t('modelPlaza.badges.exclusive') }}</span>
          <span v-if="row.group.subscription_type === 'subscription'" class="badge">{{ t('modelPlaza.badges.subscription') }}</span>
          <span v-if="row.marginal" class="badge" :title="t('modelPlaza.table.tierHintMarginal')">{{ t('modelPlaza.table.marginalBadge') }}</span>
        </div>
        <PlazaFactsLine v-if="row.stats" class="mt-1" :measured="row.stats" />
        <p v-if="row.group.description" class="muted col-span-full mt-1">{{ row.group.description }}</p>
        <p v-if="row.zone" class="muted col-span-full mt-1">{{ row.zone }}</p>
        <PlazaRuleBadges v-if="row.rules" class="mt-1" :rules="row.rules" :price-display="priceDisplay" :rate="row.rate" />
        <p v-for="note in row.notes" :key="note" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ note }}</p>
        <span v-for="[effort, multiplier] in row.efforts" :key="effort"
          class="mr-1 text-xs text-amber-700 dark:text-amber-300"
          :title="t('modelPlaza.table.reasoningMultiplierHint', { effort, multiplier })"
        >{{ t('modelPlaza.table.reasoningMultiplierBadge', { effort, multiplier }) }}</span>
      </div>
      <div class="min-w-0 space-y-3">
        <div v-for="(period, index) in row.periods" :key="index">
          <p v-if="period.label" class="mb-1 text-xs font-medium text-primary-700 dark:text-primary-300">{{ period.label }}</p>
          <div class="quote">
            <div class="rate" :style="{ '--tier-count': period.tiers.length }">
              <span class="sr-only">{{ t('modelPlaza.filters.rateLabel') }}</span>
              <del v-if="!index && row.oldRate != null" class="muted mr-1">{{ row.oldRate }}×</del>
              <span class="font-semibold tabular-nums text-primary-700 dark:text-primary-300">{{ period.rate }}×</span>
            </div>
            <PlazaExpressionRates v-if="row.model.expression_pricing" class="pricing-supplement" :pricing="row.model.expression_pricing"
              :scale="scale" :unit="row.model.price_unit" :rate="period.rate" :price-display="priceDisplay"
              :conditions="index === 0 && (rowIndex === 0 || row.expressionConditions !== rows[rowIndex - 1].expressionConditions)" />
            <template v-else>
              <template v-for="(tier, i) in period.tiers" :key="i">
                <span v-if="tiered" class="context muted" :title="row.hint">{{ tier.label || '—' }}</span>
                <dl v-if="tier.prices.length || !period.extras.length" class="amounts">
                  <div v-for="price in tier.prices" :key="price.label" :class="{ 'col-span-full': price.suffix }">
                    <dt class="muted">{{ t(price.label) }}</dt>
                    <dd><PlazaPriceLines :price="price" /></dd>
                  </div>
                  <div v-if="!tier.prices.length && !row.task" class="muted col-span-full">{{ t(row.expression ? 'modelPlaza.catalog.rulePricing' : 'modelPlaza.detail.noPricing') }}</div>
                </dl>
              </template>
              <PlazaTokenExtras v-if="period.extras.length" :prices="period.extras" class="quote-extras" />
            </template>
          </div>
        </div>
        <PlazaPriceRules v-if="row.rules" :rules="row.rules" :price-display="priceDisplay" :scale="scale" :unit="row.model.price_unit" :rate="row.rate" />
        <PlazaTaskRates v-if="row.model.task_pricing?.length" :prices="row.model.task_pricing"
          :rate="row.group.user_rate_multiplier ?? row.group.rate_multiplier" :price-display="priceDisplay" />
      </div>
    </article>
    <PlazaExpressionRates v-if="original?.default_expression_pricing && original.default_price_currency" class="my-3 border-t border-gray-200 pt-3 dark:border-dark-700"
      :pricing="original.default_expression_pricing" :native="original.default_price_currency" :scale="scale" :unit="original.default_price_unit ?? original.price_unit" />
    <PlazaPriceRules v-if="original?.default_price_rules && original.default_price_currency" :rules="original.default_price_rules"
      :native="original.default_price_currency" :scale="scale" :unit="original.default_price_unit ?? original.price_unit" />
    <PlazaOfficialRates v-if="officialModel" :model="officialModel" :scale="scale" class="my-3" />
  </div>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import { hasRateDiscount } from '@/utils/groupRate'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { formatPeakRateWindow, hasPeakRate, serverTimezoneLabel } from '@/utils/peak-rate'
import { formatPlazaPrice, plazaCustomerCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaRuleBadges from './PlazaRuleBadges.vue'
import PlazaFactsLine from './PlazaFactsLine.vue'
import PlazaOfficialRates from './PlazaOfficialRates.vue'
import PlazaExpressionRates from './PlazaExpressionRates.vue'
import PlazaTaskRates from './PlazaTaskRates.vue'
import PlazaPriceLines from './PlazaPriceLines.vue'
import PlazaTokenExtras from './PlazaTokenExtras.vue'
import PlazaPriceRules from './PlazaPriceRules.vue'
import {
  billingLabel, offerMode, offerRate, plazaClock, summarizeOffer, summarizePricing, tierLabel,
  tokenIntervals, tokenPriceColumns, type PlazaOffer
} from './plazaCatalog'

const props = defineProps<{ offers: PlazaOffer[]; selectedGroup?: number; priceDisplay?: PlazaPriceDisplay; tokenUnit: '1K' | '1M' }>()
const { t } = useI18n()
const appStore = useAppStore()
const scale = computed(() => props.tokenUnit === '1K' ? 1_000 : 1_000_000)
const currency = computed(() => plazaCustomerCurrency(props.priceDisplay) ?? t('modelPlaza.currency.credits'))
const officialModel = computed(() => props.offers.find(({ model }) => model.official_pricing)?.model)
const tierIndex = ref(0)

const hasExpression = computed(() => props.offers.some(offer => offer.model.tariff_mode === 'expression'))
const hasTaskOnly = computed(() => props.offers.every(offer => offerMode(offer) === 'task'))
const base = computed(() => {
  if (hasExpression.value) return null
  const model = props.offers.find(o => o.model.default_pricing)?.model
  if (!model?.default_pricing) return null
  const unscaled = { ...model, pricing: model.default_pricing, token_rates: model.default_token_rates, price_unit: model.default_price_unit ?? model.price_unit }
  const tiers = unscaled.pricing.billing_mode === 'token' ? tokenIntervals(unscaled).map(tierLabel) : []
  const prices = summarizePricing(unscaled, 1, scale.value, props.priceDisplay, tierIndex.value, model.default_price_currency)
  const expanded = prices.length > 6 || prices.some(price => price.lines.length > 2)
  return prices.length ? { tiers, prices, expanded, token: unscaled.pricing.billing_mode === 'token', currency: model.default_price_currency, marginal: model.default_long_context_basis === 'marginal' } : null
})

const original = computed(() => props.offers.find(({ model }) => model.default_expression_pricing || model.default_price_rules)?.model)
const allTokens = computed(() => props.offers.every(o => offerMode(o) === 'token'))
const tiered = computed(() => props.offers.some(o => offerMode(o) === 'token' && o.model.pricing?.intervals?.length))
const rows = computed(() => props.offers.map(offer => {
  const { group, model } = offer
  const mode = offerMode(offer)
  const token = mode === 'token'
  const tiers = token ? tokenIntervals(model).map(tierLabel) : []
  const rate = offerRate(offer)
  const schedule = token || model.tariff_mode === 'per_request' || mode === 'expression'
    ? model.time_pricing : undefined
  const periods = [undefined, ...(schedule?.periods ?? [])].map(period => {
    const periodRate = rate * (period?.multiplier ?? 1)
    const pricesAt = (i: number) => summarizeOffer(offer, scale.value, props.priceDisplay, i, period)
    const first = pricesAt(0)
    return {
      label: period
        ? t('modelPlaza.catalog.timeRange', { start: plazaClock(period.start_time), end: plazaClock(period.end_time) })
        : schedule?.periods.length ? t('modelPlaza.catalog.normal') : '',
      rate: Number(periodRate.toPrecision(12)),
      extras: first.filter(p => p.extraRate),
      tiers: (tiers.length ? tiers : ['']).map((label, index) => ({
        label, prices: (index === 0 ? first : pricesAt(index)).filter(p => !p.extraRate)
      }))
    }
  })
  const notes: string[] = []
  const minimum = model.pricing?.image_minimum_charge
  if (token && minimum != null && minimum > 0) {
    notes.push(t('modelPlaza.currency.minimumCharge', { amount: formatPlazaPrice(minimum, 1, 'credit', props.priceDisplay) }))
  }
  if ((token || mode === 'per_request' || mode === 'expression') && hasPeakRate(group)) {
    const window = formatPeakRateWindow(group, serverTimezoneLabel(appStore.cachedPublicSettings?.server_utc_offset))
    notes.push(t('modelPlaza.catalog.peakNote', { window }))
  }
  const independent = (mode === 'image' && group.image_rate_independent) ||
    (mode === 'video' && group.video_rate_independent)
  const marginal = model.long_context_basis === 'marginal'
  return {
    group, model, rate, token,
    method: token ? t('modelPlaza.catalog.tokenUnit', { unit: props.tokenUnit }) : mode === 'unknown' ? '' : t(billingLabel(mode, model)),
    stats: model.stats, periods, notes, marginal, expression: mode === 'expression', task: mode === 'task', rules: model.price_rules,
    expressionConditions: JSON.stringify(model.expression_pricing?.tiers?.map(tier => [tier.name, tier.when])),
    oldRate: !independent && hasRateDiscount(group.rate_multiplier, rate) ? group.rate_multiplier : null,
    zone: schedule?.weekdays_only ? t('modelPlaza.table.timePricingWeekdays') + ' · ' + schedule.timezone : schedule?.timezone,
    hint: t(marginal ? 'modelPlaza.table.tierHintMarginal' : 'modelPlaza.table.tierHint'),
    efforts: Object.entries(model.pricing?.reasoning_effort_multipliers ?? {}).filter(([, v]) => v > 0 && v !== 1)
  }
}))
const showTokenHeadings = computed(() => allTokens.value &&
  rows.value.every(row => row.periods.every(period => period.tiers.every(tier => tier.prices.length > 0))))
</script>

<style scoped>
/* Leave room for the list on landscape phones and at high browser zoom. */
@media (min-height: 480px), (min-width: 768px) and (min-height: 360px) {
  .pinned { position: sticky; top: 0; }
}
.has-base {
  @apply mb-2 rounded-xl border border-gray-200 bg-gray-50/70 px-4 py-3 dark:border-dark-700 dark:bg-dark-900/40;
}
.amounts dd { @apply text-sm text-gray-600 dark:text-dark-200; }
.amounts > :nth-child(-n+2) dd { @apply text-base text-gray-950 dark:text-white; }
.has-base .amounts > :nth-child(-n+2) dd { @apply text-lg sm:text-xl; }
.has-base .amounts > :nth-child(-n+2) :deep(.font-mono) { @apply font-bold; }
.muted { @apply text-xs text-gray-500 dark:text-dark-300; }
.badge { @apply rounded bg-violet-50 px-1.5 py-0.5 text-xs text-violet-700 dark:bg-violet-500/15 dark:text-violet-300; }
.offer, .quote, .amounts {
  display: grid;
  align-items: center;
  gap: .5rem .75rem;
  min-width: 0;
}
.offer[aria-current="true"] {
  @apply rounded-lg bg-primary-50/60 shadow-[inset_3px_0_0] shadow-primary-600 dark:bg-primary-500/10 dark:shadow-primary-400;
}
.offer { grid-template-columns: 22% minmax(0, 1fr); padding-inline: 1rem; }
.quote { grid-template-columns: 12% minmax(0, 1fr); }
.tiered .quote { grid-template-columns: 12% 11% minmax(0, 1fr); }
.amounts { grid-column: -2 / -1; grid-template-columns: repeat(3, minmax(0, 1fr)) minmax(0, 1.55fr); }
.quote-extras { grid-column: -2 / -1; }
.pricing-supplement { grid-column: 2 / -1; }
.context { grid-column: 2; }
.extra-rate { grid-column: span 2; display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 .375rem; }
@media (min-width: 768px) {
  .has-base { display: grid; grid-template-columns: 22% minmax(0, 1fr); gap: .75rem; align-items: center; }
  .has-base .base-title .ml-auto { margin-left: 0; flex-basis: 100%; }
  .base-body { display: grid; grid-template-columns: 12% minmax(0, 1fr); margin-top: 0; }
  .tiered .base-body { grid-template-columns: 12% 11% minmax(0, 1fr); }
  .base-body label { grid-column: 1 / -2; }
  .base-body .amounts { align-items: start; }
  .column-headings article .amounts > :not(.extra-rate) > dt { @apply sr-only; }
  .rate { grid-row: 1 / span var(--tier-count); }
}
@media (max-width: 767px) {
  .heading { display: none; }
  .offer { grid-template-columns: minmax(0, 1fr); padding-inline: .625rem; }
  .quote, .tiered .quote { grid-template-columns: max-content minmax(0, 1fr); }
  .quote .amounts { grid-column: 1 / -1; }
  .pricing-supplement, .quote-extras { grid-column: 1 / -1; }
  .context { justify-self: end; }
  .base-body { align-items: stretch; flex-direction: column; gap: .5rem; }
  .has-base { margin-bottom: .625rem; padding: .625rem .75rem; }
}
@media (max-width: 575px) {
  .extra-rate { grid-column: auto; display: block; }
  .amounts { grid-template-columns: minmax(0, .85fr) minmax(0, 1.15fr); gap: .375rem .5rem; }
}
</style>
