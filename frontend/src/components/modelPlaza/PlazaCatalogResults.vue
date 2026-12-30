<template>
  <div v-if="view === 'grid'" class="catalog-cards">
    <article
      v-for="row in rows" :key="row.entry.key" data-model-card
      class="model-card group relative min-w-0 gap-2.5 rounded-2xl border border-gray-200 bg-white p-4 transition hover:border-primary-400 hover:shadow-sm dark:border-dark-700 dark:bg-dark-800 dark:hover:border-primary-500"
    >
      <div class="flex min-w-0 flex-col gap-1.5">
        <div class="flex items-start gap-2.5">
          <PlazaModelIcon badge :platform="row.entry.platform" :vendor="row.vendor" :icon="row.profile?.icon" />
          <div class="min-w-0 flex-1">
            <h2 class="line-clamp-2 font-mono text-[15px] font-semibold leading-5 text-gray-950 [overflow-wrap:anywhere] dark:text-white" :title="row.entry.name">
              {{ row.profile?.display_name || row.entry.name }}
            </h2>
            <div class="mt-0.5 flex gap-1.5 text-xs text-gray-500 dark:text-dark-300">
              <span class="max-w-full shrink-0 truncate" :title="row.vendor">{{ row.vendor || platformLabel(row.entry.platform) }}</span>
              <span v-if="row.profile?.display_name" class="truncate">· {{ row.entry.name }}</span>
            </div>
          </div>
          <button type="button" class="copy-button" :aria-label="t('modelPlaza.table.copyModelId', { model: row.entry.name })" @click="copyToClipboard(row.entry.name)">
            <Icon name="copy" size="sm" />
          </button>
        </div>
        <div v-if="row.profile?.description || row.profile?.tags?.length || row.profile?.status === 'preview'" class="space-y-1.5">
          <p v-if="row.profile.description" class="line-clamp-2 text-[13px] leading-5 text-gray-600 [overflow-wrap:anywhere] dark:text-dark-200">{{ row.profile.description }}</p>
          <div v-if="row.profile.tags?.length || row.profile.status === 'preview'" class="flex flex-wrap items-center gap-1.5 text-xs">
            <span v-if="row.profile.status === 'preview'" class="rounded-md bg-amber-50 px-2 py-0.5 text-amber-800 dark:bg-amber-500/15 dark:text-amber-200">{{ t('modelPlaza.catalog.previewStatus') }}</span>
            <span v-for="tag in row.profile.tags?.slice(0, 3)" :key="tag" :title="tag" class="max-w-full truncate rounded-md bg-gray-100 px-2 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-dark-200">{{ tag }}</span>
            <span v-if="row.profile.tags && row.profile.tags.length > 3" class="text-gray-500">+{{ row.profile.tags.length - 3 }}</span>
          </div>
        </div>
        <PlazaFactsLine :facts="row.entry.facts" />
      </div>

      <div class="flex min-w-0 flex-col gap-2">
        <PlazaOfferSelector
          :offers="row.entry.offers" :current="row.offer" :performance-enabled="performanceEnabled"
          @select="selectedGroup[row.entry.key] = $event" @performance="emit('open', row.entry, row.groupId, true)"
        />
        <div class="flex flex-wrap items-center gap-1.5 text-xs">
          <span v-if="!row.task" class="unit-badge" :class="{ 'fixed-unit': !row.token, 'formula': row.expression }">{{ row.unit || row.billing }}</span>
          <label v-if="row.tiers.length" class="price-control" :title="row.tierHint">
            <span class="shrink-0">{{ t('modelPlaza.catalog.context') }}</span>
            <select v-if="row.tiers.length > 1" data-context-tier :value="row.index"
              @change="chosen[row.key] = Number(($event.target as HTMLSelectElement).value)"
            >
              <option v-for="(label, i) in row.tiers" :key="i" :value="i">{{ label }}</option>
            </select>
            <span v-else class="truncate">{{ row.tiers[0] }}</span>
          </label>
          <label v-if="row.periods.length > 1" class="price-control time-control" :title="row.zone">
            <Icon name="clock" size="sm" class="shrink-0" />
            <select
              data-period :aria-label="t('modelPlaza.catalog.period') + ' · ' + row.zone" :value="row.periodIndex"
              @change="chosenPeriod[row.key] = Number(($event.target as HTMLSelectElement).value)"
            >
              <option v-for="(period, i) in row.periods" :key="i" :value="i">{{ period.label }}</option>
            </select>
          </label>
          <span class="ml-auto font-medium text-emerald-800 dark:text-emerald-300">{{ t('modelPlaza.catalog.sitePrice') }}<span v-if="currency"> · {{ currency }}</span></span>
        </div>
      </div>

      <div class="price-container min-w-0 space-y-2" aria-live="polite">
        <PlazaExpressionRates v-if="row.model.expression_pricing" :pricing="row.model.expression_pricing"
          :scale="scale" :unit="row.model.price_unit" :price-display="priceDisplay" :rate="row.current.rate" compact />
        <p v-else-if="row.expression" class="text-xs text-gray-600 dark:text-dark-200">{{ t('modelPlaza.catalog.ruleHint') }}</p>
        <dl v-else-if="!row.task && row.current.prices.length" class="catalog-period grid gap-x-2 gap-y-1.5" :class="{ 'token-prices': row.token }">
          <div v-for="price in row.current.prices" :key="price.label" class="min-w-0">
            <dt class="text-xs text-gray-500 dark:text-dark-300">{{ t(price.label) }}</dt>
            <dd class="price"><PlazaPriceLines :price="price" /></dd>
          </div>
        </dl>
        <PlazaTokenExtras v-if="row.current.extras.length" :prices="row.current.extras" />
        <PlazaRuleBadges :rules="row.rules" :price-display="priceDisplay" :rate="row.current.rate" />
        <p v-if="row.minimum" class="text-xs text-amber-700 dark:text-amber-300">{{ row.minimum }}</p>
        <PlazaTaskRates v-if="row.model.task_pricing?.length" :prices="row.model.task_pricing" :rate="row.taskRate" :price-display="priceDisplay" compact />
        <PlazaOfficialRates :model="row.model" :scale="scale" compact />
        <div v-if="row.profile?.endpoints?.length" class="flex min-w-0 items-center gap-1 text-xs text-gray-600 dark:text-dark-200" :title="row.profile.endpoints.join(', ')">
          <span class="shrink-0 text-gray-500 dark:text-dark-300">{{ t('modelPlaza.usage.api') }}</span>
          <span class="truncate">{{ row.profile.endpoints[0] }}</span>
          <span v-if="row.profile.endpoints.length > 1" class="shrink-0">+{{ row.profile.endpoints.length - 1 }}</span>
        </div>
      </div>

      <footer class="flex min-w-0 flex-col gap-2 border-t border-gray-100 pt-2 dark:border-dark-700">
        <PlazaBenchmarks v-if="showScores" :facts="row.entry.facts" layout="card" />
        <div class="mt-auto flex items-center justify-between gap-2" :class="{ 'measured-row': row.stats?.output_tokens_per_second != null }">
          <PlazaFactsLine compact :measured="row.stats" />
          <button
            type="button" class="ml-auto inline-flex w-full max-w-max shrink-0 items-center gap-1 text-xs font-medium text-primary-700 after:absolute after:inset-0 after:rounded-2xl focus-visible:after:ring-2 focus-visible:after:ring-primary-500 dark:text-primary-300"
            :aria-label="t('modelPlaza.catalog.open', { model: row.entry.name })" @click="emit('open', row.entry, row.groupId)"
          >
            {{ t(row.more ? 'modelPlaza.catalog.compare' : 'modelPlaza.catalog.details') }}
            <Icon name="chevronRight" size="xs" class="transition group-hover:translate-x-0.5" />
          </button>
        </div>
      </footer>
    </article>
  </div>

  <div v-else class="overflow-x-auto rounded-2xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
    <table class="w-full min-w-[960px] text-left text-sm text-gray-700 dark:text-dark-200">
      <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900/60 dark:text-dark-300">
        <tr>
          <th>{{ t('modelPlaza.table.model') }}</th>
          <th v-if="hasBenchmarks" scope="col" class="min-w-32">{{ t('modelPlaza.facts.bestScores') }}</th>
          <th>{{ t('modelPlaza.filters.groupLabel') }}</th>
          <th>{{ t('modelPlaza.catalog.billing') }}<span v-if="currency" class="block">{{ t('modelPlaza.catalog.sitePrice') }} · {{ currency }}</span></th>
          <th v-for="column in tokenPriceColumns" :key="column.label" scope="col" class="min-w-20 whitespace-nowrap text-right">
            {{ t(column.label) }}
          </th>
          <th><span class="sr-only">{{ t('modelPlaza.catalog.details') }}</span></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
        <template v-for="row in rows" :key="row.entry.key">
          <template v-for="(period, index) in row.periods" :key="index">
            <tr class="catalog-period hover:bg-gray-50 dark:hover:bg-dark-700/40">
              <td v-if="index === 0" :rowspan="row.tableRows">
                <div class="flex items-center gap-2">
                  <PlazaModelIcon :platform="row.entry.platform" :vendor="row.vendor" :icon="row.profile?.icon" />
                  <div class="w-36 [overflow-wrap:anywhere] 2xl:w-48">
                    <button type="button" class="text-left font-mono font-semibold hover:underline" @click="emit('open', row.entry, row.groupId)">
                      {{ row.profile?.display_name || row.entry.name }}
                    </button>
                    <p v-if="row.profile?.display_name" class="text-xs text-gray-500">{{ row.entry.name }}</p>
                    <p class="text-xs text-gray-500 dark:text-dark-300">{{ row.vendor || platformLabel(row.entry.platform) }}<span v-if="row.profile?.status === 'preview'" class="ml-2 text-amber-700 dark:text-amber-300">{{ t('modelPlaza.catalog.previewStatus') }}</span></p>
                    <PlazaFactsLine class="mt-1" :facts="row.entry.facts" :measured="row.stats" />
                  </div>
                  <button type="button" class="copy-button" :aria-label="t('modelPlaza.table.copyModelId', { model: row.entry.name })" @click="copyToClipboard(row.entry.name)">
                    <Icon name="copy" size="sm" />
                  </button>
                </div>
                <PlazaOfficialRates :model="row.model" :scale="scale" compact class="mt-1.5" />
              </td>
              <td v-if="index === 0 && hasBenchmarks" :rowspan="row.tableRows" data-benchmarks>
                <PlazaBenchmarks v-if="row.entry.facts?.scores?.length" :facts="row.entry.facts" layout="table" />
                <span v-else>—</span>
              </td>
              <td v-if="index === 0" :rowspan="row.tableRows" class="min-w-44 max-w-56 [overflow-wrap:anywhere]">
                <PlazaOfferSelector compact
                  :offers="row.entry.offers" :current="row.offer" :performance-enabled="performanceEnabled"
                  @select="selectedGroup[row.entry.key] = $event" @performance="emit('open', row.entry, row.groupId, true)"
                />
                <PlazaRuleBadges class="mt-1.5" :rules="row.rules" :price-display="priceDisplay" :rate="row.periods[0].rate" />
                <span v-if="!row.task && row.model.task_pricing?.length" class="mt-1 block text-xs text-sky-700 dark:text-sky-300">{{ t('modelPlaza.taskPricing.title') }}</span>
                <select
                  v-if="row.tiers.length > 1" data-context-tier :value="row.index"
                  :aria-label="t('modelPlaza.catalog.context')" :title="row.tierHint"
                  class="mt-2 block max-w-full rounded-md border border-gray-200 bg-gray-50 px-2 py-1 text-xs dark:border-dark-600 dark:bg-dark-900"
                  @change="chosen[row.key] = Number(($event.target as HTMLSelectElement).value)"
                >
                  <option v-for="(label, i) in row.tiers" :key="i" :value="i">{{ label }}</option>
                </select>
                <p v-else-if="row.tiers.length" class="mt-1 text-xs">{{ row.tiers[0] }}</p>
              </td>
              <td class="whitespace-nowrap" :rowspan="period.mixed ? 2 : 1">
                <template v-if="index === 0">
                  {{ row.billing }}
                  <p class="text-xs text-gray-500 dark:text-dark-300">{{ row.unit }}</p>
                  <p v-if="row.minimum" class="text-xs text-amber-700 dark:text-amber-300">{{ row.minimum }}</p>
                  <p v-if="row.zone" class="mt-1 text-xs">{{ row.zone }}</p>
                </template>
                <p v-if="period.label" class="text-xs text-primary-700 dark:text-primary-300">{{ period.label }}</p>
              </td>
              <td v-if="row.expression" :colspan="tokenPriceColumns.length" class="text-xs text-gray-500 dark:text-dark-200">
                <PlazaExpressionRates v-if="row.model.expression_pricing" :pricing="row.model.expression_pricing"
                  :scale="scale" :unit="row.model.price_unit" :price-display="priceDisplay" :rate="period.rate" compact />
                <span v-else>{{ t('modelPlaza.catalog.ruleHint') }}</span>
              </td>
              <td v-else-if="period.extras.length && !period.mixed" :colspan="tokenPriceColumns.length">
                <PlazaTokenExtras :prices="period.extras" />
              </td>
              <template v-else-if="row.token">
                <td v-for="price in period.prices" :key="price.label" class="price text-right"><PlazaPriceLines :price="price" /></td>
              </template>
              <td v-else :colspan="tokenPriceColumns.length" class="price">
                <PlazaTaskRates v-if="row.task" :prices="row.model.task_pricing!" :rate="row.taskRate" :price-display="priceDisplay" compact />
                <PlazaPriceLines v-else :price="period.prices[0]" />
              </td>
              <td v-if="index === 0" :rowspan="row.tableRows">
                <button type="button" class="text-left text-primary-700 hover:underline dark:text-primary-300" @click="emit('open', row.entry, row.groupId)">
                  {{ t(row.more ? 'modelPlaza.catalog.compare' : 'modelPlaza.catalog.details') }}
                </button>
              </td>
            </tr>
            <tr v-if="period.mixed">
              <td :colspan="tokenPriceColumns.length"><PlazaTokenExtras :prices="period.extras" /></td>
            </tr>
          </template>
        </template>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlazaModelIcon from './PlazaModelIcon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { platformLabel } from '@/utils/platformColors'
import PlazaOfferSelector from './PlazaOfferSelector.vue'
import PlazaTokenExtras from './PlazaTokenExtras.vue'
import { useCatalogQuotes, type CatalogResultsProps } from './useCatalogQuotes'
import PlazaBenchmarks from './PlazaBenchmarks.vue'
import PlazaFactsLine from './PlazaFactsLine.vue'
import PlazaOfficialRates from './PlazaOfficialRates.vue'
import PlazaExpressionRates from './PlazaExpressionRates.vue'
import PlazaTaskRates from './PlazaTaskRates.vue'
import PlazaPriceLines from './PlazaPriceLines.vue'
import PlazaRuleBadges from './PlazaRuleBadges.vue'
import { tokenPriceColumns, type CatalogEntry } from './plazaCatalog'

const props = defineProps<CatalogResultsProps>()
const emit = defineEmits<{ open: [entry: CatalogEntry, groupId: number, showStatus?: boolean] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const { chosen, chosenPeriod, selectedGroup, scale, currency, hasBenchmarks, rows } = useCatalogQuotes(props)
</script>

<style scoped>
.catalog-cards {
  display: grid;
  gap: 1rem;
  /* Size by available content width, including when the dashboard sidebar is open. */
  grid-template-columns: repeat(auto-fill, minmax(min(100%, max(18rem, 31%)), 1fr));
}
.price-control {
  @apply relative z-10 inline-flex h-7 min-w-0 items-center gap-1 rounded-lg bg-gray-100 px-2 text-gray-600 dark:bg-dark-700/70 dark:text-dark-200;
}
.time-control {
  @apply shrink-0 bg-primary-50 text-primary-700 dark:bg-primary-500/10 dark:text-primary-300;
}
.price-control select {
  @apply min-w-0 cursor-pointer truncate border-0 bg-transparent py-0 pl-0 text-xs font-medium text-inherit;
}
.price-control option {
  @apply bg-white text-gray-800 dark:bg-dark-800 dark:text-dark-100;
}
/* Share row heights so each quote starts on the same baseline as its neighbours. */
.model-card {
  display: flex;
  flex-direction: column;
}
.price-container {
  container-type: inline-size;
}
@supports (grid-template-rows: subgrid) {
  .model-card {
    display: grid;
    grid-row: span 4;
    grid-template-rows: subgrid;
    grid-template-columns: minmax(0, 1fr);
  }
}
.token-prices {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
@container (max-width: 17rem) {
  .token-prices { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
.catalog-cards .price {
  @apply mt-0.5 text-[15px];
}
.measured-row { @apply rounded-xl bg-teal-50 pr-2 dark:bg-teal-500/10; }
.measured-row > :first-child { @apply bg-transparent; }
.measured-row button { @apply text-teal-800 dark:text-teal-200; }
.catalog-cards .catalog-period > div:nth-child(n+3) .price {
  @apply text-[13px] text-gray-600 dark:text-dark-200;
}
.price {
  @apply text-sm text-gray-900 dark:text-dark-100;
  overflow-wrap: anywhere;
}
.unit-badge {
  @apply rounded-md bg-blue-50 px-2 py-1 font-medium text-blue-800 dark:bg-blue-500/15 dark:text-blue-200;
}
.fixed-unit { @apply bg-violet-50 text-violet-800 dark:bg-violet-500/15 dark:text-violet-200; }
.formula { @apply bg-amber-50 text-amber-800 dark:bg-amber-500/15 dark:text-amber-200; }
.copy-button {
  @apply relative z-10 shrink-0 rounded-md p-1.5 text-gray-400 hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-300;
}
td.price {
  @apply whitespace-nowrap text-[13px];
}
th, td {
  @apply px-2 py-3;
}
</style>
