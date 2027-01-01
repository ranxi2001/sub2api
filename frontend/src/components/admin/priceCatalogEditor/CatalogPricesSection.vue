<template>
  <section class="space-y-4" data-testid="catalog-tariff-editor">
    <div class="space-y-3 rounded-xl border border-primary-100 bg-primary-50/60 p-4 dark:border-primary-900/60 dark:bg-primary-900/20">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 class="font-semibold">{{ e('priceTitle') }}</h2>
        <span v-if="settlingInCny" class="rounded-md bg-white px-2 py-1 text-xs font-medium text-primary-800 dark:bg-dark-800 dark:text-primary-200">
          {{ e('settlementCurrency') }} · CNY
        </span>
      </div>
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="block font-medium">
          {{ e('sourceCurrency') }}
          <select v-model="currency" class="input mt-1.5 w-full" data-testid="model-price-currency" aria-describedby="model-price-currency-help">
            <option value="USD">{{ e('usd') }}</option>
            <option value="CNY">{{ e('cny') }}</option>
          </select>
        </label>
        <label class="block font-medium">
          {{ p('tariffMode') }}
          <select v-model="selectedMode" data-testid="tariff-mode" class="input mt-1.5 w-full">
            <option value="token">{{ e('token') }}</option>
            <option value="per_request">{{ e('request') }}</option>
            <option value="rules">{{ e('tiers') }}</option>
            <option value="expression">{{ e('formula') }}</option>
          </select>
        </label>
      </div>
      <p id="model-price-currency-help" class="hint" :class="{ 'text-amber-800 dark:text-amber-200': currencyChanged }">
        {{ e(currencyChanged ? 'currencyChanged' : 'currencyHint') }}
      </p>
      <p v-if="currency === 'USD' && settlingInCny" class="hint" data-testid="model-price-exchange">
        {{ fxRate ? t('priceCatalog.editorWorkspace.exchangeRate', { rate: number(fxRate) }) : e('exchangeUnavailable') }}
      </p>
    </div>

    <CatalogPricingSummary :draft="props.draft" />

    <div v-if="fixed || usesClock" class="flex flex-wrap items-end gap-3">
      <label v-if="fixed" class="min-w-0 flex-1">
        {{ p('perRequest') }} · {{ currency }}
        <span class="mt-1 flex gap-1.5">
          <input v-model="amounts.per_request" data-testid="tariff-per_request" class="input min-w-0 flex-1" type="number" required min="0" step="any" />
          <select v-model="priceUnit" class="input !w-28 shrink-0" :aria-label="p('priceUnit')" data-testid="tariff-unit">
            <option value="">/ {{ p('requestUnit') }}</option>
            <option v-for="unit in units" :key="unit" :value="unit">/ {{ t('customUpstream.units.' + unit) }}</option>
          </select>
        </span>
        <span v-if="convertedRate(amounts.per_request) !== undefined" class="hint mt-1 block" data-testid="converted-per-request">
          {{ e('converted') }} · CNY {{ number(convertedRate(amounts.per_request)!) }}
        </span>
      </label>
      <label v-if="usesClock" class="min-w-0 flex-1 sm:max-w-sm">
        {{ p('timeZone') }}
        <input v-model.trim="timezone" data-testid="tariff-timezone" class="input mt-1 w-full" list="price-time-zones" placeholder="Asia/Shanghai" />
        <datalist id="price-time-zones"><option v-for="zone in commonZones" :key="zone" :value="zone" /></datalist>
      </label>
    </div>
    <p v-if="fixed" class="hint" data-testid="fixed-hint">{{ p(priceUnit ? 'unitPriceHint' : 'fixedHint') }}</p>
    <template v-else>
      <fieldset class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h3 class="font-medium">{{ e('baseRates') }}</h3>
          <span class="hint">{{ currency }} / 1M {{ e('tokens') }}</span>
        </div>
        <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <label v-for="key in baseKeys" :key="key" class="min-w-0">
            {{ p(key) }}
            <input v-model.number="form[key]" :data-testid="'base-' + key" required type="number" min="0" max="1000000000" step="any" class="input mt-1 w-full tabular-nums" />
            <span v-if="convertedRate(form[key]) !== undefined" class="hint mt-1 block tabular-nums" :data-testid="'converted-' + key">
              {{ e('converted') }} · CNY {{ number(convertedRate(form[key])!) }}
            </span>
          </label>
        </div>
        <label v-if="tariffEnabled && mode === 'rules'" class="mt-3 block sm:w-1/2">
          {{ p('flatPrice') }} · {{ currency }}
          <span class="mt-1 flex gap-1.5">
            <input v-model="amounts.per_request" data-testid="tariff-per_request" class="input min-w-0 flex-1" type="number" min="0" step="any" :placeholder="p('flatNone')" />
            <select v-model="priceUnit" class="input !w-28 shrink-0" :aria-label="p('priceUnit')" data-testid="tariff-unit">
              <option value="">/ {{ p('requestUnit') }}</option>
              <option v-for="unit in units" :key="unit" :value="unit">/ {{ t('customUpstream.units.' + unit) }}</option>
            </select>
          </span>
          <span class="hint mt-1 block">{{ p('flatHint') }}</span>
        </label>
      </fieldset>
    </template>

    <div class="flex flex-wrap items-center gap-2">
      <template v-if="initialTariff">
        <strong class="text-xs font-medium">{{ p('savedTariff') }}</strong>
        <button type="button" class="link" data-testid="clear-tariff" @click="tariffEnabled = !tariffEnabled">{{ p(tariffEnabled ? 'removeTariff' : 'undoRemoval') }}</button>
      </template>
      <label v-else-if="selectedMode === 'token'" class="flex items-center gap-2 text-xs font-medium">
        <input v-model="tariffEnabled" type="checkbox" />{{ e('extraRates') }}
      </label>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priceRules" :user-id="auth.user?.id" />
    </div>

    <fieldset class="rounded-xl border border-gray-200 p-4 dark:border-dark-700" data-testid="catalog-time-pricing">
      <label class="flex items-center gap-2 text-sm font-medium">
        <input v-model="timePricingEnabled" type="checkbox" @change="enableTimePricing" />
        {{ e('timePricing') }}
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.catalogTimePricing" :user-id="auth.user?.id" />
      </label>
      <p class="hint mt-1">{{ e('timePricingHint') }}</p>
      <TimePricingSection v-if="timePricingEnabled" v-model="timePricing" />
    </fieldset>

    <template v-if="tariffEnabled && !fixed">
      <div class="divide-y rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-700">
        <details v-for="group in rateGroups" :key="group.label" class="px-4 py-2.5" :open="group.fields.some(key => amounts[key] !== '')">
          <summary class="cursor-pointer text-sm font-medium">{{ p(group.label) }}</summary>
          <div class="mt-2 grid grid-cols-2 gap-3 sm:grid-cols-3">
            <CatalogOverrideField
              v-for="key in group.fields" :key="key" v-model="amounts[key]" :label="p(rateLabels[key])" :data-testid="'tariff-' + key"
              type="number" min="0" step="any" :saved="initialTariff?.[key]" :placeholder="p('flatNone')"
              :fallback="key === 'storage_per_hour' ? undefined : form[rateBase[key]]"
              :source="key === 'storage_per_hour' ? undefined : t('priceCatalog.inheritedFrom', { field: p(rateBase[key]) })"
            />
          </div>
        </details>
      </div>
      <PriceExpressionField v-if="mode === 'expression'" v-model="expression" :problem="expressionIssue" :timezone="timezone" :currency="currency" />
      <PriceRulesEditor
        v-else-if="mode === 'rules'" v-model="rules" :base="inheritedPrices" :currency="currency" :problem="ruleIssue" :sources="ruleSources"
      />
      <section v-if="usesClock" class="space-y-2 rounded-xl bg-gray-50 p-4 dark:bg-dark-900/50" data-testid="price-preview" aria-live="polite">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="font-medium">{{ p('rules.compareTitle') }}</h3>
          <button v-if="mode === 'rules'" type="button" class="link" :disabled="converting" data-testid="rules-to-expression" @click="convertToExpression">{{ p('rules.convert') }}</button>
        </div>
        <p class="hint">{{ quoteAt ? t('priceCatalog.rules.compareAt', { time: quoteAt.replace('T', ' ') }) : p('rules.compareNow') }}</p>
        <PriceQuoteTable v-if="preview?.compare" :rows="preview.compare" :currency="preview.currency" />
        <p v-else class="hint" data-testid="preview-note">{{ previewNote || p('rules.compareWaiting') }}</p>
      </section>
    </template>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import CatalogOverrideField from '../CatalogOverrideField.vue'
import TimePricingSection from '../channel/TimePricingSection.vue'
import { units } from '../customUpstream/customApiDraft'
import PriceExpressionField from '../priceRules/PriceExpressionField.vue'
import PriceQuoteTable from '../priceRules/PriceQuoteTable.vue'
import PriceRulesEditor from '../priceRules/PriceRulesEditor.vue'
import CatalogPricingSummary from './CatalogPricingSummary.vue'
import { rateBase, rateGroups, rateLabels } from '../priceRules/rulesDraft'
import { baseKeys, type CatalogPriceDraft } from './useCatalogPriceDraft'
import type { CatalogQuoteDraft } from './useCatalogQuoteDraft'

const props = defineProps<{ draft: CatalogPriceDraft; quote: CatalogQuoteDraft }>()
const { t, locale } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => t('priceCatalog.editorWorkspace.' + key)
const number = (value: number) => value.toLocaleString(locale.value, { maximumSignificantDigits: 12 })
const auth = useAuthStore()
const commonZones = ['Asia/Shanghai', 'Asia/Tokyo', 'Asia/Singapore', 'Europe/London', 'Europe/Berlin', 'America/New_York', 'America/Los_Angeles', 'UTC']
const { form, currency, currencyChanged, settlingInCny, fxRate, convertedRate, initialTariff, tariffEnabled, mode,
  selectedMode, fixed, timezone, expression, rules, usesClock, ruleSources, ruleIssue, expressionIssue, amounts,
  priceUnit, inheritedPrices, timePricing, timePricingEnabled } = props.draft
const { preview, previewNote, quoteAt, converting, convertToExpression } = props.quote

function enableTimePricing() {
  if (timePricingEnabled.value) tariffEnabled.value = true
}
</script>

<style scoped>
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
.link { @apply text-xs font-medium text-primary-700 hover:underline dark:text-primary-300; }
</style>
