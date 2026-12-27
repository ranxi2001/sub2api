<template>
  <div class="overflow-x-auto" data-testid="price-compare">
    <table class="w-full min-w-[26rem] text-xs">
      <caption class="sr-only">{{ r('compareTitle') }}</caption>
      <thead>
        <tr class="text-left text-gray-500 dark:text-dark-300">
          <th class="whitespace-nowrap py-1.5 pr-3 font-medium">{{ r('fields.context') }}</th>
          <th class="whitespace-nowrap py-1.5 pr-3 text-right font-medium">{{ r('fields.output') }}</th>
          <th class="whitespace-nowrap py-1.5 pr-3 text-right font-medium">{{ t('priceCatalog.quoteAmount') }}</th>
          <th class="py-1.5 font-medium">{{ r('matched') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="row.context" class="border-t border-gray-100 dark:border-dark-700">
          <td class="py-1.5 pr-3 tabular-nums">{{ shortCount(row.context, locale) }}</td>
          <td class="py-1.5 pr-3 text-right tabular-nums">{{ shortCount(row.output, locale) }}</td>
          <td class="py-1.5 pr-3 whitespace-nowrap text-right font-medium tabular-nums">{{ currency }} {{ row.amount.toLocaleString(locale, { maximumSignificantDigits: 6 }) }}</td>
          <td class="py-1.5 text-gray-600 dark:text-dark-200">{{ row.matched?.join(' + ') || r('basePrice') }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PriceQuoteRow } from '@/api/admin/priceCatalog'
import { shortCount } from '@/utils/priceRules'

defineProps<{ rows: PriceQuoteRow[]; currency: string }>()
const { t, locale } = useI18n()
const r = (key: string) => t('priceCatalog.rules.' + key)
</script>
