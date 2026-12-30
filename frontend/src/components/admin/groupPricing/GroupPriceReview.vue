<template>
  <section data-testid="price-review" class="min-w-0 space-y-4">
    <div>
      <h3 ref="heading" tabindex="-1" class="flex flex-wrap items-center gap-2 font-semibold outline-none">
        {{ w('reviewTitle') }}
        <code class="break-all rounded-md bg-gray-100 px-2 py-1 text-sm dark:bg-dark-700">{{ model }}</code>
      </h3>
      <p class="mt-2 text-sm text-gray-600 dark:text-gray-300">{{ w('reviewHelp') }}</p>
    </div>
    <article
      v-for="item in items" :key="item.group.id" :data-testid="'price-review-' + item.group.id"
      class="overflow-hidden rounded-xl border border-gray-200 dark:border-dark-600"
    >
      <header class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-gray-100 px-4 py-2 dark:border-dark-600">
        <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <h4 class="break-all text-sm font-semibold">{{ item.group.name }}</h4>
          <span class="text-xs text-gray-600 dark:text-gray-300">{{ item.group.platform }} · #{{ item.group.id }}</span>
          <span v-if="hidden.has(item.group.id)" class="rounded-md bg-amber-50 px-2 py-1 text-xs font-medium text-amber-900 dark:bg-amber-900/40 dark:text-amber-200">{{ w('hidden') }}</span>
        </div>
        <div class="ml-auto flex gap-3 text-sm font-medium">
          <button
            type="button" data-review-edit class="min-h-9 text-primary-700 dark:text-primary-300"
            :aria-label="t('admin.groupPricing.editNamed', {group: item.group.name})" @click="emit('edit', item.row)"
          >{{ w('revise') }}</button>
          <button
            type="button" data-review-undo class="min-h-9 text-gray-700 dark:text-gray-200"
            :aria-label="t('admin.groupPricing.undoNamed', {group: item.group.name})" @click="emit('undo', item.row)"
          >{{ w('reset') }}</button>
        </div>
      </header>
      <div class="grid divide-y divide-gray-100 sm:grid-cols-2 sm:divide-x sm:divide-y-0 dark:divide-dark-600">
        <div
          v-for="side in item.sides" :key="side.label" class="min-w-0 space-y-2 px-4 py-3"
          :class="side.label === 'next' ? 'bg-primary-50/70 dark:bg-primary-950/40' : 'bg-gray-50/70 dark:bg-dark-900/40'"
        >
          <div class="flex flex-wrap items-center gap-2 text-xs">
            <span class="font-semibold" :class="side.label === 'next' ? 'text-primary-800 dark:text-primary-200' : 'text-gray-600 dark:text-gray-300'">{{ w(side.label) }}</span>
            <GroupPriceModes :mode="side.mode" />
            <span v-if="side.mode === 'token'" class="text-gray-600 dark:text-gray-300">{{ w(units[side.mode]) }}</span>
          </div>
          <p v-if="side.mode === 'inherit'" class="text-sm">{{ w(side.label === 'next' ? 'restore' : 'source') }}</p>
          <p v-else-if="!side.fields.length" class="text-sm">{{ w('noFields') }}</p>
          <dl v-else class="space-y-2 text-sm tabular-nums">
            <div v-for="field in side.fields" :key="field.id" class="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
              <dt class="text-gray-600 dark:text-gray-300">{{ w(field.label) }}</dt>
              <dd class="ml-auto min-w-0 text-right [overflow-wrap:anywhere]">
                <span class="font-semibold">{{ field.value }}</span>
                <span v-if="field.free" class="ml-1 text-xs font-medium text-amber-800 dark:text-amber-200">{{ w('free') }}</span>
                <span v-for="rate in field.rates" :key="rate.label" class="mt-0.5 block text-xs text-gray-600 dark:text-gray-300">
                  {{ rate.rate }}× · {{ t('admin.groupPricing.' + rate.label, { value: rate.value }) }}
                </span>
              </dd>
            </div>
          </dl>
        </div>
      </div>
    </article>
    <p class="text-xs text-gray-600 dark:text-gray-300">{{ w('preview') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import GroupPriceModes from './GroupPriceModes.vue'
import { amount, previewRates, reviewFields, units, type Settlement } from './groupPriceReview'
import type { PricingRow } from './useGroupPricing'

const props = defineProps<{ rows: PricingRow[]; hidden: Set<number>; model: string; currency?: Settlement }>()
const emit = defineEmits<{ edit: [row: PricingRow]; undo: [row: PricingRow] }>()
const { t } = useI18n()
const w = (key: string) => t('admin.groupPricing.' + key)
const heading = ref<HTMLElement>()
onMounted(() => heading.value?.focus())

const items = computed(() => props.rows.map(row => {
  const { draft, group } = row
  const sides = [draft.initial, draft].map((side, index) => ({
    label: index ? 'next' : 'before',
    mode: side.mode,
    fields: reviewFields(draft, side).map(id => {
      const raw = side.values[id]?.trim()
      const fallback = id === 'image_minimum_charge' ? 'noMinimum' : 'default'
      return {
        id, label: side.mode === 'token' ? id : 'amount',
        value: raw ? amount(raw, props.currency) : w(fallback),
        free: id !== 'image_minimum_charge' && !!raw && Number(raw) === 0,
        rates: previewRates(group, side, id, props.currency),
      }
    })
  }))
  return { row, group, sides }
}))
</script>
