<template>
  <BaseDialog show :title="t('matureProviders.addAccountsTo', { name: provider.name })" width="wide" @close="close">
    <!-- Results replace the picker, so nobody has to match a message to a row. -->
    <div v-if="submitted.length" class="space-y-3" data-testid="add-results">
      <p class="text-sm font-medium text-gray-900 dark:text-gray-100" role="status">{{ progressText }}</p>
      <ul class="max-h-[26rem] divide-y divide-gray-100 overflow-auto rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-700">
        <li v-for="row in submitted" :key="row.id" class="flex items-start gap-3 px-4 py-2.5 text-sm">
          <Icon v-if="row.result" :name="row.result.status === 'failed' ? 'xCircle' : 'checkCircle'" size="sm" class="mt-0.5 shrink-0" :class="row.result.status === 'failed' ? 'text-red-600 dark:text-red-400' : 'text-primary-700 dark:text-primary-400'" />
          <Icon v-else name="refresh" size="sm" class="mt-0.5 shrink-0 text-gray-400" :class="running && 'animate-spin motion-reduce:animate-none'" />
          <div class="min-w-0 flex-1">
            <p class="break-all text-gray-900 dark:text-gray-100">{{ row.name }}</p>
            <p v-if="row.result?.status === 'failed'" class="text-red-700 dark:text-red-300">{{ failureText(row.result) }}</p>
          </div>
          <span v-if="row.result && row.result.status !== 'failed'" class="shrink-0 text-gray-500 dark:text-gray-400">{{ t(`matureProviders.result.${row.result.status}`, { id: row.result.account_id }) }}</span>
        </li>
      </ul>
      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ error }}</p>
    </div>

    <div v-else class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_16rem]">
      <section class="min-w-0">
        <div class="mb-3 flex gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-800" role="tablist">
          <button v-for="name in tabs" :id="`add-tab-${name}`" :key="name" type="button" role="tab" :aria-selected="tab === name" :tabindex="tab === name ? 0 : -1" class="flex-1 rounded-md px-3 py-1.5 text-sm transition-colors" :class="tab === name ? 'bg-white font-medium text-gray-900 shadow-sm dark:bg-dark-600 dark:text-white' : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'" :data-testid="`tab-${name}`" @click="tab = name" @keydown.left.prevent="switchTab" @keydown.right.prevent="switchTab">{{ t(`matureProviders.tab.${name}`) }}</button>
        </div>

        <div v-if="tab === 'keys'" role="tabpanel" aria-labelledby="add-tab-keys">
          <div v-if="!canLogin" class="rounded-lg bg-gray-50 px-4 py-6 text-center text-sm text-gray-600 dark:bg-dark-800 dark:text-gray-300">
            <p>{{ t('matureProviders.keysNeedLogin') }}</p>
            <button type="button" class="btn btn-secondary btn-sm mt-3" @click="emit('edit')">{{ t('matureProviders.fillLogin') }}</button>
          </div>
          <p v-else-if="loading" role="status" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.keysLoading') }}</p>
          <div v-else-if="keysError" role="alert" class="rounded-lg bg-red-50 px-4 py-4 text-sm text-red-700 dark:bg-red-950/50 dark:text-red-300">
            <p>{{ keysError }}</p>
            <div class="mt-3 flex gap-2"><button type="button" class="btn btn-secondary btn-sm" @click="loadKeys">{{ t('matureProviders.retry') }}</button><button type="button" class="btn btn-secondary btn-sm" @click="emit('edit')">{{ t('matureProviders.fillLogin') }}</button></div>
          </div>
          <p v-else-if="!keys.length" class="rounded-lg bg-gray-50 px-4 py-6 text-center text-sm text-gray-600 dark:bg-dark-800 dark:text-gray-300">{{ t('matureProviders.keysEmpty') }}</p>
          <template v-else>
            <div class="mb-2 flex items-center gap-3 text-sm">
              <label class="flex items-center gap-2 whitespace-nowrap text-gray-700 dark:text-gray-200"><input type="checkbox" class="check" :checked="allPicked" :indeterminate="picked.size > 0 && !allPicked" :disabled="!pickable.length" data-testid="pick-all" @change="toggleAll" />{{ t('matureProviders.selectAll') }}</label>
              <input v-if="keys.length > 8" v-model="search" type="search" class="input h-8 min-w-0 flex-1 px-3 py-1 text-sm" :placeholder="t('matureProviders.searchKeys')" :aria-label="t('matureProviders.searchKeys')" />
              <button type="button" class="ml-auto whitespace-nowrap text-gray-500 hover:text-primary-700 dark:text-gray-400 dark:hover:text-primary-300" @click="loadKeys">{{ t('matureProviders.reload') }}</button>
            </div>
            <ul class="max-h-80 divide-y divide-gray-100 overflow-auto rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-700">
              <li v-for="key in visibleKeys" :key="key.id">
                <label class="flex items-center gap-3 px-3 py-2.5 text-sm" :class="blocked(key) ? 'cursor-not-allowed text-gray-400 dark:text-gray-500' : 'cursor-pointer text-gray-900 hover:bg-gray-50 dark:text-gray-100 dark:hover:bg-dark-800'">
                  <input type="checkbox" class="check" :checked="picked.has(key.id)" :disabled="!!blocked(key)" :data-testid="`key-${key.id}`" @change="toggle(key.id)" />
                  <span class="min-w-0 flex-1"><span class="block break-all">{{ key.name }}</span><span class="block text-gray-500 dark:text-gray-400">{{ key.group_name || t('matureProviders.noRemoteGroup') }}</span></span>
                  <span class="shrink-0 text-right tabular-nums text-gray-500 dark:text-gray-400">{{ blocked(key) || (key.group_multiplier == null ? '' : t('matureProviders.multiplier', { rate: key.group_multiplier })) }}</span>
                </label>
              </li>
              <li v-if="!visibleKeys.length" class="px-4 py-6 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.keysNoMatch') }}</li>
            </ul>
            <p v-if="otherPlatforms.length" class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ t('matureProviders.otherPlatforms') }} <button v-for="other in otherPlatforms" :key="other.platform" type="button" class="mr-2 font-medium text-primary-700 underline underline-offset-2 dark:text-primary-300" @click="platform = other.platform">{{ platformLabel(other.platform) }} {{ other.count }}</button></p>
          </template>
        </div>

        <div v-else role="tabpanel" aria-labelledby="add-tab-paste">
          <label class="sr-only" for="pasted-keys">{{ t('matureProviders.tab.paste') }}</label>
          <textarea id="pasted-keys" ref="pasteInput" v-model="pasted" class="input font-mono text-sm leading-6" rows="7" spellcheck="false" autocomplete="off" autocapitalize="off" :placeholder="t('matureProviders.pasteExample')" data-testid="paste-keys" />
          <p class="input-hint">{{ t('matureProviders.pasteHelp') }}</p>
          <ul v-if="lines.length" class="mt-3 max-h-52 divide-y divide-gray-100 overflow-auto rounded-lg border border-gray-200 text-sm dark:divide-dark-700 dark:border-dark-700" data-testid="paste-preview">
            <li v-for="line in lines" :key="line.line" class="flex items-center gap-3 px-3 py-2">
              <span class="w-6 shrink-0 text-right tabular-nums text-gray-400">{{ line.line }}</span>
              <template v-if="line.error"><span class="min-w-0 flex-1 text-red-700 dark:text-red-300">{{ t(`matureProviders.line.${line.error}`, { line: line.duplicateOf }) }}</span></template>
              <template v-else><span class="min-w-0 flex-1 break-all text-gray-900 dark:text-gray-100">{{ line.name || fallbackName(line.line) }}</span><span class="shrink-0 font-mono text-gray-500 dark:text-gray-400">{{ maskKey(line.key) }}</span><span class="w-14 shrink-0 text-right tabular-nums text-gray-500 dark:text-gray-400">{{ line.concurrency ?? sharedConcurrency ?? '' }}</span></template>
            </li>
          </ul>
        </div>
      </section>

      <section class="space-y-4" :aria-label="t('matureProviders.applyToAll')">
        <p class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('matureProviders.applyToAll') }}</p>
        <div>
          <label class="input-label" for="add-platform">{{ t('matureProviders.platform') }}</label>
          <select id="add-platform" v-model="platform" class="input" data-testid="add-platform"><option v-for="name in platforms" :key="name" :value="name">{{ platformLabel(name) }}</option></select>
        </div>
        <div>
          <GroupSelector v-if="groups.length" v-model="groupIDs" class="one-column" :groups="groups" :platform="platform" :label="t('matureProviders.localGroups')" />
          <p v-else class="input-hint">{{ t(groupsFailed ? 'matureProviders.groupsFailed' : 'matureProviders.groupsLoading') }}</p>
          <p v-if="!groupIDs.length" class="input-hint">{{ t('matureProviders.noGroupHint') }}</p>
        </div>
        <div>
          <label class="input-label" for="add-concurrency">{{ t('matureProviders.perAccount') }}</label>
          <input id="add-concurrency" v-model="concurrency" class="input tabular-nums" :class="concurrencyInvalid && 'input-error'" inputmode="numeric" autocomplete="off" :placeholder="provider.max_concurrency ? t('matureProviders.sameAsTotal', { limit: provider.max_concurrency }) : ''" data-testid="add-concurrency" />
          <p v-if="concurrencyInvalid" class="input-error-text">{{ t('matureProviders.limitInvalid') }}</p>
          <p v-else class="input-hint">{{ t(provider.max_concurrency ? 'matureProviders.perAccountHelp' : 'matureProviders.noTotalHint') }}</p>
        </div>
      </section>
    </div>

    <template #footer>
      <div class="flex flex-wrap items-center justify-end gap-3">
        <p v-if="!submitted.length && tab === 'paste' && badLines" class="mr-auto text-sm text-red-700 dark:text-red-300">{{ t('matureProviders.badLines', { count: badLines }) }}</p>
        <template v-if="submitted.length">
          <button v-if="failed.length && !running" type="button" class="btn btn-secondary" @click="backToEdit">{{ t('matureProviders.changeSettings') }}</button>
          <button v-if="failed.length && !running" type="button" class="btn btn-primary" data-testid="retry-failed" @click="send(failed)">{{ t('matureProviders.retryFailed', { count: failed.length }) }}</button>
          <button type="button" class="btn" :class="failed.length ? 'btn-secondary' : 'btn-primary'" :disabled="running" data-testid="add-done" @click="close">{{ t('matureProviders.done') }}</button>
        </template>
        <template v-else>
          <button type="button" class="btn btn-secondary" @click="close">{{ t('matureProviders.cancel') }}</button>
          <button type="button" class="btn btn-primary" :disabled="!ready" data-testid="add-submit" @click="submit">{{ rows.length ? t('matureProviders.addCount', { count: rows.length }) : t('matureProviders.addAccounts') }}</button>
        </template>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAll as getGroups } from '@/api/admin/groups'
import { addProviderAccounts, listProviderKeys, type AddProviderAccountResult, type MatureProvider, type ProviderKey, type ProviderMember } from '@/api/admin/matureProviders'
import type { AdminGroup, GroupPlatform } from '@/types'
import { maskKey, parseKeyLines } from '@/utils/providerKeyLines'
import { platformLabel } from '@/utils/platformColors'
import { providerErrorText } from '@/utils/providerErrors'
import BaseDialog from '@/components/common/BaseDialog.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ provider: MatureProvider; members: ProviderMember[] }>()
const emit = defineEmits<{ close: []; edit: []; added: [] }>()
const { t } = useI18n()

interface Row { id: string; name: string; key_id?: string; api_key?: string; concurrency: number }
type SentRow = Row & { result?: AddProviderAccountResult }

const tabs = ['keys', 'paste'] as const
const platforms: GroupPlatform[] = ['openai', 'anthropic', 'gemini', 'grok']
const BATCH = 50

const canLogin = computed(() => props.provider.has_credential && props.provider.auth_mode !== 'key_probe')
const tab = ref<typeof tabs[number]>(canLogin.value ? 'keys' : 'paste')
const lifetime = new AbortController()
function switchTab() {
  tab.value = tab.value === 'keys' ? 'paste' : 'keys'
  document.getElementById(`add-tab-${tab.value}`)?.focus()
}

// Upstream keys
const keys = ref<ProviderKey[]>([]), loading = ref(false), keysError = ref(''), search = ref(''), picked = ref(new Set<string>())
const platform = ref<GroupPlatform>('openai')
const memberByKey = computed(() => new Map(props.members.filter(m => m.key_id).map(m => [m.key_id!, m.id])))
const keyPlatform = (key: ProviderKey) => platforms.find(p => p === key.group_platform)
function blocked(key: ProviderKey) {
  const member = memberByKey.value.get(key.id)
  if (member) return t('matureProviders.alreadyAdded', { id: member })
  return key.available ? '' : t('matureProviders.keyOff')
}
const forPlatform = computed(() => keys.value.filter(key => !keyPlatform(key) || keyPlatform(key) === platform.value))
const visibleKeys = computed(() => {
  const words = search.value.trim().toLowerCase()
  return forPlatform.value.filter(key => !words || `${key.name} ${key.group_name}`.toLowerCase().includes(words))
})
const pickable = computed(() => visibleKeys.value.filter(key => !blocked(key)))
const allPicked = computed(() => pickable.value.length > 0 && pickable.value.every(key => picked.value.has(key.id)))
const otherPlatforms = computed(() => platforms.filter(p => p !== platform.value)
  .map(p => ({ platform: p, count: keys.value.filter(key => keyPlatform(key) === p && !blocked(key)).length })).filter(p => p.count))
function toggle(id: string) {
  const next = new Set(picked.value)
  if (!next.delete(id)) next.add(id)
  picked.value = next
}
function toggleAll() {
  const next = new Set(picked.value), clear = allPicked.value
  for (const key of pickable.value) { if (clear) next.delete(key.id); else next.add(key.id) }
  picked.value = next
}
async function loadKeys() {
  loading.value = true
  keysError.value = ''
  try {
    keys.value = await listProviderKeys(props.provider.id, lifetime.signal)
    const open = keys.value.filter(key => !blocked(key))
    picked.value = new Set([...picked.value].filter(id => open.some(key => key.id === id)))
    if (!picked.value.size) {
      // Start on the platform most of the remaining keys belong to.
      const count = (p: GroupPlatform) => open.filter(key => keyPlatform(key) === p).length
      platform.value = platforms.reduce((best, p) => (count(p) > count(best) ? p : best), platform.value)
    }
  } catch (e) { if (!lifetime.signal.aborted) keysError.value = providerErrorText(e, t) }
  finally { loading.value = false }
}

// Pasted keys
const pasted = ref(''), pasteInput = ref<HTMLTextAreaElement>()
const lines = computed(() => parseKeyLines(pasted.value))
const badLines = computed(() => lines.value.filter(line => line.error).length)
const fallbackName = (line: number) => `${props.provider.name}-${props.members.length + line}`

// Shared settings
const groups = ref<AdminGroup[]>([]), groupsFailed = ref(false), groupIDs = ref<number[]>([])
const concurrency = ref(props.provider.max_concurrency ? '' : '10')
const sharedConcurrency = computed(() => {
  const value = concurrency.value.trim()
  if (value === '') return props.provider.max_concurrency
  return /^\d+$/.test(value) && +value >= 1 && +value <= 1_000_000 ? +value : null
})
const concurrencyInvalid = computed(() => sharedConcurrency.value == null)
watch(platform, () => {
  groupIDs.value = []
  const allowed = new Set(forPlatform.value.map(key => key.id))
  picked.value = new Set([...picked.value].filter(id => allowed.has(id)))
})

// The account name column holds 100 characters.
const shorten = (name: string) => Array.from(name).slice(0, 100).join('')
const rows = computed<Row[]>(() => {
  const shared = sharedConcurrency.value ?? 0
  if (tab.value === 'paste') return lines.value.filter(line => !line.error).map(line => ({ id: `l${line.line}`, name: shorten(line.name || fallbackName(line.line)), api_key: line.key, concurrency: line.concurrency ?? shared }))
  return keys.value.filter(key => picked.value.has(key.id)).map(key => ({ id: `k${key.id}`, name: shorten(`${props.provider.name}-${key.name}`), key_id: key.id, concurrency: shared }))
})
const ready = computed(() => rows.value.length > 0 && !concurrencyInvalid.value && !(tab.value === 'paste' && badLines.value))

// Sending
const submitted = ref<SentRow[]>([]), running = ref(false), error = ref('')
const failed = computed(() => submitted.value.filter(row => !row.result || row.result.status === 'failed'))
const progressText = computed(() => {
  const done = submitted.value.filter(row => row.result && row.result.status !== 'failed').length
  if (running.value) return t('matureProviders.adding', { done: submitted.value.filter(row => row.result).length, total: submitted.value.length })
  return failed.value.length ? t('matureProviders.addedSome', { done, failed: failed.value.length }) : t('matureProviders.addedAll', { done })
})
const failureText = ({ reason, message, account_id }: AddProviderAccountResult) => providerErrorText({ reason, message, account_id, status: 422 }, t)
function submit() {
  if (!ready.value) return
  submitted.value = rows.value.map(row => ({ ...row }))
  void send(submitted.value)
}
async function send(targets: SentRow[]) {
  if (running.value) return
  running.value = true
  error.value = ''
  const pending = [...targets]
  for (const row of pending) row.result = undefined
  try {
    for (let i = 0; i < pending.length && !lifetime.signal.aborted; i += BATCH) {
      const batch = pending.slice(i, i + BATCH)
      const results = await addProviderAccounts(props.provider.id, { platform: platform.value, group_ids: groupIDs.value, items: batch.map(({ name, key_id, api_key, concurrency }) => ({ name, key_id, api_key, concurrency })) })
      for (const result of results) batch[result.index].result = result
    }
  } catch (e) { error.value = providerErrorText(e, t) }
  finally { running.value = false; emit('added') }
}
function backToEdit() {
  const left = new Set(failed.value.map(row => row.id))
  picked.value = new Set([...picked.value].filter(id => left.has(`k${id}`)))
  if (tab.value === 'paste') pasted.value = pasted.value.split(/\r?\n/).filter((_, index) => left.has(`l${index + 1}`)).join('\n')
  submitted.value = []
  error.value = ''
}
function close() { if (!running.value) emit('close') }

onMounted(async () => {
  if (canLogin.value) void loadKeys()
  else pasteInput.value?.focus()
  try { groups.value = await getGroups(undefined, lifetime.signal) } catch { groupsFailed.value = true }
})
onBeforeUnmount(() => { lifetime.abort(); pasted.value = ''; submitted.value = [] })
</script>

<style scoped>
.one-column :deep(.grid) { grid-template-columns: minmax(0, 1fr); max-height: 10rem; }
.check { @apply h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500 disabled:opacity-40 dark:border-dark-500; }
</style>
