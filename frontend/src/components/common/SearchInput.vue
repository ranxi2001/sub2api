<template>
  <div class="customer-search relative w-full">
    <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-3">
      <Icon name="search" size="md" class="text-gray-400" />
    </div>
    <input
      ref="inputRef"
      v-model="searchValue"
      type="text"
      class="input pl-10 pr-12"
      :aria-label="placeholder"
      @keydown="handleKeydown"
      :placeholder="placeholder"
    />
    <button
      v-if="modelValue"
      type="button"
      class="search-clear absolute inset-y-0 right-0 flex w-11 items-center justify-center rounded-r-xl text-gray-600 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-600 dark:text-dark-300"
      :aria-label="t('common.clear')"
      @click="clearSearch"
    >
      <Icon name="x" size="md" />
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDebounceFn } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'

const props = withDefaults(defineProps<{
  modelValue: string
  placeholder?: string
  debounceMs?: number
}>(), {
  placeholder: 'Search...',
  debounceMs: 300
})

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'search', value: string): void
}>()

const { t } = useI18n()
const inputRef = ref<HTMLInputElement | null>(null)
let searchRevision = 0
const debouncedEmitSearch = useDebounceFn((value: string, revision: number) => {
  if (revision === searchRevision) emit('search', value)
}, props.debounceMs)

const searchValue = computed({
  get: () => props.modelValue,
  set: (value: string) => {
    emit('update:modelValue', value)
    debouncedEmitSearch(value, ++searchRevision)
  }
})
const clearSearch = () => {
  searchRevision++
  emit('update:modelValue', '')
  emit('search', '')
  inputRef.value?.focus()
}

const handleKeydown = (event: KeyboardEvent) => {
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape' && props.modelValue) {
    event.preventDefault()
    event.stopPropagation()
    clearSearch()
  } else if (event.key === 'Enter') {
    event.preventDefault()
    searchRevision++
    emit('search', inputRef.value?.value ?? props.modelValue)
  }
}

onBeforeUnmount(() => { searchRevision++ })
</script>

<style scoped>
@media (max-width: 639px), (pointer: coarse) {
  .customer-search .input { min-height: 44px; font-size: 16px; }
  .search-clear { min-height: 44px; }
}
</style>
