<template>
  <li class="py-4 first:pt-0 last:pb-0" :data-testid="`provider-${provider.id}`">
    <div class="grid items-center gap-x-8 gap-y-3 md:grid-cols-[minmax(0,1fr)_auto] xl:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_minmax(0,9rem)_auto]">
      <div class="flex min-w-0 items-start gap-2">
        <button type="button" class="icon-button -ml-1.5 shrink-0" :aria-expanded="open" :aria-controls="`provider-${provider.id}-accounts`" :aria-label="t(open ? 'matureProviders.hideAccounts' : 'matureProviders.showAccounts', { name: provider.name })" @click="open = !open">
          <Icon name="chevronRight" size="sm" class="transition-transform motion-reduce:transition-none" :class="open && 'rotate-90'" />
        </button>
        <div class="min-w-0">
          <h3 class="truncate font-semibold text-gray-900 dark:text-gray-100" :title="provider.name">{{ provider.name }}</h3>
          <a :href="provider.base_url" target="_blank" rel="noopener noreferrer" class="block truncate text-sm text-gray-500 hover:text-primary-700 hover:underline dark:text-gray-400 dark:hover:text-primary-300">{{ host }}</a>
        </div>
      </div>

      <div class="min-w-0 md:order-last md:col-span-2 xl:order-none xl:col-span-1">
        <div class="flex min-h-8 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <form v-if="editing" class="flex items-center gap-2" @submit.prevent="commit" @keydown.esc.stop="editing = false">
            <label class="text-gray-600 dark:text-gray-300" :for="`limit-${provider.id}`">{{ t('matureProviders.maxConcurrency') }}</label>
            <input :id="`limit-${provider.id}`" ref="limitInput" v-model="limitDraft" inputmode="numeric" autocomplete="off" class="input h-8 w-24 px-2 py-1 tabular-nums" :class="limitInvalid && 'input-error'" :aria-invalid="limitInvalid" :placeholder="t('matureProviders.unlimited')" :disabled="savingLimit" data-testid="limit-input" />
            <button class="btn btn-primary btn-sm" :disabled="savingLimit || limitInvalid">{{ t('matureProviders.save') }}</button>
            <button type="button" class="btn btn-ghost btn-sm" :disabled="savingLimit" @click="editing = false">{{ t('matureProviders.cancel') }}</button>
          </form>
          <template v-else>
            <span v-if="used == null" class="text-gray-500 dark:text-gray-400">{{ t(usage ? 'matureProviders.usageUnknown' : 'matureProviders.usageLoading') }}</span>
            <span v-else class="text-lg font-semibold tabular-nums leading-none text-gray-900 dark:text-gray-100" data-testid="in-use">{{ used }}</span>
            <button type="button" class="group inline-flex items-center gap-1 rounded text-gray-600 hover:text-primary-700 dark:text-gray-300 dark:hover:text-primary-300" :title="t('matureProviders.editLimit')" data-testid="limit-edit" @click="startEdit">
              <template v-if="limit"><span class="tabular-nums">/ {{ limit }}</span><span>{{ t('matureProviders.concurrent') }}</span><Icon name="edit" size="xs" class="text-gray-400 group-hover:text-current" /></template>
              <template v-else><span v-if="used != null">{{ t('matureProviders.concurrent') }}</span><span class="font-medium text-primary-700 underline underline-offset-2 dark:text-primary-300">{{ t('matureProviders.setLimit') }}</span></template>
            </button>
            <span v-if="full" class="badge badge-warning">{{ t('matureProviders.full') }}</span>
          </template>
          <span class="ml-auto truncate text-gray-500 dark:text-gray-400" aria-live="off">
            <template v-if="focused">{{ focused.name }} <b class="font-semibold tabular-nums text-gray-900 dark:text-gray-100">{{ focused.in_use }}</b></template>
            <button v-else-if="accounts.length" type="button" class="rounded hover:text-primary-700 hover:underline dark:hover:text-primary-300" @click="open = !open">{{ t('matureProviders.accountCount', { count: accounts.length }) }}</button>
          </span>
        </div>
        <div v-if="limit" class="mt-1.5 flex h-2 gap-0.5 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-700" role="meter" :aria-label="t('matureProviders.meterLabel', { name: provider.name })" aria-valuemin="0" :aria-valuemax="limit" :aria-valuenow="Math.min(used ?? 0, limit)" data-testid="meter" @mouseleave="focusedID = 0">
          <span v-for="part in segments" :key="part.id" class="h-full min-w-[3px] transition-[width,opacity] duration-300 motion-reduce:transition-none" :class="[full ? 'bg-amber-500' : 'bg-primary-600 dark:bg-primary-500', focusedID && focusedID !== part.id && 'opacity-30']" :style="{ width: `${part.share}%` }" data-testid="meter-part" @mouseenter="focusedID = part.id" />
        </div>
        <p v-if="limitInvalid && editing" class="mt-1 text-xs text-red-600 dark:text-red-400" role="alert">{{ t('matureProviders.limitInvalid') }}</p>
        <p v-else-if="editing" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('matureProviders.limitHelp') }}</p>
        <p v-else-if="shortfall" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('matureProviders.shortfall', { sum: shortfall, limit }) }}</p>
      </div>

      <div class="text-sm md:order-3 md:col-span-2 xl:order-none xl:col-span-1">
        <template v-if="provider.metrics.balance != null">
          <p class="tabular-nums" :class="low ? 'font-medium text-amber-700 dark:text-amber-300' : 'text-gray-900 dark:text-gray-100'" :data-testid="`provider-${provider.id}-balance`">{{ t('matureProviders.balance') }} {{ money(provider.metrics.balance) }}</p>
          <p class="text-gray-500 dark:text-gray-400"><template v-if="low">{{ t('matureProviders.lowBalance', { threshold: money(provider.low_balance_threshold!) }) }}</template><template v-else-if="provider.metrics.today_spend != null">{{ t('matureProviders.today_spend') }} {{ money(provider.metrics.today_spend) }}</template></p>
        </template>
        <p v-else class="text-gray-500 dark:text-gray-400" :data-testid="`provider-${provider.id}-balance`">{{ t(canLogin ? 'matureProviders.balanceUnread' : 'matureProviders.notSignedIn') }}</p>
      </div>

      <div class="flex items-center gap-1 md:justify-end">
        <button type="button" class="btn btn-secondary btn-sm mr-1 whitespace-nowrap" :data-testid="`provider-${provider.id}-add`" @click="emit('add')"><Icon name="plus" size="xs" />{{ t('matureProviders.addAccounts') }}</button>
        <button type="button" class="icon-button" :disabled="refreshing || !canLogin" :title="t(canLogin ? 'matureProviders.refresh' : 'matureProviders.refreshNeedsLogin')" :aria-label="t('matureProviders.refresh')" @click="emit('refresh')"><Icon name="refresh" size="sm" :class="refreshing && 'animate-spin motion-reduce:animate-none'" /></button>
        <button type="button" class="icon-button" :title="t('matureProviders.edit')" :aria-label="t('matureProviders.edit')" :data-testid="`provider-${provider.id}-edit`" @click="emit('edit')"><Icon name="edit" size="sm" /></button>
        <button type="button" class="icon-button hover:!text-red-600 dark:hover:!text-red-400" :title="t('matureProviders.remove')" :aria-label="t('matureProviders.remove')" :data-testid="`provider-${provider.id}-remove`" @click="emit('remove')"><Icon name="trash" size="sm" /></button>
      </div>
    </div>

    <p v-if="error" role="alert" class="mt-2 text-sm text-red-600 dark:text-red-400 md:pl-[34px]">{{ error }}</p>
    <p v-else-if="provider.status === 'disconnected'" class="mt-2 text-sm text-red-600 dark:text-red-400 md:pl-[34px]">
      {{ t('matureProviders.disconnected', { detail: provider.last_error || t('matureProviders.unknown') }) }}
      <button type="button" class="font-medium underline underline-offset-2" @click="emit('edit')">{{ t('matureProviders.signInAgain') }}</button>
    </p>

    <div v-if="open" :id="`provider-${provider.id}-accounts`" class="mt-3 md:pl-[34px]">
      <p v-if="!accounts.length" class="rounded-lg bg-gray-50 px-4 py-3 text-sm text-gray-600 dark:bg-dark-800 dark:text-gray-300">{{ t('matureProviders.noAccounts') }}</p>
      <div v-else class="max-h-80 overflow-auto rounded-lg border border-gray-200 dark:border-dark-700">
        <table class="w-full text-left text-sm">
          <thead class="sticky top-0 bg-gray-50 text-gray-500 dark:bg-dark-800 dark:text-gray-400"><tr>
            <th class="px-2 py-2 sm:px-4 font-normal">{{ t('matureProviders.account') }}</th><th v-if="hasRemoteGroups" class="hidden px-2 py-2 sm:px-4 font-normal sm:table-cell">{{ t('matureProviders.remoteGroup') }}</th><th class="px-2 py-2 sm:px-4 text-right font-normal">{{ t('matureProviders.concurrent') }}</th><th class="px-2 py-2 sm:px-4"><span class="sr-only">{{ t('matureProviders.accountActions') }}</span></th>
          </tr></thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="account in accounts" :key="account.id" class="hover:bg-gray-50 dark:hover:bg-dark-800/60" @mouseenter="focusedID = account.id" @mouseleave="focusedID = 0">
              <td class="w-full px-2 py-2 sm:px-4"><span class="flex min-w-0 items-center gap-2"><PlatformIcon :platform="account.platform as GroupPlatform" size="sm" class="text-gray-500" /><span class="min-w-0 break-all text-gray-900 dark:text-gray-100">{{ account.name }}</span><span class="hidden shrink-0 text-gray-400 sm:inline">#{{ account.id }}</span><span v-if="account.status !== 'active' || !account.schedulable" class="badge badge-warning shrink-0">{{ t(account.status === 'active' ? 'matureProviders.paused' : 'matureProviders.unhealthy') }}</span></span></td>
              <td v-if="hasRemoteGroups" class="hidden px-2 py-2 sm:px-4 text-gray-600 dark:text-gray-300 sm:table-cell">{{ account.remote_group || '' }}</td>
              <td class="whitespace-nowrap px-2 py-2 sm:px-4 text-right tabular-nums text-gray-600 dark:text-gray-300"><b class="font-semibold text-gray-900 dark:text-gray-100">{{ account.in_use }}</b> / {{ account.concurrency || t('matureProviders.unlimited') }}</td>
              <td class="px-2 py-2 sm:px-4 text-right"><span class="inline-flex gap-3 whitespace-nowrap sm:gap-4">
                <button type="button" class="rounded text-primary-700 hover:underline disabled:cursor-wait disabled:no-underline disabled:opacity-60 dark:text-primary-300" :disabled="openingAccount === account.id" :aria-label="t('matureProviders.editAccountNamed', { name: account.name })" :data-testid="`account-${account.id}-edit`" @click="emit('editAccount', account)">{{ t(openingAccount === account.id ? 'matureProviders.openingAccount' : 'matureProviders.editAccount') }}</button>
                <button type="button" class="rounded text-gray-500 hover:text-red-600 hover:underline dark:text-gray-400" :data-testid="`account-${account.id}-move-out`" @click="emit('detach', account)">{{ t('matureProviders.moveOut') }}</button>
              </span></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="facts.length" class="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-sm text-gray-500 dark:text-gray-400"><span v-for="fact in facts" :key="fact">{{ fact }}</span></p>
      <p v-if="provider.notes" class="mt-1 whitespace-pre-wrap break-words text-sm text-gray-600 dark:text-gray-300">{{ provider.notes }}</p>
    </div>
  </li>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { GroupPlatform } from '@/types'
import type { MatureProvider, ProviderMember, ProviderUsage } from '@/api/admin/matureProviders'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'

const props = defineProps<{
  provider: MatureProvider
  usage?: ProviderUsage
  refreshing?: boolean
  error?: string
  /** Account whose details are being read for editing. */
  openingAccount?: number
  saveLimit: (limit: number) => Promise<boolean>
}>()
const emit = defineEmits<{ add: []; edit: []; remove: []; refresh: []; detach: [account: ProviderMember]; editAccount: [account: ProviderMember] }>()
const { t } = useI18n()

const open = ref(false), focusedID = ref(0)
const accounts = computed(() => props.usage?.accounts ?? [])
const hasRemoteGroups = computed(() => accounts.value.some(a => a.remote_group))
const focused = computed(() => accounts.value.find(a => a.id === focusedID.value))
const limit = computed(() => props.provider.max_concurrency ?? 0)
const used = computed(() => props.usage?.in_use ?? null)
const full = computed(() => limit.value > 0 && (used.value ?? 0) >= limit.value)
const host = computed(() => props.provider.base_url.replace(/^https?:\/\//, '').replace(/\/$/, ''))
const canLogin = computed(() => props.provider.has_credential || props.provider.auth_mode === 'key_probe')

const segments = computed(() => {
  const parts = accounts.value.filter(a => a.in_use > 0).map(a => ({ id: a.id, value: a.in_use }))
  const known = parts.reduce((sum, part) => sum + part.value, 0)
  // Accounts without their own limit are only counted at the provider.
  if ((used.value ?? 0) > known) parts.push({ id: -1, value: used.value! - known })
  const scale = Math.max(limit.value, used.value ?? 0)
  return parts.map(part => ({ ...part, share: part.value / scale * 100 }))
})
// A total no combination of accounts can reach is usually a forgotten setting.
const shortfall = computed(() => {
  if (!limit.value || !accounts.value.length || accounts.value.some(a => !a.concurrency)) return 0
  const sum = accounts.value.reduce((total, a) => total + a.concurrency, 0)
  return sum < limit.value ? sum : 0
})

const low = computed(() => {
  const p = props.provider
  return !p.suppress_low_balance_alert && p.low_balance_threshold != null && p.metrics.balance != null && p.metrics.balance < p.low_balance_threshold
})
function money(value: number) {
  const { currency } = props.provider.metrics
  const text = value.toLocaleString(undefined, { maximumFractionDigits: 2 })
  return currency === 'USD' ? `$${text}` : `${text} ${currency || t('matureProviders.currencyUnknown')}`
}

const facts = computed(() => {
  const p = props.provider, out: string[] = []
  if (p.metrics.total_spend != null || p.metrics.total_recharge != null) out.push(t('matureProviders.totals', { spend: p.metrics.total_spend == null ? t('matureProviders.unknown') : money(p.metrics.total_spend), recharge: p.metrics.total_recharge == null ? t('matureProviders.unknown') : money(p.metrics.total_recharge) }))
  if (p.cost_multiplier != null) out.push(t('matureProviders.costIs', { rate: p.cost_multiplier }))
  if (p.observed_at) out.push(t('matureProviders.readAt', { time: new Date(p.observed_at).toLocaleString() }))
  return out
})

const editing = ref(false), savingLimit = ref(false), limitDraft = ref(''), limitInput = ref<HTMLInputElement>()
const limitInvalid = computed(() => {
  const text = limitDraft.value.trim()
  return text !== '' && (!/^\d+$/.test(text) || +text < 1 || +text > 1_000_000)
})
async function startEdit() {
  limitDraft.value = limit.value ? String(limit.value) : ''
  editing.value = true
  await nextTick()
  limitInput.value?.select()
}
async function commit() {
  if (limitInvalid.value || savingLimit.value) return
  const next = Number(limitDraft.value.trim() || 0)
  if (next === limit.value) { editing.value = false; return }
  savingLimit.value = true
  try { if (await props.saveLimit(next)) editing.value = false } finally { savingLimit.value = false }
}
</script>

<style scoped>
.icon-button { @apply inline-flex h-8 w-8 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-40 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-100; }
</style>
