<template>
  <BaseDialog show :title="t('customUpstream.tasks.title', { name: api.name })" width="extra-wide" @close="emit('close')">
    <div class="space-y-3 text-sm">
      <div class="flex items-center justify-between gap-3">
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ e('hint') }}</p>
        <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="loading" @click="load">{{ t('common.refresh') }}</button>
      </div>
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-300">{{ error }}</p>
      <p v-else-if="!tasks.length" class="py-8 text-center text-gray-500 dark:text-dark-300">{{ loading ? t('common.loading') : e('empty') }}</p>
      <div v-else class="overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-700">
        <table class="w-full min-w-[44rem] text-left text-xs">
          <thead class="text-gray-500 dark:text-dark-300">
            <tr><th v-for="column in (['created', 'user', 'model', 'state', 'usage', 'result'] as const)" :key="column" class="px-3 py-2 font-medium">{{ e('columns.' + column) }}</th></tr>
          </thead>
          <tbody>
            <tr v-for="task in tasks" :key="task.id" class="border-t border-gray-100 align-top dark:border-dark-700" data-testid="task-row">
              <td class="whitespace-nowrap px-3 py-2 tabular-nums">{{ new Date(task.created_at).toLocaleString(locale) }}<span class="block font-mono text-gray-500 dark:text-dark-300">{{ task.task_id }}</span></td>
              <td class="px-3 py-2">{{ task.user || '#' + task.user_id }}</td>
              <td class="px-3 py-2 font-mono">{{ task.model }}</td>
              <td class="px-3 py-2"><span class="inline-block whitespace-nowrap rounded px-1.5 py-0.5" :class="tones[task.state]" :title="e('stateHints.' + task.state)">{{ t('customUpstream.states.' + task.state) }}</span></td>
              <td class="whitespace-nowrap px-3 py-2 tabular-nums">{{ task.state === 'failed' ? '—' : meterText(task.meter, t, locale) || '—' }}</td>
              <td class="max-w-64 px-3 py-2">
                <a v-if="task.result && /^https?:/.test(task.result)" :href="task.result" target="_blank" rel="noopener noreferrer" class="text-primary-700 hover:underline dark:text-primary-300">{{ e('open') }}</a>
                <span v-if="task.error" class="line-clamp-2 break-words text-red-600 dark:text-red-300" :title="task.error">{{ task.error }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { customUpstreamAPI, type CustomApi, type CustomApiState, type CustomApiTask } from '@/api/admin/customUpstream'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { meterText, upstreamErrorText } from './customApiText'

const props = defineProps<{ api: CustomApi }>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const e = (key: string) => t('customUpstream.tasks.' + key)
const good = 'bg-emerald-50 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-200'
const warn = 'bg-amber-50 text-amber-800 dark:bg-amber-500/15 dark:text-amber-200'
const tones: Record<CustomApiState, string> = {
  running: 'bg-sky-50 text-sky-800 dark:bg-sky-500/15 dark:text-sky-200', succeeded: good, settled: good,
  failed: 'bg-red-50 text-red-700 dark:bg-red-500/15 dark:text-red-200', unmeasured: warn, expired: warn
}
const tasks = ref<CustomApiTask[]>([])
const loading = ref(false)
const error = ref('')
async function load() {
  loading.value = true
  error.value = ''
  try {
    tasks.value = await customUpstreamAPI.tasks(props.api.id)
  } catch (problem) {
    error.value = upstreamErrorText(problem, t)
  } finally {
    loading.value = false
  }
}
onMounted(load)
</script>
