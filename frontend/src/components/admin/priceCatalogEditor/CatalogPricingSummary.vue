<template>
  <section
    class="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800"
    data-testid="catalog-pricing-summary"
  >
    <div class="flex flex-wrap items-start justify-between gap-3 border-b border-gray-100 bg-gray-50/80 px-4 py-3 dark:border-dark-700 dark:bg-dark-900/60 sm:px-5">
      <div>
        <p class="text-xs font-medium uppercase tracking-wide text-gray-500 dark:text-dark-300">{{ e('summaryEyebrow') }}</p>
        <h3 class="mt-1 text-base font-semibold text-gray-950 dark:text-white">{{ e('summaryTitle') }}</h3>
        <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ e('summaryHint') }}</p>
      </div>
      <div class="flex flex-wrap items-center gap-2 text-xs">
        <span class="rounded-full border border-primary-200 bg-primary-50 px-2.5 py-1 font-medium text-primary-800 dark:border-primary-800 dark:bg-primary-500/10 dark:text-primary-200">
          {{ currency }} / 1M {{ e('summaryTokens') }}
        </span>
        <span class="rounded-full border border-emerald-200 bg-emerald-50 px-2.5 py-1 font-medium text-emerald-800 dark:border-emerald-800 dark:bg-emerald-500/10 dark:text-emerald-200">
          {{ e('summarySettlement') }} · {{ settlingInCny ? 'CNY' : e('summarySiteCurrency') }}
        </span>
      </div>
    </div>

    <div class="grid gap-px bg-gray-100 sm:grid-cols-2 lg:grid-cols-4 dark:bg-dark-700">
      <div v-for="rate in baseRates" :key="rate.key" class="bg-white px-4 py-3 dark:bg-dark-800 sm:px-5">
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ rate.label }}</p>
        <p class="mt-1 font-mono text-base font-semibold tabular-nums text-gray-950 dark:text-white">{{ currency }} {{ number(rate.value) }}</p>
        <p v-if="rate.converted !== undefined" class="mt-1 text-xs tabular-nums text-primary-700 dark:text-primary-300">≈ CNY {{ number(rate.converted) }}</p>
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-2 border-t border-gray-100 px-4 py-3 text-xs dark:border-dark-700 sm:px-5">
      <span class="font-medium text-gray-700 dark:text-dark-200">{{ e('summaryMode') }}</span>
      <span class="rounded-full bg-gray-100 px-2.5 py-1 font-medium text-gray-700 dark:bg-dark-700 dark:text-dark-100">{{ modeLabel }}</span>
      <span v-if="draft.initialTariff" class="rounded-full bg-emerald-50 px-2.5 py-1 font-medium text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-200">{{ e('summarySaved') }}</span>
      <span v-else class="rounded-full bg-amber-50 px-2.5 py-1 font-medium text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">{{ e('summaryDraft') }}</span>
      <span v-if="draft.initialTariff?.per_request !== undefined" class="ml-auto tabular-nums text-gray-600 dark:text-dark-200">
        {{ p('perRequest') }} · {{ currency }} {{ number(Number(draft.initialTariff.per_request)) }}
      </span>
    </div>

    <div v-if="timePricingEnabled && periods.length" class="border-t border-gray-100 px-4 py-3 dark:border-dark-700 sm:px-5" data-testid="catalog-pricing-summary-time">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p class="font-medium text-gray-900 dark:text-white">{{ e('summarySchedule') }}</p>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-300">{{ timezone }} · {{ dayScope }}</p>
        </div>
        <span class="rounded-full bg-amber-50 px-2.5 py-1 text-xs font-medium text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">× {{ e('summaryMultiplier') }}</span>
      </div>
      <div class="mt-3 grid gap-2 sm:grid-cols-2">
        <div v-for="(period, index) in periods" :key="`${period.start_time}-${period.end_time}-${index}`" class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3 py-2.5 dark:border-dark-600 dark:bg-dark-900/60">
          <div>
            <p class="text-xs text-gray-500 dark:text-dark-300">{{ e('summaryPeriod') }} {{ index + 1 }}</p>
            <p class="mt-0.5 font-mono text-sm font-medium tabular-nums text-gray-900 dark:text-white">{{ period.start_time || '—' }}–{{ period.end_time || '—' }}</p>
          </div>
          <strong class="font-mono text-sm tabular-nums text-amber-700 dark:text-amber-200">×{{ period.multiplier || '—' }}</strong>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CatalogPriceDraft } from './useCatalogPriceDraft'

const props = defineProps<{ draft: CatalogPriceDraft }>()
const { t, locale } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => t('priceCatalog.editorWorkspace.' + key)
const currency = computed(() => props.draft.currency.value)
const settlingInCny = computed(() => props.draft.settlingInCny.value)
const number = (value: number) => value.toLocaleString(locale.value, { maximumSignificantDigits: 12 })
const converted = (value: number) => props.draft.convertedRate(value)
const baseRates = computed(() => [
  { key: 'input', label: p('input'), value: Number(props.draft.form.input), converted: converted(Number(props.draft.form.input)) },
  { key: 'output', label: p('output'), value: Number(props.draft.form.output), converted: converted(Number(props.draft.form.output)) },
  { key: 'read', label: p('read'), value: Number(props.draft.form.read), converted: converted(Number(props.draft.form.read)) },
  { key: 'write', label: p('write'), value: Number(props.draft.form.write), converted: converted(Number(props.draft.form.write)) },
])
const modeLabel = computed(() => p(({ token: 'tokenMode', per_request: 'requestMode', rules: 'rulesMode', expression: 'expressionMode' } as const)[props.draft.mode.value]))
const timePricingEnabled = computed(() => props.draft.timePricingEnabled.value)
const periods = computed(() => props.draft.timePricing.value.periods)
const timezone = computed(() => props.draft.timePricing.value.timezone || 'UTC')
const dayScope = computed(() => props.draft.timePricing.value.weekdays_only ? e('summaryWeekdays') : e('summaryEveryDay'))
</script>
