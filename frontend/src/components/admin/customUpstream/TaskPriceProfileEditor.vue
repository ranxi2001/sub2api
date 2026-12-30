<template>
  <div class="space-y-5">
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <h4 class="font-semibold text-gray-900 dark:text-white">{{ t(profile.scope === 'default' ? 'taskPrices.defaultProfile' : 'taskPrices.modelProfile') }}</h4>
        <p class="mt-1 text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t(profile.scope === 'default' ? 'taskPrices.defaultHint' : 'taskPrices.modelHint') }}</p>
      </div>
      <button type="button" class="shrink-0 rounded-md px-2 py-1 text-xs font-medium text-red-700 hover:bg-red-50 dark:text-red-300 dark:hover:bg-red-900/30" data-testid="task-price-remove-profile" @click="emit('remove')">{{ t('taskPrices.removeProfile') }}</button>
    </div>

    <div class="grid gap-3" :class="{ 'sm:grid-cols-[1fr_8.5rem]': profile.scope === 'models' }">
      <label v-if="profile.scope === 'models'" class="field-label">
        {{ t('taskPrices.models') }}
        <textarea v-model="profile.models" rows="2" class="input font-mono" placeholder="video-v2&#10;video-v2-fast" spellcheck="false" data-testid="task-price-models" data-task-price-input="models" />
      </label>
      <label class="field-label max-w-48">
        {{ t('taskPrices.currency') }}
        <select v-model="profile.currency" class="input" data-testid="task-price-currency">
          <option value="USD">USD</option>
          <option value="CNY">CNY</option>
        </select>
      </label>
    </div>

    <section class="space-y-2">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h5 class="font-semibold text-gray-900 dark:text-white">{{ t('taskPrices.schema') }}</h5>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="profile.fields.length >= maxTaskPriceFields" data-testid="task-price-add-field" @click="profile.fields.push(draftTaskPriceField())">
          <Icon name="plus" size="sm" aria-hidden="true" /> {{ t('taskPrices.addField') }}
        </button>
      </div>
      <p v-if="!profile.fields.length" class="text-xs text-gray-600 dark:text-dark-300">{{ t('taskPrices.fixedHint') }}</p>
      <p v-else class="text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t('taskPrices.schemaHint') }}</p>
      <TaskPriceFieldEditor v-for="(field, index) in profile.fields" :key="field.id" v-model="profile.fields[index]" :invalid="invalidField === field.id" @remove="profile.fields.splice(index, 1)" />
    </section>

    <section class="space-y-2">
      <label class="field-label">
        {{ t('taskPrices.expression') }}
        <textarea ref="expressionInput" v-model="profile.expression" rows="4" class="input resize-y bg-gray-50 font-mono dark:bg-dark-900/50" placeholder='tier("standard", 0.08)' spellcheck="false" data-testid="task-price-expression" data-task-price-input="expression" />
      </label>
      <p class="text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t('taskPrices.expressionHint', { currency: profile.currency }) }}</p>
      <div v-if="referenceKeys.length" class="flex flex-wrap gap-1.5" :aria-label="t('taskPrices.insertField')">
        <button v-for="key in referenceKeys" :key="key" type="button" class="rounded-md border border-primary-200 bg-primary-50 px-1.5 py-0.5 font-mono text-xs text-primary-800 hover:border-primary-400 dark:border-primary-800 dark:bg-primary-950/30 dark:text-primary-200" :aria-label="t('taskPrices.insertNamedField', { key })" @click="insertField(key)">
          u({{ JSON.stringify(key) }})
        </button>
      </div>
      <button type="button" class="flex w-full items-center justify-between gap-2 rounded-lg border border-gray-200 px-3 py-2 text-left text-xs font-medium hover:border-primary-400 dark:border-dark-600 dark:hover:border-primary-500" :aria-expanded="matrixOpen" :aria-controls="matrixId" data-testid="task-price-matrix-toggle" @click="toggleMatrix">
        <span class="flex items-center gap-2"><Icon name="calculator" size="sm" aria-hidden="true" />{{ t('taskPrices.showMatrix') }}</span>
        <Icon name="chevronDown" size="sm" :class="{ 'rotate-180': matrixOpen }" aria-hidden="true" />
      </button>
      <TaskPriceMatrix v-if="matrixVisited" v-show="matrixOpen" :id="matrixId" :fields="matrixFields" :expression="profile.expression" :currency="profile.currency" @replace="profile.expression = $event" />
    </section>
    <div class="flex flex-wrap items-start gap-2 rounded-lg bg-gray-50 px-3 py-2.5 dark:bg-dark-900/50 sm:flex-nowrap">
      <Icon name="beaker" size="sm" class="shrink-0 text-primary-700 dark:text-primary-300" aria-hidden="true" />
      <p class="min-w-0 flex-1 text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t('taskPrices.trialHint') }}</p>
      <button type="button" class="shrink-0 text-xs font-semibold text-primary-700 hover:underline dark:text-primary-300" @click="emit('sample')">{{ t('taskPrices.goToTrial') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TaskPriceField } from '@/api/admin/taskPrices'
import Icon from '@/components/icons/Icon.vue'
import TaskPriceFieldEditor from './TaskPriceFieldEditor.vue'
import TaskPriceMatrix from './TaskPriceMatrix.vue'
import { draftTaskPriceField, maxTaskPriceFields, taskPriceChoices, type DraftTaskPriceProfile } from './taskPriceDraft'

const profile = defineModel<DraftTaskPriceProfile>({ required: true })
defineProps<{ invalidField?: number }>()
const emit = defineEmits<{ remove: []; sample: [] }>()
const { t } = useI18n()
const matrixId = useId()
const matrixOpen = ref(false)
const matrixVisited = ref(false)
const expressionInput = ref<HTMLTextAreaElement>()
const matrixFields = computed<TaskPriceField[]>(() => profile.value.fields.map(field => ({
  key: field.key.trim(), type: field.type, unit: field.unit || undefined,
  unit_label: field.unit_label.trim() || undefined, values: field.type === 'enum' ? taskPriceChoices(field.values) : undefined
})))
const referenceKeys = computed(() => [...new Set(matrixFields.value.map(field => field.key).filter(Boolean))])

function toggleMatrix() {
  matrixOpen.value = !matrixOpen.value
  matrixVisited.value = true
}

async function insertField(key: string) {
  const input = expressionInput.value
  if (!input) return
  const start = input.selectionStart
  const end = input.selectionEnd
  const snippet = `u(${JSON.stringify(key)})`
  profile.value.expression = profile.value.expression.slice(0, start) + snippet + profile.value.expression.slice(end)
  await nextTick()
  input.focus()
  input.setSelectionRange(start + snippet.length, start + snippet.length)
}
</script>

<style scoped>
.field-label { @apply block min-w-0 space-y-1 text-xs font-medium text-gray-700 dark:text-dark-200; }
.input { @apply mt-1 block w-full min-w-0 text-sm font-normal; }
</style>
