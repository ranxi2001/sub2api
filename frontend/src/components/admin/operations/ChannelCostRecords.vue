<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2">
        <h2 id="channel-cost-heading" class="text-lg font-semibold">{{ t('profitOps.costRecords.title') }}</h2>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.channelCostRecords" :user-id="auth.user?.id" />
      </div>
      <div class="flex gap-2">
        <button type="button" class="btn btn-secondary" :disabled="loading || show" @click="load(page)">{{ t('profitOps.costRecords.refresh') }}</button>
        <button type="button" class="btn btn-primary" data-testid="add-channel-cost" :disabled="loading || saving" @click="open">{{ t('profitOps.costRecords.add') }}</button>
      </div>
    </div>
    <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('profitOps.costRecords.description') }}</p>
    <p v-if="saved" role="status" class="text-sm text-green-700 dark:text-green-400">{{ t('profitOps.costRecords.saved') }}</p>
    <p v-if="loading" role="status">{{ t('profitOps.costRecords.loading') }}</p>
    <p v-else-if="loadError" role="alert" class="text-sm text-red-600">{{ t('profitOps.costRecords.loadError') }}</p>
    <template v-else-if="result">
      <p v-if="!result.items.length" class="py-6 text-center text-sm text-gray-500">{{ t('profitOps.costRecords.empty') }}</p>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead><tr class="border-b dark:border-dark-700">
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.channel') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.amount') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.currency') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.time') }}</th>
          </tr></thead>
          <tbody><tr v-for="record in result.items" :key="record.id" class="border-b dark:border-dark-700">
            <td class="break-all px-3 py-3">{{ record.channel_name }}</td>
            <td class="whitespace-nowrap px-3 py-3 font-medium tabular-nums">{{ record.amount }}</td>
            <td class="whitespace-nowrap px-3 py-3">{{ t('profitOps.costRecords.' + record.currency) }}</td>
            <td class="whitespace-nowrap px-3 py-3">{{ formatTime(record.recharged_at) }}</td>
          </tr></tbody>
        </table>
      </div>
      <div v-if="result.total > result.page_size || page > 1" class="flex items-center justify-end gap-3 text-sm">
        <button class="btn btn-secondary" :disabled="show || page <= 1" @click="load(page - 1)">{{ t('profitOps.previous') }}</button>
        <span>{{ t('profitOps.costRecords.pagination', { page, total: result.total }) }}</span>
        <button class="btn btn-secondary" :disabled="show || page * result.page_size >= result.total" @click="load(page + 1)">{{ t('profitOps.next') }}</button>
      </div>
    </template>
    <BaseDialog :show="show" :title="t('profitOps.costRecords.addTitle')" width="normal" :close-on-escape="!saving" :close-on-click-outside="!saving" :show-close-button="!saving" @close="close">
      <form id="channel-cost-form" class="space-y-4" @submit.prevent="save">
        <p v-if="optionsLoading" role="status">{{ t('profitOps.costRecords.loading') }}</p>
        <div v-else-if="optionsError" role="alert" class="space-y-2 text-sm text-red-600">
          <p>{{ t('profitOps.costRecords.optionsError') }}</p>
          <button type="button" class="btn btn-secondary" @click="loadOptions">{{ t('profitOps.costRecords.retry') }}</button>
        </div>
        <p v-else-if="!options.length" class="text-sm text-gray-500">{{ t('profitOps.costRecords.noChannels') }}</p>
        <fieldset class="space-y-4" :disabled="saving || !!pending">
          <label class="block text-sm">{{ t('profitOps.costRecords.channel') }}
            <select v-model="channelKey" class="input mt-1 w-full" required data-testid="cost-channel" :disabled="optionsLoading || optionsError">
              <option disabled value="">{{ t('profitOps.costRecords.chooseChannel') }}</option>
              <option v-for="option in options" :key="option.key" :value="option.key">{{ option.name }} · {{ t('profitOps.costRecords.accounts', { count: option.accounts }) }}</option>
            </select>
          </label>
          <div class="grid gap-4 sm:grid-cols-2">
            <label class="block text-sm">{{ t('profitOps.costRecords.amount') }}
              <input v-model="amount" class="input mt-1 w-full" type="text" inputmode="decimal" maxlength="15" required placeholder="0.00" data-testid="cost-amount" />
            </label>
            <label class="block text-sm">{{ t('profitOps.costRecords.currency') }}
              <select v-model="currency" class="input mt-1 w-full" data-testid="cost-currency">
                <option value="CNY">{{ t('profitOps.costRecords.CNY') }}</option>
                <option value="USD">{{ t('profitOps.costRecords.USD') }}</option>
              </select>
            </label>
          </div>
          <label class="block text-sm">{{ t('profitOps.costRecords.time') }}
            <input v-model="rechargedAt" class="input mt-1 w-full" type="datetime-local" step="1" required data-testid="cost-time" />
          </label>
          <p class="text-xs text-gray-500">{{ t('profitOps.costRecords.timezone', { timezone }) }}</p>
        </fieldset>
        <p v-if="saveError" role="alert" class="text-sm text-red-600">{{ saveError }}</p>
      </form>
      <template #footer>
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ t('profitOps.costRecords.close') }}</button>
        <button type="submit" form="channel-cost-form" class="btn btn-primary" :disabled="saving || (!pending && (optionsLoading || optionsError || !options.length))">{{ t(saving ? 'profitOps.costRecords.saving' : pending ? 'profitOps.costRecords.retrySave' : 'profitOps.costRecords.save') }}</button>
      </template>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { createChannelCostRecord, listChannelCostOptions, listChannelCostRecords, type ChannelCostDraft, type ChannelCostOption, type ChannelCostPage } from '@/api/admin/channelCostRecords'

const { t, locale } = useI18n()
const auth = useAuthStore()
const result = shallowRef<ChannelCostPage | null>(null)
const page = ref(1), loading = ref(false), loadError = ref(false), saved = ref(false)
const show = ref(false), saving = ref(false), saveError = ref('')
const options = ref<ChannelCostOption[]>([]), optionsLoading = ref(false), optionsError = ref(false)
const channelKey = ref(''), amount = ref(''), currency = ref<'CNY' | 'USD'>('CNY'), rechargedAt = ref('')
const pending = shallowRef<ChannelCostDraft | null>(null)
const lifetime = new AbortController()
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone

function localTime() {
  const now = new Date()
  return new Date(now.getTime() - now.getTimezoneOffset() * 60_000).toISOString().slice(0, 19)
}
function formatTime(value: string) { return new Date(value).toLocaleString(locale.value, { timeZoneName: 'short' }) }
async function load(next: number) {
  if (loading.value || lifetime.signal.aborted) return
  loading.value = true; loadError.value = false
  try {
    result.value = await listChannelCostRecords(next, lifetime.signal)
    page.value = result.value.page
  } catch { loadError.value = !lifetime.signal.aborted }
  finally { loading.value = false }
}
async function loadOptions() {
  if (optionsLoading.value || lifetime.signal.aborted) return
  optionsLoading.value = true; optionsError.value = false
  try { options.value = await listChannelCostOptions(lifetime.signal) }
  catch { optionsError.value = !lifetime.signal.aborted }
  finally { optionsLoading.value = false }
}
function open() {
  show.value = true; saved.value = false
  if (pending.value) return
  channelKey.value = ''; amount.value = ''; currency.value = 'CNY'; rechargedAt.value = localTime(); saveError.value = ''
  void loadOptions()
}
function close() { if (!saving.value) show.value = false }
async function save() {
  if (saving.value) return
  saveError.value = ''
  if (!pending.value) {
    const at = new Date(rechargedAt.value)
    if (!options.value.some(option => option.key === channelKey.value) || !/^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$/.test(amount.value) ||
      !/[1-9]/.test(amount.value) || !Number.isFinite(at.getTime()) || at.getFullYear() < 2000 || at.getTime() > Date.now() + 300_000) {
      saveError.value = t('profitOps.costRecords.invalid'); return
    }
    pending.value = { request_id: crypto.randomUUID(), channel_key: channelKey.value, amount: amount.value, currency: currency.value, recharged_at: at.toISOString() }
  }
  saving.value = true
  try {
    await createChannelCostRecord(pending.value)
    pending.value = null; show.value = false; saved.value = true
    await load(1)
  } catch (error) {
    const status = (error as { status?: number; response?: { status?: number } }).response?.status ?? (error as { status?: number }).status
    if (status === 400) {
      pending.value = null; saveError.value = t('profitOps.costRecords.invalid'); void loadOptions()
    } else { saveError.value = t('profitOps.costRecords.saveError') }
  } finally { saving.value = false }
}
onMounted(() => { void load(1) })
onBeforeUnmount(() => lifetime.abort())
</script>
