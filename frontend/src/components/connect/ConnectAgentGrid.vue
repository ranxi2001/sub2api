<template>
  <ul class="grid grid-cols-2 gap-3 sm:grid-cols-3" data-testid="connect-agent-grid">
    <li
      v-for="(item, index) in items"
      :key="item.id"
      class="min-w-0"
      :class="index === 0 ? 'col-span-2 sm:col-span-1' : ''"
    >
      <button
        type="button"
        :aria-pressed="modelValue === item.id"
        @click="emit('update:modelValue', item.id)"
        :data-testid="`connect-agent-card-${item.id}`"
        class="connect-agent-card group flex h-full w-full flex-col justify-between rounded-xl border p-3 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
        :class="
          modelValue === item.id
            ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/20 dark:text-primary-200'
            : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'
        "
      >
        <div>
          <h3 class="flex items-center gap-1.5 text-sm font-semibold">
            <span>{{ item.name }}</span>
            <span
              v-if="item.badge"
              class="rounded-full bg-primary-500/15 px-1.5 py-0.5 text-[10px] font-medium leading-none text-primary-700 dark:bg-primary-400/20 dark:text-primary-200"
            >
              {{ item.badge }}
            </span>
          </h3>
          <p class="mt-1.5 text-xs leading-5 opacity-85">
            {{ item.summary }}
          </p>
        </div>
      </button>
    </li>
  </ul>
</template>

<script setup lang="ts">
import type { ConnectClient } from '@/data/connectHub'

defineProps<{
  items: { id: ConnectClient; name: string; summary: string; badge?: string }[]
  modelValue: ConnectClient
}>()
const emit = defineEmits<{ (event: 'update:modelValue', client: ConnectClient): void }>()
</script>

<style scoped>
.connect-agent-card {
  transition:
    transform 160ms var(--ease-out, cubic-bezier(0.23, 1, 0.32, 1)),
    border-color 150ms ease,
    background-color 150ms ease;
}

.connect-agent-card:active {
  transform: scale(0.985);
}

@media (hover: hover) and (pointer: fine) {
  .connect-agent-card:hover {
    transform: translateY(-2px);
    @apply border-primary-400;
  }
}

@media (prefers-reduced-motion: reduce) {
  .connect-agent-card {
    transition: border-color 150ms ease, background-color 150ms ease;
  }
  .connect-agent-card:hover,
  .connect-agent-card:active {
    transform: none;
  }
}
</style>
