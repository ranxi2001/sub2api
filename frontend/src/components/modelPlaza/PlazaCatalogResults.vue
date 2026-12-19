<template>
  <div v-if="view === 'grid'" class="catalog-cards">
    <article
      v-for="row in rows" :key="row.entry.key" data-model-card
      class="group relative flex min-w-0 flex-col gap-4 rounded-2xl border border-gray-200 bg-white p-5 transition hover:border-primary-400 hover:shadow-md dark:border-dark-700 dark:bg-dark-800 dark:hover:border-primary-500"
    >
      <div class="flex items-start gap-3">
        <span class="grid h-10 w-10 shrink-0 place-items-center rounded-xl" :class="platformBadgeLightClass(row.entry.platform)">
          <PlatformIcon :platform="row.entry.platform as GroupPlatform" size="lg" />
        </span>
        <div class="min-w-0 flex-1">
          <h2 class="line-clamp-2 font-mono text-[15px] font-semibold leading-5 text-gray-950 [overflow-wrap:anywhere] dark:text-white" :title="row.entry.name">
            {{ row.entry.name }}
          </h2>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ platformLabel(row.entry.platform) }}</p>
        </div>
        <button type="button" class="copy-button" :aria-label="t('modelPlaza.table.copyModelId', { model: row.entry.name })" @click="copyToClipboard(row.entry.name)">
          <Icon name="copy" size="sm" />
        </button>
      </div>

      <div class="flex items-center gap-2 text-xs">
        <span class="truncate rounded-md bg-gray-100 px-2 py-1 text-gray-700 dark:bg-dark-700 dark:text-dark-200" :title="row.group">
          {{ row.group }}
        </span>
        <span v-if="row.more" class="shrink-0 font-medium text-primary-700 dark:text-primary-300">+{{ row.more }}</span>
        <span class="ml-auto shrink-0 text-gray-500 dark:text-dark-300">{{ row.billing }}</span>
      </div>
      <dl class="mt-auto grid gap-x-4 gap-y-3" :class="{ 'grid-cols-2': row.token }">
        <div v-for="price in row.prices" :key="price.label" class="min-w-0">
          <dt class="mb-1 text-xs text-gray-500 dark:text-dark-300">{{ t(price.label) }}</dt>
          <dd class="price">{{ price.value ?? '—' }} <span v-if="price.suffix" class="font-sans text-xs font-normal">{{ t(price.suffix) }}</span></dd>
        </div>
      </dl>
      <p v-if="row.minimum" class="text-xs text-amber-700 dark:text-amber-300">{{ row.minimum }}</p>
      <button
        type="button" class="flex w-full items-center justify-between gap-2 border-t border-gray-100 pt-3 text-xs font-medium text-gray-500 after:absolute after:inset-0 after:rounded-2xl hover:text-primary-700 focus-visible:after:ring-2 focus-visible:after:ring-primary-500 dark:border-dark-700 dark:text-dark-300"
        :aria-label="t('modelPlaza.catalog.open', { model: row.entry.name })" @click="emit('open', row.entry)"
      >
        <span>{{ row.unit }}</span>
        <span class="inline-flex items-center gap-1 text-primary-700 dark:text-primary-300">
          {{ t(row.more ? 'modelPlaza.catalog.compare' : 'modelPlaza.catalog.details') }}
          <Icon name="chevronRight" size="xs" class="transition group-hover:translate-x-0.5" />
        </span>
      </button>
    </article>
  </div>

  <div v-else class="overflow-x-auto rounded-2xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
    <table class="w-full min-w-[960px] text-left text-sm text-gray-700 dark:text-dark-200">
      <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900/60 dark:text-dark-300">
        <tr>
          <th>{{ t('modelPlaza.table.model') }}</th>
          <th>{{ t('modelPlaza.filters.groupLabel') }}</th>
          <th>{{ t('modelPlaza.catalog.billing') }}</th>
          <th v-for="column in tokenPriceColumns" :key="column.label" scope="col" class="min-w-24 whitespace-nowrap text-right">
            {{ t(column.label) }}
          </th>
          <th><span class="sr-only">{{ t('modelPlaza.catalog.details') }}</span></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
        <tr v-for="row in rows" :key="row.entry.key" class="hover:bg-gray-50 dark:hover:bg-dark-700/40">
          <td>
            <div class="flex items-center gap-2">
              <PlatformIcon :platform="row.entry.platform as GroupPlatform" :class="platformTextClass(row.entry.platform)" size="lg" />
              <div class="max-w-64 [overflow-wrap:anywhere]">
                <button type="button" class="text-left font-mono font-semibold hover:underline" @click="emit('open', row.entry)">
                  {{ row.entry.name }}
                </button>
                <p class="text-xs text-gray-500 dark:text-dark-300">{{ platformLabel(row.entry.platform) }}</p>
              </div>
              <button type="button" class="copy-button" :aria-label="t('modelPlaza.table.copyModelId', { model: row.entry.name })" @click="copyToClipboard(row.entry.name)">
                <Icon name="copy" size="sm" />
              </button>
            </div>
          </td>
          <td class="max-w-48 [overflow-wrap:anywhere]">{{ row.group }} <span v-if="row.more">+{{ row.more }}</span></td>
          <td class="whitespace-nowrap">
            {{ row.billing }}
            <p class="text-xs text-gray-500 dark:text-dark-300">{{ row.unit }}</p>
            <p v-if="row.minimum" class="text-xs text-amber-700 dark:text-amber-300">{{ row.minimum }}</p>
          </td>
          <template v-if="row.token">
            <td v-for="price in row.prices" :key="price.label" class="price text-right">{{ price.value ?? '—' }}</td>
          </template>
          <td v-else :colspan="tokenPriceColumns.length" class="price">
            {{ row.prices[0]?.value ?? '—' }}
            <span v-if="row.prices[0]?.suffix" class="font-sans text-xs font-normal">{{ t(row.prices[0].suffix) }}</span>
          </td>
          <td>
            <button type="button" class="whitespace-nowrap text-primary-700 hover:underline dark:text-primary-300" @click="emit('open', row.entry)">
              {{ t(row.more ? 'modelPlaza.catalog.compare' : 'modelPlaza.catalog.details') }}
            </button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { useClipboard } from '@/composables/useClipboard'
import type { GroupPlatform } from '@/types'
import { platformBadgeLightClass, platformLabel, platformTextClass } from '@/utils/platformColors'
import { formatPlazaPrice, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import { billingLabels, offerMode, summarizeOffer, tokenPriceColumns, type CatalogEntry } from './plazaCatalog'

const props = defineProps<{
  entries: CatalogEntry[]
  priceDisplay?: PlazaPriceDisplay
  view: 'grid' | 'table'
  unit: '1K' | '1M'
}>()
const emit = defineEmits<{ open: [entry: CatalogEntry] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()

const rows = computed(() => props.entries.map(entry => {
  const scale = props.unit === '1K' ? 1_000 : 1_000_000
  let offer = entry.offers[0]
  let prices = summarizeOffer(offer, scale, props.priceDisplay)
  for (let i = 1; !prices.length && i < entry.offers.length; i++) {
    const next = summarizeOffer(entry.offers[i], scale, props.priceDisplay)
    if (next.length) {
      offer = entry.offers[i]
      prices = next
    }
  }
  const mode = offerMode(offer)
  const minimum = offer.model.pricing?.image_minimum_charge
  return {
    entry,
    group: offer.group.name,
    more: entry.offers.length - 1,
    token: mode === 'token',
    billing: t(billingLabels[mode]),
    unit: !prices.length ? t('modelPlaza.detail.noPricing') : mode === 'token'
      ? t('modelPlaza.catalog.tokenUnit', { unit: props.unit }) : '',
    minimum: mode === 'token' && minimum != null && minimum > 0
      ? t('modelPlaza.currency.minimumCharge', { amount: formatPlazaPrice(minimum, 1, 'credit', props.priceDisplay) })
      : '',
    prices: mode === 'token' && !prices.length
      ? tokenPriceColumns.map(({ label }) => ({ label, value: null, suffix: '' }))
      : prices
  }
}))
</script>

<style scoped>
.catalog-cards {
  display: grid;
  gap: 1rem;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 294px), 1fr));
}
.price {
  @apply font-mono text-[13px] font-semibold text-gray-900 dark:text-dark-100;
  overflow-wrap: anywhere;
}
.copy-button {
  @apply relative z-10 shrink-0 rounded-md p-1.5 text-gray-400 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-300;
}
th, td {
  @apply px-3 py-3;
}
</style>
