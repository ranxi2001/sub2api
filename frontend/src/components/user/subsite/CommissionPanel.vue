<template>
  <section class="card space-y-4 p-5">
    <h2 class="flex items-center gap-2 font-semibold">
      {{ label('title') }}
      <NewFeatureBadge v-if="admin" :notice-id="NEW_FEATURE_NOTICES.subsiteCommission" :user-id="auth.user?.id" />
    </h2>
    <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
    <form class="flex flex-wrap items-end gap-3" @submit.prevent="search(1)">
      <select v-if="admin" v-model="siteID" class="input" :disabled="busy" @change="selectSite">
        <option :value="0">{{ label('sites') }}</option>
        <option v-for="row in sites" :key="row.id" :value="row.id">#{{ row.id }} {{ row.site_name }}</option>
      </select>
      <select v-model="source" class="input" :aria-label="label('sources')">
        <option value="">{{ label('sources') }}</option>
        <option v-for="kind in sources" :key="kind" :value="kind">{{ label(kind) }}</option>
      </select>
      <label v-if="admin">{{ label('start') }}<input v-model="start" type="datetime-local" class="input" /></label>
      <label v-if="admin">{{ label('end') }}<input v-model="end" type="datetime-local" class="input" /></label>
      <label><input v-model="frozen" type="checkbox" /> {{ label('onlyFrozen') }}</label>
      <button class="btn btn-secondary" :disabled="busy">{{ label('search') }}</button>
    </form>
    <template v-if="siteID && wallet">
      <div class="grid gap-3 sm:grid-cols-4">
        <div v-for="key in metrics" :key="key" class="rounded-lg border p-3">
          <p class="text-sm text-gray-500">{{ label(key) }}</p><strong>${{ wallet[key] }}</strong>
        </div>
      </div>
      <p class="text-sm text-gray-500">{{ label('hint') }}</p>
      <form class="flex flex-wrap gap-3" @submit.prevent="submit">
        <select v-if="!admin" v-model="action" class="input">
          <option value="transfer_balance">{{ label('transfer_balance') }}</option>
          <option value="redeem_issue">{{ label('redeem_issue') }}</option>
        </select>
        <input v-model.trim="amount" inputmode="decimal" required class="input" :placeholder="label('amount')" />
        <input v-if="admin" v-model.trim="reason" required maxlength="500" class="input" :placeholder="label('reason')" />
        <button class="btn btn-primary" :disabled="busy">{{ label(action) }}</button>
      </form>
      <output v-if="receipt" class="block break-all font-mono">{{ receipt }}</output>
      <form v-if="admin || site?.rebate_mode === 'self'" class="flex flex-wrap gap-3" @submit.prevent="upstream">
        <select v-if="admin" v-model="mode" class="input">
          <option value="resale">{{ label('resale') }}</option><option value="self">{{ label('self') }}</option>
        </select>
        <input v-else v-model.trim="groupName" required maxlength="70" class="input" :placeholder="label('group')" />
        <input v-if="mode === 'self'" v-model.number="account" :required="!admin" type="number" min="1" class="input" :placeholder="label('account')" />
        <button class="btn btn-secondary" :disabled="busy">{{ label(admin ? 'configure' : 'create') }}</button>
      </form>
    </template>
    <div class="overflow-x-auto">
      <table class="w-full text-left text-sm">
        <thead><tr><th v-for="key in ['time','type','amount','unlock','reference']" :key="key">{{ label(key) }}</th></tr></thead>
        <tbody><tr v-for="row in wallet?.entries" :key="row.id" class="border-t">
          <td class="py-3">{{ new Date(row.created_at).toLocaleString() }}<span v-if="admin"> · #{{ row.subsite_id }}</span></td>
          <td>{{ label(row.source) }} <span v-if="row.rebate_mode">· {{ label(row.rebate_mode) }} {{ row.rebate_mode === 'self' ? `${row.platform_percent}%` : '' }}</span></td>
          <td>{{ ['transfer_balance','redeem_issue'].includes(row.source) ? '−' : '' }}{{ row.amount }}</td>
          <td>{{ row.frozen && row.unlock_at ? new Date(row.unlock_at).toLocaleString() : '—' }}</td>
          <td class="max-w-xs break-all">{{ row.request_id || row.operation_id }} {{ row.reason }}
            <span v-if="admin && row.actor_id"> · {{ label('actor') }} #{{ row.actor_id }}</span>
            <span v-if="admin && row.settlement_id"> · {{ label('sale') }} #{{ row.settlement_id }}</span>
            <form v-if="admin && siteID && row.settlement_id" class="flex gap-2" @submit.prevent="reverse(row)">
              <input v-model.trim="refunds[row.id]" class="input" :placeholder="label('refundID')" required minlength="8" maxlength="128" />
              <button class="btn btn-secondary" :disabled="busy">{{ label('refund_reversal') }}</button>
            </form>
          </td>
        </tr></tbody>
      </table>
    </div>
    <div class="flex items-center gap-3">
      <button class="btn btn-secondary" :disabled="busy || page <= 1" @click="search(page - 1)">{{ label('prev') }}</button>
      {{ page }}
      <button class="btn btn-secondary" :disabled="busy || !wallet?.more" @click="search(page + 1)">{{ label('next') }}</button>
    </div>
    <TotpStepUpDialog v-if="admin" :controller="stepUp" />
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import { reverseAgentUsage } from '@/api/admin/affiliates'
import type { Subsite } from '@/api/subsites'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useStepUp, isStepUpCancelled } from '@/composables/useStepUp'
import { useAuthStore } from '@/stores'
import { extractTeamErrorMessage } from '@/utils/teamFormat'

const props = defineProps<{ site?: Subsite; sites?: Subsite[] }>()
const emit = defineEmits<{ changed: [] }>()
const admin = !props.site
const auth = useAuthStore()
const stepUp = useStepUp()
const { t } = useI18n()
const label = (key: string) => t(`companySites.wallet.${key}`)
const metrics = ['frozen', 'available', 'lifetime', 'debt'] as const
const sources = ['usage', 'image', 'refund_reversal', 'unfreeze', 'transfer_balance', 'redeem_issue', 'admin_adjust']
interface Entry {
  id: number; subsite_id: number; source: string; created_at: string; amount: string
  frozen: boolean; unlock_at?: string; request_id: string; operation_id: string; reason: string
  actor_id?: number; settlement_id?: number; rebate_mode: string; platform_percent: string
}
type Wallet = Record<typeof metrics[number], string> & { entries: Entry[]; more: boolean }
const wallet = ref<Wallet>()
const siteID = ref(props.site?.id ?? 0)
const mode = ref(props.site?.rebate_mode ?? 'resale')
const source = ref(''), start = ref(''), end = ref(''), amount = ref(''), reason = ref('')
const account = ref<number | ''>(''), groupName = ref(''), receipt = ref(''), error = ref('')
const frozen = ref(false), busy = ref(false), page = ref(1)
const action = ref(admin ? 'admin_adjust' : 'transfer_balance')
const refunds = ref<Record<number,string>>({})
let pending: { payload: string; id: string } | undefined

async function run(work: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await work() } catch (cause) {
    if (!isStepUpCancelled(cause)) error.value = extractTeamErrorMessage(cause, t('common.error'))
  } finally { busy.value = false }
}
async function load(target: number) {
  const path = admin ? '/admin/subsites/commissions' : `/my-sites/${siteID.value}/commissions`
  wallet.value = (await apiClient.get<Wallet>(path, { params: {
    subsite_id: siteID.value, source: source.value, frozen: frozen.value, page: target,
    start: start.value ? new Date(start.value).toISOString() : undefined,
    end: end.value ? new Date(end.value).toISOString() : undefined
  } })).data
  page.value = target
}
const search = (target: number) => run(() => load(target))
const reverse = (row: Entry) => run(async () => {
  const owner = props.sites?.find(site => site.id === row.subsite_id)?.owner_user_id
  const settlement = row.settlement_id
  const operation = refunds.value[row.id]
  if (!owner || !settlement || !operation || !window.confirm(label('confirmRefund'))) return
  await stepUp.run(() => reverseAgentUsage(owner, settlement, operation))
  delete refunds.value[row.id]
  receipt.value = label('done')
  await load(1)
})
function selectSite() {
  wallet.value = undefined
  mode.value = props.sites?.find(row => row.id === siteID.value)?.rebate_mode ?? 'resale'
  account.value = amount.value = reason.value = receipt.value = ''
  void search(1)
}
const submit = () => run(async () => {
  const body = { source: action.value, amount: amount.value, reason: reason.value }
  const payload = JSON.stringify([siteID.value, body])
  if (pending?.payload !== payload) pending = { payload, id: crypto.randomUUID() }
  const request = { ...body, operation_id: pending.id }
  const path = `${admin ? '/admin/subsites' : '/my-sites'}/${siteID.value}/commissions`
  const send = () => apiClient.post<{ code: string }>(path, request)
  const result = admin ? await stepUp.run(send) : await send()
  receipt.value = result.data.code || label('done')
  pending = undefined
  amount.value = reason.value = ''
  await load(1)
})
const upstream = () => run(async () => {
  if (admin) {
    const body = { rebate_mode: mode.value, account_id: mode.value === 'self' ? account.value || 0 : 0 }
    await stepUp.run(() => apiClient.put(`/admin/subsites/${siteID.value}/upstream`, body))
  } else {
    await apiClient.post(`/my-sites/${siteID.value}/upstream-groups`, { name: groupName.value, account_id: account.value })
  }
  account.value = groupName.value = ''
  receipt.value = label('done')
  emit('changed')
})
onMounted(() => search(1))
</script>
