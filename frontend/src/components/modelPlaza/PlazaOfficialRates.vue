<template>
  <section v-if="rows.length" data-plaza-official :class="compact ? 'mini' : 'full'">
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
      <h4 class="font-semibold">{{ t('modelPlaza.catalog.officialNative') }}</h4>
      <span class="currency">{{ currency }}</span>
      <span v-if="!compact || model.pricing?.billing_mode !== 'token'" class="muted">
        {{ t('modelPlaza.catalog.tokenUnit', { unit: scale === 1_000 ? '1K' : '1M' }) }}
      </span>
    </div>
    <div v-for="(row, index) in rows" :key="index" :class="compact ? 'mt-0.5' : 'mt-1.5'">
      <p v-if="row.tier" class="muted mb-1">{{ t('modelPlaza.catalog.context') }} {{ row.tier }}</p>
      <dl class="prices" :class="{ 'all-rates': !compact }">
        <div v-for="price in row.prices" :key="price.label">
          <dt class="muted">{{ t(price.label) }}</dt>
          <dd class="break-words"><PlazaPriceLines :price="price" /></dd>
        </div>
      </dl>
    </div>
    <p v-if="compact && hasTiers" class="muted mt-1">{{ t('modelPlaza.catalog.officialMoreTiers') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaModel } from '@/api/modelPlaza'
import { formatPlazaNativePrice } from '@/utils/plazaCurrency'
import PlazaPriceLines from './PlazaPriceLines.vue'
import { catalogCacheWrites, tierLabel, tokenPriceColumns, type CatalogPrice } from './plazaCatalog'

const props = defineProps<{ model: PlazaModel; scale: number; compact?: boolean }>()
const { t } = useI18n()
const currency = computed(() => props.model.official_pricing?.currency === 'CNY' ? 'CNY' : 'USD')
const hasTiers = computed(() => (props.model.official_pricing?.intervals?.length ?? 0) > 1)
const rows = computed(() => {
  const price = props.model.official_pricing
  if (!price) return []
  const intervals = [...(price.intervals ?? [])].sort((a, b) => a.min_tokens - b.min_tokens)
  const rates = props.compact ? intervals.slice(0, 1) : intervals
  const rows = intervals.length ? rates.map(row => ({ row, tier: tierLabel(row) })) : [{ row: price, tier: '' }]
  return rows.flatMap(({ row, tier }) => {
    const columns = props.compact ? tokenPriceColumns.slice(0, 2) : tokenPriceColumns
    const prices: CatalogPrice[] = columns.map(({ label, field }) => {
      const rates = field === 'cache_write_price'
        ? catalogCacheWrites(props.model.platform, row)
        : [{ price: row[field], duration: undefined }]
      const lines = rates.flatMap(({ price, duration }) => price != null && Number.isFinite(price)
        ? [{ value: formatPlazaNativePrice(price, props.scale, currency.value), qualifier: duration }]
        : [])
      return { label, lines }
    })
    const available = prices.filter(item => item.lines.length)
    return available.length ? [{ tier, prices: available }] : []
  })
})
</script>

<style scoped>
.mini, .full { @apply min-w-0 text-xs text-gray-600 dark:text-dark-200; }
.mini { @apply rounded-lg bg-gray-50/80 px-2.5 py-1.5 dark:bg-dark-900/50; }
.full { @apply rounded-xl border border-gray-200 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-900/35 sm:px-4; }
.muted { @apply text-gray-500 dark:text-dark-300; }
.currency { @apply rounded bg-white px-1.5 py-0.5 font-mono text-[10px] dark:bg-dark-700; }
.prices { @apply grid grid-cols-2 gap-x-2 gap-y-1; }
.prices > div { @apply min-w-0; }
.mini .prices > div { @apply flex flex-wrap items-baseline gap-x-1; }
@media (min-width: 600px) {
  .prices.all-rates { grid-template-columns: repeat(4, minmax(0, 1fr)); }
}
</style>
