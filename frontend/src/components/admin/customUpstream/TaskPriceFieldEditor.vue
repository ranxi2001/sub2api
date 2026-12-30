<template>
  <article class="rounded-xl border border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800" :class="{ '!border-red-400': invalid }" :data-task-price-field="field.id">
    <header class="flex min-w-0 items-center gap-2 px-3 py-2">
      <button type="button" class="flex min-w-0 flex-1 items-center gap-2 text-left" :aria-expanded="expanded" @click="expanded = !expanded">
        <Icon name="chevronDown" size="sm" class="shrink-0 text-gray-500 transition-transform" :class="{ '-rotate-90': !expanded }" aria-hidden="true" />
        <code class="min-w-0 break-all text-xs font-semibold">{{ field.key.trim() || t('taskPrices.untitledField') }}</code>
        <span class="ml-auto shrink-0 rounded-md bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-600 dark:bg-dark-700 dark:text-dark-200">{{ t(`taskPrices.types.${field.type}`) }}</span>
      </button>
      <button type="button" class="rounded p-1 text-gray-500 hover:bg-red-50 hover:text-red-700 dark:hover:bg-red-900/30 dark:hover:text-red-200" :aria-label="t('taskPrices.removeField', { key: field.key || t('taskPrices.untitledField') })" @click="emit('remove')">
        <Icon name="x" size="sm" aria-hidden="true" />
      </button>
    </header>

    <div v-show="expanded" class="space-y-3 border-t border-gray-100 p-3 dark:border-dark-700">
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="field-label">
          {{ t('taskPrices.fieldKey') }}
          <input v-model="field.key" class="input font-mono" placeholder="duration" spellcheck="false" data-testid="task-price-field-key" data-task-price-input="key" />
        </label>
        <label class="field-label">
          {{ t('taskPrices.fieldType') }}
          <select :value="field.type" class="input" data-testid="task-price-field-type" @change="changeType">
            <option v-for="type in types" :key="type" :value="type">{{ t(`taskPrices.types.${type}`) }}</option>
          </select>
        </label>
      </div>

      <label v-if="field.type === 'enum'" class="field-label">
        {{ t('taskPrices.enumValues') }}
        <textarea v-model="field.values" rows="2" class="input font-mono" spellcheck="false" placeholder="SD&#10;HD" data-task-price-input="enumValues" />
      </label>

      <div class="grid gap-3 sm:grid-cols-2">
        <label class="field-label">
          {{ t('taskPrices.requestPath') }}
          <input v-model="field.request_path" class="input font-mono" placeholder="duration" spellcheck="false" data-testid="task-price-field-request_path" data-task-price-input="source" />
        </label>
        <label class="field-label">
          {{ t('taskPrices.responsePath') }}
          <input v-model="field.response_path" class="input font-mono" placeholder="data.duration_ms" spellcheck="false" data-testid="task-price-field-response_path" />
        </label>
        <label class="field-label">
          {{ t('taskPrices.fieldDefault') }}
          <select v-if="field.type === 'boolean'" v-model="field.default" class="input" data-testid="task-price-field-default">
            <option value="">{{ t('taskPrices.none') }}</option>
            <option :value="true">{{ t('taskPrices.true') }}</option>
            <option :value="false">{{ t('taskPrices.false') }}</option>
          </select>
          <input v-else v-model="field.default" class="input font-mono" :inputmode="field.type === 'number' ? 'decimal' : 'text'" :placeholder="t('taskPrices.optional')" spellcheck="false" data-testid="task-price-field-default" :data-task-price-input="field.type === 'number' ? 'number' : 'enumDefault'" />
          <span v-if="defaultLimit !== undefined" class="block font-normal text-gray-500 dark:text-dark-300">{{ t('taskPrices.defaultLimitHint', { max: defaultLimit.toLocaleString(locale) }) }}</span>
        </label>
        <label v-if="field.type === 'number'" class="field-label">
          {{ t('taskPrices.fieldUnit') }}
          <select v-model="field.unit" class="input" data-testid="task-price-field-unit">
            <option value="">{{ t('taskPrices.none') }}</option>
            <option v-for="unit in units" :key="unit" :value="unit">{{ t(`taskPrices.units.${unit}`) }}</option>
          </select>
        </label>
      </div>

      <details :open="advanced" class="rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-900/40" data-task-price-normalization>
        <summary class="cursor-pointer font-medium text-gray-700 dark:text-dark-100">{{ t('taskPrices.normalization') }}</summary>
        <div class="mt-3 grid gap-3 sm:grid-cols-2">
          <template v-if="field.type === 'number'">
            <label class="field-label">
              {{ t('taskPrices.divisor') }}
              <input v-model="field.divide" inputmode="decimal" class="input font-mono" placeholder="1" data-testid="task-price-field-divide" data-task-price-input="divisor" />
            </label>
            <label class="field-label">
              {{ t('taskPrices.requestDivisor') }}
              <input v-model="field.request_divide" inputmode="decimal" class="input font-mono" :placeholder="field.divide || '1'" />
            </label>
            <p class="text-xs leading-5 text-gray-500 dark:text-dark-300 sm:col-span-2">{{ t('taskPrices.divisorsHint') }}</p>
            <label v-if="field.unit === 'second'" class="field-label">
              {{ t('taskPrices.maxSeconds') }}
              <input v-model="field.max_seconds" inputmode="numeric" class="input font-mono" placeholder="3600" data-task-price-input="seconds" data-testid="task-price-field-max-seconds" />
              <span class="block font-normal text-gray-500 dark:text-dark-300">{{ t('taskPrices.secondsLimitHint', { max: maxTaskPriceSeconds.toLocaleString(locale) }) }}</span>
            </label>
          </template>
          <label class="field-label">
            {{ t('taskPrices.unitLabel') }}
            <input v-model="field.unit_label" class="input" :placeholder="t('taskPrices.optional')" />
          </label>
        </div>
      </details>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TaskPriceFieldType, TaskPriceUnit } from '@/api/admin/taskPrices'
import Icon from '@/components/icons/Icon.vue'
import { maxTaskPriceSeconds, taskPriceDefaultLimit, type DraftTaskPriceField } from './taskPriceDraft'

const field = defineModel<DraftTaskPriceField>({ required: true })
const props = defineProps<{ invalid?: boolean }>()
const emit = defineEmits<{ remove: [] }>()
const { t, locale } = useI18n()
const types: TaskPriceFieldType[] = ['number', 'boolean', 'enum']
const units: TaskPriceUnit[] = ['second', 'count', 'token', 'credit']
const expanded = ref(!field.value.key)
const advanced = ref(Boolean(field.value.divide || field.value.request_divide || field.value.max_seconds || field.value.unit_label))
const defaultLimit = computed(() => {
  if (field.value.type !== 'number') return undefined
  const maxSeconds = Number(field.value.max_seconds)
  return taskPriceDefaultLimit(field.value.unit, Number.isInteger(maxSeconds) && maxSeconds > 0 && maxSeconds <= maxTaskPriceSeconds ? maxSeconds : undefined)
})

watch(() => props.invalid, invalid => {
  if (invalid) expanded.value = true
})

function changeType(event: Event) {
  const type = (event.target as HTMLSelectElement).value as TaskPriceFieldType
  if (type !== field.value.type) {
    field.value.type = type
    field.value.default = ''
  }
}
</script>

<style scoped>
.field-label { @apply block min-w-0 space-y-1 text-xs font-medium text-gray-700 dark:text-dark-200; }
.input { @apply mt-1 block w-full min-w-0 text-sm font-normal; }
</style>
