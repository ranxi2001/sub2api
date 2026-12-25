<template>
  <AppLayout>
    <div class="space-y-5" data-testid="media-workspace">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div class="flex items-center gap-2">
            <h1 class="text-2xl font-semibold">{{ t('mediaGeneration.title') }}</h1>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.mediaGeneration" :user-id="auth.user?.id" />
          </div>
          <p class="mt-2 text-sm text-gray-500">{{ t('mediaGeneration.description') }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button class="btn btn-secondary" :disabled="loading" @click="loadInventory">{{ t('common.refresh') }}</button>
          <button class="btn btn-primary" data-testid="create-image-account" @click="openCreate('image')">{{ t('mediaGeneration.addImage') }}</button>
          <button class="btn btn-primary" data-testid="create-video-account" @click="openCreate('video')">{{ t('mediaGeneration.addVideo') }}</button>
        </div>
      </header>
      <p v-if="error" role="alert" class="rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-950 dark:text-red-200">{{ error }}</p>
      <div class="flex flex-wrap items-center gap-3 rounded-lg border p-3 dark:border-dark-700">
        <label class="text-sm">{{ t('mediaGeneration.kind') }}
          <select v-model="kind" class="input ml-2 w-auto" data-testid="media-kind">
            <option value="all">{{ t('mediaGeneration.allMedia') }}</option>
            <option value="image">{{ t('mediaGeneration.image') }}</option>
            <option value="video">{{ t('mediaGeneration.video') }}</option>
          </select>
        </label>
        <label v-if="panel !== 'pricing'" class="text-sm">{{ t('mediaGeneration.protocol') }}
          <select v-model="platform" class="input ml-2 w-auto">
            <option value="">{{ t('mediaGeneration.allProtocols') }}</option>
            <option v-for="option in protocols" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
        </label>
        <input v-model="search" class="input min-w-0 flex-1 sm:max-w-sm" :aria-label="t('mediaGeneration.search')" :placeholder="t('mediaGeneration.search')" />
      </div>
      <nav class="flex gap-2" :aria-label="t('mediaGeneration.sections')">
        <button v-for="tab in tabs" :key="tab" :class="['btn', panel === tab ? 'btn-primary' : 'btn-secondary']" :aria-pressed="panel === tab" :data-testid="`media-tab-${tab}`" @click="panel = tab">
          {{ t(`mediaGeneration.${tab}`) }}
        </button>
      </nav>
      <p class="text-sm text-gray-500">{{ t('mediaGeneration.inventoryHint') }}</p>

      <DataTable v-if="panel === 'accounts'" :columns="accountColumns" :data="pagedAccounts" :loading="loading">
        <template #cell-name="{ row }"><span class="font-medium">{{ row.name }}</span><span class="ml-2 text-xs text-gray-500">#{{ row.id }}</span></template>
        <template #cell-platform="{ value }">{{ platformDisplayName(value) }}</template>
        <template #cell-media="{ row }">{{ kindsLabel(accountMediaKinds(row)) }}</template>
        <template #cell-status="{ row }">{{ row.status }} · {{ t(row.schedulable ? 'mediaGeneration.schedulingOn' : 'mediaGeneration.schedulingOff') }}</template>
        <template #cell-group_ids="{ row }">{{ (row.group_ids ?? []).map((id: number) => groupNames.get(id) ?? `#${id}`).join(' / ') || '—' }}</template>
        <template #cell-actions="{ row }"><button class="btn btn-secondary btn-sm" @click="openEdit(row.id)">{{ t('common.edit') }}</button></template>
      </DataTable>

      <div v-else-if="panel === 'groups'" class="space-y-3">
        <div class="flex flex-wrap gap-2">
          <RouterLink class="btn btn-secondary" to="/admin/groups?create_media=image">{{ t('mediaGeneration.addImageGroup') }}</RouterLink>
          <RouterLink class="btn btn-secondary" to="/admin/groups?create_media=video">{{ t('mediaGeneration.addVideoGroup') }}</RouterLink>
        </div>
        <DataTable :columns="groupColumns" :data="pagedGroups" :loading="loading">
          <template #cell-platform="{ value }">{{ platformDisplayName(value) }}</template>
          <template #cell-media="{ row }">{{ kindsLabel(groupMediaKinds(row, accounts, channels)) }}</template>
          <template #cell-allow_image_generation="{ value }">{{ t(value ? 'mediaGeneration.permissionOn' : 'mediaGeneration.permissionOff') }}</template>
          <template #cell-rate_multiplier="{ row }">
            {{ t('mediaGeneration.image') }} ×{{ row.image_rate_independent ? row.image_rate_multiplier : row.rate_multiplier }} /
            {{ t('mediaGeneration.video') }} ×{{ row.video_rate_independent ? row.video_rate_multiplier : row.rate_multiplier }}
          </template>
          <template #cell-actions="{ row }"><RouterLink class="btn btn-secondary btn-sm" :to="{ path: '/admin/groups', query: { edit: row.id } }">{{ t('mediaGeneration.editGroup') }}</RouterLink></template>
        </DataTable>
      </div>

      <div v-else class="space-y-3">
        <p class="rounded-lg bg-blue-50 p-3 text-sm text-blue-900 dark:bg-blue-950 dark:text-blue-100">{{ t('mediaGeneration.pricingHint') }}</p>
        <div class="flex flex-wrap gap-2">
          <RouterLink class="btn btn-secondary" to="/admin/channels/pricing">{{ t('mediaGeneration.channelEditor') }}</RouterLink>
          <RouterLink class="btn btn-secondary" to="/admin/groups">{{ t('mediaGeneration.groupEditor') }}</RouterLink>
        </div>
        <DataTable :columns="priceColumns" :data="pagedPrices" :loading="loading">
          <template #cell-sourceName="{ row }">{{ t(`mediaGeneration.source.${row.source}`) }} · {{ row.sourceName }}</template>
          <template #cell-mode="{ row }">{{ modeLabel(row.mode) }}</template>
          <template #cell-price="{ row }">{{ row.price == null ? '—' : row.price }}</template>
          <template #cell-actions="{ row }"><button v-if="row.mode !== 'token'" class="btn btn-secondary btn-sm" @click="openPrice(row)">{{ t('common.edit') }}</button><span v-else class="text-xs text-gray-500">{{ t('mediaGeneration.fullEditor') }}</span></template>
        </DataTable>
      </div>
      <Pagination v-if="filteredCount > pageSize" :page="page" :page-size="pageSize" :total="filteredCount" :show-page-size-selector="false" @update:page="page = $event" />
      <p v-if="!loading && !error" class="text-xs text-gray-500">{{ t('mediaGeneration.snapshot', { time: observedAt, accounts: accounts.length }) }}</p>
    </div>

    <CreateAccountModal v-if="createMounted" :show="showCreate" :media-kind="createKind" :proxies="proxies" :proxies-loading="proxiesLoading" :proxies-load-error="proxiesError" :groups="groups" @retry-proxies="loadProxies" @close="showCreate = false" @created="accountSaved" />
    <EditAccountModal v-if="editMounted" :show="showEdit" :account="editingAccount" :proxies="proxies" :proxies-loading="proxiesLoading" :proxies-load-error="proxiesError" :groups="groups" @retry-proxies="loadProxies" @close="showEdit = false" @updated="accountSaved" />
    <BaseDialog :show="editingPrice !== null" :title="t('mediaGeneration.editPrice')" @close="closePrice">
      <form v-if="editingPrice" class="space-y-4" @submit.prevent="savePrice">
        <p class="font-medium">{{ editingPrice.row.sourceName }} · {{ editingPrice.row.model }} · {{ editingPrice.row.tier }}</p>
        <p class="text-sm text-gray-500">{{ t('mediaGeneration.sharedRuleHint') }}</p>
        <p v-if="sharedModels" class="break-words text-sm">{{ sharedModels }}</p>
        <label class="block text-sm">{{ t('mediaGeneration.basePrice') }} · {{ modeLabel(editingPrice.row.mode) }}
          <input v-model="priceDraft" required type="number" min="0" step="any" class="input mt-1" data-testid="media-price-input" :disabled="saving || writeUncertain" />
        </label>
        <p v-if="priceError" role="alert" class="text-sm text-red-600">{{ priceError }}</p>
        <button class="btn btn-primary" :disabled="saving || writeUncertain">{{ t('common.save') }}</button>
      </form>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import type { Column } from '@/components/common/types'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import { platformDisplayName } from '@/constants/platformCatalog'
import { adminAPI } from '@/api/admin'
import type { Channel } from '@/api/admin/channels'
import type { Account, AccountListItem, AdminGroup, Proxy } from '@/types'
import { useAuthStore } from '@/stores/auth'
import { accountMediaKinds, collectMediaInventoryPages, groupMediaKinds, mediaPricePatch, mediaPriceRows, type MediaFilter, type MediaKind, type MediaPriceRow } from './mediaInventory'

const CreateAccountModal = defineAsyncComponent(() => import('@/components/account/CreateAccountModal.vue').then(module => module.default))
const EditAccountModal = defineAsyncComponent(() => import('@/components/account/EditAccountModal.vue').then(module => module.default))
const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const tabs = ['accounts', 'groups', 'pricing'] as const
type Panel = typeof tabs[number]
const panel = ref<Panel>(tabs.includes(route.query.panel as Panel) ? route.query.panel as Panel : 'accounts')
const kind = ref<MediaFilter>('all')
const platform = ref('')
const search = ref('')
const protocols = CONCRETE_PLATFORM_OPTIONS
const accounts = ref<AccountListItem[]>([])
const groups = ref<AdminGroup[]>([])
const channels = ref<Channel[]>([])
const loading = ref(false)
const error = ref('')
const observedAt = ref('')
let controller: AbortController | undefined
const matchesKind = (kinds: MediaKind[]) => kinds.length > 0 && (kind.value === 'all' || kinds.includes(kind.value))
const matchesSearch = (...values: string[]) => values.join(' ').toLowerCase().includes(search.value.trim().toLowerCase())
const groupNames = computed(() => new Map(groups.value.map(g => [g.id, g.name])))
const visibleAccounts = computed(() => accounts.value.filter(a => matchesKind(accountMediaKinds(a)) && (!platform.value || a.platform === platform.value) && matchesSearch(a.name, String(a.id))))
const visibleGroups = computed(() => groups.value.filter(g => matchesKind(groupMediaKinds(g, accounts.value, channels.value)) && (!platform.value || g.platform === platform.value) && matchesSearch(g.name, String(g.id))))
const visiblePrices = computed(() => mediaPriceRows(groups.value, channels.value).filter(p => (kind.value === 'all' || p.kind === kind.value) && matchesSearch(p.model, p.sourceName, p.tier)))
const page = ref(1)
const pageSize = 25
const pageRows = <T,>(rows: T[]) => rows.slice((page.value - 1) * pageSize, page.value * pageSize)
const pagedAccounts = computed(() => pageRows(visibleAccounts.value))
const pagedGroups = computed(() => pageRows(visibleGroups.value))
const pagedPrices = computed(() => pageRows(visiblePrices.value))
const filteredCount = computed(() => panel.value === 'accounts' ? visibleAccounts.value.length : panel.value === 'groups' ? visibleGroups.value.length : visiblePrices.value.length)
watch([kind, platform, search, panel], () => { page.value = 1 })
watch(filteredCount, count => { page.value = Math.min(page.value, Math.max(1, Math.ceil(count / pageSize))) })
const kindsLabel = (kinds: MediaKind[]) => kinds.map(k => t(`mediaGeneration.${k}`)).join(' / ')
const modeLabel = (mode: string) => t(`mediaGeneration.modes.${['image', 'video', 'per_request', 'token'].includes(mode) ? mode : 'unknown'}`)
const column = (key: string, label: string): Column => ({ key, label: t(`mediaGeneration.${label}`) })
const accountColumns = computed(() => [column('name', 'name'), column('platform', 'protocol'), column('media', 'kind'), column('status', 'status'), column('group_ids', 'groups'), column('actions', 'actions')])
const groupColumns = computed(() => [column('name', 'name'), column('platform', 'protocol'), column('media', 'kind'), column('allow_image_generation', 'permission'), column('rate_multiplier', 'multipliers'), column('actions', 'actions')])
const priceColumns = computed(() => [column('sourceName', 'priceSource'), column('model', 'model'), column('tier', 'tier'), column('mode', 'billing'), column('price', 'basePrice'), column('actions', 'actions')])

watch(panel, value => { void router.replace({ query: { ...route.query, panel: value } }) })
watch(() => route.query.panel, value => { if (tabs.includes(value as Panel)) panel.value = value as Panel })

async function loadInventory() {
  controller?.abort()
  const current = new AbortController()
  controller = current
  loading.value = true
  error.value = ''
  try {
    const results = await Promise.all([
      collectMediaInventoryPages(page => adminAPI.accounts.list(page, 100, { lite: 'true', include_scheduler_score: 'false', sort_by: 'id', sort_order: 'asc' }, { signal: current.signal }), current.signal),
      adminAPI.groups.getAllIncludingInactive(),
      collectMediaInventoryPages(page => adminAPI.channels.list(page, 100, undefined, { signal: current.signal }), current.signal)
    ])
    if (current.signal.aborted) return
    accounts.value = results[0]
    groups.value = results[1]
    channels.value = results[2]
    observedAt.value = new Date().toLocaleString()
  } catch {
    if (!current.signal.aborted) { current.abort(); error.value = t('mediaGeneration.loadFailed') }
  } finally {
    if (controller === current) loading.value = false
  }
}

const proxies = ref<Proxy[]>([])
const proxiesLoading = ref(false)
const proxiesError = ref(false)
const createMounted = ref(false)
const editMounted = ref(false)
const showCreate = ref(false)
const showEdit = ref(false)
const createKind = ref<MediaKind>('image')
const editingAccount = ref<Account | null>(null)
async function loadProxies() {
  proxiesLoading.value = true
  proxiesError.value = false
  try { proxies.value = await adminAPI.proxies.getAllWithCount() } catch { proxiesError.value = true }
  finally { proxiesLoading.value = false }
}
function openCreate(value: MediaKind) {
  createKind.value = value
  createMounted.value = true
  showCreate.value = true
  void loadProxies()
}
async function openEdit(id: number) {
  try {
    editingAccount.value = await adminAPI.accounts.getById(id)
    editMounted.value = true
    showEdit.value = true
    void loadProxies()
  } catch { error.value = t('mediaGeneration.loadFailed') }
}
function accountSaved() { showCreate.value = false; showEdit.value = false; void loadInventory() }

const editingPrice = ref<{ row: MediaPriceRow; source: AdminGroup | Channel } | null>(null)
const priceDraft = ref<string | number>('')
const priceError = ref('')
const saving = ref(false)
const writeUncertain = ref(false)
const sharedModels = computed(() => {
  const edit = editingPrice.value
  return edit?.row.ruleIndex == null ? '' : edit.source.model_pricing[edit.row.ruleIndex]?.models.join(' / ')
})
async function openPrice(row: MediaPriceRow) {
  try {
    const source = row.source === 'group' ? await adminAPI.groups.getById(row.sourceId) : await adminAPI.channels.getById(row.sourceId)
    const latest = mediaPriceRows(row.source === 'group' ? [source as AdminGroup] : [], row.source === 'channel' ? [source as Channel] : []).find(p => p.key === row.key)
    if (!latest || latest.model !== row.model || latest.tier !== row.tier || latest.mode !== row.mode) throw new Error('Pricing changed')
    editingPrice.value = { row: latest, source }
    priceDraft.value = latest.price == null ? '' : String(latest.price)
    priceError.value = ''
    writeUncertain.value = false
  } catch { error.value = t('mediaGeneration.loadFailed') }
}
function closePrice() { if (!saving.value) editingPrice.value = null }
async function savePrice() {
  const edit = editingPrice.value
  if (!edit || writeUncertain.value || saving.value) return
  const price = Number(priceDraft.value)
  if (!String(priceDraft.value).trim() || !Number.isFinite(price) || price < 0) { priceError.value = t('mediaGeneration.invalidPrice'); return }
  saving.value = true
  priceError.value = ''
  let attempted = false
  try {
    const current = edit.row.source === 'group' ? await adminAPI.groups.getById(edit.row.sourceId) : await adminAPI.channels.getById(edit.row.sourceId)
    const guardedFields = ['updated_at', 'model_pricing', 'video_model_prices', ...(edit.row.flatField ? [edit.row.flatField] : [])] as const
    const snapshot = (value: AdminGroup | Channel) => JSON.stringify(Object.fromEntries(guardedFields.map(key => [key, (value as unknown as Record<string, unknown>)[key]])))
    if (snapshot(current) !== snapshot(edit.source)) { priceError.value = t('mediaGeneration.priceChanged'); return }
    const patch = mediaPricePatch(current, edit.row, price)
    attempted = true
    if (edit.row.source === 'group') await adminAPI.groups.update(edit.row.sourceId, patch)
    else await adminAPI.channels.update(edit.row.sourceId, patch)
    const after = edit.row.source === 'group' ? await adminAPI.groups.getById(edit.row.sourceId) : await adminAPI.channels.getById(edit.row.sourceId)
    const observed = mediaPriceRows(edit.row.source === 'group' ? [after as AdminGroup] : [], edit.row.source === 'channel' ? [after as Channel] : []).find(row => row.key === edit.row.key)
    if (!observed || observed.model !== edit.row.model || observed.tier !== edit.row.tier || observed.mode !== edit.row.mode || observed.price !== price) throw new Error('Readback differs')
    editingPrice.value = null
    await loadInventory()
  } catch {
    writeUncertain.value = attempted
    priceError.value = t(attempted ? 'mediaGeneration.writeUncertain' : 'mediaGeneration.loadFailed')
  } finally { saving.value = false }
}

onMounted(loadInventory)
onUnmounted(() => controller?.abort())
</script>
