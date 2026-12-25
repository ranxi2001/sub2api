<template>
  <section class="card p-5" :aria-label="t('matureProviders.title')">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <div class="flex items-center gap-2"><h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">{{ t('matureProviders.title') }}</h2><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.providerSharedConcurrency" :user-id="auth.user?.id" /></div>
        <p class="mt-1 max-w-prose text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.description') }}</p>
      </div>
      <button v-if="providers.length || filtering" type="button" class="btn btn-primary" data-testid="provider-add" @click="openForm(null)">{{ t('matureProviders.add') }}</button>
    </header>

    <div v-if="total > 5 || filtering" class="mt-4 flex flex-wrap gap-2">
      <SearchInput v-model="query" class="min-w-0 flex-1" :placeholder="t('matureProviders.search')" @search="reload" />
      <select v-model="status" :aria-label="t('matureProviders.status')" class="input w-auto" @change="reload"><option value="">{{ t('matureProviders.allStatuses') }}</option><option v-for="state in states" :key="state" :value="state">{{ t(`matureProviders.state.${state}`) }}</option></select>
    </div>

    <div v-if="loadError" role="alert" class="mt-4 flex flex-wrap items-center gap-3 rounded-lg bg-red-50 px-4 py-3 text-sm text-red-700 dark:bg-red-950/50 dark:text-red-300">{{ loadError }}<button type="button" class="font-medium underline underline-offset-2" @click="load">{{ t('matureProviders.retry') }}</button></div>
    <p v-if="loading && !providers.length" role="status" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.loading') }}</p>
    <p v-else-if="!loadError && !providers.length && filtering" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.noMatch') }}</p>
    <div v-else-if="!loadError && !providers.length" class="py-10 text-center" data-testid="provider-empty">
      <p class="mx-auto max-w-md text-sm leading-6 text-gray-600 dark:text-gray-300">{{ t('matureProviders.empty') }}</p>
      <button type="button" class="btn btn-primary mt-4" data-testid="provider-add" @click="openForm(null)">{{ t('matureProviders.add') }}</button>
    </div>

    <ul v-if="providers.length" class="mt-5 divide-y divide-gray-100 border-t border-gray-100 pt-4 dark:divide-dark-700 dark:border-dark-700">
      <ProviderRow v-for="p in providers" :key="p.id" :provider="p" :usage="usage.get(p.id)" :refreshing="refreshing === p.id" :error="rowError?.id === p.id ? rowError.text : ''" :save-limit="limit => saveLimit(p, limit)"
        @add="adding = p" @edit="openForm(p)" @remove="deleting = p" @refresh="refresh(p)" @detach="account => detaching = { provider: p, account }" :opening-account="openingAccount" @edit-account="account => editAccount(p, account)" />
    </ul>
    <p v-if="usageFailed" role="status" class="mt-3 text-sm text-amber-700 dark:text-amber-300">{{ t('matureProviders.usageFailed') }}</p>
    <div v-if="total > pageSize" class="mt-4 flex items-center justify-between gap-3 text-sm text-gray-600 dark:text-gray-300"><span>{{ t('matureProviders.pageOf', { page, total }) }}</span><div class="flex gap-2"><button type="button" class="btn btn-secondary btn-sm" :disabled="loading || page <= 1" @click="turn(-1)">{{ t('matureProviders.previous') }}</button><button type="button" class="btn btn-secondary btn-sm" :disabled="loading || page * pageSize >= total" @click="turn(1)">{{ t('matureProviders.next') }}</button></div></div>

    <ProviderFormDialog v-if="form" :key="form.provider?.id ?? 0" :provider="form.provider" @close="form = null" @saved="saved" />
    <ProviderAddAccountsDialog v-if="adding" :key="adding.id" :provider="adding" :members="usage.get(adding.id)?.accounts ?? []" @close="adding = null" @edit="editFromAdd" @added="pollUsage" />
    <EditAccountModal v-if="editing" :key="editing.id" show :account="editing" :proxies="proxies" :proxies-loading="proxiesLoading" :proxies-load-error="proxiesError" :groups="groups" @retry-proxies="loadProxies" @close="editing = null" @updated="pollUsage" />
    <ConfirmDialog :show="!!deleting" danger :title="t('matureProviders.removeTitle', { name: deleting?.name })" :message="deleteMessage" :confirm-text="t('matureProviders.remove')" @confirm="remove" @cancel="deleting = null" />
    <ConfirmDialog :show="!!detaching" :title="t('matureProviders.moveOutTitle', { name: detaching?.account.name })" :message="t('matureProviders.moveOutNote', { name: detaching?.provider.name })" :confirm-text="t('matureProviders.moveOut')" @confirm="detach" @cancel="detaching = null" />
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { deleteProvider, getProvider, getProviderUsage, listProviders, providerInput, refreshProvider, removeProviderAccount, saveProvider, type MatureProvider, type ProviderMember, type ProviderUsage } from '@/api/admin/matureProviders'
import { getById as getAccount } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import { getAllWithCount as getProxies } from '@/api/admin/proxies'
import type { Account, AdminGroup, Proxy } from '@/types'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { providerErrorText } from '@/utils/providerErrors'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import ProviderAddAccountsDialog from './ProviderAddAccountsDialog.vue'
import ProviderFormDialog from './ProviderFormDialog.vue'
import ProviderRow from './ProviderRow.vue'

// The full account editor is large and rarely needed here.
const EditAccountModal = defineAsyncComponent(() => import('@/components/account/EditAccountModal.vue').then(module => module.default))

const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n(), auth = useAuthStore()
const states = ['unknown', 'connected', 'disconnected'] as const
const pageSize = 20, USAGE_INTERVAL = 5000

const providers = ref<MatureProvider[]>([]), total = ref(0), page = ref(1), query = ref(''), status = ref('')
const loading = ref(false), loadError = ref(''), rowError = ref<{ id: number; text: string } | null>(null), refreshing = ref<number | null>(null)
const filtering = computed(() => !!(query.value || status.value))
const form = ref<{ provider: MatureProvider | null } | null>(null), adding = ref<MatureProvider | null>(null)
const deleting = ref<MatureProvider | null>(null), detaching = ref<{ provider: MatureProvider; account: ProviderMember } | null>(null)

let listing: AbortController | undefined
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
  } catch (e) { if (!request.signal.aborted) loadError.value = providerErrorText(e, t) }
  finally { if (!request.signal.aborted) loading.value = false }
}
function reload() { page.value = 1; void load() }
function turn(step: number) { page.value += step; void load() }

// Live concurrency. Polling stops while the tab is hidden.
const usage = ref(new Map<number, ProviderUsage>()), usageFailed = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined, polling: AbortController | undefined, alive = true
async function pollUsage() {
  clearTimeout(timer)
  polling?.abort()
  if (!alive || document.hidden || !providers.value.length) return
  const request = polling = new AbortController()
  try {
    const items = await getProviderUsage(providers.value.map(p => p.id), request.signal)
    if (request.signal.aborted) return
    usage.value = new Map(items.map(item => [item.provider_id, item]))
    usageFailed.value = false
  } catch { if (!request.signal.aborted) usageFailed.value = true }
  if (!request.signal.aborted) timer = setTimeout(pollUsage, USAGE_INTERVAL)
}

function put(p: MatureProvider) { providers.value = providers.value.map(old => (old.id === p.id ? p : old)) }
function openForm(provider: MatureProvider | null) { form.value = { provider } }
function editFromAdd() { const p = adding.value; adding.value = null; if (p) openForm(p) }
async function saved(p: MatureProvider, created: boolean) {
  form.value = null
  rowError.value = null
  emit('changed')
  if (!created) { put(p); return }
  query.value = ''; status.value = ''; page.value = 1
  adding.value = p // a new provider is only useful once it has accounts
  await load()
}
async function saveLimit(p: MatureProvider, limit: number) {
  rowError.value = null
  try {
    try { put(await saveProvider(p.id, { ...providerInput(p), max_concurrency: limit })) }
    catch (e) {
      // A balance refresh also moves the revision. Only the limit changes here,
      // so applying it to the latest record overwrites nobody's edit.
      if ((e as { reason?: string }).reason !== 'PROVIDER_REVISION') throw e
      put(await saveProvider(p.id, { ...providerInput(await getProvider(p.id)), max_concurrency: limit }))
    }
    void pollUsage()
    return true
  } catch (e) { rowError.value = { id: p.id, text: providerErrorText(e, t) }; return false }
}
async function refresh(p: MatureProvider) {
  if (refreshing.value !== null) return
  refreshing.value = p.id
  rowError.value = null
  try { put(await refreshProvider(p)) } catch (e) {
    rowError.value = { id: p.id, text: providerErrorText(e, t) }
    try { put(await getProvider(p.id)) } catch { /* keep the last saved row */ }
  } finally { refreshing.value = null }
}
const deleteMessage = computed(() => {
  const count = usage.value.get(deleting.value?.id ?? 0)?.accounts.length ?? 0
  return count ? t('matureProviders.removeNoteAccounts', { count }) : t('matureProviders.removeNote')
})
async function remove() {
  const p = deleting.value
  if (!p) return
  deleting.value = null
  try { await deleteProvider(p); emit('changed'); if (providers.value.length === 1 && page.value > 1) page.value--; await load() }
  catch (e) { rowError.value = { id: p.id, text: providerErrorText(e, t) } }
}
async function detach() {
  const target = detaching.value
  if (!target) return
  detaching.value = null
  rowError.value = null
  try { await removeProviderAccount(target.provider.id, target.account.id); void pollUsage() }
  catch (e) { rowError.value = { id: target.provider.id, text: providerErrorText(e, t) } }
}

// Members are ordinary accounts, edited in the same dialog as on the accounts page.
const editing = shallowRef<Account | null>(null), openingAccount = ref(0), groups = ref<AdminGroup[]>([])
const proxies = ref<Proxy[]>([]), proxiesLoading = ref(false), proxiesError = ref(false)
async function loadProxies() {
  proxiesLoading.value = true
  proxiesError.value = false
  try { proxies.value = await getProxies() } catch { proxiesError.value = true }
  finally { proxiesLoading.value = false }
}
async function editAccount(p: MatureProvider, account: ProviderMember) {
  openingAccount.value = account.id
  rowError.value = null
  try {
    const [detail, groupList] = await Promise.all([getAccount(account.id), getGroups()])
    // A click on another account in the meantime wins.
    if (!alive || openingAccount.value !== account.id) return
    groups.value = groupList
    editing.value = detail
    void loadProxies()
  } catch (e) {
    if (openingAccount.value !== account.id) return
    rowError.value = { id: p.id, text: providerErrorText(e, t) }
    void pollUsage()
  } finally { if (openingAccount.value === account.id) openingAccount.value = 0 }
}

onMounted(() => { document.addEventListener('visibilitychange', pollUsage); void load() })
onBeforeUnmount(() => { alive = false; document.removeEventListener('visibilitychange', pollUsage); clearTimeout(timer); polling?.abort(); listing?.abort() })
</script>
