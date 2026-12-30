<template>
  <section v-if="prices.length" class="min-w-0 space-y-2 text-xs" data-plaza-task-pricing>
    <h4 class="font-semibold text-sky-900 dark:text-sky-200">{{ t('modelPlaza.taskPricing.title') }}</h4>
    <div v-for="(price, index) in rows" :key="index" class="task">
      <div class="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
        <span class="font-medium [overflow-wrap:anywhere]">{{ price.name }}</span>
        <div v-if="price.estimate" class="flex flex-wrap items-baseline gap-1">
          <span class="muted">{{ t('modelPlaza.taskPricing.estimate') }}</span>
          <span class="font-mono text-sm font-semibold tabular-nums text-sky-900 dark:text-sky-200">{{ estimate(price) }}</span>
          <span class="muted">{{ t('modelPlaza.table.perUnitRequest') }}</span>
        </div>
        <span v-else class="muted">{{ t('modelPlaza.taskPricing.usageBased') }}</span>
      </div>
      <template v-if="!compact">
        <div class="muted flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
          <span>{{ t('modelPlaza.taskPricing.original', { currency: price.currency }) }}<template v-if="price.estimate"> · {{ formatPlazaNativePrice(price.estimate.amount, 1, price.currency) }}</template></span>
          <span v-if="price.estimate?.tier">{{ price.estimate.tier }}</span>
          <span v-if="settlement && price.currency !== settlement.currency && price.settlement_rate != null">
            {{ t('modelPlaza.taskPricing.exchange', { from: price.currency, rate: price.settlement_rate, to: settlement.currency }) }}
          </span>
          <span>{{ t('modelPlaza.taskPricing.groupRate', { rate }) }}</span>
        </div>
        <details class="mt-1">
          <summary class="cursor-pointer font-medium text-sky-800 dark:text-sky-200">{{ t('modelPlaza.taskPricing.formula') }}</summary>
          <pre class="mt-2 whitespace-pre-wrap rounded-md bg-white p-2 font-mono text-[12px] [overflow-wrap:anywhere] dark:bg-dark-900"><code>{{ price.expression }}</code></pre>
          <dl v-if="price.fields.length" class="mt-2 grid gap-1.5 sm:grid-cols-2">
            <div v-for="field in price.fields" :key="field.key" class="min-w-0 rounded-md bg-white px-2 py-1 [overflow-wrap:anywhere] dark:bg-dark-900">
              <dt><code class="font-semibold">{{ field.key }}</code> · <span class="muted">{{ unit(field) }}</span></dt>
              <dd v-if="field.values?.length" class="muted">{{ field.values.join(' / ') }}</dd>
              <dd v-if="sample(price, field) != null" class="muted">{{ t('modelPlaza.taskPricing.exampleFact', { value: fact(sample(price, field)!) }) }}</dd>
            </div>
          </dl>
        </details>
      </template>
    </div>
    <p v-if="compact && prices.length > rows.length" class="muted">{{ t('modelPlaza.taskPricing.more', { count: prices.length - rows.length }) }}</p>
    <p v-if="!compact" class="muted leading-relaxed">{{ t('modelPlaza.taskPricing.hint') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaTaskPricing } from '@/api/modelPlaza'
import { formatPlazaNativePrice, formatPlazaPrice, type PlazaPriceDisplay } from '@/utils/plazaCurrency'

const props = defineProps<{ prices: PlazaTaskPricing[]; priceDisplay?: PlazaPriceDisplay; rate: number; compact?: boolean }>()
const { t } = useI18n()
const rows = computed(() => props.compact ? props.prices.slice(0, 2) : props.prices)
const settlement = computed(() => props.priceDisplay?.settlement)
type Field = PlazaTaskPricing['fields'][number]
function estimate(price: PlazaTaskPricing) {
  if (!price.estimate) return ''
  const amount = price.estimate.amount * props.rate
  if (settlement.value) {
    const rate = price.settlement_rate ?? (price.currency === settlement.value.currency ? 1 : undefined)
    return rate == null ? formatPlazaNativePrice(amount, 1, price.currency) : formatPlazaNativePrice(amount * rate, 1, settlement.value.currency)
  }
  return props.priceDisplay && price.settlement_rate != null
    ? formatPlazaPrice(amount * price.settlement_rate, 1, 'credit', props.priceDisplay)
    : formatPlazaNativePrice(amount, 1, price.currency)
}
const unit = (field: Field) => field.unit_label || t('modelPlaza.taskPricing.units.' + (field.unit ?? field.type))
const sample = (price: PlazaTaskPricing, field: Field) => price.estimate?.facts?.[field.key] ?? field.default
const fact = (value: number | string | boolean) => typeof value === 'boolean' ? t('modelPlaza.taskPricing.' + value) : value
</script>

<style scoped>
.task { @apply min-w-0 space-y-1 rounded-lg border border-sky-100 bg-sky-50/60 px-2.5 py-2 text-gray-800 dark:border-sky-500/20 dark:bg-sky-500/10 dark:text-dark-100; }
.muted { @apply text-gray-600 dark:text-dark-200; }
</style>
