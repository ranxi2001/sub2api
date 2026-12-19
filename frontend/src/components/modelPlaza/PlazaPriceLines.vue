<template>
  <span v-if="!price?.lines.length" class="font-normal text-gray-400">—</span>
  <span v-for="(line, index) in price?.lines" :key="index" class="block leading-5">
    <span class="font-mono font-semibold tabular-nums">{{ line.value }}</span>
    <span v-if="price?.suffix" class="ml-1 text-xs font-normal">{{ t(price.suffix) }}</span>
    <span v-if="line.qualifier" class="whitespace-nowrap font-sans text-[11px] font-normal text-gray-500 dark:text-dark-300">{{ qualifier(line.qualifier) }}</span>
  </span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { CatalogPrice } from './plazaCatalog'

const props = defineProps<{ price?: CatalogPrice }>()
const { t } = useI18n()
function qualifier(value: string) {
  let label = value
  if (props.price?.label === 'modelPlaza.catalog.cacheWrite') {
    const key = value.endsWith('h') ? 'modelPlaza.catalog.hours' : 'modelPlaza.catalog.minutes'
    label = t(key, { count: value.slice(0, -1) })
  }
  return t('modelPlaza.catalog.duration', { label })
}
</script>
