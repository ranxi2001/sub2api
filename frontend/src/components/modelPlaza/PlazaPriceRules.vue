<template>
  <section class="my-4 space-y-3 rounded-xl border border-gray-200 px-4 py-3 text-sm dark:border-dark-700" data-plaza-rules>
    <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h4 class="font-semibold">{{ r('title') }}</h4>
      <span class="muted">{{ rate == null ? t('modelPlaza.catalog.unscaled') : t('modelPlaza.catalog.sitePrice') }}<template v-if="native"> · {{ native }}</template></span>
      <span v-if="usesClock" class="muted">{{ t('modelPlaza.rules.timezone', { zone: rules.timezone }) }}</span>
    </div>
    <div v-if="rules.tiers?.length" class="space-y-1.5">
      <p class="muted">{{ r('tiersHint') }}</p>
      <div class="sm:overflow-x-auto">
        <table class="tiers w-full text-xs">
          <thead>
            <tr class="muted text-left">
              <th class="py-1.5 pr-3 font-medium">{{ r('tiers') }}</th>
              <th v-for="key in columns" :key="key" class="whitespace-nowrap py-1.5 pl-3 text-right font-medium">{{ columnName(key) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(tier, index) in tierRows" :key="index" class="border-t border-gray-100 align-top dark:border-dark-700">
              <th scope="row" class="py-2 pr-3 text-left font-normal">
                <span class="font-medium">{{ tier.name }}</span>
                <span v-if="tier.when" class="muted block">{{ tier.when }}</span>
              </th>
              <td v-for="key in columns" :key="key" :data-label="columnName(key)" class="py-2 pl-3 text-right font-mono tabular-nums">{{ price(tier.prices, key) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
    <div v-if="rules.adjustments?.length || rules.min_charge != null">
      <p class="muted mb-1">{{ r('adjustments') }}</p>
      <ul class="divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="(rule, index) in rules.adjustments" :key="index" class="flex items-baseline justify-between gap-x-4 py-1.5">
          <span>
            <span class="font-medium">{{ rule.name }}</span>
            <span class="muted ml-2">{{ describeConditions(rule.when, t, locale) }}</span>
            <span v-if="rule.active" class="ml-2 inline-block whitespace-nowrap rounded bg-emerald-50 px-1.5 py-0.5 text-xs text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-200">{{ r('active') }}</span>
            <span v-if="rule.included" class="muted ml-2">{{ r('included') }}</span>
          </span>
          <span class="shrink-0 font-mono tabular-nums">{{ adjustmentEffect(rule, priceDisplay, t, rate, native) }}</span>
        </li>
        <li v-if="rules.min_charge != null" class="py-1.5">{{ t('modelPlaza.rules.minCharge', { amount: money(rules.min_charge, 1) }) }}</li>
      </ul>
      <p v-if="rules.combine === 'first' && (rules.adjustments?.length ?? 0) > 1" class="muted mt-1">{{ r('firstOnly') }}</p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaModel, PlazaPriceRules } from '@/api/modelPlaza'
import { describeConditions } from '@/utils/priceRules'
import { formatPlazaNativePrice, formatPlazaPrice, type PlazaCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import { adjustmentEffect } from './plazaCatalog'

const props = defineProps<{ rules: PlazaPriceRules; priceDisplay?: PlazaPriceDisplay; scale: number; unit?: PlazaModel['price_unit']; native?: PlazaCurrency; rate?: number }>()
const { t, locale } = useI18n()
const r = (key: string) => t('modelPlaza.rules.' + key)
const general: Record<string, string> = {
  write_5m: 'write', write_30m: 'write', write_1h: 'write', write_12h: 'write', image_input: 'input', audio_input: 'input',
  image_cached: 'read', audio_cached: 'read', image_output: 'output', audio_output: 'output'
}
const all = computed(() => [props.rules.base, ...(props.rules.tiers ?? []).map(tier => tier.prices)])
// The four general prices, then every price that some tier sets separately.
const columns = computed(() => {
  const flat = all.value.some(prices => 'per_request' in prices) ? ['per_request'] : []
  // A model that is only charged per second or request has no token prices.
  if (flat.length && all.value.every(prices => Object.entries(prices).every(([key, value]) => key === 'per_request' || !value))) return flat
  return ['input', 'output', 'read', 'write', ...Object.keys(general).filter(key => all.value.some(prices => key in prices)), ...flat]
})
const columnName = (key: string) => key !== 'per_request' ? r('prices.' + key)
  : t(props.unit ? 'modelPlaza.table.billedPer.' + props.unit : 'modelPlaza.table.perRequest')
const tierRows = computed(() => [
  ...(props.rules.tiers ?? []).map(tier => ({ name: tier.name, when: describeConditions(tier.when, t, locale.value), prices: tier.prices })),
  { name: r('base'), when: '', prices: props.rules.base }
])
const money = (value: number, scale: number) => props.native
  ? formatPlazaNativePrice(value, scale, props.native)
  : formatPlazaPrice(value * (props.rate ?? 1), scale, 'credit', props.priceDisplay)
const price = (prices: Record<string, number>, key: string) =>
  money(prices[key] ?? prices[general[key]] ?? 0, key === 'per_request' ? 1 : props.scale)
const usesClock = computed(() => [...(props.rules.tiers ?? []), ...(props.rules.adjustments ?? [])]
  .some(rule => rule.when?.some(item => ['time', 'date', 'weekday'].includes(item.field))))
</script>

<style scoped>
.muted { @apply text-xs text-gray-500 dark:text-dark-300; }
/* On a phone every tier is a block: its name, then its prices in two columns. */
@media (max-width: 639px) {
  .tiers, .tiers tbody { display: block; }
  .tiers thead { @apply sr-only; }
  .tiers tbody tr { @apply grid grid-cols-2 gap-x-4; }
  .tiers th[scope="row"] { @apply col-span-2 pb-1 pr-0; }
  .tiers td { @apply flex items-baseline justify-between p-0 pb-1.5; }
  .tiers td::before { content: attr(data-label); @apply font-sans text-gray-500 dark:text-dark-300; }
}
@media (min-width: 640px) {
  .tiers { min-width: 30rem; }
}
</style>
