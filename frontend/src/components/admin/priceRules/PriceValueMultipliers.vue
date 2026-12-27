<template>
  <div class="space-y-3 rounded-xl border border-primary-200 bg-primary-50/40 p-3 dark:border-primary-800 dark:bg-primary-900/10" data-testid="value-multipliers">
    <p class="text-xs leading-5 text-gray-600 dark:text-dark-200">{{ r('byValue.hint') }}</p>
    <div class="flex flex-wrap gap-2">
      <select v-model="field" class="input !w-36 shrink-0" :aria-label="r('conditionField')" data-testid="by-value-field" @change="reset">
        <option v-for="name in valueFields" :key="name" :value="name">{{ r('fields.' + name) }}</option>
      </select>
      <input
        v-if="named" v-model.trim="key" class="input min-w-40 flex-1 font-mono" :aria-label="r('fields.' + field)"
        :placeholder="field === 'header' ? 'x-priority' : 'service_tier'" data-testid="by-value-key"
      />
    </div>
    <div v-for="(row, index) in rows" :key="row.id" class="flex items-center gap-2" data-testid="by-value-row">
      <select v-if="!named" v-model="row.value" class="input min-w-0 flex-1" :aria-label="r('value')" data-testid="by-value-value">
        <option value="">{{ r('byValue.choose') }}</option>
        <option v-for="choice in options" :key="choice" :value="choice">{{ choiceLabel(choice) }}</option>
      </select>
      <input v-else v-model="row.value" class="input min-w-0 flex-1" :placeholder="r('byValue.value')" :aria-label="r('value')" data-testid="by-value-value" />
      <span class="text-gray-400" aria-hidden="true">×</span>
      <input v-model="row.multiplier" type="number" min="0" max="1000" step="any" class="input !w-28 shrink-0" :placeholder="r('multiplier')" :aria-label="r('multiplier')" data-testid="by-value-multiplier" />
      <button type="button" class="flex h-9 w-8 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:text-red-600 disabled:opacity-30 dark:text-dark-300" :disabled="rows.length === 1" :aria-label="r('remove')" :title="r('remove')" @click="rows.splice(index, 1)">
        <Icon name="x" size="sm" aria-hidden="true" />
      </button>
    </div>
    <div class="flex flex-wrap items-center gap-3">
      <button v-if="rows.length < room" type="button" class="text-xs font-medium text-primary-700 hover:underline dark:text-primary-300" data-testid="by-value-more" @click="rows.push(emptyRow())">+ {{ r('byValue.more') }}</button>
      <span class="flex-1" />
      <button type="button" class="btn btn-secondary btn-sm" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="btn btn-primary btn-sm" :disabled="!ready" data-testid="by-value-add" @click="add">{{ r('byValue.add') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { efforts, serviceTiers, valueFields, type Amount, type ValueField } from './rulesDraft'

const props = defineProps<{ room: number }>()
const emit = defineEmits<{ add: [field: ValueField, key: string, rows: { value: string; multiplier: Amount }[]]; close: [] }>()
const { t } = useI18n()
const r = (key: string) => t('priceCatalog.rules.' + key)

let lastRow = 0
const emptyRow = () => ({ id: ++lastRow, value: '', multiplier: '' as Amount })
const field = ref<ValueField>('header')
const key = ref('')
const rows = ref([emptyRow()])
const named = computed(() => field.value === 'header' || field.value === 'param')
const options = computed(() => field.value === 'effort' ? efforts : serviceTiers)
const choiceLabel = (value: string) => field.value === 'service_tier' ? t('modelPlaza.rules.serviceTiers.' + value) : value
const ready = computed(() => (!named.value || key.value) && rows.value.length <= props.room && rows.value.every(row => {
  const multiplier = String(row.multiplier).trim()
  return row.value.trim() && multiplier && Number(multiplier) >= 0 && Number(multiplier) <= 1000
}))
function reset() {
  key.value = ''
  rows.value = [emptyRow()]
}
function add() {
  emit('add', field.value, key.value, rows.value.map(({ value, multiplier }) => ({ value: value.trim(), multiplier })))
  emit('close')
}
</script>
