<template>
  <section class="min-w-0" :aria-label="t('channelConfig.title')">
    <div v-if="shownDiscoveries.length" class="mb-4 space-y-2">
      <div v-for="entry in shownDiscoveries" :key="entry.base_url" class="flex flex-wrap items-center gap-2 rounded-lg bg-primary-50 px-4 py-2 text-sm dark:bg-primary-950/30">
        <p class="flex-1">{{ t('matureProviders.connect.discovered', { host: upstreamHost(entry.base_url), count: entry.count }) }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="openImport(entry)">{{ t('matureProviders.connect.takeIn') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" @click="dismiss(entry)">{{ t('matureProviders.connect.dismiss') }}</button>
      </div>
    </div>
    <div class="card min-w-0 p-4 sm:p-5">
      <div v-if="total > 5 || filtering" class="mb-3 flex items-center gap-2">
        <SearchInput v-model="query" class="min-w-0 flex-1" :placeholder="t('matureProviders.search')" @search="reload" />
        <select v-model="status" :aria-label="t('matureProviders.status')" class="input w-auto" @change="reload">
          <option value="">{{ t('matureProviders.allStatuses') }}</option>
          <option v-for="state in states" :key="state" :value="state">{{ t(`matureProviders.state.${state}`) }}</option>
        </select>
      </div>
      <p v-if="loadError" role="alert" class="p-3 text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
      <p v-if="loading && !providers.length" role="status" class="py-10 text-center text-sm text-gray-500">{{ t('matureProviders.loading') }}</p>
      <div v-else-if="!loadError && !providers.length" class="py-8 text-center text-sm text-gray-500" data-testid="provider-empty">
        <p>{{ t(filtering ? 'matureProviders.noMatch' : 'matureProviders.empty') }}</p>
        <button v-if="!filtering" type="button" class="btn btn-primary mt-4" data-testid="provider-add" @click="openNew">{{ t('matureProviders.connect.add') }}</button>
      </div>
      <ul v-if="providers.length" class="divide-y divide-gray-100 dark:divide-dark-700">
        <ProviderRow v-for="provider in providers" :key="provider.id" :provider="provider" :usage="usage.get(provider.id)" :group-names="groupNames"
          :refreshing="refreshing.has(provider.id)" :error="rowErrors.get(provider.id)" :opening-account="openingAccount" :hold-busy="holdBusy === provider.id"
          :working="working !== 0" :failures="failures.get(provider.id) ?? []" :result="bulkResults.get(provider.id)"
          @add="connection = { provider }" @edit="form = provider" @remove="deleting = provider" @refresh="refresh(provider)"
          @hold="held => changeHold(provider, held)" @edit-account="account => editAccount(provider, account)"
          @bulk="(action, accounts) => chooseBulk(provider, action, accounts)" />
      </ul>
      <p v-if="usageFailed" role="status" class="mt-3 text-sm text-amber-700 dark:text-amber-300">{{ t('matureProviders.usageFailed') }}</p>
      <div v-if="total > pageSize" class="mt-4 flex items-center justify-between gap-3 text-sm text-gray-600 dark:text-gray-300">
        <span>{{ t('matureProviders.pageOf', { page, total }) }}</span>
        <div class="flex gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || page <= 1" @click="turn(-1)">{{ t('matureProviders.previous') }}</button>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || page * pageSize >= total" @click="turn(1)">{{ t('matureProviders.next') }}</button>
        </div>
      </div>
    </div>

    <ProviderFormDialog v-if="form" :key="form.id" :provider="form" @close="form = undefined" @saved="saved" />
    <ProviderAddAccountsDialog v-if="connection" :provider="connection.provider" :discovery="connection.discovery" :discoveries="discoveries" @close="connection = undefined" @changed="accountsChanged" />
    <EditAccountModal v-if="editing" :key="editing.id" show :account="editing" :proxies="proxies" :proxies-loading="proxiesLoading" :proxies-load-error="proxiesError" :groups="groups" @retry-proxies="loadProxies" @close="editing = null" @updated="pollUsage" />
    <ConfirmDialog :show="!!deleting" danger :title="t('matureProviders.removeTitle', { name: deleting?.name })" :message="deleteMessage" :confirm-text="t('matureProviders.remove')" @confirm="remove" @cancel="deleting = undefined" />
    <ConfirmDialog :show="!!holdConflict" danger :title="t('matureProviders.connect.stop')" :message="t('matureProviders.connect.emptyGroups')" :confirm-text="t('matureProviders.connect.stop')" @confirm="confirmHold" @cancel="holdConflict = undefined">
      <ul class="list-disc space-y-1 pl-5 text-sm">
        <li v-for="group in holdConflict?.groups" :key="group.id">{{ group.name }}</li>
      </ul>
    </ConfirmDialog>
    <BaseDialog v-if="bulk" show :title="t(`matureProviders.connect.actions.${bulk.action}`)" width="narrow" @close="bulk = undefined">
      <p class="mb-3 text-sm text-gray-600 dark:text-gray-400">{{ t(`matureProviders.connect.bulkText.${bulk.action}`, { count: bulk.accounts.length }) }}</p>
      <GroupSelector v-if="bulk.action === 'groups'" v-model="bulkGroups" :groups="bulkGroupOptions" :label="t('matureProviders.connect.replaceGroups')" />
      <label v-if="bulk.action === 'priority'" class="block text-sm">
        {{ t('admin.accounts.priority') }}
        <input v-model.number="bulkPriority" class="input mt-1 w-full" type="number" min="1" step="1" />
      </label>
      <div v-for="account in bulkGateways" :key="account.id" class="mt-3 rounded border p-3 dark:border-dark-600">
        <p class="text-sm font-medium">{{ account.name }}</p>
        <p v-if="!account.group_ids?.length" class="text-xs text-amber-700 dark:text-amber-300">{{ t('matureProviders.noGroupHint') }}</p>
        <template v-else>
          <label class="mt-2 block text-sm">
            {{ t('matureProviders.connect.testModel') }}
            <input v-model.trim="bulkModelIDs[account.id]" type="text" :list="`upstream-test-models-${account.id}`" class="input mt-1 w-full" @focus="loadTestModels(account.id)" />
            <datalist :id="`upstream-test-models-${account.id}`">
              <option v-for="model in testModels[account.id] ?? []" :key="model" :value="model" />
            </datalist>
          </label>
          <label v-if="account.group_ids.length > 1" class="mt-2 block text-sm">
            {{ t('matureProviders.connect.localGroups') }}
            <select v-model.number="bulkTestGroups[account.id]" class="input mt-1 w-full">
              <option v-for="id in account.group_ids" :key="id" :value="id">{{ groupNames.get(id) ?? '#' + id }}</option>
            </select>
          </label>
        </template>
      </div>
      <template #footer>
        <div class="flex flex-wrap justify-end gap-2">
          <button class="btn btn-secondary" type="button" @click="bulk = undefined">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" type="button" :disabled="bulkInvalid" @click="runBulk">{{ t('common.confirm') }}</button>
        </div>
      </template>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { deleteProvider, discoverProviders, getProvider, getProviderUsage, listProviders, refreshProvider, removeProviderAccount, setProviderHold, type DiscoveredProvider, type MatureProvider, type ProviderMember, type ProviderUsage } from '@/api/admin/matureProviders'
import { bulkUpdate, getAvailableModels, getById as getAccount } from '@/api/admin/accounts'
import { buildApiUrl } from '@/api/client'
import { getAll as getGroups } from '@/api/admin/groups'
import { getAllWithCount as getProxies } from '@/api/admin/proxies'
import type { Account, AdminGroup, Proxy } from '@/types'
import { consumeAccountTestStream } from '@/utils/accountTestStream'
import { providerErrorText } from '@/utils/providerErrors'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import ProviderAddAccountsDialog from './ProviderAddAccountsDialog.vue'
import ProviderFormDialog from './ProviderFormDialog.vue'
import ProviderRow, { type BulkAction, type BulkFailure } from './ProviderRow.vue'
import { upstreamHost } from './providerDisplay'

const EditAccountModal = defineAsyncComponent(() => import('@/components/account/EditAccountModal.vue').then(module => module.default))

const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const states = ['unknown', 'connected', 'disconnected'] as const
const pageSize = 20
const providers = ref<MatureProvider[]>([])
const total = ref(0), page = ref(1), query = ref(''), status = ref('')
const loading = ref(false), loadError = ref('')
const rowErrors = ref(new Map<number, string>())
const refreshing = ref(new Set<number>())
const filtering = computed(() => !!(query.value || status.value))
const form = ref<MatureProvider>()
const connection = ref<{ provider?: MatureProvider; discovery?: DiscoveredProvider }>()
const deleting = ref<MatureProvider>()
const discoveries = ref<DiscoveredProvider[]>([])
const ignored = ref(new Set<string>())
const dismissKey = computed(() => `sub2api:upstream-connect-dismissed:${auth.user?.id ?? ''}`)
const shownDiscoveries = computed(() => discoveries.value.filter(entry => !ignored.value.has(entry.base_url)))
const usage = ref(new Map<number, ProviderUsage>()), usageFailed = ref(false)
const groups = ref<AdminGroup[]>([])
const groupNames = computed(() => new Map(groups.value.map(group => [group.id, group.name])))

let listing: AbortController | undefined
let discovering: AbortController | undefined
async function load() {
  listing?.abort()
  const request = listing = new AbortController()
  loading.value = true
  loadError.value = ''
  try {
    const result = await listProviders({ search: query.value, status: status.value, page: page.value, page_size: pageSize }, request.signal)
    if (request.signal.aborted) return
    providers.value = result.items
    total.value = result.total
    void pollUsage()
  } catch (error) { if (!request.signal.aborted) loadError.value = providerErrorText(error, t) }
  finally { if (!request.signal.aborted) loading.value = false }
}
async function discover() {
  discovering?.abort()
  const request = discovering = new AbortController()
  try {
    const items = await discoverProviders(request.signal)
    if (!request.signal.aborted) discoveries.value = items ?? []
  } catch { /* The upstream list remains available if discovery fails. */ }
}
function reload() { page.value = 1; void load() }
function turn(step: number) { page.value += step; void load() }
function openNew() { connection.value = {} }
function openImport(discovery: DiscoveredProvider) { connection.value = { discovery } }
function dismiss(entry: DiscoveredProvider) {
  ignored.value.add(entry.base_url)
  try { localStorage.setItem(dismissKey.value, JSON.stringify([...ignored.value])) } catch { /* Keep it hidden for this visit. */ }
}
function changed() { emit('changed'); void load(); void discover() }
function put(provider: MatureProvider) { providers.value = providers.value.map(old => old.id === provider.id ? provider : old) }
function accountsChanged(provider: MatureProvider) {
  changed()
  if (provider.auth_mode === 'key') void refresh(provider).then(pollUsage)
}
function saved(provider: MatureProvider) { form.value = undefined; put(provider); changed() }

let timer: ReturnType<typeof setTimeout> | undefined, polling: AbortController | undefined, alive = true
async function pollUsage() {
  clearTimeout(timer)
  polling?.abort()
  if (!alive || document.hidden || !providers.value.length) return
  const request = polling = new AbortController()
  try {
    const items = await getProviderUsage(providers.value.map(provider => provider.id), request.signal)
    if (request.signal.aborted) return
    usage.value = new Map(items.map(item => [item.provider_id, item]))
    usageFailed.value = false
  } catch { if (!request.signal.aborted) usageFailed.value = true }
  if (!request.signal.aborted) timer = setTimeout(pollUsage, 5000)
}

async function refresh(provider: MatureProvider) {
  if (refreshing.value.has(provider.id)) return
  refreshing.value.add(provider.id)
  rowErrors.value.delete(provider.id)
  try { put(await refreshProvider(provider)) } catch (error) {
    rowErrors.value.set(provider.id, providerErrorText(error, t))
    try { put(await getProvider(provider.id)) } catch { /* Keep last saved settings. */ }
  } finally { refreshing.value.delete(provider.id) }
}
async function refreshAll() {
  await load()
  void discover()
  for (const provider of providers.value) await refresh(provider)
  void pollUsage()
  emit('changed')
}
defineExpose({ openNew, refreshAll })

const deleteMessage = computed(() => {
  const count = usage.value.get(deleting.value?.id ?? 0)?.accounts.length ?? 0
  return count ? t('matureProviders.removeNoteAccounts', { count }) : t('matureProviders.removeNote')
})
async function remove() {
  const provider = deleting.value
  if (!provider) return
  deleting.value = undefined
  try {
    await deleteProvider(provider)
    if (providers.value.length === 1 && page.value > 1) page.value--
    changed()
  } catch (error) { rowErrors.value.set(provider.id, providerErrorText(error, t)) }
}

const holdBusy = ref(0)
const holdConflict = ref<{ provider: MatureProvider; groups: { id: number; name: string }[] }>()
async function changeHold(provider: MatureProvider, held: boolean, confirm = false) {
  if (holdBusy.value) return
  holdBusy.value = provider.id
  rowErrors.value.delete(provider.id)
  try {
    await setProviderHold(provider.id, held, confirm)
    put(await getProvider(provider.id))
    void pollUsage()
  } catch (error) {
    const response = error as { reason?: string; metadata?: { groups?: string } }
    if (response.reason === 'PROVIDER_HOLD_EMPTIES_GROUPS' && response.metadata?.groups) {
      try {
        holdConflict.value = { provider, groups: JSON.parse(response.metadata.groups) }
      } catch { rowErrors.value.set(provider.id, t('matureProviders.connect.emptyGroups')) }
    } else rowErrors.value.set(provider.id, providerErrorText(error, t))
  } finally { holdBusy.value = 0 }
}
function confirmHold() {
  const conflict = holdConflict.value
  holdConflict.value = undefined
  if (conflict) void changeHold(conflict.provider, true, true)
}

const editing = shallowRef<Account | null>(null), openingAccount = ref(0)
const proxies = ref<Proxy[]>([]), proxiesLoading = ref(false), proxiesError = ref(false)
async function loadProxies() {
  proxiesLoading.value = true
  proxiesError.value = false
  try { proxies.value = await getProxies() } catch { proxiesError.value = true }
  finally { proxiesLoading.value = false }
}
async function editAccount(provider: MatureProvider, account: ProviderMember) {
  openingAccount.value = account.id
  rowErrors.value.delete(provider.id)
  try {
    const detail = await getAccount(account.id)
    if (!alive || openingAccount.value !== account.id) return
    editing.value = detail
    void loadProxies()
  } catch (error) {
    if (openingAccount.value !== account.id) return
    rowErrors.value.set(provider.id, providerErrorText(error, t))
    void pollUsage()
  } finally { if (openingAccount.value === account.id) openingAccount.value = 0 }
}

const bulk = ref<{ provider: MatureProvider; action: BulkAction; accounts: ProviderMember[] }>()
const bulkGroups = ref<number[]>([])
const bulkPriority = ref<number | ''>('')
const bulkModelIDs = ref<Record<number, string>>({})
const bulkTestGroups = ref<Record<number, number>>({})
const testModels = ref<Record<number, string[]>>({})
const bulkGateways = computed(() => bulk.value?.action === 'test' ? bulk.value.accounts.filter(account => account.platform === 'gateway') : [])
const bulkInvalid = computed(() => bulk.value?.action === 'priority'
  ? typeof bulkPriority.value !== 'number' || !Number.isInteger(bulkPriority.value) || bulkPriority.value < 1
  : bulkGateways.value.some(account => account.group_ids?.length && !bulkModelIDs.value[account.id]))
const working = ref(0)
const failures = ref(new Map<number, BulkFailure[]>())
const bulkResults = ref(new Map<number, string>())
const bulkGroupOptions = computed(() => groups.value.filter(group => bulk.value?.accounts.every(account => account.platform === 'gateway'
  ? !group.require_oauth_only : group.platform === account.platform || group.platform === 'composite')))
let bulkTest: AbortController | undefined
function chooseBulk(provider: MatureProvider, action: BulkAction, accounts: ProviderMember[]) {
  bulkGroups.value = []
  bulkPriority.value = Math.max(accounts[0]?.priority ?? 1, 1)
  bulkModelIDs.value = {}
  bulkTestGroups.value = Object.fromEntries(accounts.map(account => [account.id, account.group_ids?.[0] ?? 0]))
  bulk.value = { provider, action, accounts }
}
async function loadTestModels(id: number) {
  if (testModels.value[id]) return
  testModels.value[id] = []
  try { testModels.value[id] = (await getAvailableModels(id)).map(model => model.id) }
  catch { delete testModels.value[id] }
}
async function testAccount(account: ProviderMember, model: string, groupID: number) {
  const gateway = account.platform === 'gateway'
  if (gateway && !groupID) return t('matureProviders.noGroupHint')
  const payload = gateway ? { model_id: model, group_id: groupID } : {}

  bulkTest = new AbortController()
  const signal = bulkTest.signal
  const response = await fetch(buildApiUrl(`/admin/accounts/${account.id}/test`), {
    method: 'POST',
    headers: { Authorization: `Bearer ${localStorage.getItem('auth_token')}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal
  })
  if (!response.ok) return t('matureProviders.errors.server', { status: response.status })
  let success = false
  let upstreamStatus: number | undefined
  await consumeAccountTestStream(response, signal, event => {
    if (event.type === 'upstream_response' && typeof event.upstream_status === 'number' && event.upstream_status >= 400 && event.upstream_status <= 599) upstreamStatus = event.upstream_status
    if (event.type === 'test_complete') success = event.success === true
    if (event.type === 'error') success = false
  })
  if (success) return ''
  if (upstreamStatus === 401 || upstreamStatus === 403) return t('matureProviders.connect.probe.key_rejected')
  if (upstreamStatus) return t('matureProviders.connect.testFailedHTTP', { status: upstreamStatus })
  return t('matureProviders.connect.testFailed')
}
async function runBulk() {
  const target = bulk.value
  if (!target || working.value) return
  bulk.value = undefined
  const { provider, action, accounts } = target
  const models = { ...bulkModelIDs.value }, testGroups = { ...bulkTestGroups.value }
  working.value = provider.id
  const failed: BulkFailure[] = []
  function addFailure(account: ProviderMember, message: string) { failed.push({ id: account.id, name: account.name, message }) }
  failures.value.delete(provider.id)
  bulkResults.value.delete(provider.id)
  try {
    if (action === 'test' || action === 'detach') {
      for (const account of accounts) {
        if (!alive) break
        try {
          if (action === 'detach') await removeProviderAccount(provider.id, account.id)
          else {
            const message = await testAccount(account, models[account.id], testGroups[account.id])
            if (message) addFailure(account, message)
          }
        } catch (error) { addFailure(account, providerErrorText(error, t)) }
      }
    } else {
      const values = action === 'groups' ? { group_ids: bulkGroups.value } : action === 'priority' ? { priority: bulkPriority.value } : { schedulable: action === 'enable' }
      const result = await bulkUpdate(accounts.map(account => account.id), values)
      for (const item of result.results ?? []) {
        const account = accounts.find(account => account.id === item.account_id)
        if (account && !item.success) addFailure(account, item.error || t('matureProviders.failed'))
      }
    }
  } catch (error) {
    for (const account of accounts) addFailure(account, providerErrorText(error, t))
  } finally {
    failures.value.set(provider.id, failed)
    if (!failed.length) bulkResults.value.set(provider.id, t('matureProviders.connect.updated', { count: accounts.length }))
    working.value = 0
    void pollUsage()
    if (action === 'detach') void discover()
  }
}

onMounted(() => {
  document.addEventListener('visibilitychange', pollUsage)
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(dismissKey.value) || '[]')
    if (Array.isArray(saved)) ignored.value = new Set(saved.filter(item => typeof item === 'string'))
  } catch { /* Nothing is dismissed. */ }
  void load()
  void discover()
  void getGroups().then(result => { groups.value = result }).catch(() => {})
})
onBeforeUnmount(() => {
  alive = false
  document.removeEventListener('visibilitychange', pollUsage)
  clearTimeout(timer)
  polling?.abort()
  listing?.abort()
  discovering?.abort()
  bulkTest?.abort()
})
</script>
