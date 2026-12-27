<template>
  <div class="min-w-0">
    <label :for="inputId" class="text-sm">{{ label }}</label>
    <div class="mt-1 flex gap-1.5">
      <input
        :id="inputId" v-model.trim="path" class="input min-w-0 flex-1 font-mono text-xs" :class="{ '!border-red-400': wrong, 'ring-2 ring-primary-400': picking }"
        :placeholder="placeholder" spellcheck="false" autocomplete="off" :data-testid="'path-' + field"
      />
      <button
        type="button" class="pick" :aria-pressed="picking" :title="t('customUpstream.editor.pickHint')" :data-testid="'pick-' + field"
        @click="emit('pick', field)"
      >{{ t('customUpstream.editor.' + (picking ? 'picking' : 'pick')) }}</button>
    </div>
    <p v-if="value" class="mt-1 truncate text-xs text-emerald-700 dark:text-emerald-300" :title="value" :data-testid="'reads-' + field">{{ t('customUpstream.editor.reads', { value }) }}</p>
    <p v-else-if="missing" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('customUpstream.editor.notInSample') }}</p>
    <p v-else-if="hint" class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ hint }}</p>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PathField } from './customApiDraft'

const path = defineModel<string>({ required: true })
defineProps<{
  field: PathField
  label: string
  placeholder?: string
  hint?: string
  /** What the sample has there. */
  value?: string
  /** The sample exists and lacks the field. */
  missing?: boolean
  picking?: boolean
  wrong?: boolean
}>()
const emit = defineEmits<{ pick: [field: PathField] }>()
const { t } = useI18n()
const inputId = useId()
</script>

<style scoped>
.pick { @apply shrink-0 rounded-lg border border-gray-200 px-2.5 text-xs text-gray-600 transition hover:border-primary-400 hover:text-primary-700 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:text-primary-700 dark:border-dark-600 dark:text-dark-200 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-200; }
</style>
