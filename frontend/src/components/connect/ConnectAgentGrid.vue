<template>
  <ul class="grid grid-cols-2 gap-3 sm:grid-cols-4" data-testid="connect-agent-grid">
    <li v-for="item in items" :key="item.id" class="min-w-0">
      <button type="button"
        :aria-pressed="modelValue === item.id"
        @click="emit('update:modelValue', item.id)"
        :data-testid="`connect-agent-card-${item.id}`"
        class="connect-agent-card group flex h-full w-full flex-col justify-between rounded-xl border p-3 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
        :class="modelValue === item.id ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/20 dark:text-primary-200' : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'"
      >
        <div>
          <h3 class="text-sm font-semibold">
            {{ item.name }}
          </h3>
          <p class="mt-1.5 text-xs leading-5">
            {{ item.summary }}
          </p>
        </div>
      </button>
    </li>
  </ul>
</template>

<script setup lang="ts">
// Adapted from kiss-kedaya/sub2api 7c17e8a01fcdd2cb2afcc2137269a91f6e57133d.
// Keep the real card structure and reduced-motion behavior, replacing Nuxt UI
// and nested agent routes with this fork's native controls and in-page selection.
import type { ConnectClient } from '@/data/connectHub'
defineProps<{ items: { id: ConnectClient; name: string; summary: string }[]; modelValue: ConnectClient }>()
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
    border-color: rgb(var(--color-primary-500, 20 184 166));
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
