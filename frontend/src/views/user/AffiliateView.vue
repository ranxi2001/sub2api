<template>
  <AppLayout>
    <div class="space-y-6">
      <div v-if="loading" class="flex justify-center py-12">
        <div
          class="h-8 w-8 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"
        ></div>
      </div>

      <template v-else-if="detail">
        <div v-if="showRechargeRebate" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div class="card p-5">
            <p class="flex items-center gap-1.5 text-sm text-gray-500 dark:text-dark-400">
              <Icon name="dollar" size="sm" class="text-primary-500" />
              {{ t('affiliate.stats.rebateRate') }}
            </p>
            <p class="mt-2 text-2xl font-semibold text-primary-600 dark:text-primary-400">
              {{ formattedRebateRate }}<span class="ml-0.5 text-base font-medium">%</span>
            </p>
            <p class="mt-1 text-xs text-gray-400 dark:text-dark-500">
              {{ t('affiliate.stats.rebateRateHint') }}
            </p>
          </div>
          <div class="card p-5">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('affiliate.stats.invitedUsers') }}</p>
            <p class="mt-2 text-2xl font-semibold text-gray-900 dark:text-white">
              {{ formatCount(detail.aff_count) }}
            </p>
          </div>
          <div class="card p-5">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('affiliate.stats.availableQuota') }}</p>
            <p class="mt-2 text-2xl font-semibold text-emerald-600 dark:text-emerald-400">
              {{ formatCurrency(detail.aff_quota) }}
            </p>
          </div>
          <div class="card p-5">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('affiliate.stats.totalQuota') }}</p>
            <p class="mt-2 text-2xl font-semibold text-gray-900 dark:text-white">
              {{ formatCurrency(detail.aff_history_quota) }}
            </p>
            <p v-if="detail.aff_frozen_quota > 0" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
              {{ t('affiliate.stats.frozenQuota') }}: {{ formatCurrency(detail.aff_frozen_quota) }}
            </p>
          </div>
        </div>

        <div v-if="showRechargeRebate || showAgentPanel" class="card p-6">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t(showAgentPanel ? 'agentReseller.title' : 'affiliate.title') }}</h3>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t(showAgentPanel ? 'agentReseller.description' : 'affiliate.description') }}</p>

          <div class="mt-5 grid gap-4 md:grid-cols-2">
            <div class="space-y-2">
              <p class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('affiliate.yourCode') }}</p>
              <div class="flex flex-col items-stretch gap-2 rounded-xl border border-gray-200 bg-gray-50 px-3 py-2 dark:border-dark-700 dark:bg-dark-900 sm:flex-row sm:items-center">
                <code class="min-w-0 break-all text-sm font-semibold text-gray-900 dark:text-white sm:flex-1 sm:truncate">{{ detail.aff_code }}</code>
                <button class="btn btn-secondary btn-sm w-full sm:w-auto sm:shrink-0" @click="copyCode">
                  <Icon name="copy" size="sm" />
                  <span>{{ t('affiliate.copyCode') }}</span>
                </button>
              </div>
            </div>

            <div class="space-y-2">
              <p class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('affiliate.inviteLink') }}</p>
              <div class="flex flex-col items-stretch gap-2 rounded-xl border border-gray-200 bg-gray-50 px-3 py-2 dark:border-dark-700 dark:bg-dark-900 sm:flex-row sm:items-center">
                <code class="min-w-0 break-all text-sm text-gray-700 dark:text-gray-300 sm:flex-1 sm:truncate">{{ inviteLink }}</code>
                <button class="btn btn-secondary btn-sm w-full sm:w-auto sm:shrink-0" @click="copyInviteLink">
                  <Icon name="copy" size="sm" />
                  <span>{{ t('affiliate.copyLink') }}</span>
                </button>
              </div>
            </div>
          </div>

          <div v-if="showRechargeRebate" class="mt-5 rounded-xl border border-primary-200 bg-primary-50 p-4 dark:border-primary-900/40 dark:bg-primary-900/20">
            <p class="text-sm font-medium text-primary-800 dark:text-primary-200">{{ t('affiliate.tips.title') }}</p>
            <ul class="mt-2 space-y-1 text-sm text-primary-700 dark:text-primary-300">
              <li>1. {{ t('affiliate.tips.line1') }}</li>
              <li>2. {{ t('affiliate.tips.line2', { rate: `${formattedRebateRate}%` }) }}</li>
              <li>3. {{ t('affiliate.tips.line3') }}</li>
              <li v-if="detail.aff_frozen_quota > 0">4. {{ t('affiliate.tips.line4') }}</li>
            </ul>
          </div>
        </div>

        <div v-if="showRechargeRebate || (detail.aff_quota ?? 0)!==0 || (detail.aff_frozen_quota ?? 0)>0" class="card p-6">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('affiliate.transfer.title') }}</h3>
              <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('affiliate.transfer.description') }}</p>
            </div>
            <button
              class="btn btn-primary"
              :disabled="transferring || detail.aff_quota <= 0"
              @click="transferQuota"
            >
              <Icon v-if="transferring" name="refresh" size="sm" class="animate-spin" />
              <Icon v-else name="dollar" size="sm" />
              <span>{{ transferring ? t('affiliate.transfer.transferring') : t('affiliate.transfer.button') }}</span>
            </button>
          </div>
          <p v-if="detail.aff_quota <= 0" class="mt-3 text-sm text-amber-600 dark:text-amber-400">
            {{ detail.aff_quota < 0 ? t('affiliate.transfer.debt', { amount: formatCurrency(-detail.aff_quota) }) : t('affiliate.transfer.empty') }}
          </p>
        </div>

        <div class="card p-6">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('affiliate.invitees.title') }}</h3>
          <div v-if="detail.invitees.length === 0" class="mt-4 rounded-xl border border-dashed border-gray-300 p-6 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-dark-400">
            {{ t('affiliate.invitees.empty') }}
          </div>
          <div v-else class="mt-4 overflow-x-auto">
            <table class="w-full min-w-[560px] text-left text-sm">
              <thead>
                <tr class="border-b border-gray-200 text-gray-500 dark:border-dark-700 dark:text-dark-400">
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.email') }}</th>
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.username') }}</th>
                  <th v-if="showRechargeRebate" class="px-3 py-2 font-medium text-right">{{ t('affiliate.invitees.columns.rebate') }}</th>
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.joinedAt') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="item in detail.invitees"
                  :key="item.user_id"
                  class="border-b border-gray-100 last:border-b-0 dark:border-dark-800"
                >
                  <td class="px-3 py-3 text-gray-900 dark:text-white">{{ item.email || '-' }}</td>
                  <td class="px-3 py-3 text-gray-700 dark:text-gray-300">{{ item.username || '-' }}</td>
                  <td v-if="showRechargeRebate" class="px-3 py-3 text-right font-medium text-emerald-600 dark:text-emerald-400">{{ formatCurrency(item.total_rebate) }}</td>
                  <td class="px-3 py-3 text-gray-700 dark:text-gray-300">{{ formatDateTime(item.created_at) || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <section v-if="showAgentPanel" class="card space-y-5 p-6">
          <div class="flex flex-wrap items-end justify-between gap-3">
            <div><h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('agentReseller.title') }}</h3><p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('agentReseller.description') }}</p></div>
            <div class="flex flex-wrap gap-4 text-sm"><span>{{ t('agentReseller.total') }} <b>{{ formatCurrency(agentTotals.commission) }}</b></span><span>{{ t('agentReseller.pending') }} <b>{{ formatCurrency(agentTotals.pending) }}</b></span><span>{{ t('agentReseller.settled') }} <b>{{ formatCurrency(agentTotals.settled) }}</b></span></div>
          </div>
          <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-700">
            <table class="min-w-[690px] w-full text-sm"><thead><tr class="bg-gray-50 text-left text-xs text-gray-500 dark:bg-dark-800"><th class="p-3">{{ t('agentReseller.group') }}</th><th class="p-3">{{ t('agentReseller.purchase') }}</th><th class="p-3">{{ t('agentReseller.sell') }}</th><th class="p-3">{{ t('agentReseller.customerCharge') }}</th><th class="p-3">{{ t('agentReseller.profit') }}</th><th class="p-3"></th></tr></thead><tbody><tr v-for="rate in agentRates" :key="rate.group_id" class="border-t border-gray-100 dark:border-dark-700"><td class="p-3">{{ rate.group_name }}</td><td class="p-3">{{ rate.purchase_multiplier }}</td><td class="p-3"><input v-model.number="sellDrafts[rate.group_id]" class="input w-32" type="number" min="0" max="100" step="0.000001" /></td><td class="p-3">{{ Number(sellDrafts[rate.group_id] ?? rate.sell_multiplier) }} × B</td><td class="p-3 text-emerald-600">{{ Number((Number(sellDrafts[rate.group_id] ?? rate.sell_multiplier)-rate.purchase_multiplier).toFixed(6)) }} × B</td><td class="p-3"><button class="btn btn-secondary btn-sm" :disabled="savingAgent || !rate.enabled || !agentEditingEnabled" @click="saveAgentRate(rate.group_id)">{{ savingAgent ? t('common.saving') : t('common.save') }}</button></td></tr><tr v-if="agentRates.length===0"><td colspan="6" class="p-6 text-center text-gray-400">{{ t('agentReseller.noGroups') }}</td></tr></tbody></table>
          </div>
          <p class="text-xs text-gray-500">{{ t('agentReseller.formula') }}</p>
          <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-700"><table class="min-w-[720px] w-full text-sm"><thead><tr class="bg-gray-50 text-left text-xs text-gray-500 dark:bg-dark-800"><th class="p-3">{{ t('agentReseller.time') }}</th><th class="p-3">{{ t('agentReseller.customer') }}</th><th class="p-3">{{ t('agentReseller.group') }}</th><th class="p-3">{{ t('agentReseller.customerCharge') }}</th><th class="p-3">{{ t('agentReseller.profit') }}</th><th class="p-3">{{ t('agentReseller.status') }}</th></tr></thead><tbody><tr v-for="entry in agentLedger" :key="entry.id" class="border-t border-gray-100 dark:border-dark-700"><td class="p-3 whitespace-nowrap">{{ formatDateTime(entry.created_at) }}</td><td class="p-3">{{ entry.user_email || `#${entry.user_id}` }}</td><td class="p-3">{{ entry.group_name }}</td><td class="p-3">{{ formatCurrency(entry.actual_cost) }}</td><td class="p-3" :class="entry.commission_amount<0?'text-red-600':'text-emerald-600'">{{ formatCurrency(entry.commission_amount) }}</td><td class="p-3">{{ entry.kind==='refund'?t('agentReseller.reversal'):entry.settlement_status==='settled'?t('agentReseller.settled'):t('agentReseller.pending') }}</td></tr><tr v-if="agentLedger.length===0"><td colspan="6" class="p-6 text-center text-gray-400">{{ t('agentReseller.noLedger') }}</td></tr></tbody></table></div>
          <button class="btn btn-secondary" :disabled="savingAgent || !agentLedger.length" @click="loadMoreLedger">{{ t('agentReseller.loadMore') }}</button>
        </section>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import userAPI from '@/api/user'
import type { UserAffiliateDetail } from '@/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTime } from '@/utils/format'
const formatCurrency = (value: number) => `$${Number(value ?? 0).toFixed(8)}`
import { extractApiErrorMessage } from '@/utils/apiError'
import type { AgentGroupRate, AgentUsageSettlement } from '@/api/user'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { copyToClipboard } = useClipboard()

const loading = ref(true)
const transferring = ref(false)
const detail = ref<UserAffiliateDetail | null>(null)
const showRechargeRebate = computed(() => appStore.cachedPublicSettings?.affiliate_enabled !== false)
const showAgentPanel = computed(() => detail.value?.is_agent === true)
const agentEditingEnabled = computed(() => appStore.cachedPublicSettings?.agent_reseller_enabled === true)
const agentRates = ref<AgentGroupRate[]>([])
const agentLedger = ref<AgentUsageSettlement[]>([])
const agentTotals = ref({commission:0,pending:0,settled:0})
const sellDrafts = reactive<Record<number,number>>({})
const savingAgent = ref(false)

const inviteLink = computed(() => {
  if (!detail.value) return ''
  if (typeof window === 'undefined') return `/register?aff=${encodeURIComponent(detail.value.aff_code)}`
  return `${window.location.origin}/register?aff=${encodeURIComponent(detail.value.aff_code)}`
})

// Rebate rate is a percentage in the range [0, 100]; backend already clamps it.
// We trim trailing zeros (e.g. 20.00 → "20", 12.50 → "12.5") for a cleaner UI.
const formattedRebateRate = computed(() => {
  const v = detail.value?.effective_rebate_rate_percent ?? 0
  const rounded = Math.round(v * 100) / 100
  return Number.isInteger(rounded) ? String(rounded) : rounded.toString()
})

function formatCount(value: number): string {
  return value.toLocaleString()
}

async function loadAffiliateDetail(silent = false): Promise<void> {
  if (!silent) {
    loading.value = true
  }
  try {
    detail.value = await userAPI.getAffiliateDetail()
    if (detail.value.is_agent) await loadAgentData()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.loadFailed')))
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

async function loadAgentData(): Promise<void> {
  try {
    const [rates,ledger,totals]=await Promise.all([userAPI.getMyAgentGroupRates(),userAPI.getMyAgentSettlements(),userAPI.getMyAgentTotals()])
    agentRates.value=rates;agentLedger.value=ledger;agentTotals.value=totals
    for(const rate of rates) sellDrafts[rate.group_id]=rate.sell_multiplier
  } catch(error) { appStore.showError(extractApiErrorMessage(error,t('agentReseller.loadFailed'))) }
}

async function loadMoreLedger():Promise<void>{
 const last=agentLedger.value.at(-1);if(!last||savingAgent.value)return
 savingAgent.value=true
 try{agentLedger.value.push(...await userAPI.getMyAgentSettlements(100,last.id))}
 catch(error){appStore.showError(extractApiErrorMessage(error,t('agentReseller.loadFailed')))}finally{savingAgent.value=false}
}
async function saveAgentRate(groupId:number):Promise<void>{
  if(savingAgent.value)return
  savingAgent.value=true
  try { await userAPI.updateMyAgentSellMultiplier(groupId,Number(sellDrafts[groupId])); appStore.showSuccess(t('agentReseller.saved')); await loadAgentData() }
  catch(error){appStore.showError(extractApiErrorMessage(error,t('agentReseller.saveFailed')))}
  finally{savingAgent.value=false}
}

async function copyCode(): Promise<void> {
  if (!detail.value?.aff_code) return
  await copyToClipboard(detail.value.aff_code, t('affiliate.codeCopied'))
}

async function copyInviteLink(): Promise<void> {
  if (!inviteLink.value) return
  await copyToClipboard(inviteLink.value, t('affiliate.linkCopied'))
}

async function transferQuota(): Promise<void> {
  if (!detail.value || detail.value.aff_quota <= 0 || transferring.value) return
  transferring.value = true
  try {
    const resp = await userAPI.transferAffiliateQuota()
    appStore.showSuccess(t('affiliate.transfer.success', { amount: formatCurrency(resp.transferred_quota) }))
    await Promise.all([
      loadAffiliateDetail(true),
      authStore.refreshUser().catch(() => undefined),
    ])
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.transferFailed')))
  } finally {
    transferring.value = false
  }
}

onMounted(() => {
  void loadAffiliateDetail()
})
</script>
