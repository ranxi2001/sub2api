<template>
  <div class="group-quote flex min-w-0 items-center gap-1.5 text-xs" :class="{ 'flex-wrap': compact }">
    <label
      v-if="offers.length > 1"
      class="relative z-10 inline-flex min-h-9 min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-lg border border-gray-300 bg-white px-2.5 hover:border-primary-500 focus-within:ring-2 focus-within:ring-primary-500 dark:border-dark-500 dark:bg-dark-800"
      :title="current.group.name"
    >
      <span v-if="!compact" class="shrink-0 text-gray-600 dark:text-dark-200">{{ t('modelPlaza.catalog.offers', { count: offers.length }) }}</span>
      <span class="truncate font-medium text-gray-900 dark:text-white">{{ current.group.name }}</span>
      <span class="ml-auto shrink-0 font-semibold tabular-nums text-primary-800 dark:text-primary-300">{{ rate }}×</span>
      <Icon name="chevronDown" size="sm" class="shrink-0 text-gray-600 dark:text-dark-200" />
      <select
        data-offer-group :aria-label="t('modelPlaza.catalog.switchGroup', { model: current.model.name })"
        :value="current.group.id" class="absolute inset-0 h-full w-full cursor-pointer opacity-0"
        @change="emit('select', Number(($event.target as HTMLSelectElement).value))"
      >
        <option v-for="offer in offers" :key="offer.group.id" :value="offer.group.id">
          {{ offer.group.name }} · {{ t(billingLabel(offerMode(offer), offer.model)) }} · {{ offerRate(offer) }}×
        </option>
      </select>
    </label>
    <div v-else class="inline-flex min-h-9 min-w-0 items-center gap-1.5">
      <span v-if="!compact" class="shrink-0 text-gray-600 dark:text-dark-200">{{ t('modelPlaza.filters.groupLabel') }}</span>
      <span class="truncate font-medium text-gray-900 dark:text-white" :title="current.group.name">{{ current.group.name }}</span>
      <span class="shrink-0 tabular-nums text-primary-800 dark:text-primary-300">{{ rate }}×</span>
    </div>
    <button
      v-if="performanceEnabled" type="button" class="group-link"
      :title="performanceLabel" :aria-label="performanceLabel" @click="emit('performance')"
    >
      <Icon name="trendingUp" size="sm" />
      <span class="sr-only">{{ current.group.name }}</span>
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { billingLabel, offerMode, offerRate, type PlazaOffer } from './plazaCatalog'

const props = defineProps<{
  offers: PlazaOffer[]
  current: PlazaOffer
  performanceEnabled?: boolean
  compact?: boolean
}>()
const emit = defineEmits<{ select: [id: number]; performance: [] }>()
const { t } = useI18n()
const rate = computed(() => offerRate(props.current))
const performanceLabel = computed(() => t('modelPlaza.performance.open', { group: props.current.group.name }))
</script>

<style scoped>
.group-link {
  @apply relative z-10 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-primary-700 hover:bg-primary-50 focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-primary-300 dark:hover:bg-primary-500/10;
}
</style>
