<template>
  <section
    class="space-y-2 rounded-xl border border-default bg-muted/25 p-3 text-sm"
    aria-live="polite"
    data-testid="deposit-check"
  >
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-baseline gap-2">
        <span class="font-medium">{{ t('teams.billing.depositFunds.available') }}</span>
        <strong class="text-lg tabular-nums text-highlighted" data-testid="deposit-available">
          {{ preview && !blocked && !waiting ? usd(preview.available) : '—' }}
        </strong>
      </div>
      <button
        type="button"
        class="text-primary hover:underline disabled:opacity-50"
        :disabled="loading || busy"
        data-testid="deposit-refresh"
        @click="refresh()"
      >
        {{ loading && !preview ? t('common.loading') : t('teams.billing.recheck') }}
      </button>
    </div>
    <p v-if="failed" class="text-error" role="alert">{{ t('teams.billing.previewError') }}</p>
    <template v-if="preview">
      <dl class="space-y-1 text-xs tabular-nums">
        <div v-for="[label, value] in rows" :key="label" class="flex justify-between gap-3">
          <dt class="text-muted">{{ label }}</dt>
          <dd class="shrink-0 font-medium">{{ value }}</dd>
        </div>
      </dl>
      <div v-if="blocked" class="space-y-1 text-sm text-amber-800 dark:text-amber-300" role="alert">
        <p v-if="preview.frozen_mismatch">{{ t('teams.billing.depositFunds.mismatch') }}</p>
        <p v-if="legacy" data-testid="deposit-legacy">{{ t('teams.billing.depositFunds.legacy', { count: legacy }) }}</p>
        <p v-if="preview.review_requests > legacy">{{ t('teams.billing.depositFunds.review', { count: preview.review_requests - legacy }) }}</p>
        <p v-if="waiting" class="text-xs text-muted">{{ t('teams.billing.depositFunds.alsoWaiting', { count: preview.waiting_requests }) }}</p>
      </div>
      <div v-else-if="waiting" class="space-y-2 text-xs">
        <p>{{ t('teams.billing.depositFunds.waiting', { count: preview.waiting_requests }) }}</p>
        <label class="flex cursor-pointer items-start gap-2 text-sm font-medium">
          <input v-model="wait" type="checkbox" class="mt-1" :disabled="busy" data-testid="deposit-wait" />
          {{ t('teams.billing.depositFunds.waitOption') }}
        </label>
        <p class="text-muted">{{ t('teams.billing.depositFunds.waitHint') }}</p>
        <p v-if="wait" class="text-muted">{{ t('teams.billing.depositFunds.waitLimit', { amount: usd(limit) }) }}</p>
      </div>
      <p v-if="!blocked && (!waiting || wait) && amount > limit" class="text-sm text-error" role="alert">
        {{ t('teams.billing.depositFunds.exceeds', { amount: usd(limit) }) }}
      </p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { teamsAPI } from '@/api/teams'
import type { TeamDepositPreview } from '@/types/teams'

const props = defineProps<{ teamId: number; amount: number; busy: boolean }>()
const preview = defineModel<TeamDepositPreview | null>({ required: true })
const wait = defineModel<boolean>('wait', { required: true })
const { t } = useI18n()
const failed = ref(false)
const loading = ref(false)
const waiting = computed(() => (preview.value?.waiting_requests ?? 0) > 0)
const legacy = computed(() => Math.min(preview.value?.legacy_review_requests ?? 0, preview.value?.review_requests ?? 0))
const blocked = computed(() => preview.value?.frozen_mismatch || (preview.value?.review_requests ?? 0) > 0)
const limit = computed(() => (waiting.value ? preview.value?.waiting_limit : preview.value?.available) ?? 0)
const currency = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
const usd = (value: number) => currency.format(value)
const rows = computed(() => {
  const p = preview.value
  if (!p) return []
  const lines = [[t('teams.billing.depositFunds.personal'), usd(p.balance)]]
  if (p.frozen_balance) lines.push([t('teams.billing.depositFunds.frozen'), usd(p.frozen_balance)])
  if (p.pending_debits) lines.push([t('teams.billing.depositFunds.pending'), usd(p.pending_debits)])
  if (p.reserved_amount > 0 || (p.active_requests && !waiting.value && !blocked.value)) {
    const label = waiting.value || blocked.value
      ? t('teams.billing.depositFunds.reserved')
      : t('teams.billing.depositFunds.requests', { count: p.active_requests })
    lines.push([label, usd(p.reserved_amount)])
  }
  if (!blocked.value && !waiting.value && props.amount > 0 && props.amount <= p.available) {
    lines.push([t('teams.billing.depositFunds.remaining'), usd(p.balance - props.amount)])
  }
  return lines
})

let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
function stop() {
  clearTimeout(timer)
  request?.abort()
  loading.value = false
}

async function refresh(background = false) {
  stop()
  if (props.busy) return
  const controller = new AbortController()
  request = controller
  failed.value = false
  loading.value = true
  if (!background) preview.value = null
  try {
    const data = await teamsAPI.depositPreview(props.teamId, controller.signal)
    if (controller.signal.aborted) return
    preview.value = data
    if (data.waiting_requests && !data.review_requests && !data.frozen_mismatch) {
      timer = setTimeout(() => refresh(true), 3000)
    } else {
      wait.value = false
    }
  } catch {
    if (controller.signal.aborted) return
    preview.value = null
    wait.value = false
    failed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

watch(() => props.teamId, () => {
  wait.value = false
  void refresh()
}, { immediate: true })
watch(() => props.busy, (busy) => {
  if (busy) stop()
  else void refresh()
})
onBeforeUnmount(stop)
</script>
