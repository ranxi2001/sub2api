<template>
  <div class="divide-y divide-gray-100 dark:divide-dark-700">
    <details v-for="section in sections" :key="section.id" open class="group py-3 first:pt-0 last:pb-0">
      <summary class="flex cursor-pointer list-none items-center justify-between gap-2 text-sm font-semibold text-gray-900 dark:text-dark-100">
        {{ section.title }}
        <Icon name="chevronDown" size="sm" class="-rotate-90 text-gray-400 transition group-open:rotate-0" />
      </summary>
      <PlazaScrollArea
        slim :label="section.title" content-class="space-y-1"
        class="mt-2" :class="section.id === 'billing' ? 'billing-options' : 'max-h-60'"
      >
        <button
          v-for="option in section.options" :key="option.id" type="button"
          :aria-pressed="filters[section.id] === option.id"
          :data-filter="section.id"
          class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-sm text-gray-600 transition hover:bg-gray-100 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:text-dark-300 dark:hover:bg-dark-700 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-300"
          @click="filters[section.id] = filters[section.id] === option.id ? '' : option.id"
        >
          <PlatformIcon
            v-if="section.id === 'platform' && option.id" :platform="option.id as GroupPlatform"
            :class="platformTextClass(option.id)"
          />
          <span class="min-w-0 flex-1 [overflow-wrap:anywhere]">{{ option.label }}</span>
          <span class="text-xs tabular-nums opacity-75">{{ option.count }}</span>
        </button>
      </PlazaScrollArea>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { platformLabel, platformTextClass } from '@/utils/platformColors'
import type { GroupPlatform } from '@/types'
import PlazaScrollArea from './PlazaScrollArea.vue'
import { billingLabels, offerMode, offerRate, type CatalogEntry, type PlazaOffer, type CatalogFilters } from './plazaCatalog'

const props = defineProps<{ entries: CatalogEntry[] }>()
const filters = defineModel<CatalogFilters>({ required: true })
const { t } = useI18n()

// The same model can have several offers with the same billing mode or rate.
// Counts describe distinct models, not the number of quotes.
function section(id: keyof CatalogFilters, title: string, get: (offer: PlazaOffer) => [string, string]) {
  const options = new Map<string, { id: string; label: string; count: number }>()
  for (const entry of props.entries) {
    const seen = new Set<string>()
    for (const offer of entry.offers) {
      const [value, label] = get(offer)
      if (seen.has(value)) continue
      seen.add(value)
      const option = options.get(value) ?? { id: value, label, count: 0 }
      option.count++
      options.set(value, option)
    }
  }
  return {
    id, title,
    options: [
      { id: '', label: t('modelPlaza.filters.all'), count: props.entries.length },
      ...[...options.values()].sort((a, b) => id === 'rate' ? Number(a.id) - Number(b.id) : b.count - a.count)
    ]
  }
}

const sections = computed(() => [
  section('platform', t('modelPlaza.filters.platformLabel'), ({ model }) => [model.platform, platformLabel(model.platform)]),
  section('billing', t('modelPlaza.catalog.billing'), offer => [offerMode(offer), t(billingLabels[offerMode(offer)])]),
  section('group', t('modelPlaza.filters.groupLabel'), ({ group }) => [String(group.id), group.name]),
  section('rate', t('modelPlaza.filters.rateLabel'), offer => [String(offerRate(offer)), `${offerRate(offer)}×`])
])
</script>

<style scoped>
/* Four billing rows, including the larger touch targets on mobile. */
.billing-options { max-height: 10rem; }
@media (max-width: 639px), (pointer: coarse) {
  .billing-options { max-height: 12rem; }
  .billing-options button { min-height: 2.75rem; }
}
</style>
