<template>
  <span v-if="modes.length" class="flex shrink-0 flex-wrap gap-1" :title="t('admin.groupPricing.modeLabel')">
    <span v-for="item in modes" :key="item" class="whitespace-nowrap rounded-md px-2 py-0.5 text-xs font-medium" :class="badges[item]">
      {{ t('admin.groupPricing.' + item) }}
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ChannelModelPricing } from '@/api/admin/channels'
import type { PriceMode } from './groupPrice'

const props = defineProps<{ pricing?: ChannelModelPricing[]; mode?: PriceMode }>()
const { t } = useI18n()
const modes = computed(() => {
  if (props.mode) return [props.mode]
  const modelPrices = (props.pricing ?? []).filter(p => p.models.some(name => !name.toLowerCase().startsWith('deepseek-tools-')))
  return [...new Set(modelPrices.map(p => p.billing_mode || 'token'))]
})

const badges = {
  token: 'bg-blue-100 text-blue-800 dark:bg-blue-900/50 dark:text-blue-200',
  image: 'bg-teal-100 text-teal-800 dark:bg-teal-900/60 dark:text-teal-200',
  per_request: 'bg-violet-100 text-violet-800 dark:bg-violet-900/60 dark:text-violet-200',
  video: 'bg-amber-100 text-amber-900 dark:bg-amber-900/50 dark:text-amber-200',
  inherit: 'bg-gray-100 text-gray-600 dark:bg-dark-600 dark:text-gray-300',
}
</script>
