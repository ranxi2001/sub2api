<template>
  <div v-if="offers.length" class="border-t border-gray-100 px-4 py-3 dark:border-dark-700 sm:px-5">
    <h3 class="mb-2 text-sm font-semibold text-gray-800 dark:text-dark-100">{{ t('modelPlaza.rules.title') }}</h3>
    <details v-for="{ model, group } in offers" :key="model.platform + ':' + model.name" class="model">
      <summary class="cursor-pointer font-mono font-medium [overflow-wrap:anywhere]">
        {{ model.profile?.display_name || model.name }}
        <span v-if="model.task_pricing?.length" class="ml-1.5 rounded bg-sky-50 px-1.5 py-0.5 font-sans text-xs text-sky-800 dark:bg-sky-500/15 dark:text-sky-200">
          {{ t('modelPlaza.taskPricing.title') }}
        </span>
      </summary>
      <div class="mt-3 space-y-3">
        <PlazaExpressionRates v-if="model.expression_pricing" :pricing="model.expression_pricing" :scale="scale"
          :rate="offerRate({ model, group })" :price-display="priceDisplay" :unit="model.price_unit" />
        <PlazaPriceRules v-if="model.price_rules" :rules="model.price_rules" :scale="scale"
          :rate="offerRate({ model, group })" :price-display="priceDisplay" :unit="model.price_unit" />
        <PlazaExpressionRates v-if="model.default_expression_pricing && model.default_price_currency" :pricing="model.default_expression_pricing"
          :scale="scale" :native="model.default_price_currency" :unit="model.default_price_unit ?? model.price_unit" />
        <PlazaPriceRules v-if="model.default_price_rules && model.default_price_currency" :rules="model.default_price_rules"
          :scale="scale" :native="model.default_price_currency" :unit="model.default_price_unit ?? model.price_unit" />
        <PlazaTaskRates v-if="model.task_pricing?.length" :prices="model.task_pricing" :price-display="priceDisplay"
          :rate="group.user_rate_multiplier ?? group.rate_multiplier" />
      </div>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelPlazaGroup } from '@/api/modelPlaza'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaExpressionRates from './PlazaExpressionRates.vue'
import PlazaPriceRules from './PlazaPriceRules.vue'
import PlazaTaskRates from './PlazaTaskRates.vue'
import { offerRate } from './plazaCatalog'

const props = defineProps<{ group: ModelPlazaGroup; priceDisplay?: PlazaPriceDisplay; tokenUnit?: '1K' | '1M' }>()
const { t } = useI18n()
const scale = computed(() => props.tokenUnit === '1K' ? 1_000 : 1_000_000)
const offers = computed(() => props.group.models
  .filter(model => model.profile?.status !== 'hidden' &&
    (model.expression_pricing || model.price_rules || model.default_expression_pricing || model.default_price_rules || model.task_pricing?.length))
  .map(model => ({ model, group: props.group })))
</script>

<style scoped>
.model { @apply my-1.5 min-w-0 rounded-lg border border-gray-200 px-3 py-2 text-sm text-gray-800 dark:border-dark-600 dark:text-dark-100; }
</style>
