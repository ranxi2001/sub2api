<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="task-price-matrix">
    <div>
      <h4 class="font-medium text-gray-900 dark:text-white">{{ t('taskPriceMatrix.title') }}</h4>
      <p class="mt-1 text-xs text-gray-600 dark:text-dark-300">{{ t('taskPriceMatrix.intro', { currency }) }}</p>
      <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('taskPriceMatrix.draftHint') }}</p>
    </div>
    <p v-if="error" class="text-sm text-red-700 dark:text-red-300" role="alert">{{ t('taskPriceMatrix.' + error) }}</p>
    <div v-else class="space-y-3">
      <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('taskPriceMatrix.rowCount', { count: rows.length }) }}</p>
      <div v-for="(row, index) in rows" :key="row.id" class="space-y-2 rounded-md bg-gray-50 p-3 dark:bg-dark-800">
        <p class="break-words text-sm font-medium text-gray-800 dark:text-dark-100">
          {{ row.conditions.length ? row.conditions.map(c => `${c.key} = ${c.value}`).join(' · ') : t('taskPriceMatrix.allRequests') }}
        </p>
        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
          <label class="text-xs text-gray-700 dark:text-dark-200">
            {{ t('taskPriceMatrix.base', { currency }) }}
            <input v-model="prices[row.id].base" class="input mt-1 w-full" type="text" inputmode="decimal" :aria-label="t('taskPriceMatrix.baseRow', { row: index + 1, currency })" />
          </label>
          <label v-for="field in numberFields" :key="field.key" class="text-xs text-gray-700 dark:text-dark-200">
            {{ field.key }} · {{ t('taskPriceMatrix.rate', { currency, unit: unitName(field) }) }}
            <input v-model="prices[row.id].rates[field.key]" class="input mt-1 w-full" type="text" inputmode="decimal" :aria-label="t('taskPriceMatrix.rateRow', { row: index + 1, field: field.key, currency, unit: unitName(field) })" />
          </label>
        </div>
      </div>
      <button type="button" class="btn btn-secondary" data-testid="matrix-preview" @click="showPreview">{{ t('taskPriceMatrix.preview') }}</button>
      <p v-if="priceError" class="text-sm text-red-700 dark:text-red-300" role="alert">{{ t('taskPriceMatrix.price') }}</p>
      <div v-if="preview" class="space-y-2">
        <p class="text-sm text-amber-700 dark:text-amber-300">{{ t('taskPriceMatrix.confirmHint') }}</p>
        <pre class="max-h-44 overflow-auto whitespace-pre-wrap break-all rounded bg-gray-100 p-2 text-xs dark:bg-dark-900 dark:text-dark-100" data-testid="matrix-expression">{{ preview }}</pre>
        <button type="button" class="btn btn-primary" data-testid="matrix-apply" @click="apply">{{ t('taskPriceMatrix.apply') }}</button>
        <button type="button" class="btn btn-secondary ml-2" @click="preview = ''">{{ t('taskPriceMatrix.cancel') }}</button>
      </div>
    </div>
    <button v-if="canUndo" type="button" class="btn btn-secondary" data-testid="matrix-undo" @click="undo">{{ t('taskPriceMatrix.undo') }}</button>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TaskPriceField } from '@/api/admin/taskPrices'
import { buildExpression, buildRows, type MatrixPrice, type MatrixRow } from './taskPriceMatrix'

const props = withDefaults(defineProps<{ fields: TaskPriceField[]; expression: string; currency?: 'USD' | 'CNY' }>(), { currency: 'USD' })
const emit = defineEmits<{ replace: [expression: string] }>()
const { t } = useI18n()
const prices = reactive<Record<string, MatrixPrice>>({})
const rows = ref<MatrixRow[]>([])
const error = ref('')
const priceError = ref(false)
const preview = ref('')
const beforePreview = ref('')
const previous = ref('')
const applied = ref('')
const hasUndo = ref(false)
const numberFields = computed(() => props.fields.filter(field => field.type === 'number'))
const canUndo = computed(() => hasUndo.value && props.expression === applied.value)

watch(() => props.fields, fields => {
  preview.value = ''
  try {
    const next = buildRows(fields)
    for (const row of next) {
      prices[row.id] ??= { base: '', rates: {} }
      for (const field of fields.filter(item => item.type === 'number')) prices[row.id].rates[field.key] ??= ''
    }
    rows.value = next
    error.value = ''
  } catch (err) {
    error.value = err instanceof Error && err.message === 'limit' ? 'limit' : 'fields'
    rows.value = []
  }
}, { immediate: true, deep: true })
watch(prices, () => { preview.value = ''; priceError.value = false }, { deep: true, flush: 'sync' })
watch(() => props.expression, () => { preview.value = '' })

function unitName(field: TaskPriceField): string {
  return field.unit === 'token' ? t('taskPriceMatrix.millionTokens') : field.unit_label || t(`taskPriceMatrix.units.${field.unit || 'count'}`)
}
function showPreview() {
  try {
    preview.value = buildExpression(props.fields, rows.value, prices)
    beforePreview.value = props.expression
    priceError.value = false
  } catch {
    priceError.value = true
    preview.value = ''
  }
}
function apply() {
  if (!preview.value || beforePreview.value !== props.expression) return
  previous.value = props.expression
  applied.value = preview.value
  hasUndo.value = true
  emit('replace', preview.value)
  preview.value = ''
}
function undo() {
  if (!canUndo.value) return
  emit('replace', previous.value)
  hasUndo.value = false
}
</script>
