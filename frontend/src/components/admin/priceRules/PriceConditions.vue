<template>
  <div class="space-y-2" data-testid="price-conditions">
    <div v-for="(condition, index) in conditions" :key="condition.id" class="flex items-start gap-2" data-testid="price-condition">
      <span class="w-8 shrink-0 pt-2.5 text-xs text-gray-500 dark:text-dark-300">{{ r(index ? 'andLabel' : 'whenLabel') }}</span>
      <div class="flex min-w-0 flex-1 flex-wrap items-start gap-2">
        <select
          :value="condition.field" class="input !w-36 shrink-0" :aria-label="r('conditionField')" data-testid="condition-field"
          @change="changeField(index, ($event.target as HTMLSelectElement).value as ConditionField)"
        >
          <option v-for="field in fields" :key="field" :value="field">{{ r('fields.' + field) }}</option>
        </select>

        <template v-if="condition.field === 'context' || condition.field === 'output'">
          <select v-model="condition.op" class="input !w-16 shrink-0" :aria-label="r('comparison')" data-testid="condition-op">
            <option v-for="(sign, op) in comparisons" :key="op" :value="op">{{ sign }}</option>
          </select>
          <div class="min-w-32 flex-1">
            <input v-model="condition.value" type="number" min="0" step="1" class="input w-full" :aria-label="r('tokenCount')" placeholder="200000" data-testid="condition-value" />
            <span v-if="Number(condition.value) >= 1000" class="note">{{ shortCount(Number(condition.value), locale) }} Token</span>
          </div>
        </template>

        <div v-else-if="condition.field === 'time' || condition.field === 'date'" class="min-w-56 flex-1">
          <div class="flex items-center gap-2">
            <input v-model="condition.from" :type="condition.field" class="input min-w-0 flex-1 !px-2.5" :aria-label="r('from')" data-testid="condition-from" />
            <span class="text-gray-400">–</span>
            <input v-model="condition.to" :type="condition.field" class="input min-w-0 flex-1 !px-2.5" :aria-label="r('to')" data-testid="condition-to" />
          </div>
          <span v-if="condition.field === 'date'" class="note">{{ r('dateNote') }}</span>
          <span v-else-if="condition.from && condition.to && condition.from > condition.to" class="note">{{ r('overnight') }}</span>
        </div>

        <div v-else-if="choices[condition.field]" class="flex min-w-56 flex-1 flex-wrap gap-1.5 pt-1" role="group" :aria-label="r('fields.' + condition.field)">
          <button
            v-for="choice in choices[condition.field]" :key="choice.value" type="button" :aria-pressed="condition.values.includes(choice.value)"
            class="choice" :data-testid="'choice-' + choice.value" @click="toggle(condition, choice.value)"
          >{{ choice.label }}</button>
        </div>

        <template v-else>
          <div class="min-w-40 flex-1">
            <input
              v-model.trim="condition.key" class="input w-full font-mono" :list="condition.field === 'param' ? listId : undefined"
              :placeholder="condition.field === 'param' ? 'thinking.type' : 'x-plan'" :aria-label="r('fields.' + condition.field)" data-testid="condition-key"
            />
            <span v-if="condition.field === 'header' && !limited" class="note">{{ r('headerNote') }}</span>
          </div>
          <select v-model="condition.op" class="input !w-28 shrink-0" :aria-label="r('comparison')" data-testid="condition-op">
            <option v-for="op in textOps" :key="op" :value="op">{{ comparisons[op] ?? r('ops.' + op) }}</option>
          </select>
          <div v-if="condition.op !== 'exists' && condition.op !== 'missing'" class="min-w-32 flex-1">
            <input v-if="comparisons[condition.op]" v-model="condition.value" type="number" step="any" class="input w-full" :aria-label="r('value')" data-testid="condition-value" />
            <input v-else v-model="condition.text" class="input w-full" :placeholder="r('valuesHint')" :aria-label="r('value')" data-testid="condition-text" />
          </div>
        </template>
      </div>
      <button type="button" class="remove" :aria-label="r('removeCondition')" :title="r('removeCondition')" @click="conditions.splice(index, 1)">
        <Icon name="x" size="sm" aria-hidden="true" />
      </button>
    </div>
    <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-300">
      <span v-if="!conditions.length">{{ r(required ? 'needsCondition' : 'alwaysNote') }}</span>
      <button v-if="conditions.length < 8" type="button" class="font-medium text-primary-700 hover:underline dark:text-primary-300" data-testid="add-condition" @click="conditions.push(draftCondition(newField))">
        + {{ r('addCondition') }}
      </button>
    </div>
    <datalist :id="listId"><option v-for="path in commonParams" :key="path" :value="path" /></datalist>
  </div>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { comparisons, shortCount, weekdays } from '@/utils/priceRules'
import { conditionFields, draftCondition, efforts, serviceTiers, textOps, type ConditionField, type DraftCondition } from './rulesDraft'

const conditions = defineModel<DraftCondition[]>({ required: true })
const props = defineProps<{
  required?: boolean
  /** Only these kinds of conditions, the usual one first. */
  only?: readonly ConditionField[]
}>()
const limited = computed(() => !!props.only)
const fields = computed(() => props.only ?? conditionFields)
const newField = computed<ConditionField>(() => props.only?.[0] ?? (props.required && !conditions.value.length ? 'context' : 'time'))
const { t, locale } = useI18n()
const r = (key: string) => t('priceCatalog.rules.' + key)
const listId = useId()
const commonParams = [
  'thinking.type', 'thinking.budget_tokens', 'reasoning.effort', 'reasoning_effort', 'tools.*.type', 'stream', 'service_tier',
  'generationConfig.thinkingConfig.thinkingBudget', 'size', 'quality', 'n', 'resolution', 'duration', 'generate_audio', 'content.*.type'
]
const choices = computed<Partial<Record<ConditionField, { value: string; label: string }[]>>>(() => ({
  weekday: weekdays.map(value => ({ value, label: t('modelPlaza.rules.days.' + value) })),
  service_tier: serviceTiers.map(value => ({ value, label: t('modelPlaza.rules.serviceTiers.' + value) })),
  effort: efforts.map(value => ({ value, label: value }))
}))
function changeField(index: number, field: ConditionField) {
  conditions.value.splice(index, 1, { ...draftCondition(field), id: conditions.value[index].id })
}
function toggle(condition: DraftCondition, value: string) {
  condition.values = condition.values.includes(value) ? condition.values.filter(item => item !== value) : [...condition.values, value]
}
</script>

<style scoped>
.note { @apply mt-1 block text-xs text-gray-500 dark:text-dark-300; }
.choice { @apply rounded-lg border border-gray-200 px-2.5 py-1 text-xs transition hover:border-primary-400 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:border-dark-600 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-200; }
.remove { @apply mt-1 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-gray-400 hover:bg-gray-100 hover:text-red-600 dark:hover:bg-dark-700; }
</style>
