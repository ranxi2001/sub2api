<template>
  <section class="space-y-3" data-testid="channel-model-mapping-editor">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <label class="input-label mb-0 text-xs">{{ t('admin.channels.form.modelMapping', 'Model Mapping') }} <NewFeatureBadge v-if="noticeUserId != null" :notice-id="NEW_FEATURE_NOTICES.channelModelMappingEditor" :user-id="noticeUserId" /></label>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.channels.form.modelMappingHint', 'Map request model names to actual model names.') }}
        </p>
      </div>
      <div class="inline-flex rounded-lg bg-gray-100 p-1 text-xs dark:bg-dark-800" role="tablist" :aria-label="t('admin.channels.form.mappingMode', 'Mapping editor mode')">
        <button
          type="button"
          data-testid="mapping-visual-mode"
          class="rounded-md px-2.5 py-1.5 font-medium transition"
          :class="mode === 'visual' ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 hover:text-gray-800 dark:text-dark-300 dark:hover:text-white'"
          :aria-selected="mode === 'visual'"
          role="tab"
          @click="mode = 'visual'"
        >{{ t('admin.channels.form.mappingVisual', 'Visual') }}</button>
        <button
          type="button"
          data-testid="mapping-json-mode"
          class="rounded-md px-2.5 py-1.5 font-medium transition"
          :class="mode === 'json' ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 hover:text-gray-800 dark:text-dark-300 dark:hover:text-white'"
          :aria-selected="mode === 'json'"
          role="tab"
          @click="enterJsonMode"
        >{{ t('admin.channels.form.mappingJson', 'JSON') }}</button>
      </div>
    </div>

    <div v-if="mode === 'visual'" class="space-y-2">
      <div v-if="rows.length === 0" class="rounded-lg border border-dashed border-gray-300 p-3 text-center text-xs text-gray-400 dark:border-dark-500">
        {{ t('admin.channels.form.noMappingRules', 'No mapping rules. Click Add to create one.') }}
      </div>
      <div v-for="row in rows" :key="row.key" class="flex items-start gap-2" :data-testid="`mapping-row-${row.key}`">
        <input
          :ref="(element) => setSourceRef(row.key, element)"
          :value="row.key"
          type="text"
          class="input flex-1 text-xs"
          :placeholder="t('admin.channels.form.mappingSource', 'Source model')"
          :aria-label="t('admin.channels.form.mappingSource', 'Source model')"
          @change="renameSource(row.key, ($event.target as HTMLInputElement).value)"
        />
        <span class="pt-2 text-xs text-gray-400" aria-hidden="true">→</span>
        <input
          :value="row.value"
          type="text"
          class="input flex-1 text-xs"
          :placeholder="t('admin.channels.form.mappingTarget', 'Target model')"
          :aria-label="t('admin.channels.form.mappingTarget', 'Target model')"
          @input="updateTarget(row.key, ($event.target as HTMLInputElement).value)"
        />
        <button
          type="button"
          class="rounded p-1.5 text-gray-400 hover:text-red-500"
          :aria-label="t('admin.channels.form.removeMapping', 'Remove mapping')"
          @click="removeRow(row.key)"
        >
          <span aria-hidden="true">×</span>
        </button>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" data-testid="mapping-add-row" class="text-xs font-medium text-primary-600 hover:text-primary-700" @click="addRow">
          + {{ t('common.add', 'Add') }}
        </button>
        <span v-if="incompleteRows" class="text-xs text-amber-600 dark:text-amber-300" role="status">
          {{ t('admin.channels.form.mappingIncomplete', { count: incompleteRows }, '{count} incomplete mapping(s) will be ignored on save.') }}
        </span>
      </div>

      <details class="rounded-lg border border-gray-200 px-3 py-2 text-xs dark:border-dark-700">
        <summary class="cursor-pointer font-medium text-gray-600 dark:text-gray-300">{{ t('admin.channels.form.mappingBatchTitle', 'Batch add mappings') }}</summary>
        <p class="mt-2 text-gray-500 dark:text-dark-400">{{ t('admin.channels.form.mappingBatchHint', 'One mapping per line, using source -> target.') }}</p>
        <textarea
          v-model="batchText"
          rows="4"
          class="input mt-2 font-mono text-xs"
          data-testid="mapping-batch-input"
          :placeholder="t('admin.channels.form.mappingBatchPlaceholder', 'gpt-4o -> gpt-4o-mini\nclaude-3 -> claude-3-5-sonnet')"
        ></textarea>
        <div class="mt-2 flex items-center justify-between gap-3">
          <p v-if="batchError" class="text-red-600 dark:text-red-300" role="alert">{{ batchError }}</p>
          <span v-else></span>
          <button type="button" data-testid="mapping-batch-apply" class="btn btn-secondary btn-sm" :disabled="!batchText.trim()" @click="applyBatch">{{ t('admin.channels.form.mappingBatchApply', 'Add mappings') }}</button>
        </div>
      </details>
    </div>

    <div v-else class="space-y-2">
      <textarea
        v-model="jsonText"
        rows="10"
        class="input font-mono text-xs"
        data-testid="mapping-json-input"
        :aria-label="t('admin.channels.form.mappingJson', 'JSON')"
        spellcheck="false"
      ></textarea>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <p v-if="jsonError" class="text-red-600 dark:text-red-300" role="alert">{{ jsonError }}</p>
        <p v-else class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.channels.form.mappingJsonHint', 'Use a JSON object with source model names as keys.') }}</p>
        <button type="button" data-testid="mapping-json-apply" class="btn btn-secondary btn-sm" @click="applyJson">{{ t('admin.channels.form.mappingJsonApply', 'Apply JSON') }}</button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

type Mapping = Record<string, string>
type EditorMode = 'visual' | 'json'

const props = withDefaults(defineProps<{
  modelValue: Mapping
  disabled?: boolean
  noticeUserId?: number | null
}>(), { disabled: false, noticeUserId: null })

const emit = defineEmits<{
  'update:modelValue': [value: Mapping]
}>()

const { t } = useI18n()
const mode = ref<EditorMode>('visual')
const jsonText = ref('')
const jsonError = ref('')
const batchText = ref('')
const batchError = ref('')
const pendingFocusKey = ref('')
const sourceRefs = new Map<string, HTMLInputElement>()

const rows = computed(() => Object.entries(props.modelValue).map(([key, value]) => ({ key, value })))
const incompleteRows = computed(() => rows.value.filter(row => !row.key.trim() || !row.value.trim()).length)

function serialize(value: Mapping): string {
  return JSON.stringify(value, null, 2)
}

watch(() => props.modelValue, value => {
  if (mode.value === 'json') jsonText.value = serialize(value)
}, { deep: true, immediate: true })

function setMapping(value: Mapping) {
  emit('update:modelValue', value)
}

function setSourceRef(key: string, element: unknown) {
  if (element instanceof HTMLInputElement) sourceRefs.set(key, element)
  else sourceRefs.delete(key)
}

async function addRow() {
  let key = 'model-1'
  let index = 1
  while (key in props.modelValue) key = `model-${++index}`
  setMapping({ ...props.modelValue, [key]: '' })
  pendingFocusKey.value = key
  await nextTick()
  sourceRefs.get(pendingFocusKey.value)?.focus()
  pendingFocusKey.value = ''
}

function removeRow(key: string) {
  const next = { ...props.modelValue }
  delete next[key]
  setMapping(next)
}

function renameSource(oldKey: string, rawValue: string) {
  const newKey = rawValue.trim()
  if (!newKey || newKey === oldKey) return
  if (newKey in props.modelValue) {
    batchError.value = t('admin.channels.form.mappingDuplicateSource', { source: newKey }, `Source model "${newKey}" already exists.`)
    return
  }
  const next: Mapping = {}
  for (const [key, value] of Object.entries(props.modelValue)) next[key === oldKey ? newKey : key] = value
  batchError.value = ''
  setMapping(next)
}

function updateTarget(key: string, value: string) {
  setMapping({ ...props.modelValue, [key]: value })
}

function enterJsonMode() {
  jsonText.value = serialize(props.modelValue)
  jsonError.value = ''
  mode.value = 'json'
}

function applyJson() {
  try {
    const parsed: unknown = JSON.parse(jsonText.value)
    if (!parsed || Array.isArray(parsed) || typeof parsed !== 'object') throw new Error('object')
    const next: Mapping = {}
    for (const [key, value] of Object.entries(parsed)) {
      if (typeof value !== 'string') throw new Error(key)
      if (key.trim()) next[key.trim()] = value.trim()
    }
    jsonError.value = ''
    setMapping(next)
    mode.value = 'visual'
  } catch {
    jsonError.value = t('admin.channels.form.mappingJsonInvalid', 'Enter a valid JSON object whose values are strings.')
  }
}

function applyBatch() {
  const next: Mapping = { ...props.modelValue }
  const seen = new Set<string>()
  const lines = batchText.value.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  for (const line of lines) {
    const match = line.match(/^(.+?)\s*(?:->|=>|\t)\s*(.+)$/)
    if (!match) {
      batchError.value = t('admin.channels.form.mappingBatchInvalid', { line }, `Invalid mapping line: ${line}`)
      return
    }
    const source = match[1].trim()
    const target = match[2].trim()
    if (!source || !target || seen.has(source) || source in next) {
      batchError.value = t('admin.channels.form.mappingDuplicateSource', { source }, `Source model "${source}" already exists.`)
      return
    }
    seen.add(source)
    next[source] = target
  }
  batchError.value = ''
  batchText.value = ''
  setMapping(next)
}
</script>
