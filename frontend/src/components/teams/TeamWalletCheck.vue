<template>
  <section class="space-y-2 rounded-xl border border-gray-200 p-3 text-sm dark:border-gray-700" data-testid="wallet-check" aria-live="polite">
    <div class="flex items-center justify-between gap-3">
      <strong>{{ t('teams.billing.preview') }}</strong>
      <button type="button" class="text-primary-600 hover:underline disabled:opacity-50 dark:text-primary-400" :disabled="loading" @click="refresh">
        {{ loading ? t('common.loading') : t('teams.billing.recheck') }}
      </button>
    </div>
    <p v-if="failed" class="text-red-600 dark:text-red-300" role="alert">{{ t('teams.billing.previewError') }}</p>
    <template v-if="modelValue">
      <dl class="space-y-1 tabular-nums">
        <div v-for="[label, value] in rows" :key="label" class="flex justify-between gap-3">
          <dt class="text-gray-500 dark:text-gray-400">{{ label }}</dt>
          <dd class="font-medium">{{ value }}</dd>
        </div>
      </dl>
      <ul v-if="reasons.length" class="space-y-1 text-xs text-amber-800 dark:text-amber-300" role="alert">
        <li v-for="item in reasons" :key="item">{{ item }}</li>
      </ul>
      <p v-else-if="action === 'dissolve'" class="text-xs">{{ t('teams.billing.dissolveImpact', { count: modelValue.key_count, amount: usd(modelValue.balance) }) }}</p>
      <p v-else-if="action === 'withdraw'" class="text-xs text-gray-500 dark:text-gray-400">{{ t('teams.billing.capHint') }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { teamsAPI } from '@/api/teams'
import type { TeamWalletPreview } from '@/types/teams'

const props = defineProps<{
  teamId: number
  modelValue: TeamWalletPreview | null
  action: 'withdraw' | 'transfer' | 'dissolve'
  amount?: number
}>()
const emit = defineEmits<{ 'update:modelValue': [value: TeamWalletPreview | null] }>()
const { t } = useI18n()
const failed = ref(false)
const loading = ref(false)
let visit = 0
function usd(amount: number) {
  return amount.toLocaleString('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
}
const rows = computed(() => {
  const p = props.modelValue
  if (!p) return []
  const lines = [[t('teams.billing.availableBalance'), usd(p.balance)], [t('teams.billing.frozenBalance'), usd(p.frozen_balance)]]
  if (props.action !== 'transfer') {
    lines.push([t('teams.billing.cap'), usd(p.owner_cap)], [t('teams.billing.withdrawable'), usd(p.withdrawable)])
  }
  return lines
})
const reasons = computed(() => {
  const p = props.modelValue
  if (!p) return []
  const messages: string[] = []
  if (p.pending) messages.push(t('teams.billing.pending'))
  if (props.action !== 'withdraw' && p.frozen_balance !== 0) messages.push(t('teams.billing.releaseFirst'))
  if (props.action === 'transfer') {
    if (!p.active) messages.push(t('teams.billing.activeFirst'))
    if (p.balance !== 0) messages.push(t('teams.billing.zeroFirst'))
  } else if (props.action === 'dissolve') {
    if (p.balance < 0) messages.push(t('teams.billing.debtFirst'))
    if (p.balance > p.owner_cap) messages.push(t('teams.billing.otherFunds'))
  } else if (!p.pending && (p.withdrawable <= 0 || (props.amount || 0) > p.withdrawable)) {
    messages.push(t('teams.billing.exceedsCap', { amount: usd(p.withdrawable) }))
  }
  return messages
})

async function refresh() {
  const seq = ++visit
  loading.value = true
  failed.value = false
  emit('update:modelValue', null)
  try {
    const preview = await teamsAPI.walletPreview(props.teamId)
    if (seq === visit) emit('update:modelValue', preview)
  } catch {
    if (seq === visit) failed.value = true
  } finally {
    if (seq === visit) loading.value = false
  }
}
watch(() => props.teamId, refresh, { immediate: true })
onBeforeUnmount(() => { visit++ })
</script>
