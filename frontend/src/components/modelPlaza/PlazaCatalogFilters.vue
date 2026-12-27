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
    <section v-for="section in sections" :key="section.id" class="py-3 last:pb-0" :aria-label="section.title">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-dark-100">{{ section.title }}</h3>
      <div v-if="section.chips" class="mt-2 flex flex-wrap gap-1.5">
        <button
          v-for="option in section.options" :key="option.id" type="button" class="filter-chip" :data-filter="section.id"
          :aria-pressed="pressed(section.id, option.id)" @click="toggle(section.id, option.id)"
        >
          <span class="[overflow-wrap:anywhere]">{{ option.label }}</span>
          <span class="text-xs tabular-nums opacity-70">{{ option.count }}</span>
        </button>
      </div>
      <div v-else class="mt-2 space-y-1">
        <button
          v-for="option in section.options" :key="option.id" type="button" class="filter-option"
          :aria-pressed="pressed(section.id, option.id)"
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
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { platformLabel, platformTextClass } from '@/utils/platformColors'
import type { GroupPlatform } from '@/types'
import { billingLabels, type CatalogEntry } from './plazaCatalog'
import { abilities, contextSizes, countAbilities, countValues, formatTokens, modalities, type CatalogFilters, type ChoiceFilter } from './plazaFacts'
import { isPlazaAPI, plazaAPIs } from './plazaSamples'

const props = defineProps<{ entries: CatalogEntry[] }>()
const filters = defineModel<CatalogFilters>({ required: true })
const { t } = useI18n()

function pressed(key: keyof CatalogFilters, value: string) {
  return key === 'abilities' ? filters.value.abilities.includes(value) : filters.value[key] === value
}

function toggle(key: keyof CatalogFilters, value: string) {
  if (key === 'abilities') {
    const current = filters.value.abilities
    filters.value = { ...filters.value, abilities: current.includes(value) ? current.filter(item => item !== value) : [...current, value] }
  } else {
    filters.value = { ...filters.value, [key]: filters.value[key] === value ? '' : value }
  }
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

interface Section {
  id: keyof CatalogFilters
  title: string
  chips?: boolean
  options: { id: string; label: string; count: number }[]
}

// Counts describe distinct models, not the number of quotes.
function listed(id: ChoiceFilter, title: string, label: (value: string) => string): Section {
  const options = [...countValues(props.entries, id)].map(([value, count]) => ({ id: value, label: label(value), count }))
  return {
    id, title,
    options: [
      { id: '', label: t('modelPlaza.filters.all'), count: props.entries.length },
      ...options.sort((a, b) => b.count - a.count)
    ]
  }
}

function chips(id: ChoiceFilter, title: string, label: (value: string) => string, order?: readonly string[]): Section {
  let options = [...countValues(props.entries, id)].map(([value, count]) => ({ id: value, label: label(value), count }))
  options = order
    ? options.filter(option => order.includes(option.id)).sort((a, b) => order.indexOf(a.id) - order.indexOf(b.id))
    : options.sort((a, b) => b.count - a.count || a.label.localeCompare(b.label))
  return { id, title, chips: true, options }
}

// Where every platform serves one vendor, both filters would do the same.
const vendorsDiffer = computed(() => {
  const pairs = new Set(props.entries.map(entry => entry.platform + '\n' + (entry.vendor ?? '')))
  const count = (key: 'platform' | 'vendor') => new Set(props.entries.map(entry => entry[key] ?? '')).size
  return pairs.size !== count('platform') || pairs.size !== count('vendor')
})

const sections = computed(() => {
  const counts = countAbilities(props.entries)
  const vendor = chips('vendor', t('modelPlaza.facts.vendor'), value => value)
  return [
    ...(filters.value.vendor || vendor.options.length > 1 && vendorsDiffer.value ? [vendor] : []),
    listed('platform', t('modelPlaza.filters.platformLabel'), platformLabel),
    {
      id: 'abilities', title: t('modelPlaza.facts.capabilities'), chips: true,
      options: abilities.filter(value => counts.has(value)).map(value => ({ id: value, label: t('modelPlaza.facts.abilities.' + value), count: counts.get(value)! }))
    } satisfies Section,
    chips('input', t('modelPlaza.facts.input'), value => t('modelPlaza.facts.modalities.' + value), modalities),
    chips('context', t('modelPlaza.facts.context'), value => '≥' + formatTokens(Number(value)), contextSizes.map(String)),
    chips('api', t('modelPlaza.usage.api'), value => isPlazaAPI(value) ? t('modelPlaza.usage.apis.' + value) : value, plazaAPIs),
    listed('billing', t('modelPlaza.catalog.billing'), value => t(billingLabels[value as keyof typeof billingLabels])),
    chips('tag', t('modelPlaza.filters.tagLabel'), value => value)
  ].filter(section => !section.chips || section.options.length)
})
</script>

<style scoped>
.filter-option {
  @apply flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-sm text-gray-600 transition hover:bg-gray-100 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:text-dark-300 dark:hover:bg-dark-700 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-300;
}
.filter-chip {
  @apply inline-flex max-w-full items-center gap-1.5 rounded-lg border border-gray-200 px-2 py-1 text-left text-[13px] text-gray-600 transition hover:border-primary-400 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:border-dark-600 dark:text-dark-300 dark:hover:border-primary-500 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-300;
}
</style>
