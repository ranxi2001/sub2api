<template>
  <section class="mt-3 overflow-hidden rounded-xl border border-primary-200 dark:border-primary-800/70" data-testid="task-price-reading">
    <div class="flex flex-wrap items-start justify-between gap-2 bg-primary-50/70 px-3 py-2.5 dark:bg-primary-950/30">
      <div>
        <h5 class="text-xs font-semibold text-primary-800 dark:text-primary-200">{{ t('taskPrices.result.title') }}</h5>
        <p class="mt-0.5 text-lg font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="task-price-amount">{{ moneyText(result.amount, originalCurrency, locale) }}</p>
      </div>
      <div v-if="result.tier" class="min-w-0 text-right">
        <p class="text-[11px] text-gray-600 dark:text-dark-300">{{ t('taskPrices.result.tier') }}</p>
        <p class="break-all font-mono text-xs font-semibold" data-testid="task-price-tier">{{ result.tier }}</p>
      </div>
    </div>
    <p v-if="price != null && currency && currency !== originalCurrency" class="border-t border-primary-100 px-3 py-2 text-xs text-gray-700 dark:border-primary-900/60 dark:text-dark-200" data-testid="task-price-settlement">
      {{ t('taskPrices.result.settlement', { price: moneyText(price, currency, locale) }) }}
      <span v-if="result.settlement_rate">{{ t('taskPrices.result.exchangeRate', { rate: formatNumber(result.settlement_rate) }) }}</span>
    </p>
    <p v-if="estimateRetained" class="border-t border-amber-100 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-200" data-testid="task-price-estimate-retained">
      {{ t('taskPrices.result.estimateRetained') }}
    </p>
    <div v-if="factRows.length" class="border-t border-primary-100 px-3 py-2.5 dark:border-primary-900/60">
      <h6 class="text-xs font-semibold text-gray-800 dark:text-dark-100">{{ t('taskPrices.result.facts') }}</h6>
      <dl class="mt-1.5 grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
        <template v-for="fact in factRows" :key="fact.key">
          <dt class="break-all font-mono text-gray-600 dark:text-dark-300">{{ fact.key }}</dt>
          <dd class="break-words text-right tabular-nums" :data-testid="'task-price-fact-' + fact.key">{{ fact.text }}</dd>
        </template>
      </dl>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TaskPriceReading } from '@/api/admin/taskPrices'
import { moneyText } from './customApiText'

const props = defineProps<{ result: TaskPriceReading; price?: number | null; currency?: string; estimateRetained?: boolean }>()
const { t, locale } = useI18n()
const originalCurrency = computed(() => props.result.profile?.currency || 'USD')
const formatNumber = (number: number) => number.toLocaleString(locale.value, { maximumSignificantDigits: 10 })
const factRows = computed(() => Object.entries(props.result.facts ?? {}).map(([key, value]) => {
  const field = props.result.profile?.fields.find(item => item.key === key)
  const label = field?.unit_label || (field?.unit ? t('taskPrices.units.' + field.unit) : '')
  const text = typeof value === 'number' ? formatNumber(value) : typeof value === 'boolean' ? t(value ? 'taskPrices.true' : 'taskPrices.false') : value
  return { key, text: label ? `${text} · ${label}` : text }
}))
</script>
