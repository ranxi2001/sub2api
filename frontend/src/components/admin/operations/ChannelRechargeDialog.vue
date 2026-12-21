<template>
  <BaseDialog :show="show" :title="t('profitOps.costRecords.addTitle')" :close-on-escape="!saving" :close-on-click-outside="!saving" :show-close-button="!saving" @close="close">
    <form id="channel-recharge-form" class="space-y-4" @submit.prevent="save">
      <label class="block text-sm">{{ t('profitOps.costRecords.channel') }}
        <input :value="channel?.name || ''" readonly class="input mt-1 w-full bg-gray-50 dark:bg-dark-800" data-testid="recharge-channel-name" />
      </label>
      <fieldset class="space-y-4" :disabled="saving || !!pending">
        <div class="grid gap-4 sm:grid-cols-2">
          <label class="block text-sm">{{ t('profitOps.costRecords.amount') }}
            <input v-model="amount" class="input mt-1 w-full" type="text" inputmode="decimal" maxlength="15" placeholder="0.00" required data-testid="recharge-amount" />
          </label>
          <label class="block text-sm">{{ t('profitOps.costRecords.currency') }}
            <select v-model="currency" class="input mt-1 w-full" data-testid="recharge-currency">
              <option value="CNY">{{ t('profitOps.costRecords.CNY') }}</option>
              <option value="USD">{{ t('profitOps.costRecords.USD') }}</option>
            </select>
          </label>
        </div>
        <label class="block text-sm">{{ t('profitOps.costRecords.method') }}
          <select v-model="method" class="input mt-1 w-full" data-testid="recharge-method">
            <option v-for="value in CHANNEL_PAYMENT_METHODS" :key="value" :value="value">{{ t('profitOps.costRecords.methods.' + value) }}</option>
          </select>
        </label>
        <label class="block text-sm">{{ t('profitOps.costRecords.time') }}
          <input v-model="rechargedAt" class="input mt-1 w-full" type="datetime-local" step="1" required data-testid="recharge-time" />
        </label>
        <p class="text-xs text-gray-500">{{ t('profitOps.costRecords.timezone', { timezone }) }}</p>
      </fieldset>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ t('profitOps.costRecords.close') }}</button>
      <button type="submit" form="channel-recharge-form" class="btn btn-primary" :disabled="saving || !channel">{{ t(saving ? 'profitOps.costRecords.saving' : pending ? 'profitOps.costRecords.retrySave' : 'profitOps.costRecords.save') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { CHANNEL_PAYMENT_METHODS, createChannelCostRecord, type ChannelPaymentMethod, type ChannelCostDraft, type ChannelCostRecord } from '@/api/admin/channelCostRecords'

const props = defineProps<{ show: boolean; channel: { id: string; name: string } | null }>()
const emit = defineEmits<{ close: []; saved: [record: ChannelCostRecord]; locked: [value: boolean] }>()
const { t } = useI18n()
const amount = ref(''), currency = ref<'CNY' | 'USD'>('CNY'), method = ref<ChannelPaymentMethod>('wechat')
const rechargedAt = ref(''), error = ref(''), saving = ref(false)
const pending = shallowRef<{ channelId: string; draft: ChannelCostDraft } | null>(null)
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
watch(() => props.show, show => {
  if (!show || pending.value) return
  const now = new Date()
  rechargedAt.value = new Date(now.getTime() - now.getTimezoneOffset() * 60_000).toISOString().slice(0, 19)
  amount.value = ''; currency.value = 'CNY'; method.value = 'wechat'; error.value = ''
}, { immediate: true })
function close() { if (!saving.value) emit('close') }
async function save() {
  if (saving.value || !props.channel) return
  error.value = ''
  if (!pending.value) {
    const at = new Date(rechargedAt.value)
    if (!/^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$/.test(amount.value) || !/[1-9]/.test(amount.value) ||
      !Number.isFinite(at.getTime()) || at.getFullYear() < 2000 || at.getTime() > Date.now() + 300_000) {
      error.value = t('profitOps.costRecords.invalid'); return
    }
    pending.value = { channelId: props.channel.id, draft: { request_id: crypto.randomUUID(), amount: amount.value, currency: currency.value, payment_method: method.value, recharged_at: at.toISOString() } }
  }
  saving.value = true; emit('locked', true)
  try {
    const record = await createChannelCostRecord(pending.value.channelId, pending.value.draft)
    pending.value = null; emit('locked', false); emit('saved', record)
  } catch (cause) {
    const e = cause as { status?: number; response?: { status?: number } }
    const status = e.response?.status ?? e.status
    if (status === 400 || status === 404) {
      pending.value = null; emit('locked', false)
      error.value = t(status === 404 ? 'profitOps.costRecords.channelMissing' : 'profitOps.costRecords.invalid')
    } else if (status === 409) {
      // This ID belongs to an already saved, different payload. A fresh attempt
      // requires reviewing the ledger first, rather than silently generating an ID.
      error.value = t('profitOps.costRecords.conflict')
    } else { error.value = t('profitOps.costRecords.saveError') }
  } finally { saving.value = false }
}
</script>
