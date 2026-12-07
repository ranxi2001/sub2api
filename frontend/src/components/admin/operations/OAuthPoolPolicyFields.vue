<template>
  <div class="space-y-4" data-testid="oauth-pool-policy">
    <label class="block"><span class="field-label">{{ t('autoConfig.pool.mode') }}</span><select v-model="model.observe_only" class="input w-full" data-testid="pool-mode"><option :value="false">{{ t('autoConfig.pool.execute') }}</option><option :value="true">{{ t('autoConfig.pool.observe') }}</option></select></label>
    <label class="block"><span class="field-label">{{ t('autoConfig.pool.scope') }}</span><select v-model="model.scope" class="input w-full" data-testid="pool-scope"><option value="all">{{ t('autoConfig.pool.all') }}</option><option value="groups">{{ t('autoConfig.pool.groups') }}</option><option value="accounts">{{ t('autoConfig.pool.accounts') }}</option></select></label>
    <div v-if="model.scope === 'groups'" class="max-h-48 space-y-2 overflow-auto rounded-xl border p-3 dark:border-dark-700"><label v-for="g in groups.filter(g => g.platform === 'openai')" :key="g.id" class="flex items-center gap-2 text-sm"><input v-model="model.group_ids" type="checkbox" :value="g.id" />{{ g.name }}</label><label v-for="id in model.group_ids.filter(id => !groups.some(g => g.id === id && g.platform === 'openai'))" :key="id" class="flex gap-2 text-amber-600"><input v-model="model.group_ids" type="checkbox" :value="id" />#{{ id }} · {{ t('autoConfig.pool.missing') }}</label></div>
    <template v-if="model.scope === 'accounts'">
      <QualityAccountSelector v-model="model.oauth_ids" v-model:search="search" v-model:group="group" v-model:type="type" v-model:statuses="statuses" v-model:scope="scope"
        search-id="oauth-pool-search" :label="t('autoConfig.pool.accounts')" :selection-hint="t('autoConfig.pool.scopeHint')" :accounts="visible" :groups="groups.filter(g => g.platform === 'openai')" :accounts-loading="loading" :accounts-error="failed ? t('autoConfig.pool.loadFailed') : ''" :selecting-accounts="false" :account-page="page" :account-pages="pages" :accounts-total="filtered.length" :bulk="false" :disabled-reason="accountDisabledReason" hide-scope hide-type-filter hide-status-filter
        @search="n => { page = n; appliedSearch = search }" @select-page="select(visible)" @select-all="select(filtered)" @clear="model.oauth_ids = []" />
      <label v-for="id in missing" :key="id" class="flex gap-2 text-sm text-amber-600"><input v-model="model.oauth_ids" type="checkbox" :value="id" />#{{ id }} · {{ t('autoConfig.pool.missing') }}</label>
      <button type="button" class="text-sm text-primary-600 underline" :disabled="loading" @click="load">{{ t('autoConfig.retry') }}</button>
    </template>
    <p class="text-xs leading-5 text-gray-500">{{ t('autoConfig.pool.scopeHint') }}</p>
    <fieldset class="space-y-3 rounded-xl border p-3 dark:border-dark-700"><legend class="px-1 text-sm font-medium">{{ t('autoConfig.pool.conditions') }}</legend>
      <label class="flex items-center gap-2"><input v-model="model.capacity_enabled" data-testid="pool-capacity" type="checkbox" />{{ t('autoConfig.pool.capacity') }}</label>
      <div v-if="model.capacity_enabled" class="grid gap-3 sm:grid-cols-2">
        <label><span class="field-label">{{ t('autoConfig.pool.capacityMode') }}</span><select v-model="model.capacity_mode" class="input w-full"><option value="available">{{ t('autoConfig.pool.availableMode') }}</option><option value="quota">{{ t('autoConfig.pool.quotaMode') }}</option></select></label>
        <label><span class="field-label">{{ t('autoConfig.pool.threshold') }}</span><input v-model.number="model.available_threshold" class="input w-full" type="number" min="0" max="10000" required /></label>
      </div>
      <label class="flex items-center gap-2"><input v-model="model.metric_enabled" data-testid="pool-metric" type="checkbox" />{{ t('autoConfig.pool.quality') }}</label>
      <label v-if="model.metric_enabled" class="block"><span class="field-label">{{ t('autoConfig.pool.samples') }}</span><input v-model.number="model.minimum_samples" class="input w-full" type="number" min="1" max="10000000" required /></label>
      <label class="block"><span class="field-label">{{ t('autoConfig.pool.combination') }}</span><select v-model="model.combination" class="input w-full"><option value="any">{{ t('autoConfig.pool.any') }}</option><option value="all">{{ t('autoConfig.pool.every') }}</option></select></label>
      <p class="text-xs leading-5 text-gray-500">{{ t('autoConfig.pool.unknownHint') }}</p>
    </fieldset>
    <div class="grid gap-3 sm:grid-cols-2"><label><span class="field-label">{{ t('autoConfig.pool.triggerSeconds') }}</span><input v-model.number="model.trigger_seconds" class="input w-full" type="number" min="0" max="86400" required /></label><label><span class="field-label">{{ t('autoConfig.pool.cooldown') }}</span><input v-model.number="model.cooldown_seconds" class="input w-full" type="number" min="0" max="86400" required /></label></div>
    <fieldset class="space-y-3 rounded-xl border p-3 dark:border-dark-700"><legend class="px-1 text-sm font-medium">{{ t('autoConfig.pool.recovery') }}</legend>
      <select v-model="model.recovery_action" :aria-label="t('autoConfig.pool.recovery')" data-testid="pool-recovery" class="input w-full"><option value="keep">{{ t('autoConfig.pool.keep') }}</option><option value="disable">{{ t('autoConfig.pool.close') }}</option><option value="pause">{{ t('autoConfig.pool.pause') }}</option></select>
      <div class="grid gap-3 sm:grid-cols-2"><label><span class="field-label">{{ t('autoConfig.pool.recoveryAvailable') }}</span><input v-model.number="model.recovery_available" class="input w-full" type="number" :min="model.available_threshold + 1" max="10000" required /></label><label><span class="field-label">{{ t('autoConfig.pool.recoverySeconds') }}</span><input v-model.number="model.recovery_seconds" class="input w-full" type="number" min="0" max="86400" required /></label></div>
      <label v-if="model.recovery_action === 'pause'" class="block"><span class="field-label">{{ t('autoConfig.apikeyDisposition.duration') }}</span><input v-model.number="model.pause_minutes" class="input w-full" type="number" min="1" max="43200" required /></label>
      <label class="block"><span class="field-label">{{ t('autoConfig.apikeyDisposition.timezone') }}</span><select v-model="model.timezone" class="input w-full"><option value="Asia/Shanghai">Asia/Shanghai (UTC+8)</option><option value="UTC">UTC</option><option v-if="!['UTC', 'Asia/Shanghai'].includes(model.timezone)" :value="model.timezone">{{ model.timezone }}</option></select></label>
      <p class="text-xs leading-5 text-gray-500">{{ t('autoConfig.pool.recoveryHint') }}</p>
    </fieldset>
    <label class="flex items-start gap-2 text-sm"><input v-model="model.cancel_pending" type="checkbox" />{{ t('autoConfig.pool.cancelPending') }}</label>
    <p class="rounded-xl bg-amber-50 p-3 text-xs leading-5 text-amber-800 dark:bg-amber-950/30 dark:text-amber-200">{{ t('autoConfig.pool.manualHint') }}</p>
  </div>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountListItem, Group } from '@/types'
import { list } from '@/api/admin/accounts'
import type { OAuthPoolPolicy } from '@/utils/oauthPoolPolicy'
import QualityAccountSelector from './QualityAccountSelector.vue'
const model = defineModel<OAuthPoolPolicy>({ required: true })
defineProps<{ groups: Group[] }>()
const { t } = useI18n()
const accounts = ref<AccountListItem[]>([]), loading = ref(false), failed = ref(false)
const search = ref(''), appliedSearch = ref(''), group = ref(''), type = ref('oauth'), statuses = ref<string[]>([]), scope = ref<'all' | 'manual'>('manual'), page = ref(1)
const filtered = computed(() => accounts.value.filter(a => (!appliedSearch.value || `${a.name} #${a.id}`.toLowerCase().includes(appliedSearch.value.toLowerCase())) && (!group.value || (group.value === 'ungrouped' ? !a.group_ids?.length : a.group_ids?.includes(Number(group.value))))))
const pages = computed(() => Math.max(1, Math.ceil(filtered.value.length / 20)))
const visible = computed(() => filtered.value.slice((Math.min(page.value, pages.value) - 1) * 20, Math.min(page.value, pages.value) * 20))
const missing = computed(() => loading.value || failed.value ? [] : model.value.oauth_ids.filter(id => !accounts.value.some(a => a.id === id)))
let alive = true
function accountDisabledReason(a: AccountListItem): string {
 if (loading.value || failed.value) return t('autoConfig.pool.loadFailed')
 return !model.value.oauth_ids.includes(a.id) && model.value.oauth_ids.length >= 1000 ? t('autoConfig.apikeyDisposition.selectionLimit') : ''
}
function select(items: AccountListItem[]) { if (!loading.value && !failed.value) model.value.oauth_ids = [...new Set([...model.value.oauth_ids, ...items.map(a => a.id)])].slice(0, 1000) }
async function load() {
 if (loading.value) return
 loading.value = true; failed.value = false
 try {
  const found = new Map<number, AccountListItem>()
  for (let n = 1; ; n++) {
   const r = await list(n, 100, { platform: 'openai', type: 'oauth', lite: '1', sort_by: 'id', sort_order: 'asc' })
   if (!alive) return
   if (r.page !== n || !Number.isSafeInteger(r.pages) || r.pages < 0 || !Number.isSafeInteger(r.total) || r.total < 0) throw new Error('Incomplete inventory')
   for (const a of r.items) found.set(a.id, a)
   if (n >= r.pages) { if (found.size < r.total) throw new Error('Incomplete inventory'); break }
   if (!r.items.length) throw new Error('Incomplete inventory')
  }
  accounts.value = [...found.values()].filter(a => a.platform === 'openai' && a.type === 'oauth' && a.parent_account_id == null)
 } catch { if (alive) failed.value = true } finally { if (alive) loading.value = false }
}
watch(() => model.value.scope, value => { if (value === 'accounts') void load() })
onMounted(() => { if (model.value.scope === 'accounts') void load() })
onBeforeUnmount(() => { alive = false })
defineExpose({ validationError: () => model.value.scope === 'accounts' && (loading.value || failed.value || missing.value.length > 0) ? 'autoConfig.pool.loadFailed' : null })
</script>
<style scoped>
.field-label { @apply mb-2 block text-sm font-medium; }
input[type=checkbox] { @apply mt-0.5 h-4 w-4 shrink-0 rounded text-primary-600; }
</style>
