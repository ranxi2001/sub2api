<template>
  <div class="flex min-h-0 flex-1 flex-col">
    <div class="flex shrink-0 flex-col-reverse gap-x-4 border-b border-gray-200 px-4 dark:border-dark-700 sm:flex-row sm:items-center sm:justify-between sm:px-6">
      <div
        v-if="performanceEnabled" ref="tablist" role="tablist" :aria-label="entry.name"
        class="flex gap-5 sm:gap-7"
      >
        <button
          v-for="tab in tabs" :id="tabId(tab)" :key="tab" type="button" role="tab" :data-plaza-tab="tab"
          :aria-selected="active === tab" :tabindex="active === tab ? 0 : -1" :aria-controls="panelId(tab)"
          class="relative inline-flex h-12 flex-1 items-center justify-center gap-2 whitespace-nowrap px-1 text-sm font-medium text-gray-500 transition-colors hover:text-primary-700 aria-selected:text-primary-700 dark:text-dark-300 dark:hover:text-primary-300 dark:aria-selected:text-primary-300 sm:h-14 sm:flex-none"
          @click="select(tab)" @keydown="navigate"
        >
          <Icon :name="tab === 'prices' ? 'dollar' : 'trendingUp'" size="md" />
          {{ label(tab) }}
          <span v-if="active === tab" class="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-primary-500 dark:bg-primary-400"></span>
        </button>
      </div>
      <div
        class="flex min-w-0 items-center gap-2 text-xs font-medium text-gray-500 dark:text-dark-300 sm:text-sm"
        :class="performanceEnabled ? 'pt-3 sm:pt-0' : 'py-3'"
      >
        <PlazaModelIcon :platform="entry.platform" :icon="profile?.icon" :class="platformTextClass(entry.platform)" />
        <span class="truncate">{{ entry.offers[0]?.model.provider || platformLabel(entry.platform) }}</span>
        <span aria-hidden="true" class="text-gray-400">·</span>
        <span class="shrink-0">{{ t('modelPlaza.catalog.offers', { count: entry.offers.length }) }}</span>
      </div>
    </div>
    <div v-if="profile && (profile.description || profile.tags?.length || profile.endpoints?.length || profile.display_name || profile.status === 'preview')" class="max-h-[24dvh] shrink-0 space-y-2 overflow-y-auto border-b px-4 py-3 text-sm dark:border-dark-700 sm:px-6">
      <div v-if="profile.display_name || profile.status === 'preview'" class="flex flex-wrap items-center gap-2">
        <code v-if="profile.display_name" class="text-xs text-gray-500 dark:text-dark-300">{{ entry.name }}</code>
        <span v-if="profile.status === 'preview'" class="rounded bg-amber-50 px-2 py-0.5 text-xs text-amber-800 dark:bg-amber-500/15 dark:text-amber-200">{{ t('modelPlaza.catalog.previewStatus') }}</span>
      </div>
      <p v-if="profile.description" class="whitespace-pre-wrap text-gray-700 dark:text-dark-100">{{ profile.description }}</p>
      <div v-if="profile.tags?.length" class="flex flex-wrap gap-1.5">
        <span v-for="tag in profile.tags" :key="tag" class="rounded-md bg-gray-100 px-2 py-0.5 text-xs text-gray-700 dark:bg-dark-700 dark:text-dark-200">{{ tag }}</span>
      </div>
      <div v-if="profile.endpoints?.length" class="flex flex-wrap items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300">
        <span>{{ t('modelPlaza.catalog.supportedEndpoints') }}</span>
        <code v-for="endpoint in profile.endpoints" :key="endpoint" class="rounded-md bg-primary-50 px-2 py-1 text-primary-800 dark:bg-primary-500/10 dark:text-primary-200">{{ endpoint }}</code>
      </div>
    </div>
    <div
      v-for="tab in tabs" :id="panelId(tab)" :key="tab" class="min-h-0 flex-1" :hidden="active !== tab"
      :role="performanceEnabled ? 'tabpanel' : undefined" :aria-labelledby="performanceEnabled ? tabId(tab) : undefined"
    >
      <!-- Mount each pane only on its first visit. Keep its own scroll position and chart choices until close. -->
      <PlazaPriceComparison
        v-if="tab === 'prices' && (active === tab || visitedBoth)"
        :offers="offers" :price-display="priceDisplay" :token-unit="tokenUnit"
      />
      <PlazaScrollArea v-else-if="tab === 'status' && (active === tab || visitedBoth)" :label="label(tab)" content-class="space-y-4 py-4">
        <PlazaGroupSection
          v-for="{ group, model } in offers" :key="group.id"
          status-only :group="{ ...group, models: [model] }"
        />
      </PlazaScrollArea>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlazaModelIcon from './PlazaModelIcon.vue'
import { platformLabel, platformTextClass } from '@/utils/platformColors'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import type { CatalogEntry } from './plazaCatalog'
import PlazaScrollArea from './PlazaScrollArea.vue'
import PlazaPriceComparison from './PlazaPriceComparison.vue'
import PlazaGroupSection from './PlazaGroupSection.vue'

const props = defineProps<{
  entry: CatalogEntry
  initialGroup?: number
  priceDisplay?: PlazaPriceDisplay
  tokenUnit: '1K' | '1M'
  performanceEnabled?: boolean
}>()
type Tab = 'prices' | 'status'
const { t } = useI18n()
const profile = computed(() => props.entry.offers[0]?.model.profile)
const id = useId()
const tablist = ref<HTMLElement>()
const tabId = (tab: Tab) => `plaza-tab-${id}-${tab}`
const panelId = (tab: Tab) => `plaza-panel-${id}-${tab}`
const label = (tab: Tab) => tab === 'prices' ? t('modelPlaza.catalog.modelPrices') : t('modelPlaza.performance.title')
const tabs = computed<Tab[]>(() => props.performanceEnabled ? ['prices', 'status'] : ['prices'])
const active = ref<Tab>(props.performanceEnabled && props.initialGroup != null ? 'status' : 'prices')
const visitedBoth = ref(false)
const offers = computed(() => {
  const list = props.entry.offers
  if (props.initialGroup == null) return list
  return [...list].sort((a, b) => Number(b.group.id === props.initialGroup) - Number(a.group.id === props.initialGroup))
})

watch(() => props.performanceEnabled, enabled => {
  if (!enabled) {
    active.value = 'prices'
    visitedBoth.value = false
  }
})

function select(tab: Tab) {
  if (tab === active.value) return
  visitedBoth.value = true
  active.value = tab
}

function navigate(event: KeyboardEvent) {
  let next: Tab
  switch (event.key) {
    case 'ArrowLeft':
    case 'ArrowRight':
      next = active.value === 'prices' ? 'status' : 'prices'
      break
    case 'Home': next = 'prices'; break
    case 'End': next = 'status'; break
    default: return
  }
  event.preventDefault()
  select(next)
  tablist.value?.querySelector<HTMLButtonElement>(`[data-plaza-tab="${next}"]`)?.focus()
}
</script>
