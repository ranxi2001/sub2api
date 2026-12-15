<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { builtin, isIconURL, uploadPrefix } from './appIcons'

const props = withDefaults(defineProps<{ value?: string; size?: 'sm' | 'md' | 'lg' }>(), {
  value: '', size: 'md'
})
const emit = defineEmits<{ failed: [] }>()
const broken = ref(false)
watch(() => props.value, () => { broken.value = false })
const symbol = computed(() => builtin(props.value))
const image = computed(() => props.value.startsWith(uploadPrefix) || isIconURL(props.value))
</script>

<template>
  <span aria-hidden="true" class="inline-flex shrink-0 items-center justify-center overflow-hidden rounded-lg bg-gray-100 text-gray-500 dark:bg-dark-700"
    :class="{ 'h-8 w-8': size === 'sm', 'h-10 w-10': size === 'md', 'h-16 w-16': size === 'lg' }"
    :style="{ backgroundColor: symbol?.color }">
    <img v-if="image && !broken" :key="value" :src="value" alt="" referrerpolicy="no-referrer"
      class="h-full w-full object-contain" @error="broken = true; emit('failed')">
    <Icon v-else :name="symbol?.name ?? 'grid'" :class="{ 'text-white': symbol }" :size="size === 'lg' ? 'xl' : 'md'" />
  </span>
</template>
