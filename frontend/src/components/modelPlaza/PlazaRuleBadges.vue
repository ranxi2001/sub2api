<template>
  <ul v-if="badges.length" class="flex flex-wrap items-center gap-1.5 text-xs" data-plaza-rule-badges :aria-label="t('modelPlaza.rules.title')">
    <li
      v-for="badge in badges.slice(0, 2)" :key="badge.name" :title="badge.when" class="max-w-full truncate rounded-md px-2 py-0.5"
      :class="badge.active ? 'bg-emerald-50 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-200' : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200'"
    >{{ badge.name }} {{ badge.effect }} <span v-if="badge.active" class="sr-only">{{ t('modelPlaza.rules.active') }}</span></li>
    <li v-if="badges.length > 2" class="text-gray-500 dark:text-dark-300">+{{ badges.length - 2 }}</li>
  </ul>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaPriceRules } from '@/api/modelPlaza'
import { describeConditions } from '@/utils/priceRules'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import { adjustmentEffect } from './plazaCatalog'

/** The rules that the listed prices do not show: discounts, fees and special tiers. */
const props = defineProps<{ rules?: PlazaPriceRules; priceDisplay?: PlazaPriceDisplay; rate?: number }>()
const { t, locale } = useI18n()
const badges = computed(() => {
  const { tiers = [], adjustments = [] } = props.rules ?? {}
  return [
    ...adjustments.filter(rule => !rule.included || rule.fee != null).map(rule => ({ ...rule, effect: adjustmentEffect(rule, props.priceDisplay, undefined, props.rate) })),
    ...tiers.filter(tier => tier.when.some(item => item.field !== 'context')).map(tier => ({ ...tier, active: false, effect: '' }))
  ].map(rule => ({ name: rule.name, effect: rule.effect, active: rule.active, when: describeConditions(rule.when, t, locale.value) }))
    .sort((a, b) => Number(b.active ?? false) - Number(a.active ?? false))
})
</script>
