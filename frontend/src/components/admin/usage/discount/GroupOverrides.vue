<template>
  <section class="space-y-3 border-t border-gray-200 pt-4 text-sm dark:border-dark-700">
    <p class="muted">{{ t('usageDiscount.overrideNote', { cap }) }}</p>
    <p v-if="loading" role="status">{{ t('common.loading') }}</p>
    <button v-else-if="error" class="btn btn-secondary" type="button" @click="load(true)">{{ t('usageDiscount.retryGroups') }}</button>
    <template v-else>
      <div class="flex flex-wrap items-center gap-2">
        <input v-model.trim="query" type="search" class="input min-w-40 flex-1" :aria-label="t('usageDiscount.searchGroup')" :placeholder="t('usageDiscount.searchGroup')" />
        <label class="flex items-center gap-2"><input v-model="customOnly" type="checkbox" />{{ t('usageDiscount.onlyOverrides') }}</label>
        <button class="btn btn-secondary btn-sm" type="button" @click="chosen = visible.map(g => g.id)">{{ t('usageDiscount.selectResults', { count: visible.length }) }}</button>
        <button class="btn btn-secondary btn-sm" type="button" @click="chosen = groups.map(g => g.id)">{{ t('usageDiscount.selectAll', { count: groups.length }) }}</button>
      </div>
      <div v-if="chosen.length" class="flex flex-wrap items-center gap-3 rounded-lg bg-teal-50 p-3 dark:bg-teal-900/20">
        <strong>{{ t('usageDiscount.chosen', { count: chosen.length }) }}</strong>
        <label class="flex items-center gap-2">{{ t('usageDiscount.cap') }}<input ref="bulk" v-model.number="percent" class="input !w-24" type="number" required min="0" max="100" step="0.01" /></label>
        <button type="button" class="btn btn-primary btn-sm" @click="applyBatch">{{ t('usageDiscount.apply') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" @click="update(chosen)">{{ t('usageDiscount.inherit') }}</button>
        <button type="button" class="text-xs underline" @click="chosen = []">{{ t('usageDiscount.clear') }}</button>
      </div>
      <ul class="divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="g in items" :key="g.id" class="flex flex-wrap items-center gap-3 py-2 pr-1">
          <label class="flex min-w-40 flex-1 items-center gap-2 break-all">
            <input v-model="chosen" type="checkbox" :value="g.id" />
            <span class="muted">#{{ g.id }}</span>{{ g.name }}
          </label>
          <span class="muted">{{ t('usageDiscount.groupRate') }} {{ formatMultiplier(g.rate_multiplier) }}</span>
          <span class="text-xs" :class="modelValue[g.id] != null ? 'accent' : 'muted'">{{ t(modelValue[g.id] != null ? 'usageDiscount.custom' : 'usageDiscount.global') }}</span>
          <label class="flex items-center gap-1"><input type="number" min="0" max="100" step="0.01" class="input !w-24" :aria-label="`${g.name} ${t('usageDiscount.cap')}`"
            :placeholder="String(cap)" :value="modelValue[g.id] == null ? '' : modelValue[g.id] / 100" @change="editOne(g.id, $event)" />%</label>
          <button type="button" class="text-xs underline disabled:opacity-30" :disabled="modelValue[g.id] == null" @click="update([g.id])">{{ t('usageDiscount.inherit') }}</button>
        </li>
        <li v-if="!visible.length" class="muted py-4 text-center">{{ t('usageDiscount.noMatches') }}</li>
      </ul>
      <Pagination v-if="visible.length > 10" v-model:page="page" v-model:page-size="size" :total="visible.length" class="overflow-x-auto" />
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAll } from '@/api/admin/groups'
import { useDashboardRequest } from '@/composables/useDashboardRequest'
import { formatMultiplier } from '@/utils/formatters'
import Pagination from '@/components/common/Pagination.vue'
import { useDiscountPage } from './useDiscountPage'
import type { Overrides } from './discount'

const { t } = useI18n()
const props = defineProps<{ modelValue: Overrides; cap: number }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: Overrides): void }>()
const query = ref('')
const chosen = ref<number[]>([])
const customOnly = ref(false)
const percent = ref(props.cap)
const bulk = ref<HTMLInputElement>()
const { data, loading, error, load } = useDashboardRequest(signal => getAll(undefined, signal))
onMounted(() => load())
const groups = computed(() => (data.value ?? []).filter(g => g.subscription_type === 'standard' && g.status === 'active'))
const visible = computed(() => groups.value.filter(g => `#${g.id} ${g.name}`.toLowerCase().includes(query.value.toLowerCase()) &&
  (!customOnly.value || props.modelValue[g.id] != null)))
const { page, size, items } = useDiscountPage(visible)
function update(ids: number[], value?: number) {
  const next = { ...props.modelValue }
  for (const id of ids) {
    if (value === undefined) delete next[id]
    else next[id] = Math.round(value * 100)
  }
  emit('update:modelValue', next)
  if (ids === chosen.value) chosen.value = []
}
function applyBatch() {
  if (bulk.value?.reportValidity()) update(chosen.value, percent.value)
}
function editOne(id: number, event: Event) {
  const input = event.target as HTMLInputElement
  if (!input.reportValidity()) {
    input.value = props.modelValue[id] == null ? '' : String(props.modelValue[id] / 100)
    return
  }
  update([id], input.value === '' ? undefined : input.valueAsNumber)
}
</script>
