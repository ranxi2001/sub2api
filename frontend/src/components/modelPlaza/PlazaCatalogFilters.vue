<template>
  <div class="divide-y divide-gray-100 dark:divide-dark-700">
    <section class="pb-3" :aria-label="t('modelPlaza.filters.groupLabel')">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-dark-100">{{ t('modelPlaza.filters.groupLabel') }}</h3>
      <div class="mt-2 space-y-1">
        <button
          v-for="option in groups" :key="option.id" type="button" class="filter-option" data-filter="group"
          :aria-pressed="filters.group === option.id" @click="toggle('group', option.id)"
        >
          <span class="min-w-0 flex-1 [overflow-wrap:anywhere]">{{ option.label }}</span>
          <span v-if="option.rate != null" class="shrink-0 whitespace-nowrap text-xs font-medium tabular-nums">
            <span class="sr-only">{{ t('modelPlaza.filters.rateLabel') }}</span>{{ option.rate }}×
          </span>
        </button>
      </div>
    </section>
    <details v-for="section in sections" :key="section.id" open class="group py-3 last:pb-0">
      <summary class="flex cursor-pointer list-none items-center justify-between gap-2 text-sm font-semibold text-gray-900 dark:text-dark-100">
        {{ section.title }}
        <Icon name="chevronDown" size="sm" class="-rotate-90 text-gray-400 transition group-open:rotate-0" />
      </summary>
      <PlazaScrollArea
        slim :label="section.title" content-class="space-y-1"
        class="mt-2" :class="section.id === 'billing' ? 'billing-options' : 'max-h-60'"
      >
        <button
          v-for="option in section.options" :key="option.id" type="button" class="filter-option"
          :aria-pressed="filters[section.id] === option.id"
          :data-filter="section.id"
          @click="toggle(section.id, option.id)"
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
import { billingLabels, offerMode, type CatalogEntry, type PlazaOffer, type CatalogFilters } from './plazaCatalog'

const props = defineProps<{ entries: CatalogEntry[] }>()
const filters = defineModel<CatalogFilters>({ required: true })
const { t } = useI18n()

function toggle(key: keyof CatalogFilters, value: string) {
  filters.value = { ...filters.value, [key]: filters.value[key] === value ? '' : value }
}

// Show a group once across all models. Per-image and video rates belong to
// individual offers and must not replace the group's effective multiplier.
const groups = computed(() => {
  const options = new Map<number, { id: string; label: string; rate: number }>()
  for (const entry of props.entries) {
    for (const { group } of entry.offers) {
      if (options.has(group.id)) continue
      options.set(group.id, {
        id: String(group.id), label: group.name, rate: group.user_rate_multiplier ?? group.rate_multiplier
      })
    }
  }
  return [
    { id: '', label: t('modelPlaza.filters.all'), rate: null },
    ...[...options.values()].sort((a, b) => a.rate - b.rate || a.label.localeCompare(b.label))
  ]
})

// Counts describe distinct models, not the number of quotes.
function section(id: 'platform' | 'billing', title: string, get: (offer: PlazaOffer) => [string, string]) {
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
      ...[...options.values()].sort((a, b) => b.count - a.count)
    ]
  }
}

const sections = computed(() => [
  section('platform', t('modelPlaza.filters.platformLabel'), ({ model }) => [model.platform, platformLabel(model.platform)]),
  section('billing', t('modelPlaza.catalog.billing'), offer => [offerMode(offer), t(billingLabels[offerMode(offer)])])
])
</script>

<style scoped>
.filter-option {
  @apply flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-sm text-gray-600 transition hover:bg-gray-100 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:text-dark-300 dark:hover:bg-dark-700 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-300;
}

/* Four billing rows, including the larger touch targets on mobile. */
.billing-options { max-height: 10rem; }
@media (max-width: 639px), (pointer: coarse) {
  .billing-options { max-height: 12rem; }
  .billing-options button { min-height: 2.75rem; }
}
</style>
