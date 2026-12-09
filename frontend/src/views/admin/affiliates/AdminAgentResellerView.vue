<template>
  <AppLayout>
    <div class="space-y-5 p-4 lg:p-6">
      <div>
        <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('agentReseller.admin.title') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.agentReseller" :user-id="auth.user?.id" /></h1>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('agentReseller.admin.description') }}</p>
      </div>

      <div class="grid gap-5 xl:grid-cols-[300px_minmax(0,1fr)]">
        <section class="card p-4">
          <input v-model="search" class="input" :placeholder="t('agentReseller.admin.search')" @keyup.enter="loadAgents" @change="loadAgents" />
          <div class="mt-3 max-h-[70vh] space-y-1 overflow-y-auto">
            <button v-for="profile in profiles" :key="profile.user_id" class="w-full rounded-lg border px-3 py-2 text-left" :class="selected?.user_id===profile.user_id ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20' : 'border-gray-200 dark:border-dark-700'" :disabled="saving" @click="selectAgent(profile)">
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ profile.username || profile.email }}</span>
              <span class="block text-xs text-gray-500">{{ profile.email }} · #{{ profile.user_id }}</span>
              <span class="mt-1 inline-block rounded px-1.5 py-0.5 text-[10px]" :class="profile.is_agent ? 'bg-emerald-100 text-emerald-700' : 'bg-gray-100 text-gray-500'">{{ profile.is_agent ? t('agentReseller.admin.agent') : t('agentReseller.admin.customer') }}</span>
            </button>
            <p v-if="!profiles.length" class="py-8 text-center text-sm text-gray-400">{{ t('agentReseller.admin.empty') }}</p>
          </div>
        </section>

        <div v-if="selected" class="space-y-5"><p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
          <section class="card flex flex-wrap items-center justify-between gap-4 p-5">
            <div><h2 class="font-semibold text-gray-900 dark:text-white">{{ selected.username || selected.email }}</h2><p class="text-sm text-gray-500">{{ selected.email }} · #{{ selected.user_id }}</p></div>
            <label class="flex items-center gap-3 text-sm"><span>{{ t('agentReseller.admin.agentEnabled') }}</span><Toggle :disabled="saving || loading" :model-value="selected.is_agent" @update:model-value="toggleAgent" /></label>
          </section>

          <section class="card space-y-4 p-5">
            <div class="flex flex-wrap items-end justify-between gap-3">
              <div><h2 class="font-semibold text-gray-900 dark:text-white">{{ t('agentReseller.admin.groupsTitle') }}</h2><p class="mt-1 text-xs text-gray-500">{{ t('agentReseller.admin.groupsHint') }}</p></div>
              <div class="flex flex-wrap gap-2">
                <select v-model.number="newGroupId" class="input min-w-48"><option :value="0">{{ t('agentReseller.admin.chooseGroup') }}</option><option v-for="g in availableGroups" :key="g.id" :value="g.id">{{ g.name }}</option></select>
                <input v-model.number="newPurchaseRate" class="input w-32" type="number" min="0" max="100" step="0.000001" :aria-label="t('agentReseller.admin.purchaseMultiplier')" />
                <button class="btn btn-primary" :disabled="!selected.is_agent || !newGroupId || saving" @click="addGroup">{{ t('agentReseller.admin.assignGroup') }}</button>
              </div>
            </div>
            <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-700">
              <table class="min-w-[700px] w-full text-sm">
                <thead><tr class="bg-gray-50 text-left text-xs text-gray-500 dark:bg-dark-800"><th class="p-3">{{ t('agentReseller.admin.group') }}</th><th class="p-3">{{ t('agentReseller.admin.purchaseMultiplier') }}</th><th class="p-3">{{ t('agentReseller.admin.sellMultiplier') }}</th><th class="p-3">{{ t('agentReseller.admin.status') }}</th><th class="p-3"></th></tr></thead>
                <tbody><tr v-for="rate in rates" :key="rate.group_id" class="border-t border-gray-100 dark:border-dark-700"><td class="p-3">{{ rate.group_name }} <span class="text-xs text-gray-400">#{{ rate.group_id }}</span></td><td class="p-3"><input v-model.number="purchaseDrafts[rate.group_id]" class="input w-32" type="number" min="0" max="100" step="0.000001" /></td><td class="p-3">{{ rate.sell_multiplier }}</td><td class="p-3">{{ rate.enabled ? t('agentReseller.admin.enabled') : t('agentReseller.admin.disabled') }}</td><td class="p-3"><div class="flex gap-3"><button class="text-primary-600 hover:underline" :disabled="saving || loading || !loaded" @click="savePurchase(rate)">{{ t('common.save') }}</button><button class="text-gray-500 hover:underline" :disabled="saving || loading || !loaded" @click="toggleGroup(rate)">{{ rate.enabled ? t('agentReseller.admin.disable') : t('agentReseller.admin.enable') }}</button></div></td></tr>
                  <tr v-if="!rates.length"><td colspan="5" class="p-6 text-center text-gray-400">{{ t('agentReseller.admin.noGroups') }}</td></tr></tbody>
              </table>
            </div>
          </section>

          <section class="card space-y-4 p-5">
            <div class="flex flex-wrap items-center justify-between gap-3"><div><h2 class="font-semibold text-gray-900 dark:text-white">{{ t('agentReseller.admin.ledgerTitle') }}</h2><p class="mt-1 text-sm text-gray-500">{{ t('agentReseller.admin.totals', { commission: money(totals.commission), pending: money(totals.pending), settled: money(totals.settled) }) }}</p></div>
              <div class="flex flex-wrap items-end gap-2"><label class="text-xs text-gray-500">{{ t('agentReseller.admin.from') }}<input v-model="periodStart" type="datetime-local" class="input mt-1" /></label><label class="text-xs text-gray-500">{{ t('agentReseller.admin.to') }}<input v-model="periodEnd" type="datetime-local" class="input mt-1" /></label><button class="btn btn-primary" :disabled="saving || loading || !loaded" @click="settle">{{ t('agentReseller.admin.settle') }}</button></div>
            </div>
            <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-700"><table class="min-w-[900px] w-full text-sm"><thead><tr class="bg-gray-50 text-left text-xs text-gray-500 dark:bg-dark-800"><th class="p-3">{{ t('agentReseller.admin.time') }}</th><th class="p-3">{{ t('agentReseller.admin.customer') }}</th><th class="p-3">{{ t('agentReseller.admin.group') }}</th><th class="p-3">{{ t('agentReseller.admin.customerCharge') }}</th><th class="p-3">{{ t('agentReseller.admin.purchaseAmount') }}</th><th class="p-3">{{ t('agentReseller.admin.commission') }}</th><th class="p-3">{{ t('agentReseller.admin.status') }}</th><th class="p-3"></th></tr></thead><tbody><tr v-for="row in ledger" :key="row.id" class="border-t border-gray-100 dark:border-dark-700"><td class="p-3 whitespace-nowrap">{{ date(row.created_at) }}</td><td class="p-3">{{ row.user_email || `#${row.user_id}` }}</td><td class="p-3">{{ row.group_name }}</td><td class="p-3">{{ money(row.actual_cost) }}</td><td class="p-3">{{ money(row.purchase_amount) }}</td><td class="p-3" :class="row.commission_amount<0?'text-red-600':'text-emerald-600'">{{ money(row.commission_amount) }}</td><td class="p-3">{{ row.kind==='refund' ? t('agentReseller.admin.reversal') : row.settlement_status==='settled' ? t('agentReseller.admin.settled') : t('agentReseller.admin.pending') }}</td><td class="p-3"><button v-if="row.kind==='accrual'" class="text-red-600 hover:underline" :disabled="saving || reversedIds.has(row.id)" @click="reverse(row)">{{ reversedIds.has(row.id) ? t('agentReseller.admin.reversed') : t('agentReseller.admin.reverse') }}</button></td></tr><tr v-if="!ledger.length"><td colspan="8" class="p-6 text-center text-gray-400">{{ t('agentReseller.admin.noLedger') }}</td></tr></tbody></table></div>
            <button class="btn btn-secondary" :disabled="saving || loading || ledger.length === 0" @click="loadMore">{{ t('agentReseller.loadMore') }}</button>
          </section>
        </div>
        <section v-else class="card flex min-h-64 items-center justify-center p-8 text-center text-gray-400">{{ t('agentReseller.admin.selectAgent') }}</section>
      </div>
    </div>
  <ConfirmDialog :show="confirmation !== null" :title="t('common.confirm')" :message="confirmation?.message ?? ''" @confirm="confirmAction" @cancel="confirmation = null" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Toggle from '@/components/common/Toggle.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import adminAPI from '@/api/admin'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { AgentProfile, AgentGroupRate, AgentLedgerEntry, AgentLedgerTotals } from '@/api/admin/affiliates'
import type { AdminGroup } from '@/types'

const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const search = ref('')
const profiles = ref<AgentProfile[]>([])
const groups = ref<AdminGroup[]>([])
const selected = ref<AgentProfile | null>(null)
const rates = ref<AgentGroupRate[]>([])
const ledger = ref<AgentLedgerEntry[]>([])
const totals = ref<AgentLedgerTotals>({ commission: 0, pending: 0, settled: 0 })
const purchaseDrafts = ref<Record<number, number>>({})
const newGroupId = ref(0)
const newPurchaseRate = ref(1)
const saving = ref(false)
const loading = ref(false)
const loaded = ref(false)
const confirmation = ref<null | { message: string; run: () => Promise<void> }>(null)
const reversalKeys = new Map<string, string>()
const settlementKeys = new Map<string, string>()
const reversedIds = computed(() => new Set(ledger.value.flatMap(v => v.original_id ? [v.original_id] : [])))
const asLocal = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
const now = new Date()
const periodStart = ref(asLocal(new Date(now.getFullYear(), now.getMonth(), 1)))
const periodEnd = ref(asLocal(now))
const availableGroups = computed(() => groups.value.filter(g => g.subscription_type === 'standard' && !rates.value.some(r => r.group_id === g.id)))
const money = (n: number) => `$${n.toFixed(8)}`
const date = (value: string) => formatDateTime(value)
let searchGeneration = 0
let selectionGeneration = 0

async function loadAgents() {
  const generation = ++searchGeneration
  try {
    const result = await adminAPI.affiliates.listAgents(search.value)
    if (generation === searchGeneration) profiles.value = result
  } catch (error) {
    if (generation === searchGeneration) app.showError(extractApiErrorMessage(error, t('common.error')))
  }
}
async function loadAgentData() {
  const id = selected.value?.user_id
  if (!id) return
  const generation = ++selectionGeneration
  loading.value = true
  loaded.value = false
  try {
    const [resultRates, resultLedger, resultTotals] = await Promise.all([
      adminAPI.affiliates.listAgentRates(id), adminAPI.affiliates.listAgentLedger(id), adminAPI.affiliates.getAgentTotals(id)
    ])
    if (generation !== selectionGeneration || selected.value?.user_id !== id) return
    rates.value = resultRates
    ledger.value = resultLedger
    totals.value = resultTotals
    purchaseDrafts.value = Object.fromEntries(resultRates.map(v => [v.group_id, v.purchase_multiplier]))
    loaded.value = true
  } catch (error) {
    if (generation === selectionGeneration) app.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    if (generation === selectionGeneration) loading.value = false
  }
}
async function loadMore() {
 const id=selected.value?.user_id, last=ledger.value.at(-1)
 if(!id||!last||loading.value)return
 loading.value=true
 try{const page=await adminAPI.affiliates.listAgentLedger(id,{before_id:last.id});if(id===selected.value?.user_id)ledger.value.push(...page)}
 catch(error){app.showError(extractApiErrorMessage(error,t('common.error')))}finally{loading.value=false}
}
async function selectAgent(profile: AgentProfile) {
  if (saving.value) return
  selected.value = profile
  rates.value = []; ledger.value = []; newGroupId.value = 0
  await loadAgentData()
}
async function change(action: () => Promise<unknown>) {
  if (saving.value) return
  saving.value = true
  try { await action(); app.showSuccess(t('common.saved')); await loadAgentData() }
  catch (error) { app.showError(extractApiErrorMessage(error, t('common.error'))) }
  finally { saving.value = false }
}
async function toggleAgent(value: boolean) {
  const profile = selected.value
  if (!profile) return
  await change(async () => {
    await adminAPI.affiliates.setAgentEnabled(profile.user_id, value)
    profile.is_agent = value
    await loadAgents()
  })
}
async function addGroup() {
  const id = selected.value?.user_id
  if (!id || !newGroupId.value) return
  const group = newGroupId.value, rate = newPurchaseRate.value
  await change(async () => { await adminAPI.affiliates.setAgentPurchaseRate(id, group, rate); newGroupId.value = 0 })
}
async function savePurchase(row: AgentGroupRate) {
  const id = selected.value?.user_id
  if (!id) return
  await change(() => adminAPI.affiliates.setAgentPurchaseRate(id, row.group_id, purchaseDrafts.value[row.group_id]))
}
async function toggleGroup(row: AgentGroupRate) {
  const id = selected.value?.user_id
  if (id) await change(() => adminAPI.affiliates.setAgentGroupEnabled(id, row.group_id, !row.enabled))
}
function settle() {
  const id = selected.value?.user_id
  const start = new Date(periodStart.value), end = new Date(periodEnd.value)
  if (!id || !loaded.value || !Number.isFinite(+start) || !Number.isFinite(+end) || +start >= +end) return
  const key = `${id}:${start.toISOString()}:${end.toISOString()}`
  const operation = settlementKeys.get(key) ?? crypto.randomUUID()
  settlementKeys.set(key, operation)
  confirmation.value = {
    message: t('agentReseller.admin.confirmSettle'),
    run: async () => change(async () => {
      const result = await adminAPI.affiliates.settleAgent(id, { operation_id: operation, period_start: start.toISOString(), period_end: end.toISOString() })
      app.showSuccess(t('agentReseller.admin.settledResult', { amount: money(result.amount), count: result.entry_count }))
    })
  }
}
function reverse(row: AgentLedgerEntry) {
  const id = selected.value?.user_id
  if (!id || !loaded.value) return
  const key = `${id}:${row.id}`
  const operation = reversalKeys.get(key) ?? crypto.randomUUID()
  reversalKeys.set(key, operation)
  confirmation.value = { message: t('agentReseller.admin.confirmReverse'), run: () => change(() => adminAPI.affiliates.reverseAgentUsage(id, row.id, operation)) }
}
async function confirmAction() {
  const action = confirmation.value
  confirmation.value = null
  if (action) await action.run()
}
onMounted(async () => {
  try { groups.value = await adminAPI.groups.getAll() }
  catch (error) { app.showError(extractApiErrorMessage(error, t('common.error'))) }
  await loadAgents()
})
</script>
