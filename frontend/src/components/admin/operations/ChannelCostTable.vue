<template>
  <section class="card min-w-0 space-y-4 p-4" data-testid="channel-cost-table">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2">
        <h2 class="text-lg font-semibold">{{ t('profitOps.costRecords.title') }}</h2>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.channelCostRecords" :user-id="auth.user?.id" />
      </div>
      <button class="btn btn-secondary" :disabled="loading" @click="load(page)">{{ t('profitOps.costRecords.refresh') }}</button>
    </header>
    <p class="text-sm text-gray-500">{{ t('profitOps.costRecords.description') }}</p>
    <div class="flex flex-wrap items-end gap-3">
      <label class="min-w-48 text-sm">{{ t('profitOps.costRecords.channel') }}
        <select v-model="channelId" class="input mt-1 w-full" data-testid="cost-filter-channel" @change="load(1)">
          <option value="">{{ t('profitOps.costRecords.allChannels') }}</option>
          <option v-for="channel in channels" :key="channel.id" :value="channel.id">{{ channel.name }}</option>
        </select>
      </label>
      <label class="min-w-40 text-sm">{{ t('profitOps.costRecords.method') }}
        <select v-model="method" class="input mt-1 w-full" data-testid="cost-filter-method" @change="load(1)">
          <option value="">{{ t('profitOps.costRecords.allMethods') }}</option>
          <option v-for="value in CHANNEL_PAYMENT_METHODS" :key="value" :value="value">{{ t('profitOps.costRecords.methods.' + value) }}</option>
        </select>
      </label>
      <button type="button" class="btn btn-secondary" @click="reset">{{ t('profitOps.costRecords.reset') }}</button>
    </div>
    <p v-if="loading" role="status">{{ t('profitOps.costRecords.loading') }}</p>
    <p v-else-if="error" role="alert" class="text-sm text-red-600">{{ t('profitOps.costRecords.loadError') }}</p>
    <template v-else-if="result">
      <p v-if="!result.items.length" class="py-6 text-center text-sm text-gray-500">{{ t('profitOps.costRecords.empty') }}</p>
      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[650px] text-left text-sm">
          <thead><tr class="border-b dark:border-dark-700">
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.channel') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.amount') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.currency') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.method') }}</th>
            <th scope="col" class="px-3 py-3">{{ t('profitOps.costRecords.time') }}</th>
          </tr></thead>
          <tbody><tr v-for="record in result.items" :key="record.id" class="border-b dark:border-dark-700">
            <td class="px-3 py-3">{{ record.channel_name }}</td>
            <td class="px-3 py-3 font-medium tabular-nums">{{ record.amount }}</td>
            <td class="px-3 py-3">{{ t('profitOps.costRecords.' + record.currency) }}</td>
            <td class="px-3 py-3">{{ t('profitOps.costRecords.methods.' + record.payment_method) }}</td>
            <td class="whitespace-nowrap px-3 py-3">{{ new Date(record.recharged_at).toLocaleString(locale, { timeZoneName: 'short' }) }}</td>
          </tr></tbody>
        </table>
      </div>
      <div class="flex flex-wrap items-center justify-end gap-3 text-sm">
        <span>{{ t('profitOps.costRecords.pagination', { page, total: result.total }) }}</span>
        <button class="btn btn-secondary" :disabled="page <= 1" @click="load(page - 1)">{{ t('profitOps.previous') }}</button>
        <button class="btn btn-secondary" :disabled="page * result.page_size >= result.total" @click="load(page + 1)">{{ t('profitOps.next') }}</button>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { CHANNEL_PAYMENT_METHODS, listChannelCostRecords, type ChannelPaymentMethod, type ChannelCostPage } from '@/api/admin/channelCostRecords'

const { t, locale } = useI18n(), auth = useAuthStore()
const channelId = ref(''), method = ref<ChannelPaymentMethod | ''>(''), page = ref(1)
const loading = ref(false), error = ref(false), result = shallowRef<ChannelCostPage | null>(null)
const channels = ref<ChannelCostPage['channels']>([])
let request = 0, controller: AbortController | undefined, alive = true
async function load(next = 1) {
  const id = ++request
  controller?.abort(); controller = new AbortController()
  loading.value = true; error.value = false
  try {
    const data = await listChannelCostRecords({ channel_id: channelId.value, payment_method: method.value, page: next }, controller.signal)
    if (alive && id === request) { result.value = data; channels.value = data.channels; page.value = data.page }
  } catch { if (alive && id === request) error.value = true }
  finally { if (alive && id === request) loading.value = false }
}
function reset() { channelId.value = ''; method.value = ''; void load(1) }
function showChannel(id: string) { channelId.value = id; method.value = ''; return load(1) }
defineExpose({ showChannel, refresh: () => load(page.value) })
onMounted(() => { void load(1) })
onBeforeUnmount(() => { alive = false; controller?.abort() })
</script>
