<template>
  <div class="flex items-start gap-3 rounded-xl border p-4 text-sm" :class="tones[color || 'info'] || tones.info" :role="color === 'error' ? 'alert' : 'status'">
    <Icon v-if="icon" :name="icon" class="mt-0.5 shrink-0" />
    <div class="min-w-0 flex-1 break-words">
      <p v-if="title" class="font-medium">{{ title }}</p>
      <p v-if="description" class="mt-1 leading-6">{{ description }}</p>
      <slot />
      <div v-if="$slots.actions" class="mt-2"><slot name="actions" /></div>
    </div>
  </div>
</template>
<script setup lang="ts">
import Icon from './Icon.vue'
defineProps<{ title?: string; description?: string; color?: string; variant?: string; icon?: string; ui?: unknown }>()
const tones: Record<string,string> = {
  info: 'border-blue-200 bg-blue-50 text-blue-900 dark:border-blue-800 dark:bg-blue-950 dark:text-blue-200',
  success: 'border-emerald-200 bg-emerald-50 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950 dark:text-emerald-200',
  error: 'border-red-200 bg-red-50 text-red-900 dark:border-red-800 dark:bg-red-950 dark:text-red-200',
  warning: 'border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-200',
}
</script>
