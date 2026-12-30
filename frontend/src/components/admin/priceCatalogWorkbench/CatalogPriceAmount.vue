<template>
  <span v-if="amount == null" class="text-gray-400">—</span>
  <template v-else>
    <span v-if="showOriginal" class="whitespace-nowrap font-medium text-gray-900 dark:text-white">
      {{ money(amount, currency) }}
    </span>
    <span v-if="showSettlement" class="block whitespace-nowrap" :class="showOriginal ? 'mt-0.5 text-xs text-primary-700 dark:text-primary-300' : 'font-medium text-gray-900 dark:text-white'">
      {{ converted === undefined ? '—' : money(converted, settlement!.currency) }}
    </span>
  </template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BillingCurrency, SettlementSettings } from '@/api/admin/settlementSettings'
import { settlementPrice } from './catalogWorkspace'

const props = defineProps<{
  amount?: number
  currency: BillingCurrency
  settlement?: SettlementSettings
  display: 'both' | 'original' | 'settlement'
}>()
const { locale } = useI18n()
const converted = computed(() => props.amount === undefined ? undefined : settlementPrice(props.amount, props.currency, props.settlement))
const showOriginal = computed(() => props.display !== 'settlement' || !props.settlement)
const showSettlement = computed(() => props.display === 'settlement'
  ? Boolean(props.settlement)
  : props.display === 'both' && props.settlement?.currency !== props.currency && converted.value !== undefined)
const money = (amount: number, currency: BillingCurrency) =>
  currency + ' ' + amount.toLocaleString(locale.value, { maximumSignificantDigits: 12 })
</script>
