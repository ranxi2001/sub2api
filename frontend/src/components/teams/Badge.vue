<template>
  <span class="inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium" :class="tones[color || 'neutral'] || tones.neutral" :data-color="color">
    <slot>{{ label }}</slot>
  </span>
</template>
<script setup lang="ts">
defineProps<{ label?: string; color?: string; variant?: string; size?: string; icon?: string; ui?: unknown }>()
const tones: Record<string, string> = {
  neutral: 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-200',
  success: 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200',
  primary: 'bg-primary-50 text-primary-800 dark:bg-primary-900/40 dark:text-primary-200',
  info: 'bg-blue-50 text-blue-800 dark:bg-blue-900/40 dark:text-blue-200',
  warning: 'bg-amber-50 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
  error: 'bg-red-50 text-red-800 dark:bg-red-900/40 dark:text-red-200',
}
</script>
