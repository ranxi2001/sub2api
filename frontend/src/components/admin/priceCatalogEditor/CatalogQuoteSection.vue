<template>
  <div class="space-y-4" data-testid="catalog-quote">
    <div class="rounded-xl border border-primary-200 bg-primary-50/60 p-4 dark:border-primary-900/60 dark:bg-primary-900/20">
      <h2 class="font-semibold">{{ e('estimate') }}</h2>
      <p class="hint mt-1">{{ p('quoteHint') }}</p>
    </div>
    <div v-if="!fixed" class="flex flex-wrap items-center gap-1.5 text-xs">
      <span class="text-gray-500 dark:text-dark-300">{{ p('rules.usageSamples') }}</span>
      <button v-for="(sample, name) in usageSamples" :key="name" type="button" class="rounded-md border border-gray-200 px-2 py-1 font-medium text-primary-700 hover:border-primary-400 dark:border-dark-700 dark:text-primary-300" :data-testid="'usage-sample-' + name" @click="fillUsage(sample)">{{ p('rules.usageSample.' + name) }}</button>
    </div>
    <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
      <label v-for="key in primaryUsage" :key="key" class="min-w-0 text-xs">
        {{ p(usageLabels[key]) }}
        <input
          v-model="quantities[key]" :data-testid="'usage-' + key" type="number"
          :min="least(key)" step="1" :placeholder="String(least(key))" class="input mt-1 w-full"
        />
      </label>
      <label v-if="storageEnabled" class="min-w-0 text-xs">
        {{ p('storageHours') }}
        <input v-model="storageHours" data-testid="usage-storage" type="number" min="0" step="any" placeholder="0" class="input mt-1 w-full" />
      </label>
    </div>
    <details v-if="extraUsage.length || usesClock" class="rounded-xl border border-gray-200 p-3 dark:border-dark-700">
      <summary class="cursor-pointer font-medium">{{ e('estimateDetails') }}</summary>
      <div v-if="extraUsage.length" class="mt-3 grid grid-cols-2 gap-3 sm:grid-cols-4">
        <label v-for="key in extraUsage" :key="key" class="min-w-0 text-xs">
          {{ p(usageLabels[key]) }}
          <input v-model="quantities[key]" :data-testid="'usage-' + key" type="number" :min="least(key)" step="1"
            :placeholder="String(least(key))" class="input mt-1 w-full" />
        </label>
      </div>
      <div v-if="usesClock" class="mt-3 grid gap-3 sm:grid-cols-3">
      <label class="min-w-0 text-xs">
        {{ p('quoteAt') }} · {{ browserZone }}
        <input v-model="quoteAt" data-testid="quote-at" type="datetime-local" class="input mt-1 w-full" />
      </label>
      <label class="min-w-0 text-xs">
        {{ p('rules.fields.service_tier') }}
        <select v-model="simulation.service_tier" data-testid="quote-tier" class="input mt-1 w-full">
          <option v-for="tier in serviceTiers" :key="tier" :value="tier === 'standard' ? '' : tier">{{ t('modelPlaza.rules.serviceTiers.' + tier) }}</option>
        </select>
      </label>
      <label class="min-w-0 text-xs">
        {{ p('rules.fields.effort') }}
        <select v-model="simulation.effort" data-testid="quote-effort" class="input mt-1 w-full">
          <option value="">{{ p('rules.notSet') }}</option>
          <option v-for="effort in efforts" :key="effort" :value="effort">{{ effort }}</option>
        </select>
      </label>
      <label class="text-xs sm:col-span-3">
        {{ p('rules.requestBody') }}
        <textarea v-model="simulation.request" data-testid="quote-request" class="input mt-1 w-full font-mono text-xs" rows="3" spellcheck="false" placeholder="{&quot;thinking&quot;: {&quot;type&quot;: &quot;enabled&quot;}}" />
      </label>
      <label v-if="readsHeaders" class="text-xs sm:col-span-3">
        {{ p('rules.requestHeaders') }}
        <textarea v-model="simulation.headers" data-testid="quote-headers" class="input mt-1 w-full font-mono text-xs" rows="2" spellcheck="false" placeholder="x-plan: gold" />
      </label>
      </div>
    </details>
    <button type="button" class="btn btn-primary" :disabled="busy || quoteBusy" @click="runQuote">{{ p('quoteButton') }}</button>
    <div v-if="result" role="status" class="space-y-1 rounded-xl bg-primary-50 p-4 dark:bg-primary-500/10">
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <p class="hint">{{ e('settlementTotal') }}</p>
          <p class="text-xl font-semibold tabular-nums text-primary-800 dark:text-primary-200" data-testid="settlement-total">{{ result.currency }} {{ number(result.amount) }}</p>
        </div>
        <div v-if="result.source_currency && result.source_currency !== result.currency && result.source_amount !== undefined">
          <p class="hint">{{ e('sourceTotal') }}</p>
          <p class="text-xl font-semibold tabular-nums" data-testid="source-total">{{ result.source_currency }} {{ number(result.source_amount) }}</p>
        </div>
      </div>
      <p v-if="!fixed" class="hint">{{ p('quoteBase') }} · {{ result.currency }} {{ number(result.base) }}</p>
      <p v-if="storageEnabled" class="hint">{{ p('storageSubtotal') }} · {{ result.currency }} {{ number(result.storage ?? 0) }}</p>
      <ol v-if="result.steps?.length" class="space-y-1 border-t border-primary-200/60 pt-2 text-xs dark:border-primary-500/20" data-testid="quote-steps">
        <li v-for="(step, index) in result.steps" :key="index" class="flex flex-wrap justify-between gap-x-4">
          <span>{{ stepText(step) }}</span>
          <span class="tabular-nums">{{ result.currency }} {{ number(step.amount) }}</span>
        </li>
      </ol>
      <p v-else-if="result.matched?.length" class="hint" data-testid="quote-matched">{{ p('rules.matched') }} · {{ result.matched.join(' + ') }}</p>
    </div>
    <PriceQuoteTable v-if="result?.compare" :rows="result.compare" :currency="result.currency" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PriceQuoteStep } from '@/api/admin/priceCatalog'
import PriceQuoteTable from '../priceRules/PriceQuoteTable.vue'
import { efforts, serviceTiers } from '../priceRules/rulesDraft'
import { usageLabels, type CatalogQuoteDraft, type UsageKey } from './useCatalogQuoteDraft'
import type { CatalogPriceDraft } from './useCatalogPriceDraft'

const props = defineProps<{ prices: CatalogPriceDraft; quote: CatalogQuoteDraft; busy: boolean }>()
const { t, locale } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => t('priceCatalog.editorWorkspace.' + key)
const number = (value: number) => value.toLocaleString(locale.value, { maximumSignificantDigits: 12 })
const { fixed, usesClock, storageEnabled } = props.prices
const { visibleUsage, least, quantities, quoteAt, usageSamples, fillUsage, simulation, readsHeaders,
  storageHours, quoteBusy, result, runQuote } = props.quote
const baseUsage = new Set<UsageKey>(['p', 'c', 'cr', 'cc', 'requests', 'units'])
const primaryUsage = computed(() => visibleUsage.value.filter(key => baseUsage.has(key)))
const extraUsage = computed(() => visibleUsage.value.filter(key => !baseUsage.has(key)))
const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone

function stepText({ kind, name, value = 0 }: PriceQuoteStep) {
  if (kind === 'tier') return t('priceCatalog.rules.steps.tier', { name: name || p('rules.basePrice') })
  return t('priceCatalog.rules.steps.' + kind, { name, value: number(value) })
}
</script>

<style scoped>
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
</style>
