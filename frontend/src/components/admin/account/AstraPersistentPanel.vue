<template>
  <section class="space-y-4" data-testid="persistent-panel">
    <p class="text-sm text-gray-700 dark:text-gray-300">{{ t(`${ns}.intro`) }}</p>
    <code class="block break-words rounded-md bg-gray-50 p-3 text-sm dark:bg-dark-800">gpt-6.3-astra · reasoning.effort = "disabled"</code>
    <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.hint`) }}</p>
    <p v-if="!supported" class="text-sm text-amber-700 dark:text-amber-300">{{ t(`${ns}.unsupported_account`) }}</p>
    <button type="button" class="btn btn-primary" data-testid="persistent-start" :disabled="!supported || busy" @click="start">
      {{ t(`${ns}.${busy ? 'running' : 'start'}`) }}
    </button>
    <div role="status" aria-live="polite">
      <p v-if="requestFailed">{{ t(`${ns}.inconclusive`) }} · {{ t(`${ns}.requestFailed`) }}</p>
      <div v-else-if="result" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <strong data-testid="persistent-verdict">{{ t(`${ns}.${result.verdict}`) }}</strong>
        <span v-if="result.http_status" class="ml-2 text-xs text-gray-500">HTTP {{ result.http_status }}</span>
        <p v-if="result.reason" class="mt-1 text-sm">{{ t(`${ns}.${result.reason}`) }}</p>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { probeAstraPersistent, type AstraPersistentProbeResult } from '@/api/admin/accounts'

const props = defineProps<{ accountId: number; supported: boolean }>()
const emit = defineEmits<{ running: [boolean] }>()
const { t } = useI18n()
const ns = 'admin.accounts.pelicanTest.persistent'
const result = ref<AstraPersistentProbeResult | null>(null)
const requestFailed = ref(false)
const busy = ref(false)
let controller: AbortController | undefined

async function start() {
  if (!props.supported || busy.value) return
  const request = new AbortController()
  controller = request
  result.value = null
  requestFailed.value = false
  busy.value = true
  emit('running', true)
  try {
    const next = await probeAstraPersistent(props.accountId, request.signal)
    if (!request.signal.aborted) result.value = next
  } catch {
    if (!request.signal.aborted) requestFailed.value = true
  } finally {
    if (!request.signal.aborted) {
      busy.value = false
      emit('running', false)
    }
  }
}

onBeforeUnmount(() => {
  controller?.abort()
  if (busy.value) emit('running', false)
})
</script>
