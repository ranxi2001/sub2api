<template>
  <section
    class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900"
    data-testid="account-ops-rules"
  >
    <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
      <div v-if="!channelView">
        <h3 class="text-sm font-semibold">{{ t('accountOps.accountRules') }} <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.accountOpsProviderBalance" :user-id="userId" /></h3>
        <p class="mt-1 text-xs text-gray-500">{{ t('accountOps.rulesOnceSummary') }}</p>
      </div>
      <div v-else class="flex flex-wrap items-center gap-1">
        <button v-for="view in channelViews" :key="view" type="button" :aria-pressed="activeView === view"
          :data-testid="`channel-view-${view}`" class="rounded-lg px-3 py-2 text-sm font-medium"
          :class="activeView === view ? 'bg-primary-50 text-primary-700 dark:bg-primary-950 dark:text-primary-300' : 'text-gray-600 dark:text-gray-300'"
          @click="activeView = view">{{ t(`channelConfig.${view}`) }}</button>
        <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.channelBalanceOverview" :user-id="userId" />
      </div>
      <div class="flex flex-wrap gap-2">
        <slot name="actions" />
        <input v-model="search" class="input w-48 text-sm" :placeholder="t('accountOps.search')" :aria-label="t('accountOps.search')" />
        <select v-if="!channelView || activeView === 'official'" v-model="type" class="input w-auto text-sm" :aria-label="t('accountOps.accountType')">
          <option value="all">{{ t('accountOps.allAccounts') }}</option>
          <option v-if="!channelView" value="apikey">API Key</option>
          <option v-if="!channelView" value="oauth">OAuth</option>
          <option value="temporary">{{ t('accountOps.oauthTemporary') }}</option>
          <option value="long_term">{{ t('accountOps.oauthLongTerm') }}</option>
          <option v-if="!channelView" value="mixed">API Key + OAuth</option>
        </select>
        <select v-model="state" class="input w-auto text-sm" :aria-label="t('accountOps.ruleState')">
          <option value="all">{{ t('accountOps.allStates') }}</option>
          <option v-for="value in states" :key="value" :value="value">{{ t(`accountOps.ruleStates.${value}`) }}</option>
        </select>
      </div>
    </div>
    <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-3 dark:border-dark-700">
      <div class="min-w-0 space-y-1">
        <p class="text-sm font-medium" aria-live="polite">
          {{ selectedGroups.length ? t('accountOps.selectedGroups', { count: selectedGroups.length }) : t('accountOps.directEditHint') }}
          <span v-if="selectedTypes.length" class="ml-2 text-xs text-gray-500">{{ selectedTypes.join(' / ') }}</span>
        </p>
        <p v-if="selectedGroups.length" class="text-xs leading-5 text-gray-500">{{ t('accountOps.batchSelectionHint') }}</p>
      </div>
      <div class="flex shrink-0 items-center gap-3">
        <button v-if="selectedGroups.length" type="button" class="text-sm text-gray-500 hover:underline" :disabled="busy" @click="clearSelection">{{ t('accountOps.clearSelection') }}</button>
        <button type="button" class="btn btn-secondary text-sm" data-testid="batch-edit-rules" :disabled="selectionUnavailable || !selectedGroups.length || !selectedAccounts.length" @click="editBatch">{{ t('accountOps.batchEditRules') }}</button>
      </div>
    </div>
    <div class="overflow-x-auto">
      <table class="w-full min-w-[820px] text-left text-sm">
        <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800">
          <tr>
            <th class="w-12 py-3 pl-5 pr-2">
              <input type="checkbox" data-testid="select-visible-groups" :aria-label="t(channelView ? 'channelConfig.pageSelect' : 'accountOps.selectVisibleGroups')" :checked="allVisibleSelected" :indeterminate="someVisibleSelected && !allVisibleSelected" :disabled="selectionUnavailable || !selectableRows.length" @change="selectVisible(($event.target as HTMLInputElement).checked)" />
            </th>
            <th class="px-3 py-3">{{ t(channelView ? `channelConfig.${activeView}` : 'accountOps.accountGroup') }}</th>
            <th class="px-4 py-3">{{ t('accountOps.metric') }}</th>
            <th class="px-4 py-3">{{ t('accountOps.currentValue') }}</th>
            <th class="px-4 py-3">{{ t('accountOps.ruleSummary') }}</th>
            <th class="px-5 py-3 text-right">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in visibleRows" :key="row.group.id" class="border-t border-gray-100 dark:border-dark-700" :data-testid="`rule-row-${row.group.id}`">
            <td class="py-4 pl-5 pr-2">
              <input type="checkbox" :data-testid="`select-group-${row.group.id}`" :aria-label="t('accountOps.selectGroup', { name: row.group.name })" :checked="selectedIds.has(row.group.id)" :disabled="selectionUnavailable || row.group.mode === 'account'" @change="selectGroup(row.group.id, ($event.target as HTMLInputElement).checked)" />
            </td>
            <td class="px-3 py-4">
              <p class="font-medium text-gray-900 dark:text-gray-100">{{ row.group.name }}</p>
              <p v-if="!channelView" class="mt-1 text-xs text-gray-500">{{ row.group.site || row.group.provider || '—' }} · {{ t('accountOps.groupMemberCount', { count: row.accounts.length }) }}</p>
              <details v-if="channelView && row.accounts.length" class="mt-1 text-xs text-gray-500">
                <summary class="cursor-pointer">{{ t('channelConfig.memberDetails', { count: row.accounts.length }) }}</summary>
                <div v-for="account in row.accounts" :key="account.account_id" class="mt-1">
                  <AccountOpsBalanceNotification v-if="account.type === 'apikey'" :account="account" :config="config" :user-id="userId" :disabled="selectionUnavailable" @saved="emit('saved', $event)" />
                  <template v-else>
                    <AccountOpsLifecycleSelector :account="account" :user-id="userId" :disabled="selectionUnavailable" @updated="emit('refresh')" />
                    <span v-for="window in account.usage_windows" :key="window.window" class="mr-2">
                      {{ window.label }} · {{ window.status === 'ok' && window.used_percent != null ? `${window.used_percent.toFixed(1)}%` : t(`accountOps.observations.${window.status}`) }}
                    </span>
                  </template>
                </div>
              </details>
              <template v-if="!channelView">
                <p class="mt-1 max-w-72 truncate text-xs text-gray-500" :title="row.memberNames">{{ row.memberNames || t('accountOps.noAccountGroups') }}</p>
                <a v-if="row.group.provider_id" href="/admin/channel-operations" class="mt-1 inline-block text-xs text-primary-600">{{ t('accountOps.providerBalanceSource') }} #{{ row.group.provider_id }}</a>
                <p v-if="row.balanceAccounts.length > 1" class="mt-1 text-xs text-gray-500">{{ t('accountOps.sharedBalanceHint') }}</p>
                <AccountOpsBalanceNotification v-for="account in row.balanceAccounts" :key="`balance-${account.account_id}`" :account="account" :config="config" :user-id="userId" :disabled="selectionUnavailable" @saved="emit('saved', $event)" />
                <AccountOpsLifecycleSelector v-for="account in row.quotaAccounts" :key="account.account_id" :account="account" :user-id="userId" :disabled="selectionUnavailable" @updated="emit('refresh')" />
              </template>
            </td>
            <td class="px-4 py-4 text-xs text-gray-500">
              <span v-if="row.balanceAccounts.length" class="block">{{ t('accountOps.balanceMetric') }}</span>
              <span v-if="row.quotaAccounts.length" class="mt-1 block">{{ t('accountOps.quotaMetric') }}</span>
              <span v-if="!row.balanceAccounts.length && !row.quotaAccounts.length">—</span>
              <span v-if="row.quotaWindow" class="mt-1 block">{{ row.quotaWindow }}</span>
            </td>
            <td class="px-4 py-4">
              <AccountOpsBalanceStatus v-if="row.balanceAccounts.length" :accounts="row.balanceAccounts.slice(0, 1)" :disabled="selectionUnavailable" @updated="emit('refresh')" />
              <p v-if="row.quotaValue" class="mt-1 font-mono text-xs">{{ row.quotaValue }}</p>
              <span v-if="row.state !== 'unknown' || row.quotaAccounts.length || row.balanceAccounts.some(account => account.balance_status === 'ok')" class="mt-1 inline-block text-xs" :class="row.state === 'warning' ? 'text-amber-700 dark:text-amber-400' : row.state === 'normal' ? 'text-emerald-700 dark:text-emerald-400' : 'text-gray-500'">{{ t(`accountOps.ruleStates.${row.state}`) }}</span>
            </td>
            <td class="px-4 py-4">
              <template v-if="row.balanceRule || row.quotaRule">
                <p v-if="row.balanceRule" class="text-xs">≤ {{ row.balanceRule.threshold.toFixed(2) }} {{ row.balanceRule.unit }}</p>
                <p v-if="row.quotaRule" class="mt-1 text-xs">≥ {{ row.quotaRule.threshold_percent }}%</p>
                <p class="mt-1 text-xs text-gray-500">{{ policy(row) }}</p>
              </template>
              <span v-else class="text-xs text-gray-400">{{ t('accountOps.ruleStates.unconfigured') }}</span>
            </td>
            <td class="px-5 py-4">
              <div class="flex items-center justify-end gap-4">
                <label v-if="row.balanceRule || row.quotaRule" class="flex items-center gap-1.5 text-xs text-gray-500">
                  <input type="checkbox" :data-testid="`toggle-rule-${row.group.id}`" :checked="row.balanceRule?.enabled ?? row.quotaRule?.enabled" :disabled="busy" :aria-label="`${row.group.name} ${t('accountOps.ruleEnabled')}`" @change="emit('toggle', row.group, row.accounts, ($event.target as HTMLInputElement).checked)" />
                  {{ t('accountOps.channelEnabled') }}
                </label>
                <button type="button" class="text-sm text-primary-600 hover:underline" :data-testid="`edit-rule-${row.group.id}`" :disabled="selectionUnavailable" @click="editRow(row)">{{ t(row.group.mode === 'account' ? 'accountOps.manageGroups' : 'accountOps.editRule') }}</button>
              </div>
              <slot v-if="channelView && activeView === 'wallets'" name="row-actions" :group="row.group" />
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <Pagination v-if="channelView && filtered.length > pageSize" :page="page" :page-size="pageSize" :total="filtered.length"
      :show-page-size-selector="false" :show-jump="false" @update:page="page = $event" />
    <details class="border-t border-gray-100 dark:border-dark-700" data-testid="failure-settings"><summary class="cursor-pointer px-5 py-3 text-sm text-gray-500">{{ t('accountOps.failureSettingsSummary') }}</summary><slot name="global-settings" /></details>
    <p v-if="error" role="status" class="px-5 py-3 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <p v-if="loading" role="status" class="p-8 text-center text-sm text-gray-500">{{ t('common.loading') }}</p>
    <p v-else-if="!filtered.length && !error" class="p-8 text-center text-sm text-gray-500">{{ t(channelView && activeView === 'wallets' ? 'channelConfig.emptyWallets' : 'accountOps.noThresholdAccounts') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Pagination from '@/components/common/Pagination.vue'
import { channelRuleGroups, type ChannelRuleView } from './channelRuleGroups'
import AccountOpsBalanceStatus from './AccountOpsBalanceStatus.vue'
import AccountOpsLifecycleSelector from './AccountOpsLifecycleSelector.vue'
import AccountOpsBalanceNotification from './AccountOpsBalanceNotification.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useI18n } from 'vue-i18n'
import type { AccountOpsConfig, AccountOpsGroup, AccountOpsThresholdAccount } from '@/api/admin/accountOps'

interface GroupRow {
  group: AccountOpsGroup
  accounts: AccountOpsThresholdAccount[]
  balanceAccounts: AccountOpsThresholdAccount[]
  quotaAccounts: AccountOpsThresholdAccount[]
  balanceRule?: NonNullable<AccountOpsConfig['balance_thresholds']>[number]
  quotaRule?: NonNullable<AccountOpsConfig['quota_thresholds']>[number]
  quotaValue: string
  quotaWindow: string
  memberNames: string
  state: string
}

const props = withDefaults(defineProps<{ channelView?: boolean; scoped?: boolean; userId?: number | null; accounts: AccountOpsThresholdAccount[]; groups?: AccountOpsGroup[]; config: AccountOpsConfig; loading: boolean; ready: boolean; error: string; busy?: boolean }>(), { groups: () => [] })
const emit = defineEmits<{ (event: 'refresh'): void; (event: 'saved', config: AccountOpsConfig): void; (event: 'batch-edit', accounts: AccountOpsThresholdAccount[]): void; (event: 'edit-group', group: AccountOpsGroup): void; (event: 'toggle', group: AccountOpsGroup, accounts: AccountOpsThresholdAccount[], enabled: boolean): void }>()
const { t } = useI18n()
const search = ref(''), type = ref('all'), state = ref('all'), selectedIds = ref(new Set<string>())
const channelViews: ChannelRuleView[] = ['wallets', 'official', 'other']
const activeView = ref<ChannelRuleView>('wallets')
const page = ref(1)
const pageSize = 10
const states = ['warning', 'normal', 'unknown', 'unconfigured', 'disabled']
const accountByID = computed(() => new Map(props.accounts.map(account => [account.account_id, account])))
const groups = computed(() => {
  const result = props.groups.filter(group => group.mode === 'manual').map(group => ({ ...group, account_ids: Array.isArray(group.account_ids) ? [...group.account_ids] : [] }))
  const known = new Set(result.map(group => group.id))
  for (const account of props.accounts) {
    if (account.group_mode !== 'manual' || !account.group_id || known.has(account.group_id)) continue
    result.push({ id: account.group_id, name: account.group_name || account.group_id, default_name: account.group_name || account.group_id, provider_id: account.provider_id, provider: account.platform, site: account.platform, mode: 'manual', account_ids: props.accounts.filter(member => member.group_id === account.group_id).map(member => member.account_id) })
    known.add(account.group_id)
  }
  return result
})
function metricState(account: AccountOpsThresholdAccount, rule: GroupRow['balanceRule'] | GroupRow['quotaRule'] | undefined): string {
  if (!rule) return 'unconfigured'
  if (!rule.enabled) return 'disabled'
  if ('unit' in rule) {
    if (account.balance_status !== 'ok' || account.balance == null || rule.unit !== account.unit) return 'unknown'
    return account.balance <= rule.threshold ? 'warning' : 'normal'
  }
  const selected = rule.window || 'any'
  const windows = account.usage_windows.filter(item => selected === 'any' || selected === '' || selected === item.window)
  const valid = windows.filter(item => item.status === 'ok' && item.used_percent != null && Number.isFinite(item.used_percent))
  if (!windows.length || valid.length !== windows.length) return 'unknown'
  return valid.some(item => item.used_percent! >= rule.threshold_percent) ? 'warning' : 'normal'
}
function metricValue(account: AccountOpsThresholdAccount, rule: GroupRow['balanceRule'] | GroupRow['quotaRule'] | undefined): string {
  if (!rule) return ''
  if ('unit' in rule) return account.balance_status === 'ok' && account.balance != null ? `${account.balance.toFixed(2)} ${account.unit}` : t(`accountOps.observations.${account.balance_status}`)
  const selected = rule.window || 'any'
  const current = account.usage_windows.find(item => (selected === 'any' || selected === '' || selected === item.window) && item.status === 'ok' && item.used_percent != null)
  return current ? `${current.used_percent!.toFixed(1)}%` : t('accountOps.observations.unknown')
}
const displayedGroups = computed(() => props.channelView
  ? channelRuleGroups(groups.value, props.accounts, activeView.value, !!props.scoped)
  : groups.value)
const rows = computed<GroupRow[]>(() => displayedGroups.value.map(group => {
  const accounts = group.account_ids.map(id => accountByID.value.get(id)).filter((account): account is AccountOpsThresholdAccount => !!account)
  const balanceAccounts = accounts.filter(account => account.type === 'apikey')
  const quotaAccounts = accounts.filter(account => account.type === 'oauth')
  const balanceRule = balanceAccounts.map(account => props.config.balance_thresholds?.find(rule => rule.account_id === account.account_id)).find((rule): rule is NonNullable<GroupRow['balanceRule']> => !!rule)
  const quotaRule = quotaAccounts.map(account => props.config.quota_thresholds?.find(rule => rule.account_id === account.account_id)).find((rule): rule is NonNullable<GroupRow['quotaRule']> => !!rule)
  const statesForGroup = [...balanceAccounts.slice(0, 1).map(account => metricState(account, balanceRule)), ...quotaAccounts.map(account => metricState(account, quotaRule))]
  const rowState = statesForGroup.includes('warning') ? 'warning' : statesForGroup.includes('unknown') ? 'unknown' : statesForGroup.length > 0 && statesForGroup.every(value => value === 'disabled') ? 'disabled' : statesForGroup.length > 0 && statesForGroup.every(value => value === 'unconfigured') ? 'unconfigured' : 'normal'
  return { group, accounts, balanceAccounts, quotaAccounts, balanceRule, quotaRule, quotaValue: quotaRule && quotaAccounts[0] ? metricValue(quotaAccounts[0], quotaRule) : '', quotaWindow: quotaRule?.window && quotaRule.window !== 'any' ? quotaRule.window : '', memberNames: accounts.map(account => account.account_name).join('、'), state: rowState }
}))
const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return rows.value.filter(row => {
    const hasType = type.value === 'all' || (['temporary', 'long_term'].includes(type.value) && row.quotaAccounts.some(account => (account.oauth_lifecycle || 'temporary') === type.value)) || (type.value === 'apikey' && row.balanceAccounts.length > 0 && row.quotaAccounts.length === 0) || (type.value === 'oauth' && row.quotaAccounts.length > 0 && row.balanceAccounts.length === 0) || (type.value === 'mixed' && row.balanceAccounts.length > 0 && row.quotaAccounts.length > 0)
    const matches = !needle || `${row.group.name} ${row.group.id} ${row.group.site} ${row.memberNames}`.toLowerCase().includes(needle)
    return hasType && (state.value === 'all' || row.state === state.value) && matches
  })
})
const visibleRows = computed(() => props.channelView
  ? filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize)
  : filtered.value)
const selectableRows = computed(() => visibleRows.value.filter(row => row.group.mode !== 'account'))
watch([search, type, state], () => { page.value = 1 })
watch(activeView, () => { type.value = 'all'; state.value = 'all'; search.value = ''; page.value = 1; clearSelection() })
watch(() => filtered.value.length, length => { page.value = Math.min(page.value, Math.max(1, Math.ceil(length / pageSize))) })
const selectionUnavailable = computed(() => props.busy || props.loading || !props.ready || !!props.error)
const selectedGroups = computed(() => filtered.value.filter(row => selectedIds.value.has(row.group.id)))
const selectedAccounts = computed(() => {
  const unique = new Map<number, AccountOpsThresholdAccount>()
  for (const row of selectedGroups.value) for (const account of row.accounts) unique.set(account.account_id, account)
  return [...unique.values()]
})
const selectedTypes = computed(() => [...(selectedAccounts.value.some(account => account.type === 'apikey') ? ['API Key'] : []), ...(selectedAccounts.value.some(account => account.type === 'oauth') ? ['OAuth'] : [])])
const allVisibleSelected = computed(() => selectableRows.value.length > 0 && selectableRows.value.every(row => selectedIds.value.has(row.group.id)))
const someVisibleSelected = computed(() => selectableRows.value.some(row => selectedIds.value.has(row.group.id)))
const policy = (row: GroupRow) => {
  const rules = [row.balanceRule, row.quotaRule].filter(Boolean)
  const alert = rules.some(rule => rule?.notify_alert ?? true), recovery = rules.some(rule => rule?.notify_recovery ?? true)
  return t(alert ? (recovery ? 'accountOps.policyBoth' : 'accountOps.policyAlert') : (recovery ? 'accountOps.policyRecovery' : 'accountOps.policyRecord'))
}
function clearSelection() { selectedIds.value = new Set() }
watch([type, state], clearSelection, { flush: 'sync' })
watch(filtered, visible => { const visibleIDs = new Set(visible.map(row => row.group.id)); selectedIds.value = new Set([...selectedIds.value].filter(id => visibleIDs.has(id))) }, { flush: 'sync' })
function selectGroup(id: string, checked: boolean) { if (selectionUnavailable.value) return; const next = new Set(selectedIds.value); if (checked) next.add(id); else next.delete(id); selectedIds.value = next }
function selectVisible(checked: boolean) {
  if (selectionUnavailable.value) return
  const next = new Set(selectedIds.value)
  for (const row of selectableRows.value) {
    if (checked) next.add(row.group.id)
    else next.delete(row.group.id)
  }
  selectedIds.value = next
}
function editRow(row: GroupRow) {
  if (selectionUnavailable.value) return
  if (row.group.mode !== 'account' && row.accounts.length) emit('batch-edit', row.accounts)
  else emit('edit-group', row.group)
}
function editBatch() { if (!selectionUnavailable.value && selectedAccounts.value.length) emit('batch-edit', selectedAccounts.value) }
defineExpose({ clearSelection })
</script>
