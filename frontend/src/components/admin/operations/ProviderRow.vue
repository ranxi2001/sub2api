<template>
  <li class="min-w-0 py-4">
    <div class="grid items-start gap-3 xl:grid-cols-[minmax(10rem,1.4fr)_minmax(6rem,0.65fr)_minmax(6rem,0.65fr)_minmax(7rem,0.8fr)_minmax(3rem,0.4fr)_auto]">
      <div class="min-w-0">
        <button type="button" :aria-expanded="expanded" class="flex max-w-full items-center gap-2 rounded font-semibold hover:text-primary-600" @click="expanded = !expanded">
          <Icon name="chevronRight" size="sm" class="shrink-0" :class="expanded && 'rotate-90'" />
          <span class="truncate" :title="provider.name">{{ provider.name }}</span>
        </button>
        <span v-if="held" class="badge badge-warning ml-6 mt-1">{{ t('matureProviders.connect.held') }}</span>
        <p class="ml-6 truncate text-xs text-gray-500 dark:text-gray-400" :title="provider.base_url">{{ provider.base_url }}</p>
      </div>

      <div class="grid grid-cols-2 gap-2 xl:contents">
        <div class="min-w-0">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.balance') }}</p>
          <p class="font-medium tabular-nums" :data-testid="`provider-${provider.id}-balance`">
            {{ balanceText }}
            <HelpTooltip v-if="metrics?.balance == null && balanceFailure" :content="t(`matureProviders.connect.probe.${balanceFailure}`)" />
          </p>
          <p v-if="metrics?.balance_scope === 'key'" class="text-xs text-gray-500">{{ t('matureProviders.connect.keyBalance') }}</p>
        </div>
        <div>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.today_spend') }}</p>
          <p class="font-medium tabular-nums">{{ formatMoney(metrics?.today_spend, metrics?.currency) }}</p>
        </div>
        <div>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.maxConcurrency') }}</p>
          <p class="font-medium tabular-nums">
            <span v-if="usage?.in_use != null" data-testid="in-use">{{ usage.in_use }}</span>
            <span v-else :title="t('matureProviders.usageUnknown')">—</span>
            / {{ provider.max_concurrency ?? t('matureProviders.unlimited') }}
          </p>
          <progress v-if="usage?.in_use != null && provider.max_concurrency" class="h-1.5 w-full accent-primary-500" :value="usage.in_use" :max="provider.max_concurrency" :aria-label="t('matureProviders.meterLabel', { name: provider.name })" data-testid="meter" />
        </div>
        <div>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.account') }}</p>
          <p class="font-medium tabular-nums">{{ usage?.accounts.length ?? '—' }}</p>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-2 xl:justify-end">
        <button type="button" class="btn btn-secondary btn-sm" :data-testid="`provider-${provider.id}-add`" @click="emit('add')">{{ t('matureProviders.addAccounts') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="holdBusy" :data-testid="`provider-${provider.id}-hold`" @click="emit('hold', !held)">{{ t(held ? 'matureProviders.connect.resume' : 'matureProviders.connect.stop') }}</button>
        <details class="relative">
          <summary class="btn btn-secondary btn-sm" :aria-label="t('matureProviders.more')">⋯</summary>
          <div class="absolute right-0 z-20 mt-2 flex min-w-44 flex-col gap-1 rounded-lg border bg-white p-2 shadow-lg dark:border-dark-600 dark:bg-dark-800">
            <button type="button" class="btn btn-secondary btn-sm" :data-testid="`provider-${provider.id}-edit`" @click="emit('edit')">{{ t('matureProviders.edit') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="refreshing" @click="emit('refresh')">{{ t('matureProviders.refresh') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :data-testid="`provider-${provider.id}-remove`" @click="emit('remove')">{{ t('matureProviders.remove') }}</button>
          </div>
        </details>
      </div>
    </div>
    <p v-if="error" role="alert" class="mt-2 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <p v-if="provider.status === 'disconnected' && provider.last_error && provider.auth_mode !== 'key'" class="mt-2 text-sm text-amber-700 dark:text-amber-300">{{ t('matureProviders.disconnected', { detail: provider.last_error }) }}</p>

    <div v-if="expanded" class="mt-3">
      <p v-if="!accounts.length" class="text-sm text-gray-500">{{ t('matureProviders.noAccounts') }}</p>
      <template v-else>
        <div v-if="picked.length" class="mb-2 flex flex-wrap items-center gap-2 rounded bg-gray-50 p-2 text-sm dark:bg-dark-800">
          <span>{{ t('common.selectedCount', { count: picked.length }) }}</span>
          <button v-for="action in actions" :key="action" class="btn btn-secondary btn-sm" type="button" :disabled="working" :data-testid="`bulk-${action}`" @click="emit('bulk', action, picked)">{{ t(`matureProviders.connect.actions.${action}`) }}</button>
        </div>
        <div class="overflow-x-auto rounded border dark:border-dark-600">
          <table class="w-full min-w-[760px] text-left text-sm">
            <thead class="bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="p-2"><input type="checkbox" :aria-label="t('matureProviders.selectAll')" :checked="picked.length === accounts.length" @change="selectAll" /></th>
                <th v-for="column in columns" :key="column" class="p-2">{{ t(column) }}</th>
              </tr>
            </thead>
            <tbody class="divide-y dark:divide-dark-600">
              <tr v-for="account in accounts" :key="account.id">
                <td class="p-2"><input v-model="selection" type="checkbox" :aria-label="account.name" :value="account.id" /></td>
                <td class="min-w-28 break-words p-2 font-medium">{{ account.name }}</td>
                <td class="p-2">{{ platformLabel(account.platform) }}</td>
                <td class="p-2">{{ account.observation?.groups?.map(item => typeof item === 'string' ? item : item.name).join(', ') || account.observation?.group || (provider.auth_mode !== 'key' ? account.remote_group : '') || '—' }}</td>
                <td class="p-2 tabular-nums">{{ account.observation?.rate ?? '—' }}</td>
                <td class="p-2 tabular-nums">
                  <span v-if="account.observation?.balance == null && account.observation?.failure_reason" :title="t(`matureProviders.connect.probe.${account.observation.failure_reason}`)">
                    {{ account.observation.failure_reason === 'wallet_hidden' ? t('matureProviders.connect.hidden') : t('matureProviders.connect.unavailable') }}
                    <HelpTooltip v-if="account.observation.failure_reason === 'wallet_hidden'" :content="t('matureProviders.connect.probe.wallet_hidden')" />
                  </span>
                  <span v-else>{{ formatMoney(account.observation?.balance, account.observation?.currency) }}</span>
                </td>
                <td class="p-2">{{ account.group_ids?.map(id => groupNames.get(id) ?? '#' + id).join(', ') || '—' }}</td>
                <td class="p-2 tabular-nums">{{ account.in_use ?? '—' }}</td>
                <td class="p-2">
                  <span v-if="account.provider_held" class="badge badge-warning">{{ t('matureProviders.connect.held') }}</span>
                  <span v-else>{{ account.schedulable && account.status === 'active' ? t('matureProviders.connect.enabled') : t(account.status === 'active' ? 'matureProviders.paused' : 'matureProviders.unhealthy') }}</span>
                </td>
                <td class="p-2">
                  <button class="btn btn-secondary btn-sm" type="button" :data-testid="`account-${account.id}-edit`" :disabled="openingAccount === account.id" @click="emit('edit-account', account)">{{ t('matureProviders.editAccount') }}</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <ul v-if="failures.length" role="alert" class="mt-2 space-y-1 text-sm text-red-600 dark:text-red-400">
          <li v-for="failure in failures" :key="failure.id">{{ failure.name }} · {{ failure.message }}</li>
        </ul>
        <p v-else-if="result" role="status" class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ result }}</p>
      </template>
    </div>
  </li>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MatureProvider, ProviderMember, ProviderUsage } from '@/api/admin/matureProviders'
import { platformLabel } from '@/utils/platformColors'
import Icon from '@/components/icons/Icon.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import { formatMoney } from './providerDisplay'

export type BulkAction = 'groups' | 'priority' | 'enable' | 'disable' | 'test' | 'detach'
export type BulkFailure = { id: number; name: string; message: string }
const actions: BulkAction[] = ['groups', 'priority', 'enable', 'disable', 'test', 'detach']
const columns = ['matureProviders.name', 'matureProviders.platform', 'matureProviders.remoteGroup', 'matureProviders.connect.rate', 'matureProviders.balance', 'matureProviders.connect.localGroups', 'matureProviders.concurrent', 'matureProviders.status', 'matureProviders.accountActions']

const props = defineProps<{ provider: MatureProvider; usage?: ProviderUsage; error?: string; openingAccount: number; holdBusy: boolean; refreshing: boolean; working: boolean; failures: BulkFailure[]; result?: string; groupNames: Map<number, string> }>()
const emit = defineEmits<{ add: []; edit: []; remove: []; refresh: []; hold: [held: boolean]; 'edit-account': [account: ProviderMember]; bulk: [action: BulkAction, accounts: ProviderMember[]] }>()
const { t } = useI18n()
const expanded = ref(false)
const selection = ref<number[]>([])
const accounts = computed(() => props.usage?.accounts ?? [])
const picked = computed(() => accounts.value.filter(account => selection.value.includes(account.id)))
const held = computed(() => !!props.provider.hold && Object.keys(props.provider.hold).length > 0)
const metrics = computed(() => props.provider.auth_mode === 'key' ? props.usage?.metrics : props.provider.metrics)
const balanceFailure = computed(() => accounts.value.find(account => account.observation?.failure_reason === 'wallet_hidden')?.observation?.failure_reason
  || accounts.value.find(account => account.observation?.failure_reason)?.observation?.failure_reason)
const balanceText = computed(() => {
  if (metrics.value?.balance != null || props.provider.auth_mode !== 'key') return formatMoney(metrics.value?.balance, metrics.value?.currency)
  if (props.provider.site_type === 'other') return t('matureProviders.connect.noSiteBalance')
  if (balanceFailure.value === 'wallet_hidden') return t('matureProviders.connect.hidden')
  return t(balanceFailure.value ? 'matureProviders.connect.unavailable' : 'matureProviders.balanceUnread')
})
function selectAll(event: Event) { selection.value = (event.target as HTMLInputElement).checked ? accounts.value.map(account => account.id) : [] }
watch(accounts, next => { selection.value = selection.value.filter(id => next.some(account => account.id === id)) })
</script>
