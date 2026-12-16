<template>
  <div role="alert" class="flex flex-wrap items-center gap-3 p-5 text-sm text-red-600 dark:text-red-300">
    <span class="min-w-0 break-words">{{ message }}</span>
    <button type="button" class="btn btn-secondary" @click="emit('retry')">{{ t('common.retry') }}</button>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ message: string }>()
const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>
