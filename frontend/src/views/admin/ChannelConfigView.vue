<template>
  <AppLayout>
    <div class="min-w-0 space-y-5">
      <SmartOpsPageHeader :title="t('channelConfig.title')">
        <template #badges><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamConnect" :user-id="auth.user?.id" /></template>
        <template #actions>
          <button class="btn btn-secondary" :disabled="!upstreams || refreshingUpstreams" @click="refreshUpstreams"><Icon name="refresh" size="sm" :class="{ 'animate-spin': refreshingUpstreams }" />{{ t('common.refresh') }}</button>
          <button class="btn btn-primary" data-testid="connect-new-upstream" :disabled="!upstreams" @click="upstreams?.openNew?.()"><Icon name="plus" size="sm" />{{ t('matureProviders.connect.add') }}</button>
        </template>
      </SmartOpsPageHeader>
      <MatureProvidersPanel ref="upstreams" @changed="upstreamsChanged" />
      <details ref="other" class="group space-y-4" @toggle="openOther">
        <summary class="card flex cursor-pointer list-none flex-wrap items-center gap-2 p-4">
          <Icon name="chevronRight" size="sm" class="group-open:rotate-90" />
          <span class="font-medium">{{ t('matureProviders.connect.other') }}</span>
          <span class="text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.connect.otherSections') }}</span>
        </summary>
      <section v-if="otherLoaded" ref="directory" class="card min-w-0 scroll-mt-4 overflow-hidden" data-testid="channel-directory">
        <div class="flex flex-wrap items-center justify-between gap-3 p-5">
          <h2 class="text-lg font-semibold">{{ t('channelConfig.directory') }}</h2>
          <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto">
            <button class="btn btn-secondary btn-sm" type="button" @click="edit()">{{ t('channelConfig.create') }}</button>
            <div class="relative min-w-0 flex-1 sm:w-72">
            <Icon name="search" size="md" class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
            <input v-model="search" type="search" class="input w-full pl-10" :placeholder="t('upstreamEntities.search')" :aria-label="t('upstreamEntities.search')" />
            </div>
          </div>
        </div>
        <p v-if="!syncing && (!providers || !balances)" role="alert" class="px-5 pb-3 text-sm text-amber-700 dark:text-amber-400">{{ t('channelConfig.partial') }}</p>
        <DataTable :columns="columns" :data="rows" :loading="loading" row-key="id">
          <template #cell-name="{ row }">
            <div class="flex items-center gap-3">
              <span class="hidden rounded-xl bg-primary-50 p-2 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400 md:inline-flex"><Icon name="server" /></span>
              <div class="min-w-0">
                <button :id="`upstream-channel-${row.id}`" class="block max-w-56 scroll-mt-4 truncate font-semibold hover:text-primary-600" :title="row.name" @click="edit(row)">{{ row.name }}</button>
                <p class="mt-1 max-w-56 truncate font-mono text-xs text-gray-500 dark:text-gray-400" :title="row.code">#{{ row.id }} · {{ row.code }}</p>
                <p v-if="row.remark" class="mt-1 max-w-56 truncate text-xs text-gray-500 dark:text-gray-400" :title="row.remark">{{ row.remark }}</p>
              </div>
            </div>
          </template>
          <template #cell-members="{ row }">
            <button class="font-medium tabular-nums text-primary-600 hover:underline dark:text-primary-400" @click="showMembers(row)">{{ row.members.toLocaleString() }}</button>
          </template>
          <template #cell-providers="{ row }">
            <button class="flex max-w-52 flex-wrap gap-1.5" @click="open('providers', row)">
              <span v-if="!providers">—</span>
              <span v-else-if="!row.links.length" class="badge badge-gray">{{ t('channelConfig.unlinked') }}</span>
              <span v-for="provider in row.links" :key="provider.provider_id" class="badge badge-primary max-w-full"><span class="truncate" :title="provider.provider_name">{{ provider.provider_name }}</span></span>
            </button>
          </template>
          <template #cell-balance="{ row }">
            <span v-if="!row.links.length" class="text-gray-400">—</span>
            <span v-else class="badge" :class="row.state === 'low' ? 'badge-warning' : row.state === 'normal' ? 'badge-success' : 'badge-gray'">{{ t(`channelConfig.${row.state}`) }}</span>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex flex-wrap items-center justify-end gap-x-4 gap-y-2 text-sm font-medium text-primary-600 dark:text-primary-400">
              <button class="hover:underline" @click="showMembers(row)">{{ t('channelConfig.members') }}</button>
              <button class="hover:underline" @click="open('providers', row)">{{ t('channelConfig.providers') }}</button>
              <button class="hover:underline" @click="scopeRules(row)">{{ t('channelConfig.rules') }}</button>
              <button class="text-gray-500 hover:text-primary-600 dark:text-gray-400" :aria-label="t('upstreamEntities.edit')" :title="t('upstreamEntities.edit')" @click="edit(row)"><Icon name="edit" size="sm" /></button>
            </div>
          </template>
          <template #empty>
            <EmptyState :title="t(failed ? 'upstreamEntities.failed' : search ? 'channelConfig.noMatches' : 'channelConfig.empty')" :icon="channelIcon">
              <template #action>
                <button v-if="failed" class="btn btn-secondary" @click="refresh">{{ t('common.retry') }}</button>
                <button v-else-if="search" class="btn btn-secondary" @click="search = ''">{{ t('channelConfig.reset') }}</button>
                <button v-else class="btn btn-primary" @click="edit()">{{ t('channelConfig.create') }}</button>
              </template>
            </EmptyState>
          </template>
        </DataTable>
        <Pagination v-if="matches > 20" :page="page" :total="matches" :page-size="20" :show-page-size-selector="false" @update:page="loadDirectory" />
        <div class="flex flex-wrap gap-2 border-t border-gray-100 px-5 py-3 dark:border-dark-700">
          <RouterLink class="btn btn-secondary btn-sm" to="/admin/channels/pricing">{{ t('channelOps.pricing') }}</RouterLink>
          <button v-for="tool in tools" :key="tool" class="btn btn-secondary btn-sm" @click="open(tool)">{{ t(`channelConfig.${tool}`) }}</button>
        </div>
      </section>
      <section v-if="otherLoaded" ref="rules" class="channel-rules card min-w-0 scroll-mt-4 p-5" @keydown.capture="navigateRules">
        <div v-if="channelId || accountId" class="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-primary-50 px-4 py-2 text-sm dark:bg-primary-900/20">
          <span class="font-medium">{{ scopeName }} <span v-if="accountId">{{ t('profitOps.account') }} #{{ accountId }}</span></span>
          <button class="text-primary-600 hover:underline dark:text-primary-400" @click="scopeRules()">{{ t('channelConfig.reset') }}</button>
        </div>
        <AccountOpsView :key="`${channelId}:${accountId}:${membershipVersion}`" embedded :channel-id="channelId" :account-id="accountId" />
      </section>
      </details>
      <BaseDialog v-if="panel" :show="true" :title="panelTitle" :width="wide ? 'extra-wide' : 'normal'" @close="close">
        <div class="space-y-4 text-sm">
          <p v-if="error" role="alert" class="text-red-600 dark:text-red-400">{{ error }}</p>
          <LoadingSpinner v-if="busy" class="mx-auto" />
          <template v-if="panel === 'edit' && draft">
            <label class="block">{{ t('upstreamEntities.code') }}<input v-model="draft.code" class="input mt-1 w-full" maxlength="64" :disabled="!!draft.id || busy" /></label>
            <label class="block">{{ t('upstreamEntities.name') }}<input v-model="draft.name" class="input mt-1 w-full" :disabled="busy" /></label>
            <label class="block">{{ t('upstreamEntities.remark') }}<textarea v-model="draft.remark" class="input mt-1 w-full" :disabled="busy" /></label>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('upstreamEntities.validation') }}</p>
            <p v-if="latest" class="break-words">{{ t('upstreamEntities.currentRemark') }}: {{ latest }}</p>
            <p v-if="draft.id">{{ t('upstreamEntities.impact') }} {{ draft.members }}</p>
            <label class="flex items-start gap-2"><input v-model="confirmed" type="checkbox" :disabled="busy" />{{ t(draft.id ? 'upstreamEntities.confirmEdit' : 'upstreamEntities.confirmNewChannel') }}</label>
            <div class="flex flex-wrap justify-end gap-2">
              <button v-if="draft.id" class="btn btn-danger mr-auto" :disabled="busy || needsRead || !confirmed || !!draft.members" @click="save(true)">{{ t('upstreamEntities.delete') }}</button>
              <button v-if="draft.id" class="btn btn-secondary" :disabled="busy" @click="readLatest">{{ t('upstreamEntities.readLatest') }}</button>
              <button class="btn btn-primary" :disabled="busy || needsRead || !confirmed || invalid" @click="save(false)">{{ t('common.save') }}</button>
            </div>
          </template>
          <template v-if="panel === 'members' && selected">
            <p class="text-gray-500 dark:text-gray-400">{{ t('upstreamEntities.history') }}</p>
            <div v-if="members.length" class="max-h-64 divide-y divide-gray-100 overflow-auto dark:divide-dark-700">
              <label v-for="member in members" :key="member.account_id" class="flex items-center gap-3 rounded-lg p-3 hover:bg-gray-50 dark:hover:bg-dark-800">
                <input v-model="checked" type="checkbox" :value="member.account_id" />{{ member.account_name }}
                <span v-if="member.deleted" class="badge badge-gray">{{ t('profitOps.deleted') }}</span>
                <span class="ml-auto tabular-nums text-gray-500">#{{ member.account_id }}</span>
              </label>
            </div>
            <EmptyState v-else-if="!busy && !error" :title="t('channelConfig.noMembers')" />
            <Pagination v-if="memberTotal > 20" :page="memberPage" :total="memberTotal" :page-size="20" :show-page-size-selector="false" @update:page="loadMembers" />
            <label class="block">{{ t('channelConfig.addMembers') }}<input v-model="extraIds" class="input mt-1 w-full" placeholder="12, 34" /></label>
            <AccountUpstreamChannelBinding :account-ids="bindingIds" @saved="membershipChanged" />
          </template>
          <template v-if="panel === 'providers' && selected">
            <p class="text-gray-500 dark:text-gray-400">{{ t('profitOps.linkImpact') }}</p>
            <div v-for="provider in currentLinks" :key="provider.provider_id" class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-800">
              <span class="break-all font-medium">{{ provider.provider_name }}</span>
              <span class="badge badge-success">{{ t('channelConfig.connected') }}</span>
            </div>
            <p v-if="!providers">{{ t('profitOps.providerLoadFailed') }}</p>
            <p v-else-if="!providers.length">{{ t('profitOps.providersEmpty') }}</p>
            <template v-else>
              <label class="block">{{ t('channelConfig.assign') }}
                <select v-model="candidate" class="input mt-1 w-full" :disabled="busy" @change="confirmed = false">
                  <option :value="null">—</option>
                  <option v-for="provider in providers" :key="provider.provider_id" :value="provider" :disabled="provider.channel_id === selected.id">{{ provider.provider_name }} · {{ provider.channel_name || t('channelConfig.unlinked') }}</option>
                </select>
              </label>
              <label v-if="candidate" class="flex gap-2"><input v-model="confirmed" type="checkbox" :disabled="busy" />{{ candidate.provider_name }} → {{ selected.name }} #{{ selected.id }}</label>
              <button class="btn btn-primary" :disabled="!candidate || !confirmed || busy" @click="assign">{{ t('common.save') }}</button>
            </template>
            <button class="btn btn-secondary ml-2" :disabled="busy" @click="open('connections')">{{ t('channelConfig.connections') }}</button>
          </template>
          <template v-if="panel === 'connections'">
            <ProfitProviders @changed="loadProviders" />
          </template>
          <UpstreamPools v-if="panel === 'pools'" in-dialog :user-id="auth.user?.id" />
          <UpstreamAnalytics v-if="panel === 'observations'" embedded />
        </div>
      </BaseDialog>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { watchDebounced } from '@vueuse/core'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Pagination from '@/components/common/Pagination.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import AccountUpstreamChannelBinding from '@/components/account/AccountUpstreamChannelBinding.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { listProviders, type MatureProvider } from '@/api/admin/matureProviders'
import { listProfitProviders, linkProfitChannel, type ProfitProvider } from '@/api/admin/profitOperations'
import {
  listUpstreamChannels, getUpstreamChannel, saveUpstreamChannel, deleteUpstreamChannel,
  getChannelMembers, type UpstreamChannel, type ChannelBinding
} from '@/api/admin/upstreamChannels'

const AccountOpsView = defineAsyncComponent(() => import('./AccountOpsView.vue').then(module => module.default))
const UpstreamPools = defineAsyncComponent(() => import('@/components/admin/operations/UpstreamPools.vue').then(module => module.default))
const ProfitProviders = defineAsyncComponent(() => import('@/components/admin/operations/ProfitProviders.vue').then(module => module.default))
const MatureProvidersPanel = defineAsyncComponent(() => import('@/components/admin/operations/MatureProvidersPanel.vue').then(module => module.default))
const UpstreamAnalytics = defineAsyncComponent(() => import('@/components/admin/operations/UpstreamAnalytics.vue').then(module => module.default))
const { t } = useI18n()
const route = useRoute(), router = useRouter(), auth = useAuthStore()
const channelIcon = () => h(Icon, { name: 'server', size: 'lg' })
const columns = computed(() => [
  { key: 'name', label: t('channelConfig.channel') },
  { key: 'members', label: t('upstreamEntities.members'), class: 'text-right' },
  { key: 'providers', label: t('channelConfig.providers') },
  { key: 'balance', label: t('channelConfig.balance') },
  { key: 'actions', label: t('upstreamEntities.actions'), class: 'text-right' }
])
const channels = ref<UpstreamChannel[]>([])
const matches = ref(0), page = ref(1), search = ref('')
const loading = ref(true), failed = ref(false), syncing = ref(true)
let request = 0
async function loadDirectory(next = 1): Promise<void> {
  const sequence = ++request, query = search.value.trim()
  loading.value = true
  failed.value = false
  try {
    const result = await listUpstreamChannels(query, next)
    if (sequence !== request) return
    if (!result.items.length && next > 1) return loadDirectory(1)
    channels.value = result.items
    matches.value = result.total
    page.value = next
  } catch {
    if (sequence !== request) return
    failed.value = true
    channels.value = []
    matches.value = 0
  } finally {
    if (sequence === request) loading.value = false
  }
}
watchDebounced(search, () => loadDirectory(), { debounce: 250 })

const providers = ref<ProfitProvider[]>()
const balances = ref<Map<number, MatureProvider>>()
const linked = computed(() => providers.value?.filter(provider => provider.channel_id))
function balanceState(provider: ProfitProvider) {
  const wallet = balances.value?.get(provider.provider_id)
  if (!wallet || wallet.status !== 'connected' || wallet.metrics.balance == null || wallet.low_balance_threshold == null || wallet.suppress_low_balance_alert) return 'unknown'
  return wallet.metrics.balance < wallet.low_balance_threshold ? 'low' : 'normal'
}
const rows = computed(() => channels.value.map(channel => {
  const links = linked.value?.filter(provider => provider.channel_id === channel.id) ?? []
  const states = links.map(balanceState)
  return { ...channel, links, state: states.includes('low') ? 'low' : states.includes('unknown') ? 'unknown' : 'normal' }
}))
async function allPages<Item>(read: (page: number) => Promise<{ items: Item[]; total: number }>) {
  const items: Item[] = []
  for (let current = 1; ; current++) {
    const result = await read(current)
    items.push(...result.items)
    if (items.length >= result.total) return items
    if (!result.items.length) throw new Error('Incomplete directory')
  }
}
let controller: AbortController | undefined
onBeforeUnmount(() => controller?.abort())
async function loadProviders() {
  controller?.abort()
  controller = new AbortController()
  const { signal } = controller
  syncing.value = true
  const [links, wallets] = await Promise.allSettled([
    allPages(current => listProfitProviders(current, signal)),
    allPages(current => listProviders({ page: current, page_size: 20, search: '', status: '' }, signal))
  ])
  if (signal.aborted) return
  providers.value = links.status === 'fulfilled' ? links.value : undefined
  balances.value = wallets.status === 'fulfilled' ? new Map(wallets.value.map(wallet => [wallet.id, wallet])) : undefined
  syncing.value = false
}
function refresh() {
  void loadDirectory(page.value)
  void loadProviders()
}

const tools = ['connections', 'pools', 'observations'] as const
type Panel = typeof tools[number] | 'members' | 'providers' | 'edit'
const panel = ref<Panel>(), selected = ref<UpstreamChannel>()
const busy = ref(false), confirmed = ref(false), error = ref('')
const wide = computed(() => tools.some(tool => tool === panel.value))
const panelTitle = computed(() => panel.value === 'edit'
  ? t(selected.value ? 'upstreamEntities.edit' : 'channelConfig.create')
  : [selected.value?.name, t(`channelConfig.${panel.value}`)].filter(Boolean).join(' · '))
function open(view: Panel, channel?: UpstreamChannel) {
  selected.value = channel
  panel.value = view
  confirmed.value = false
  candidate.value = null
  error.value = ''
}
function close() {
  if (!busy.value) panel.value = undefined
}
const candidate = ref<ProfitProvider | null>(null)
const currentLinks = computed(() => linked.value?.filter(provider => provider.channel_id === selected.value?.id))
async function assign() {
  if (!candidate.value || !selected.value || !confirmed.value || busy.value) return
  const provider = candidate.value
  busy.value = true
  error.value = ''
  try {
    await linkProfitChannel(provider.provider_id, selected.value.id, provider.revision)
  } catch (cause) {
    error.value = t((cause as { status?: number }).status === 409 ? 'profitOps.linkConflict' : 'profitOps.linkUnconfirmed')
  } finally {
    await loadProviders()
    confirmed.value = busy.value = false
    candidate.value = null
  }
  if (!currentLinks.value?.some(item => item.provider_id === provider.provider_id)) error.value ||= t('profitOps.linkUnconfirmed')
}

const draft = ref<UpstreamChannel>(), latest = ref(''), needsRead = ref(false)
const invalid = computed(() => !draft.value || !/^[a-z0-9][a-z0-9_-]{0,63}$/.test(draft.value.code) ||
  !draft.value.name.trim() || Array.from(draft.value.name.trim()).length > 100 || Array.from(draft.value.remark.trim()).length > 500)
function edit(channel?: UpstreamChannel) {
  open('edit', channel)
  latest.value = ''
  needsRead.value = false
  draft.value = channel ? { ...channel } : { id: 0, name: '', code: '', remark: '', members: 0, revision: 0 }
}
async function readLatest() {
  if (!draft.value?.id) return
  busy.value = true
  try {
    const fresh = await getUpstreamChannel(draft.value.id)
    latest.value = `${fresh.name} · ${fresh.remark}`
    draft.value.revision = fresh.revision
    draft.value.members = fresh.members
    confirmed.value = needsRead.value = false
    error.value = ''
  } catch { error.value = t('upstreamEntities.failed') }
  finally { busy.value = false }
}
async function save(remove: boolean) {
  const channel = draft.value
  if (!channel || busy.value || !confirmed.value || needsRead.value || (remove ? !channel.id || channel.members : invalid.value)) return
  busy.value = true
  try {
    if (remove) {
      await deleteUpstreamChannel(channel.id, channel.revision)
      if (channel.id === channelId.value) void scopeRules()
    } else {
      const name = channel.name.trim(), remark = channel.remark.trim()
      const written = await saveUpstreamChannel(channel.id, { name, remark, code: channel.code, revision: channel.revision, confirm: true })
      channel.id = written.id
      channel.revision = written.revision
      const fresh = await getUpstreamChannel(written.id)
      if (fresh.name !== name || fresh.remark !== remark || fresh.revision !== written.revision) throw new Error('readback')
    }
    panel.value = undefined
    refresh()
  } catch (cause) {
    needsRead.value = !!channel.id
    error.value = t(remove ? 'upstreamEntities.deleteBlocked' : (cause as { status?: number }).status === 409 ? 'upstreamEntities.conflict' : 'upstreamEntities.readbackFailed')
  } finally { busy.value = false }
}

const members = ref<ChannelBinding[]>([]), checked = ref<number[]>([]), extraIds = ref('')
const memberTotal = ref(0), memberPage = ref(1), membershipVersion = ref(0)
const bindingIds = computed(() => {
  const ids = extraIds.value.trim() ? extraIds.value.trim().split(/[,，\s]+/).map(Number) : []
  return ids.every(id => Number.isSafeInteger(id) && id > 0) ? [...new Set([...checked.value, ...ids])] : []
})
function showMembers(channel: UpstreamChannel) {
  open('members', channel)
  void loadMembers(1)
}
async function loadMembers(next: number): Promise<void> {
  if (!selected.value) return
  busy.value = true
  members.value = []
  checked.value = []
  extraIds.value = error.value = ''
  memberTotal.value = 0
  try {
    const result = await getChannelMembers(selected.value.id, next)
    if (!result.items.length && next > 1) return await loadMembers(1)
    members.value = result.items
    memberTotal.value = result.total
    memberPage.value = next
  } catch { error.value = t('upstreamEntities.failed') }
  finally { busy.value = false }
}
function membershipChanged() {
  void loadMembers(memberPage.value)
  void loadDirectory(page.value)
  membershipVersion.value++
}

function positiveId(value: unknown) {
  const id = Number(value)
  return Number.isSafeInteger(id) && id > 0 ? id : 0
}
const rules = ref<HTMLElement>()
const channelId = computed(() => positiveId(route.query.channel_id))
const accountId = computed(() => positiveId(route.query.account_id))
const scopeName = computed(() => channels.value.find(channel => channel.id === channelId.value)?.name || (channelId.value ? `#${channelId.value}` : ''))
async function scopeRules(channel?: UpstreamChannel) {
  await router.replace({ query: channel ? { panel: 'accounts', channel_id: String(channel.id) } : {}, hash: route.hash })
  await nextTick()
  rules.value?.querySelector<HTMLButtonElement>('#ops-tab-settings')?.click()
  rules.value?.scrollIntoView?.({ block: 'start' })
}
function navigateRules(event: KeyboardEvent) {
  if (!(event.target instanceof HTMLButtonElement) || !['ops-tab-settings', 'ops-tab-records'].includes(event.target.id)) return
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  event.stopPropagation()
  const first = event.key === 'Home' || (event.key !== 'End' && event.target.id === 'ops-tab-records')
  const target = rules.value?.querySelector<HTMLButtonElement>(first ? '#ops-tab-settings' : '#ops-tab-records')
  target?.click()
  target?.focus()
}
const upstreams = ref<{ openNew: () => void; refreshAll: () => Promise<void> }>()
const refreshingUpstreams = ref(false)
const other = ref<HTMLDetailsElement>()
const directory = ref<HTMLElement>()
const otherLoaded = ref(false)
function openOther() {
  if (!other.value?.open || otherLoaded.value) return
  otherLoaded.value = true
  refresh()
}
function upstreamsChanged() {
  if (otherLoaded.value) void loadProviders()
}
async function refreshUpstreams() {
  if (refreshingUpstreams.value) return
  refreshingUpstreams.value = true
  try { await upstreams.value?.refreshAll?.() }
  finally { refreshingUpstreams.value = false }
}
async function locate() {
  const query = route.query
  if (query.panel !== 'accounts' && query.panel !== 'channels' && !query.channel_id && !query.account_id && !query.pool_id) return
  if (other.value) other.value.open = true
  openOther()
  await nextTick()
  if (query.pool_id) {
    directory.value?.scrollIntoView?.({ block: 'start' })
    open('pools')
  } else if (query.panel === 'accounts' || query.account_id) rules.value?.scrollIntoView?.({ block: 'start' })
  else scrollDirectory()
}
function scrollDirectory() {
  const target = channelId.value ? document.getElementById(`upstream-channel-${channelId.value}`) : null
  const section = target ?? directory.value
  section?.scrollIntoView?.({ block: 'start' })
}
watch(channels, () => {
  if (route.query.panel === 'channels' && channelId.value && !route.query.pool_id) scrollDirectory()
}, { flush: 'post' })
onMounted(() => { void locate() })
watch(() => [route.query.panel, route.query.pool_id, route.query.channel_id, route.query.account_id], locate, { flush: 'post' })
</script>

<style scoped>
.channel-rules :deep(#ops-tab-costs),
.channel-rules :deep(#ops-tab-users),
.channel-rules :deep(#ops-tab-funds),
.channel-rules :deep([data-testid="channel-recharge-record"]) {
  display: none;
}
</style>
