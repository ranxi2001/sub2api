<template>
  <section ref="editor" class="min-w-0 space-y-3" :aria-label="group.name">
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div class="min-w-0">
        <h4 class="break-words text-base font-semibold text-gray-900 dark:text-gray-100">{{ group.name }}</h4>
        <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-600 dark:text-gray-300">
          <span>{{ group.platform }} · #{{ group.id }}</span>
          <span>{{ w('rate') }} {{ group.rate_multiplier }}×</span>
          <span v-if="group.image_rate_independent">{{ w('imageRate') }} {{ group.image_rate_multiplier }}×</span>
          <span v-if="group.video_rate_independent">{{ w('videoRate') }} {{ group.video_rate_multiplier }}×</span>
        </div>
      </div>
      <div class="flex items-center gap-3">
        <button v-if="pending(draft)" type="button" class="text-sm font-medium text-amber-700 dark:text-amber-400" @click="emit('reset')">{{ w('reset') }}</button>
        <button type="button" data-testid="group-full-edit" :disabled="hasEdits" class="text-sm font-medium text-primary-700 disabled:opacity-50 dark:text-primary-400" @click="emit('full')">
          {{ w('groupForm') }} →
        </button>
      </div>
    </div>
    <div v-if="row.failure" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950/30 dark:text-red-300">
      {{ w(row.failure === 'conflict' ? 'stale' : 'saveError') }}
      <button v-if="row.failure === 'conflict'" type="button" class="ml-1 underline" @click="emit('reload')">{{ w('reload') }}</button>
    </div>
    <div v-if="draft.locked" class="space-y-3 rounded-xl border border-gray-200 p-4 text-sm dark:border-dark-600">
      <template v-if="draft.rule">
        <p class="font-semibold">{{ w('matches') }} · {{ w(draft.mode) }}</p>
        <p class="break-all font-mono">{{ draft.rule.models.join(', ') }}</p>
      </template>
      <p>{{ w(draft.locked === 'sharedPattern' ? 'wildcardHint' : draft.locked === 'tagFallback' ? 'taggedHint' : 'advancedHint') }}</p>
    </div>
    <template v-else>
      <div>
        <div class="mb-2 flex items-center justify-between gap-2 text-sm">
          <span class="font-medium">{{ w('modeLabel') }}</span>
          <button v-if="draft.rule && draft.mode !== 'inherit'" type="button" class="text-xs font-medium text-primary-700 dark:text-primary-400" @click="setMode('inherit')">
            {{ w('restore') }}
          </button>
        </div>
        <div class="grid grid-cols-2 gap-1 rounded-xl bg-gray-100 p-1 sm:grid-cols-4 dark:bg-dark-900" role="group" :aria-label="w('modeLabel')">
          <button
            v-for="method in methods" :key="method" type="button" :aria-pressed="method === draft.mode" :data-testid="'rate-mode-' + method"
            class="rounded-lg px-2 py-2 text-sm font-medium transition-colors focus-visible:ring-2 focus-visible:ring-primary-500"
            :class="method === draft.mode
              ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300'
              : 'text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-200'"
            @click="setMode(method)"
          >{{ w(method) }}</button>
        </div>
      </div>
      <p v-if="draft.mode === 'inherit'" class="rounded-xl bg-gray-50 p-4 text-sm text-gray-600 dark:bg-dark-900 dark:text-gray-300">
        {{ w(draft.rule ? 'restoreHint' : 'sourceHint') }}
      </p>
      <template v-else>
        <div class="space-y-3">
          <div class="text-sm font-medium">{{ t('admin.groupPricing.units', {unit: w(units[draft.mode])}) }} · {{ currency || w('settlement') }}</div>
          <div v-if="draft.mode === 'token'" class="grid grid-cols-2 gap-3">
            <label v-for="field in primaryFields" :key="field" class="min-w-0">
              <span class="input-label">{{ w(field) }}</span>
              <input v-bind="attrs(field)" @input="write(field, $event)" />
              <span v-if="error(field)" :id="errorId(field)" role="alert" class="mt-1 block text-xs text-red-700 dark:text-red-300">{{ w(error(field)) }}</span>
              <span v-for="line in preview(field)" :key="line" class="mt-1 block break-words text-xs tabular-nums text-primary-700 dark:text-primary-300">{{ line }}</span>
            </label>
          </div>
          <div v-else class="grid grid-cols-2 items-start gap-3">
            <label class="min-w-0">
              <span class="input-label">{{ w('amount') }}</span>
              <input v-bind="attrs(draft.mode)" @input="writeUnit" />
              <span v-if="error(draft.mode)" :id="errorId(draft.mode)" role="alert" class="mt-1 block text-xs text-red-700 dark:text-red-300">{{ w(error(draft.mode)) }}</span>
            </label>
            <div class="mt-[1.625rem] flex min-h-[42px] min-w-0 items-center [overflow-wrap:anywhere] rounded-lg bg-primary-50 px-3 py-2 text-sm font-semibold tabular-nums text-primary-800 dark:bg-primary-900/20 dark:text-primary-300">
              {{ preview(draft.mode)[0] || '—' }}
            </div>
          </div>
          <details v-if="draft.mode === 'token'" class="rounded-lg border border-gray-200 px-3 py-2 dark:border-dark-600">
            <summary class="cursor-pointer text-sm">{{ w(group.platform === 'openai' ? 'cache' : 'cacheOnly') }}</summary>
            <div class="mt-3 grid grid-cols-2 gap-3">
              <label v-for="field in extras" :key="field" class="min-w-0">
                <span class="input-label">{{ w(field) }}</span>
                <input v-bind="attrs(field)" @input="write(field, $event)" />
                <span v-if="error(field)" :id="errorId(field)" role="alert" class="mt-1 block text-xs text-red-700 dark:text-red-300">{{ w(error(field)) }}</span>
              </label>
              <p v-if="group.platform === 'openai'" class="self-end text-xs text-gray-500">{{ w('minimumHint') }}</p>
            </div>
          </details>
        </div>
        <div class="space-y-1 rounded-xl bg-gray-50 p-3 text-xs leading-relaxed text-gray-600 dark:bg-dark-900 dark:text-gray-300">
          <p v-if="draft.rule && draft.mode !== draft.initial.mode" class="font-medium text-amber-700 dark:text-amber-400">{{ w('modeChange') }}</p>
          <p>{{ w(hints[draft.mode]) }}</p>
          <p>{{ w('preview') }}</p>
        </div>
        <p v-if="draft.mode === 'image' && !group.allow_image_generation" class="text-sm text-amber-700 dark:text-amber-400">{{ w('noImages') }}</p>
      </template>
      <p v-if="(draft.rule?.models.length ?? 0) > 1" class="text-xs text-gray-500">{{ w('otherModels') }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { cacheFields, pending, priceFieldIssue, primaryFields, type PriceDraft, type PriceField, type PriceMode } from './groupPrice'
import { previewRates, units, type Settlement } from './groupPriceReview'
import type { PricingRow } from './useGroupPricing'

const props = defineProps<{ row: PricingRow; hasEdits: boolean; currency?: Settlement }>()
const emit = defineEmits<{ update: [value: PriceDraft]; reset: []; full: []; reload: [] }>()
const { t } = useI18n()
const w = (key: string) => t('admin.groupPricing.' + key)
const group = computed(() => props.row.group)
const draft = computed(() => props.row.draft)
const editor = ref<HTMLElement>()
const id = useId()
const error = (field: PriceField) => priceFieldIssue(draft.value, field)
const errorId = (field: PriceField) => id + '-price-' + field

function focusIssue() {
  const input = editor.value?.querySelector<HTMLInputElement>('input[aria-invalid="true"]')
  const details = input?.closest('details')
  if (details) details.open = true
  const target = input ?? editor.value?.querySelector<HTMLButtonElement>('[role="alert"] button, [aria-pressed="true"]')
  target?.focus()
}
defineExpose({ focusIssue })
const methods = ['token', 'image', 'per_request', 'video'] as const
const hints = { token: 'tokenHint', image: 'imageHint', per_request: 'callHint', video: 'videoHint' }
const extras = computed<readonly PriceField[]>(() => group.value.platform === 'openai'
  ? [...cacheFields, 'image_minimum_charge'] : cacheFields)

function attrs(field: PriceField) {
  return {
    value: draft.value.values[field], class: ['input tabular-nums', error(field) && 'border-red-600 dark:border-red-400'],
    inputmode: 'decimal' as const, 'aria-invalid': !!error(field),
    'aria-describedby': error(field) ? errorId(field) : undefined,
    'data-testid': 'rate-field-' + field, autocomplete: 'off',
    placeholder: draft.value.mode === 'token' && field !== 'image_minimum_charge' ? w('default') : '0.00',
  }
}

function setMode(mode: PriceMode) {
  emit('update', { ...draft.value, mode })
}

function write(field: PriceField, event: Event) {
  const value = (event.target as HTMLInputElement).value
  emit('update', { ...draft.value, values: { ...draft.value.values, [field]: value } })
}

function writeUnit(event: Event) {
  const mode = draft.value.mode
  if (mode !== 'inherit' && mode !== 'token') write(mode, event)
}

function preview(field: PriceField) {
  if (error(field)) return []
  return previewRates(group.value, draft.value, field, props.currency)
    .map(item => t('admin.groupPricing.' + item.label, { value: item.value }))
}
</script>
