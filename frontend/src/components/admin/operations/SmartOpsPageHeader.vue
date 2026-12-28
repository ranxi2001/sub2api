<template>
  <div class="min-w-0 space-y-5" data-testid="smart-ops-page-header">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0 flex-[1_1_20rem]">
        <div class="flex flex-wrap items-center gap-2">
          <h1 class="flex items-center gap-2 text-2xl font-semibold text-gray-900 dark:text-gray-100">
            <slot name="icon" />{{ title }}
          </h1>
          <slot name="badges" />
        </div>
        <p v-if="description" class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ description }}</p>
      </div>
      <div v-if="$slots.actions" class="flex min-w-0 flex-wrap items-center gap-2">
        <slot name="actions" />
      </div>
    </header>
    <SmartOpsNav />
  </div>
</template>

<script setup lang="ts">
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'

defineProps<{ title: string; description?: string }>()
</script>
