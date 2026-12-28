<template>
  <BaseDialog show :title="title" width="extra-wide" @close="requestClose">
    <div class="space-y-4">
      <div class="grid gap-3 sm:grid-cols-[2fr_1fr_1fr]">
        <label class="block">
          <span class="input-label">{{ t('matureProviders.url') }}</span>
          <input v-model.trim="baseURL" data-testid="provider-url" class="input w-full" type="url" placeholder="https://api.example.com" :readonly="!!active || !!discovery" :disabled="busy" />
          <span v-if="inspecting" role="status" class="mt-1 block text-xs text-gray-500">{{ t('matureProviders.connect.checking') }}</span>
          <span v-else-if="siteType" class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t(`matureProviders.connect.site.${siteType}`) }}</span>
        </label>
        <label class="block">
          <span class="input-label">{{ t('matureProviders.maxConcurrency') }}</span>
          <input v-model.number="limit" data-testid="provider-limit" type="number" min="0" max="1000000" step="1" class="input w-full" :placeholder="t('matureProviders.unlimited')" :readonly="!!active && !importing" :disabled="busy" />
          <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.connect.limitHelp') }}</span>
        </label>
        <label class="block">
          <span class="input-label">{{ t('matureProviders.name') }}</span>
          <input v-model.trim="name" class="input w-full" :placeholder="hostname" :readonly="!!active" :disabled="busy" />
        </label>
      </div>

      <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <p v-if="leftover" role="status" class="text-sm text-amber-700 dark:text-amber-300">{{ leftover }}</p>
      <div v-if="matching && !discovery" class="flex flex-wrap items-center gap-3 rounded-lg bg-primary-50 p-3 text-sm dark:bg-primary-950/30">
        <span>{{ t('matureProviders.connect.discovered', { host: hostname, count: matching.count }) }}</span>
        <button v-if="!importing" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="chooseImport(matching)">{{ t('matureProviders.connect.takeTogether') }}</button>
      </div>
      <fieldset v-if="importing" class="rounded-lg border p-3 dark:border-dark-600" :disabled="busy">
        <legend class="px-2 text-sm font-medium">{{ t('matureProviders.connect.importAccounts') }}</legend>
        <div class="grid max-h-40 gap-2 overflow-auto sm:grid-cols-2">
          <label v-for="account in importAccounts" :key="account.id" class="flex items-center gap-2 text-sm">
            <input v-model="importIDs" type="checkbox" :value="account.id" />
            <span>{{ account.name }} <span class="text-gray-500">({{ platformLabel(account.platform) }})</span></span>
            <span v-if="importErrors[account.id]" class="text-xs text-red-600 dark:text-red-400">{{ importErrors[account.id] }}</span>
          </label>
        </div>
      </fieldset>

      <template v-if="!discovery">
        <div v-if="selected.length" class="flex flex-wrap items-start gap-2 rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
          <span class="py-2">{{ t('common.selectedCount', { count: selected.length }) }}</span>
          <select class="input w-auto" :aria-label="t('matureProviders.platform')" :disabled="busy" @change="setSelectedPlatform">
            <option value="">{{ t('matureProviders.platform') }}</option>
            <option v-for="option in platforms" :key="option.value" :value="option.value" :disabled="siteType === 'other' && option.value === 'gateway'">{{ option.label }}</option>
          </select>
          <details id="upstream-bulk-groups" class="relative" @toggle="openBulkGroups">
            <summary class="btn btn-secondary">{{ t('matureProviders.connect.localGroups') }}</summary>
            <div class="mt-2 max-w-80">
              <GroupSelector v-if="bulkGroupsExpanded" :model-value="bulkGroupIDs" :label="t('matureProviders.connect.localGroups')" :groups="bulkGroupOptions" @update:model-value="applyGroups" />
            </div>
          </details>
          <button type="button" class="btn btn-secondary ml-auto" :disabled="busy" @click="removeSelected">{{ t('common.delete') }}</button>
        </div>
        <p v-if="groupsFailed" class="text-sm text-amber-700 dark:text-amber-300">{{ t('matureProviders.groupsFailed') }}</p>
        <p v-if="siteType === 'newapi' && rows.length && !inspecting" class="text-xs text-gray-500 dark:text-gray-400">
          {{ t(pricingPublic ? 'matureProviders.connect.chooseNewAPIGroup' : 'matureProviders.connect.manualNewAPIGroup') }}
        </p>
        <div v-if="rows.length" class="max-h-[42vh] overflow-auto rounded-lg border dark:border-dark-600">
          <table class="w-full min-w-[840px] text-left text-sm">
            <thead class="sticky top-0 z-10 bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="px-2 py-2"><input type="checkbox" :aria-label="t('matureProviders.selectAll')" :checked="allSelected" @change="toggleAll" /></th>
                <th v-for="column in tableColumns" :key="column" class="px-2 py-2">{{ t(column) }}</th>
              </tr>
            </thead>
            <tbody class="divide-y dark:divide-dark-600">
              <template v-for="row in rows" :key="row.ref">
                <tr>
                  <td class="px-2 py-2"><input v-model="row.selected" type="checkbox" :aria-label="shownName(row)" :disabled="busy" /></td>
                  <td class="px-2 py-2">
                    <input v-model.trim="row.name" class="input min-w-28" :aria-label="t('matureProviders.name')" :placeholder="row.defaultName" :disabled="busy || !!row.inputError" />
                  </td>
                  <td class="whitespace-nowrap px-2 py-2 font-mono">{{ row.key ? maskKey(row.key) : '—' }}</td>
                  <td class="px-2 py-2">
                    <select :value="row.platform" :aria-label="t('matureProviders.platform')" class="input min-w-28" :disabled="busy || !!row.inputError" @change="setPlatform(row, ($event.target as HTMLSelectElement).value)">
                      <option value="">{{ t('matureProviders.connect.choosePlatform') }}</option>
                      <option v-for="option in platforms" :key="option.value" :value="option.value" :disabled="siteType === 'other' && option.value === 'gateway'">{{ option.label }}</option>
                    </select>
                  </td>
                  <td class="px-2 py-2">
                    <span v-if="row.observation?.groups?.length">{{ row.observation.groups.map(group => typeof group === 'string' ? group : group.name).join(', ') }}</span>
                    <span v-else-if="siteType === 'sub2api' && row.observation?.group">{{ row.observation.group }}</span>
                    <select v-else-if="siteType === 'newapi' && pricingPublic" v-model="row.remoteGroup" class="input min-w-28" :aria-label="t('matureProviders.remoteGroup')" :disabled="busy || !!row.inputError">
                      <option value="">{{ t('matureProviders.chooseGroup') }}</option>
                      <option v-for="group in publicGroups" :key="group.name" :value="group.name">{{ group.description || group.name }}</option>
                    </select>
                    <input v-else-if="!row.inputError" v-model.trim="row.remoteGroup" class="input min-w-28" :aria-label="t('matureProviders.remoteGroup')" :placeholder="row.checking ? t('matureProviders.connect.checking') : t('matureProviders.connect.enterGroup')" :disabled="busy" />
                    <span v-else>—</span>
                  </td>
                  <td class="px-2 py-2">
                    <span v-if="currentRate(row) != null">{{ currentRate(row) }}</span>
                    <input v-else-if="!row.inputError && !row.observation?.groups?.length && (siteType !== 'newapi' || !pricingPublic)" :value="row.remoteRate ?? ''" type="number" min="0" step="any" class="input w-20" :aria-label="t('matureProviders.connect.rate')" :disabled="busy" @input="setRate(row, $event)" />
                    <span v-else>—</span>
                  </td>
                  <td class="whitespace-nowrap px-2 py-2">
                    <span v-if="row.checking">{{ t('matureProviders.connect.checking') }}</span>
                    <span v-else-if="row.observation?.balance != null">{{ formatMoney(row.observation.balance, row.observation.currency) }}</span>
                    <span v-else-if="row.observation?.failure_reason" :title="t(`matureProviders.connect.probe.${row.observation.failure_reason}`)">{{ row.observation.failure_reason === 'wallet_hidden' ? t('matureProviders.connect.hidden') : t('matureProviders.connect.unavailable') }}</span>
                    <span v-else>—</span>
                  </td>
                  <td class="px-2 py-2">
                    <details v-if="!row.inputError" class="min-w-28" @toggle="row.groupsExpanded = ($event.target as HTMLDetailsElement).open">
                      <summary class="cursor-pointer">{{ row.groupIDs.map(groupName).join(', ') || t('matureProviders.connect.localGroups') }}</summary>
                      <GroupSelector v-if="row.groupsExpanded" v-model="row.groupIDs" :label="t('matureProviders.connect.localGroups')" :groups="groups" :platform="row.platform || undefined" />
                    </details>
                  </td>
                </tr>
                <tr v-if="row.inputError || row.failure || duplicateAccount(row) || row.observation?.failure_reason">
                  <td colspan="8" class="px-4 pb-2 text-xs text-amber-700 dark:text-amber-300">
                    <span v-if="row.inputError">{{ t(`matureProviders.line.${row.inputError}`, { line: row.duplicateOf }) }}</span>
                    <template v-else>
                      <span v-if="row.failure" role="alert">{{ row.failure }}</span>
                      <button v-if="row.mixedChannel" type="button" class="ml-2 underline" :disabled="busy" @click="confirmMixed(row)">{{ t('matureProviders.connect.addAnyway') }}</button>
                      <span v-else-if="duplicateAccount(row)">{{ t('matureProviders.connect.accountExists') }}</span>
                      <span v-else-if="row.observation?.failure_reason">{{ t(`matureProviders.connect.probe.${row.observation.failure_reason}`) }}</span>
                    </template>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>
        <div class="rounded-lg border border-dashed p-3 dark:border-dark-600" @dragover.prevent @drop.prevent="dropFile">
          <label class="block">
            <span class="input-label">{{ t('matureProviders.connect.paste') }}</span>
            <textarea v-model="pasted" data-testid="paste-keys" autocomplete="off" spellcheck="false" class="input w-full" rows="2" :placeholder="t('matureProviders.connect.pasteHelp')" :disabled="busy || rows.length >= MAX_ROWS" @paste.prevent="pasteKeys" />
          </label>
          <div class="mt-2 flex flex-wrap items-center gap-2">
            <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !pasted.trim()" data-testid="add-rows" @click="addPasted">{{ t('matureProviders.connect.addRows') }}</button>
            <label class="btn btn-secondary btn-sm cursor-pointer">
              {{ t('matureProviders.connect.chooseFile') }}
              <input type="file" accept=".txt,.csv,.tsv,.json" class="sr-only" :disabled="busy || rows.length >= MAX_ROWS" @change="pickFile" />
            </label>
          </div>
        </div>
      </template>

      <details v-if="!active" class="text-sm">
        <summary class="cursor-pointer font-medium">{{ t('matureProviders.more') }}</summary>
        <div class="mt-3 grid gap-3 sm:grid-cols-2">
          <label>{{ t('matureProviders.notes') }}<textarea v-model="notes" class="input mt-1 w-full" :disabled="busy" /></label>
          <label>{{ t('matureProviders.threshold') }}<input v-model.number="threshold" class="input mt-1 w-full" type="number" min="0" step="any" :disabled="busy" /></label>
        </div>
      </details>
    </div>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="requestClose">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" data-testid="provider-save" :disabled="busy || !root || invalidLimit || !!pasted.trim() || (!canCreate && !readyRows.length && !importIDs.length)" @click="save()">
          {{ busy ? t('common.saving') : pendingCount ? t('matureProviders.connect.saveCount', { count: pendingCount }) : t('common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
  <ConfirmDialog :show="closeConfirm" :title="t('matureProviders.connect.discardTitle')" :message="t('matureProviders.connect.discardBody')" danger @cancel="closeConfirm = false" @confirm="emit('close')" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAll as getGroups } from '@/api/admin/groups'
import { addProviderAccounts, getProvider, importProviderAccounts, inspectProvider, providerInput, saveProvider, type DiscoveredProvider, type MatureProvider, type ProviderInspectResult, type ProviderInspectRow } from '@/api/admin/matureProviders'
import type { AdminGroup, GroupPlatform } from '@/types'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import { maskKey, parseKeyFile, parseKeyLines, type KeyLine } from '@/utils/providerKeyLines'
import { platformLabel } from '@/utils/platformColors'
import { providerErrorText } from '@/utils/providerErrors'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import { formatMoney, upstreamRoot } from './providerDisplay'

type Draft = {
  ref: string
  key: string
  name: string
  defaultName: string
  selected: boolean
  platform: GroupPlatform | ''
  suggestedPlatform: boolean
  groupIDs: number[]
  groupsExpanded: boolean
  checking: boolean
  remoteGroup: string
  remoteRate?: number
  inputError?: KeyLine['error']
  duplicateOf?: number
  observation?: ProviderInspectRow
  failure?: string
  mixedChannel?: boolean
  confirmMixed?: boolean
}

const props = defineProps<{ provider?: MatureProvider; discoveries: DiscoveredProvider[]; discovery?: DiscoveredProvider }>()
const emit = defineEmits<{ close: []; changed: [provider: MatureProvider] }>()
const { t } = useI18n()
const MAX_ROWS = 500
const tableColumns = ['matureProviders.name', 'matureProviders.connect.key', 'matureProviders.platform', 'matureProviders.remoteGroup', 'matureProviders.connect.rate', 'matureProviders.balance', 'matureProviders.connect.localGroups']
const active = ref(props.provider)
const baseURL = ref(props.provider?.base_url ?? props.discovery?.base_url ?? '')
const root = computed(() => upstreamRoot(baseURL.value))
const hostname = computed(() => root.value ? new URL(root.value).host : '')
const limit = ref<number | ''>(props.provider?.max_concurrency ?? '')
const name = ref(props.provider?.name || '')
const threshold = ref<number | ''>('')
const notes = ref('')
const error = ref('')
const leftover = ref('')
const busy = ref(false)
const inspecting = ref(false)
const closeConfirm = ref(false)
const siteType = ref<ProviderInspectResult['site_type'] | undefined>(props.provider?.site_type)
const pricingPublic = ref(false)
const publicGroups = ref<NonNullable<ProviderInspectResult['groups']>>([])
const groups = ref<AdminGroup[]>([])
const groupsFailed = ref(false)
const platforms = computed(() => [...CONCRETE_PLATFORM_OPTIONS, { value: 'gateway', label: 'Sub2API / New API' }])
const pasted = ref('')
const rows = ref<Draft[]>([])
const selected = computed(() => rows.value.filter(row => row.selected))
const validRows = computed(() => rows.value.filter(row => !row.inputError))
const readyRows = computed(() => validRows.value.filter(row => row.platform && !duplicateAccount(row)))
const allSelected = computed(() => rows.value.length > 0 && rows.value.every(row => row.selected))
const matching = computed(() => props.discoveries.find(entry => upstreamRoot(entry.base_url) === root.value))
const importing = ref(false)
const importAccounts = ref<DiscoveredProvider['accounts']>([])
const importIDs = ref<number[]>([])
const importErrors = ref<Record<number, string>>({})
const canCreate = computed(() => !active.value && rows.value.length === 0 && !importing.value)
const pendingCount = computed(() => readyRows.value.length + importIDs.value.length)
const invalidLimit = computed(() => limit.value !== '' && (!Number.isInteger(limit.value) || limit.value < 0 || limit.value > 1_000_000))
const title = computed(() => props.discovery
  ? t('matureProviders.connect.importAccounts')
  : props.provider ? t('matureProviders.addAccountsTo', { name: props.provider.name }) : t('matureProviders.connect.add'))

let number = 0
let inspectTimer: ReturnType<typeof setTimeout> | undefined
let inspectRequest: AbortController | undefined
let previousRoot = root.value
let lastAddressChange = 0
const savedNames = new Set<string>()
const savedKeys: { key: string; platform: string; ref: string }[] = []
const bulkGroupIDs = ref<number[]>([])
const bulkGroupsExpanded = ref(false)

function openBulkGroups(event: Event) {
  bulkGroupsExpanded.value = (event.target as HTMLDetailsElement).open
  if (bulkGroupsExpanded.value) bulkGroupIDs.value = []
}

const bulkGroupOptions = computed(() => groups.value.filter(group => selected.value.some(row => groupMatches(group, row.platform))))
const groupName = (id: number) => groups.value.find(group => group.id === id)?.name || String(id)
const groupMatches = (group: AdminGroup, platform: string) => platform === 'gateway' ? !group.require_oauth_only : group.platform === platform || group.platform === 'composite'
const duplicateAccount = (row: Draft) => !!row.platform && !!row.observation?.existing_platforms?.includes(row.platform)
const shownName = (row: Draft) => row.name || row.defaultName
const currentRate = (row: Draft) => row.observation?.rate ?? publicGroups.value.find(group => group.name === row.remoteGroup)?.rate

function applyGroups(ids: number[]) {
  bulkGroupIDs.value = ids
  for (const row of selected.value) row.groupIDs = groups.value.filter(group => ids.includes(group.id) && groupMatches(group, row.platform)).map(group => group.id)
}

function setPlatform(row: Draft, platform: string, suggested = false) {
  if (row.platform !== platform) {
    row.platform = platform as GroupPlatform | ''
    row.groupIDs = groups.value.filter(group => row.groupIDs.includes(group.id) && groupMatches(group, platform)).map(group => group.id)
    row.failure = undefined
    row.mixedChannel = false
    row.confirmMixed = false
  }
  row.suggestedPlatform = suggested
}

function setSelectedPlatform(event: Event) {
  const select = event.target as HTMLSelectElement
  if (select.value) for (const row of selected.value) setPlatform(row, select.value)
  select.value = ''
}

function setRate(row: Draft, event: Event) {
  const field = event.target as HTMLInputElement
  row.remoteRate = field.value !== '' && field.validity.valid ? field.valueAsNumber : undefined
}

function fillNames() {
  const used = new Set([...savedNames, ...rows.value.map(row => row.name).filter(Boolean)])
  for (const row of rows.value) {
    if (row.inputError || row.name) continue
    const group = row.observation?.group || row.remoteGroup
    const prefix = `${name.value || hostname.value || t('matureProviders.connect.upstream')}-${group || row.ref}`
    let candidate = prefix
    for (let suffix = 2; used.has(candidate); suffix++) candidate = `${prefix}-${suffix}`
    row.defaultName = candidate
    used.add(candidate)
  }
}

function append(input: KeyLine[]) {
  if (input.length > MAX_ROWS - rows.value.length) leftover.value = t('matureProviders.connect.tooManyRows')
  const prior = [...savedKeys, ...rows.value.filter(row => row.key)]
  const batchOffset = number
  for (const line of input.slice(0, Math.max(0, MAX_ROWS - rows.value.length))) {
    const ref = String(batchOffset + line.line)
    number = Number(ref)
    const platform = platforms.value.find(option => [option.value.toLowerCase(), option.label.toLowerCase()].includes(line.platform.toLowerCase()))?.value || ''
    const existing = prior.find(row => row.key === line.key && (!row.platform || !platform || row.platform === platform))
    const duplicateOf = existing ? Number(existing.ref) : line.duplicateOf === undefined ? undefined : batchOffset + line.duplicateOf
    const skipped = !!line.key && duplicateOf !== undefined
    const row: Draft = {
      ref, key: skipped ? '' : line.key, name: line.name, defaultName: ref, platform: platform as GroupPlatform | '',
      inputError: skipped ? 'duplicate' : line.error, duplicateOf, selected: !line.error && !skipped,
      groupIDs: [], groupsExpanded: false, checking: !!root.value, remoteGroup: line.group,
      suggestedPlatform: false
    }
    rows.value.push(row)
    if (row.key) prior.push(row)
  }
  fillNames()
  queueInspect()
}

function addPasted() {
  if (!pasted.value.trim()) return
  append(parseKeyLines(pasted.value))
  pasted.value = ''
}

function pasteKeys(event: ClipboardEvent) {
  const text = event.clipboardData?.getData('text')
  if (text && !busy.value) {
    pasted.value = [pasted.value, text].filter(Boolean).join('\n')
    addPasted()
  }
}

async function readFile(file: File | undefined) {
  if (!file || busy.value) return
  error.value = ''
  try { append(parseKeyFile(await file.text(), file.name)) }
  catch { error.value = t('matureProviders.connect.badFile') }
}
function pickFile(event: Event) {
  const input = event.target as HTMLInputElement
  void readFile(input.files?.[0])
  input.value = ''
}
function dropFile(event: DragEvent) { void readFile(event.dataTransfer?.files[0]) }
function toggleAll(event: Event) { for (const row of rows.value) row.selected = (event.target as HTMLInputElement).checked }
function removeSelected() { rows.value = rows.value.filter(row => !row.selected) }

function queueInspect(wait = 0) {
  clearTimeout(inspectTimer)
  inspectRequest?.abort()
  inspecting.value = false
  if (root.value) inspectTimer = setTimeout(() => void inspect(), Math.max(wait, lastAddressChange + 600 - Date.now()))
}

async function inspect() {
  if (!root.value) return
  const request = inspectRequest = new AbortController()
  const input = active.value?.id ? { provider_id: active.value.id } : { base_url: root.value }
  const existing = validRows.value.filter(row => !row.observation)
  inspecting.value = true
  for (const row of existing) row.checking = true
  try {
    for (let start = 0; start < Math.max(1, existing.length); start += 20) {
      const batch = existing.slice(start, start + 20)
      const result = await inspectProvider({ ...input, rows: batch.map(row => ({ ref: row.ref, api_key: row.key })) }, request.signal)
      if (request.signal.aborted) return
      siteType.value = result.site_type
      publicGroups.value = result.groups ?? []
      pricingPublic.value = result.pricing_public ?? publicGroups.value.length > 0
      for (const row of batch) {
        row.observation = result.rows?.find(resultRow => resultRow.ref === row.ref)
        row.checking = false
        const suggested = row.observation?.suggested_platform
        if ((!row.platform || row.suggestedPlatform) && suggested && platforms.value.some(option => option.value === suggested)) setPlatform(row, suggested, true)
      }
      fillNames()
    }
  } catch {
    if (!request.signal.aborted) for (const row of existing.filter(row => row.checking)) {
      row.checking = false
      row.observation = { ref: row.ref, failure_reason: 'unreachable' }
    }
  } finally {
    if (!request.signal.aborted) inspecting.value = false
  }
}

function chooseImport(discovery: DiscoveredProvider) {
  importing.value = true
  importAccounts.value = discovery.accounts
  importIDs.value = discovery.accounts.map(account => account.id)
  importErrors.value = {}
  if (!props.provider && discovery.provider_id) void loadExisting(discovery.provider_id)
}

async function loadExisting(id: number) {
  if (active.value?.id === id) return
  busy.value = true
  try {
    const provider = await getProvider(id)
    if (upstreamRoot(provider.base_url) !== root.value) return
    active.value = provider
    name.value = provider.name
    limit.value = provider.max_concurrency ?? ''
  } catch { error.value = t('matureProviders.failed') }
  finally { busy.value = false }
}

function requestClose() {
  if (busy.value) return
  if (rows.value.length || pasted.value.trim() || importIDs.value.length) closeConfirm.value = true
  else emit('close')
}

async function confirmMixed(row: Draft) {
  row.confirmMixed = true
  await save([row])
}

async function save(only?: Draft[]) {
  if (busy.value || !root.value || invalidLimit.value) return
  busy.value = true
  error.value = leftover.value = ''
  let changed = false
  try {
    if (!active.value && matching.value?.provider_id) active.value = await getProvider(matching.value.provider_id)
    if (!active.value) {
      active.value = await saveProvider(null, {
        name: name.value || hostname.value, base_url: root.value, site_type: siteType.value,
        max_concurrency: Number(limit.value), notes: notes.value, low_balance_threshold: threshold.value === '' ? null : threshold.value,
        auth_mode: 'key', account: '', user_id: '', cost_multiplier: null, suppress_low_balance_alert: false
      })
      changed = true
    } else if (importing.value && Number(limit.value) !== (active.value.max_concurrency ?? 0)) {
      active.value = await saveProvider(active.value.id, { ...providerInput(active.value), max_concurrency: Number(limit.value) })
      changed = true
    }
    const providerID = active.value.id
    if (!only && importIDs.value.length) {
      const accounts = [...importIDs.value]
      for (let start = 0; start < accounts.length; start += 100) {
        const batch = accounts.slice(start, start + 100)
        const results = await importProviderAccounts(providerID, batch)
        const completed = new Set<number>()
        for (const [index, id] of batch.entries()) {
          const result = results?.find(item => item.index === index)
          if (result && result.status !== 'failed') completed.add(id)
          else importErrors.value[id] = providerErrorText(result, t)
        }
        importAccounts.value = importAccounts.value.filter(account => !completed.has(account.id))
        importIDs.value = importIDs.value.filter(id => !completed.has(id))
        if (completed.size) changed = true
      }
    }
    const pending = only ?? [...readyRows.value]
    for (let start = 0; start < pending.length; start += 100) {
      const batch = pending.slice(start, start + 100)
      const results = await addProviderAccounts(providerID, {
        items: batch.map(row => ({
          name: shownName(row), api_key: row.key, platform: row.platform, group_ids: row.groupIDs,
          remote_group: row.remoteGroup || row.observation?.group || undefined,
          remote_rate: currentRate(row) === undefined ? row.remoteRate : undefined,
          confirm_mixed_channel_risk: row.confirmMixed || undefined
        }))
      })
      const completed = new Set<string>()
      for (const [index, row] of batch.entries()) {
        const result = results.find(item => item.index === index)
        if (result && result.status !== 'failed') {
          savedKeys.push({ key: row.key, platform: row.platform, ref: row.ref })
          savedNames.add(shownName(row))
          completed.add(row.ref)
          changed = true
        } else {
          row.failure = providerErrorText(result, t).split(row.key).join(maskKey(row.key))
          row.mixedChannel = result?.reason === 'MIXED_CHANNEL'
          row.confirmMixed = false
        }
      }
      rows.value = rows.value.filter(row => !completed.has(row.ref))
    }
    if (!rows.value.length && !importIDs.value.length) emit('close')
    else if (!only) leftover.value = t('matureProviders.connect.remaining')
  } catch {
    error.value = t('matureProviders.failed')
  } finally {
    if (changed && active.value) emit('changed', active.value)
    busy.value = false
  }
}

watch(root, next => {
  if (previousRoot === next) return
  previousRoot = next
  lastAddressChange = Date.now()
  if (!active.value) {
    importing.value = false
    importAccounts.value = []
    importIDs.value = []
    siteType.value = undefined
  }
  publicGroups.value = []
  pricingPublic.value = false
  for (const row of validRows.value) {
    row.observation = undefined
    row.checking = !!next
    if (row.suggestedPlatform) setPlatform(row, '')
  }
  fillNames()
  queueInspect(600)
})
watch([name, () => rows.value.map(row => row.remoteGroup).join('\n')], fillNames)

onMounted(() => {
  void getGroups().then(result => { groups.value = result }).catch(() => { groupsFailed.value = true })
  if (props.discovery) chooseImport(props.discovery)
  queueInspect()
})
onBeforeUnmount(() => {
  clearTimeout(inspectTimer)
  inspectRequest?.abort()
})
</script>
