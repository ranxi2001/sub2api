<template>
  <section class="flex min-w-0 flex-col">
    <div class="flex items-center justify-between gap-2 px-1 text-xs text-gray-500 dark:text-gray-400">
      <h4 class="font-semibold text-gray-800 dark:text-gray-100">{{ t('admin.groupPricing.rows', {count: rows.length}) }}</h4>
      <span>{{ t('admin.groupPricing.configured', {count: rows.filter(row => row.draft.mode !== 'inherit').length}) }}</span>
    </div>
    <label class="relative my-3 block">
      <Icon name="search" size="sm" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
      <input v-model="search" type="search" class="input pl-9" :placeholder="t('admin.groupPricing.search')" :aria-label="t('admin.groupPricing.search')" />
    </label>
    <div v-if="!rows.length" class="py-10 text-center text-sm text-gray-500">
      <p>{{ t('admin.groupPricing.noMatches') }}</p>
      <button type="button" class="mt-2 text-primary-600" @click="emit('clear')">{{ t('admin.groupPricing.clear') }}</button>
    </div>
    <div class="space-y-1 overflow-y-auto overscroll-contain pb-1 md:max-h-[min(42vh,24rem)] md:pr-1">
      <button
        v-for="row in rows" :key="row.group.id"
        type="button"
        :data-testid="'group-rate-' + row.group.id"
        :aria-pressed="row.group.id === currentId"
        class="flex w-full flex-col gap-1.5 rounded-xl border px-3 py-3 text-left transition-colors focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500"
        :class="row.group.id === currentId
          ? 'border-primary-400 bg-primary-50/75 dark:border-primary-500 dark:bg-primary-950/40'
          : 'border-transparent hover:bg-gray-50 dark:hover:bg-dark-700'"
        @click="emit('pick', row)"
      >
        <span class="flex w-full items-center justify-between gap-2">
          <span class="truncate text-sm font-semibold text-gray-900 dark:text-gray-100" :title="row.group.name">{{ row.group.name }}</span>
          <GroupPriceModes :mode="row.draft.mode" />
        </span>
        <span class="flex w-full items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
          <span>{{ row.group.platform }}</span>
          <span class="tabular-nums">{{ effectiveRate(row.group, row.draft.mode) }}×</span>
          <span v-if="row.group.status === 'inactive'">{{ t('admin.groupPricing.inactive') }}</span>
          <span v-if="row.failure || pricingIssue(row.draft)" class="ml-auto text-red-600 dark:text-red-400">
            {{ t('admin.groupPricing.' + (row.failure === 'conflict' ? 'conflict' : row.failure ? 'failed' : 'reviewIssue')) }}
          </span>
          <span v-else-if="pending(row.draft)" class="ml-auto font-medium text-amber-700 dark:text-amber-400">{{ t('admin.groupPricing.unsaved') }}</span>
        </span>
        <span class="block w-full truncate text-xs tabular-nums text-gray-700 dark:text-gray-300">{{ summary(row.draft) }}</span>
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import GroupPriceModes from './GroupPriceModes.vue'
import Icon from '@/components/icons/Icon.vue'
import { effectiveRate, pending, pricingIssue, type PriceDraft } from './groupPrice'
import type { PricingRow } from './useGroupPricing'

defineProps<{ rows: PricingRow[]; currentId?: number }>()
const search = defineModel<string>('search', { required: true })
const emit = defineEmits<{ pick: [row: PricingRow]; clear: [] }>()
const { t } = useI18n()

function summary({ mode, values, rule, locked }: PriceDraft) {
  if (locked && rule) return rule.models.join(', ')
  if (mode === 'inherit') return t('admin.groupPricing.source')
  if (mode === 'token') {
    const imageOnly = !(values.input_price || values.output_price) && (values.image_input_price || values.image_output_price)
    const [input, output] = imageOnly
      ? [values.image_input_price, values.image_output_price] : [values.input_price, values.output_price]
    return t('admin.groupPricing.' + (imageOnly ? 'imageSummary' : 'tokenSummary'), {
      input: input || '—', output: output || '—',
    }) + ' / 1M'
  }
  const units = { image: 'unitImage', per_request: 'unitRequest', video: 'unitVideo' }
  return t('admin.groupPricing.' + units[mode]) + ' ' + (values[mode] || '—')
}
</script>
