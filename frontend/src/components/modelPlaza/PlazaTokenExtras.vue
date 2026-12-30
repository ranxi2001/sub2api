<template>
  <div data-token-extras class="min-w-0 space-y-1.5">
    <dl class="grid grid-cols-2 gap-x-2 gap-y-1.5 text-left">
      <div v-for="price in prices" :key="price.label" class="min-w-0">
        <dt class="text-xs text-gray-600 dark:text-dark-200">{{ t(price.label) }}</dt>
        <dd class="mt-0.5 text-[15px] text-gray-950 [overflow-wrap:anywhere] dark:text-white"><PlazaPriceLines :price="price" /></dd>
      </div>
    </dl>
    <div v-if="generated.length" data-generated-rate class="flex flex-wrap gap-x-3 gap-y-1 rounded-lg bg-sky-50 px-2 py-1.5 text-left text-xs text-sky-900 dark:bg-sky-500/10 dark:text-sky-200">
      <span class="font-semibold">{{ t('modelPlaza.catalog.whenGenerated') }}</span>
      <span v-for="price in generated" :key="price.label">
        {{ t(price.label) }} <b class="font-mono font-semibold tabular-nums">{{ price.generated }}</b>
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CatalogPrice } from './plazaCatalog'
import PlazaPriceLines from './PlazaPriceLines.vue'

const props = defineProps<{ prices: CatalogPrice[] }>()
const { t } = useI18n()
const generated = computed(() => props.prices.filter(price => price.generated))
</script>
