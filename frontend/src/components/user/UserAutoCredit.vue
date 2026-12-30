<template>
  <section v-if="visible || error" :class="showHistory ? 'card space-y-4 p-6' : 'mt-2 space-y-2'" data-testid="user-auto-credit">
    <div v-if="visible" class="flex flex-wrap items-center justify-between gap-2">
      <h2 v-if="showHistory" class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t('autoCredit.customerHistory') }}
      </h2>
      <p class="text-sm font-medium text-amber-700 dark:text-amber-400" data-testid="auto-credit-outstanding">
        {{ t('autoCredit.customerOutstanding') }}: {{ money(state!.outstanding) }}
      </p>
      <button type="button" class="text-xs text-primary-600 dark:text-primary-400" :disabled="loading" @click="load()">
        {{ t('autoCredit.reload') }}
      </button>
    </div>
    <p v-if="error" role="alert" class="text-xs text-red-600 dark:text-red-400">
      {{ t('autoCredit.customerLoadError') }}
      <button type="button" class="underline" :disabled="loading" @click="load(failedCursor)">{{ t('autoCredit.reload') }}</button>
    </p>
    <template v-if="showHistory && visible">
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('autoCredit.customerHelp') }}</p>
      <ul class="space-y-3">
        <li v-for="entry in state!.entries" :key="entry.id" class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-800" data-testid="auto-credit-entry">
          <div>
            <p class="text-sm font-medium text-gray-900 dark:text-white">
              {{ t(entry.status === 'settled' ? 'autoCredit.customerSettled' : 'autoCredit.customerPending') }}
            </p>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ formatDateTime(entry.created_at) }}</p>
          </div>
          <p class="font-semibold text-emerald-600 dark:text-emerald-400">+{{ money(entry.amount) }}</p>
        </li>
      </ul>
      <p v-if="!state!.entries.length" class="text-sm text-gray-500 dark:text-gray-400">{{ t('autoCredit.customerEmpty') }}</p>
      <button v-if="state!.has_more" type="button" class="btn btn-secondary" :disabled="loading" @click="load(state!.next_before_id)">
        {{ t('autoCredit.more') }}
      </button>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getMyAutoCredit, type UserAutoCreditState } from '@/api/autoCredit'
import { formatDateTime } from '@/utils/format'

const props = withDefaults(defineProps<{ showHistory?: boolean; costPrefix?: string }>(), { costPrefix: '$' })
const { t } = useI18n()
const state = ref<UserAutoCreditState | null>(null)
const loading = ref(false)
const error = ref(false)
const failedCursor = ref(0)
// Disabling future advances must not hide an existing customer's debt/history.
const visible = computed(() => state.value && (
  state.value.enabled || state.value.entries.length > 0 || /[1-9]/.test(state.value.outstanding)
))

function money(amount: string): string {
  const [whole, fraction = ''] = amount.split('.')
  return `${props.costPrefix}${whole}.${fraction.replace(/0+$/, '').padEnd(2, '0')}`
}

async function load(beforeId = 0) {
  if (loading.value) return
  loading.value = true
  error.value = false
  failedCursor.value = beforeId
  try {
    const result = await getMyAutoCredit(beforeId)
    state.value = beforeId && state.value
      ? { ...result, entries: [...state.value.entries, ...result.entries] }
      : result
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => load())
</script>
