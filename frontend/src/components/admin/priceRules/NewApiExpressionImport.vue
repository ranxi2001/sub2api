<template>
  <div class="min-w-0 space-y-2">
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" data-testid="import-new-api" class="inline-flex items-center gap-1 rounded-md border border-primary-200 bg-white px-2 py-1 text-xs font-medium text-primary-700 hover:bg-primary-50 dark:border-primary-800 dark:bg-dark-800 dark:text-primary-300" :aria-expanded="open" @click="open ? close() : open = true">
        <svg aria-hidden="true" class="h-3.5 w-3.5" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M10 2v10m-4-4 4 4 4-4M3 13v3a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-3"/></svg>
        {{ msg('title') }}
      </button>
      <NewFeatureBadge :user-id="auth.user?.id" :notice-id="NEW_FEATURE_NOTICES.newApiExpressionImport" />
      <button v-if="canUndo" type="button" class="text-xs font-medium text-primary-700 underline dark:text-primary-300" data-testid="undo-new-api" @click="undo">{{ msg('undo') }}</button>
    </div>
    <section v-if="open" class="space-y-3 rounded-lg border border-primary-200 bg-white p-3 text-xs dark:border-primary-800 dark:bg-dark-800">
      <div v-if="currency === 'CNY'" class="space-y-2 leading-5 text-amber-800 dark:text-amber-300">
        <p>{{ msg('currency') }}</p>
        <label class="flex items-start gap-2 font-medium">
          <input v-model="confirmedCny" type="checkbox" class="mt-0.5" data-testid="confirm-new-api-cny" />
          {{ msg('confirmCny') }}
        </label>
      </div>
      <template v-if="canConvert">
        <p class="leading-5 text-gray-600 dark:text-dark-200">{{ msg('hint') }}</p>
        <div class="grid min-w-0 gap-3 lg:grid-cols-2">
          <label class="flex min-w-0 flex-col gap-1.5 font-medium">
            <span>{{ msg('source') }}</span>
            <textarea v-model="source" rows="5" spellcheck="false" data-testid="new-api-source" class="input w-full flex-1 font-mono text-xs font-normal leading-5" :placeholder="example" :aria-invalid="!!result.error" />
          </label>
          <div class="flex min-w-0 flex-col gap-1.5">
            <span class="font-medium">{{ msg('preview') }} · {{ currency }}</span>
            <div class="max-h-52 min-h-20 flex-1 overflow-auto rounded-lg bg-gray-50 p-2 leading-5 dark:bg-dark-900" aria-live="polite">
              <p v-if="result.error" role="alert" class="text-red-700 dark:text-red-300">{{ msg(result.error) }}</p>
              <code v-else-if="result.text" class="whitespace-pre-wrap break-words" data-testid="new-api-preview">{{ result.text }}</code>
              <p v-else class="text-gray-500 dark:text-dark-300">{{ msg('empty') }}</p>
            </div>
          </div>
        </div>
        <p class="leading-5 text-gray-600 dark:text-dark-200">{{ msg('review') }}</p>
      </template>
      <div class="flex flex-wrap items-center justify-end gap-2">
        <button v-if="currency === 'USD' && !source" type="button" class="mr-auto text-primary-700 dark:text-primary-300" @click="source = example">{{ msg('sample') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="cancel-new-api" @click="close">{{ t('common.cancel') }}</button>
        <button v-if="canConvert" type="button" class="btn btn-primary btn-sm" data-testid="apply-new-api" :disabled="!result.text" @click="apply">{{ msg('apply') }}</button>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { convertNewApiExpression } from './newApiExpression'

const expression = defineModel<string>({ required: true })
const props = defineProps<{ timezone: string; currency: string }>()
const auth = useAuthStore()
const { t } = useI18n()
const msg = (key: string) => t('priceCatalog.newApiImport.' + key, { currency: props.currency })
const example = 'len <= 64000\n  ? tier("standard", p * 2 + c * 8 + cr * 0.2)\n  : tier("long", p * 4 + c * 12 + cr * 0.4)'
const open = ref(false)
const source = ref('')
const confirmedCny = ref(false)
const canConvert = computed(() => props.currency === 'USD' || (props.currency === 'CNY' && confirmedCny.value))
const last = ref<{ before: string; after: string }>()
const canUndo = computed(() => last.value && expression.value === last.value.after)
watch(expression, () => { if (!canUndo.value) last.value = undefined })
watch(() => props.currency, () => {
  resetSource()
  last.value = undefined
})

const result = computed(() => {
  if (!canConvert.value || !source.value.trim()) return {}
  try {
    return { text: convertNewApiExpression(source.value, props.timezone) }
  } catch (e) {
    const message = e instanceof Error ? e.message : ''
    return { error: ['rules', 'size', 'timezone'].includes(message) ? message : 'unsupported' }
  }
})
function resetSource() {
  source.value = ''
  confirmedCny.value = false
}
function close() {
  open.value = false
  resetSource()
}
function apply() {
  if (!result.value.text) return
  last.value = { before: expression.value, after: result.value.text }
  expression.value = result.value.text
  close()
}
function undo() {
  if (last.value && canUndo.value) expression.value = last.value.before
  last.value = undefined
}
</script>
