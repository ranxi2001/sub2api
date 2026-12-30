<template>
  <div class="min-w-0">
    <div class="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
      <label :for="id">{{ label }}</label>
      <span :id="id + '-source'" class="text-xs" :class="isCustom ? 'text-primary-700 dark:text-primary-300' : 'text-gray-500 dark:text-dark-300'">
        {{ origin }}
      </span>
    </div>
    <div class="relative mt-1">
      <input
        :id="id" ref="field"
        v-bind="$attrs"
        v-model="value"
        :type="type"
        :aria-describedby="id + '-source'"
        class="input w-full tabular-nums" :class="{ '!pr-10': canReset }"
        @focus="selectDefault" @blur="endEdit"
      />
      <button
        v-if="canReset" type="button"
        class="absolute inset-y-0 right-0 flex w-9 items-center justify-center rounded-r-lg text-gray-500 hover:bg-gray-100 hover:text-primary-700 dark:hover:bg-dark-700 dark:hover:text-primary-300"
        :aria-label="resetLabel"
        :title="resetLabel"
        @click="reset"
      >
        <Icon name="refresh" size="sm" />
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

// An inherited value belongs to the display, not to the override payload.
// Keep this distinction even if the operator explicitly types the same value.
defineOptions({ inheritAttrs: false })
const props = withDefaults(defineProps<{
  label: string
  type?: 'number' | 'text'
  fallback?: string | number
  source?: string
  saved?: string | number
}>(), { type: 'text' })
const draft = defineModel<number | string>()
const { t } = useI18n()
const field = ref<HTMLInputElement>()
const id = useId()
const emptyDuringEdit = ref(false)

const populated = (value?: string | number) => value != null && value !== ''
const isCustom = computed(() => populated(draft.value))
const hasDefault = computed(() => populated(props.fallback))
const canReset = computed(() => isCustom.value && hasDefault.value)

const origin = computed(() => {
  if (isCustom.value) {
    return populated(props.saved) && String(props.saved) === String(draft.value)
      ? t('priceCatalog.saved')
      : t('priceCatalog.customValue')
  }
  if (hasDefault.value) return props.source || t('priceCatalog.factsAuto')
  return ''
})
const resetLabel = computed(() => t('priceCatalog.restoreValue', {
  label: props.label,
  value: props.fallback,
}))

const value = computed({
  get() {
    if (emptyDuringEdit.value) return ''
    return isCustom.value ? draft.value : props.fallback ?? ''
  },
  set(next: string | number | undefined) {
    // Don't put a default back in the middle of typing a replacement.
    emptyDuringEdit.value = !populated(next)
    draft.value = next
  },
})

function selectDefault() {
  if (!isCustom.value && hasDefault.value) field.value?.select()
}

function endEdit() {
  if (typeof draft.value === 'string') draft.value = draft.value.trim()
  emptyDuringEdit.value = false
}

async function reset() {
  draft.value = ''
  emptyDuringEdit.value = false
  // Wait for the inherited value before selecting it for keyboard users.
  await nextTick()
  field.value?.focus()
}
</script>
