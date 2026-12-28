<template>
  <main class="mx-auto max-w-7xl space-y-6 p-6">
    <header class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-2xl font-bold">{{ t('supplierPortal.title') }}</h1>
        <p v-if="profile?.name" class="text-sm text-gray-500">{{ profile.name }}</p>
      </div>
      <nav class="flex gap-2" :aria-label="t('supplierPortal.title')">
        <button v-for="item in tabs" :key="item.key" class="btn" :class="tab === item.key ? 'btn-primary' : 'btn-secondary'" @click="search = ''; tab = item.key">{{ t(`supplierPortal.${item.key}`) }}</button>
      </nav>
      <button class="btn btn-secondary" @click="handleLogout">{{ t('nav.logout') }}</button>
    </header>

    <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-red-700">{{ t('supplierPortal.error') }}</p>

    <section v-if="tab === 'dashboard'" class="space-y-6">
      <section class="card space-y-4 p-5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 class="text-lg font-semibold">{{ t('supplierPortal.platformData') }}</h2>
          <button v-if="pendingRates.length" class="btn btn-primary" :disabled="busy" @click="acceptAll">{{ t('supplierPortal.acceptAllRates') }} · {{ pendingRates.length }}</button>
        </div>
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <article v-for="stat in stats" :key="stat.key" class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
            <p class="text-sm text-gray-500">{{ t(`supplierPortal.${stat.key}`) }}</p><strong class="mt-1 block text-xl">{{ stat.value }}</strong>
          </article>
        </div>
        <p class="text-sm text-gray-600">{{ t('supplierPortal.supplierStatus') }}: {{ t(`supplierPortal.${profile?.status ?? 'active'}`) }} · {{ t('supplierPortal.defaultRate') }}: {{ profile?.default_settlement_rate ?? t('supplierPortal.notSet') }}</p>
        <h3 class="font-semibold">{{ t('supplierPortal.publicRates') }}</h3>
        <div class="overflow-x-auto">
          <table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.product') }}</th><th class="p-2">{{ t('supplierPortal.matchRule') }}</th><th class="p-2">{{ t('supplierPortal.settlementRate') }}</th></tr></thead>
            <tbody><tr v-for="product in products" :key="product.id" class="border-t"><td class="p-2">{{ product.name }}</td><td class="p-2">{{ [product.platform, product.account_type, product.plan_key && `${product.plan_key}=${product.plan_value}`].filter(Boolean).join(' · ') || '—' }}</td><td class="p-2">{{ product.rate }}x</td></tr><tr v-if="!products.length"><td colspan="3" class="p-3 text-gray-500">{{ t('supplierPortal.noProducts') }}</td></tr></tbody>
          </table>
        </div>
      <section v-if="myAccounts.length" class="space-y-3">
        <h2 class="text-lg font-semibold">{{ t('supplierPortal.myAccountRates') }}</h2>
        <div class="overflow-x-auto"><table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.name') }}</th><th class="p-2">{{ t('supplierPortal.settlementRate') }}</th><th class="p-2">{{ t('supplierPortal.rateSource') }}</th><th class="p-2">{{ t('supplierPortal.rateState') }}</th><th class="p-2"></th></tr></thead><tbody><tr v-for="account in myAccounts" :key="account.id" class="border-t"><td class="p-2">{{ account.name }}</td><td class="p-2">{{ account.applicable_rate ?? '—' }}<span v-if="account.supplier_rate_previous != null"> ({{ account.supplier_rate_previous }} → {{ account.applicable_rate ?? '—' }})</span></td><td class="p-2">{{ t(`supplierPortal.rateSources.${account.rate_source}`) }}</td><td class="p-2">{{ t(`supplierPortal.${account.pricing_status}`) }}</td><td class="p-2"><button v-if="account.pricing_status === 'awaiting_acceptance'" class="btn btn-primary text-xs" :disabled="busy" @click="acceptOne(account)">{{ t('supplierPortal.acceptRate') }}</button></td></tr></tbody></table></div>
      </section>
      </section>
      <section class="card space-y-4 p-5">
        <h2 class="text-lg font-semibold">{{ t('supplierPortal.accountUsageData') }}</h2>
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.todayRequests') }}</p><strong>{{ profile?.today?.requests ?? 0 }}</strong></article>
          <article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.todayTokens') }}</p><strong>{{ periods[0].tokens }}</strong></article>
          <article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.hourRequests') }}</p><strong>{{ overview.reduce((sum, item) => sum + Number(item.hour_requests || 0), 0) }}</strong></article>
          <article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.todayAccrued') }}</p><strong>{{ profile?.today?.accrued_amount ?? 0 }}</strong></article>
        </div>
        <div class="grid gap-3 md:grid-cols-2"><article v-for="item in overview" :key="item.platform" class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><h3 class="font-semibold">{{ item.platform }}</h3><p>{{ t('supplierPortal.rpm') }}: {{ item.rpm }} · {{ t('supplierPortal.tpm') }}: {{ item.tpm }} · {{ t('supplierPortal.hourRequests') }}: {{ item.hour_requests }} · {{ t('supplierPortal.hourTokens') }}: {{ item.hour_tokens }} · {{ t('supplierPortal.concurrency') }}: {{ item.concurrency }}</p></article></div>
        <p v-for="period in periods" :key="period.key">{{ t(`supplierPortal.${period.key}`) }} · {{ period.requests }} {{ t('supplierPortal.requests') }} · {{ period.tokens }} {{ t('supplierPortal.tokens') }} · {{ t('supplierPortal.successRate') }}: {{ period.success }}</p>
        <div v-if="usageSummary.top.length" class="overflow-x-auto"><h3 class="mb-2 font-medium">{{ t('supplierPortal.topAccounts') }}</h3><table class="w-full text-left text-sm"><tbody><tr v-for="item in usageSummary.top" :key="item.account_id" class="border-t"><td class="p-2"><button class="text-primary-600" @click="search = item.account_name; tab = 'accounts'">{{ item.account_name }}</button></td><td class="p-2">{{ item.requests }} {{ t('supplierPortal.requests') }}</td><td class="p-2">{{ item.tokens }} {{ t('supplierPortal.tokens') }}</td></tr></tbody></table></div>
      </section>

      <section class="card space-y-4 p-5">
        <h2 class="text-lg font-semibold">{{ t('supplierPortal.billingData') }}</h2>
        <div class="grid gap-3 sm:grid-cols-2"><article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.todayAccrued') }}</p><strong>{{ billingSummary.today }}</strong></article><article class="rounded-xl border border-gray-200 p-4 dark:border-dark-600"><p class="text-sm text-gray-500">{{ t('supplierPortal.recentAccrued') }}</p><strong>{{ billingSummary.recent }}</strong></article></div>
        <div v-if="billingRows.length" class="overflow-x-auto"><table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.date') }}</th><th class="p-2">{{ t('supplierPortal.name') }}</th><th class="p-2">{{ t('supplierPortal.requests') }}</th><th class="p-2">{{ t('supplierPortal.accrued') }}</th></tr></thead><tbody><tr v-for="(row, index) in billingRows" :key="index" class="border-t"><td class="p-2">{{ row.day }}</td><td class="p-2">{{ row.account_name }}</td><td class="p-2">{{ row.requests }}</td><td class="p-2">{{ row.accrued_amount }}</td></tr></tbody></table></div>
      </section>


    </section>

    <section v-else-if="tab==='accounts'" class="space-y-5">
      <form class="card grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-3" @submit.prevent="createAccount"><h2 class="text-lg font-semibold sm:col-span-full">{{ t('supplierPortal.import') }}</h2>
        <label>{{ t('supplierPortal.name') }}<input v-model.trim="form.name" class="input mt-1 w-full" maxlength="100" required /></label>
        <label>{{ t('supplierPortal.platform') }}<select v-model="form.platform" class="input mt-1 w-full"><option>openai</option><option>anthropic</option><option>gemini</option></select></label>
        <div class="space-y-2">
          <p>{{ t('supplierPortal.key') }}</p>
          <div v-for="(_, index) in keys" :key="index" class="flex items-center gap-2">
            <input v-model.trim="keys[index]" type="password" autocomplete="new-password" :aria-label="`${t('supplierPortal.key')} ${index + 1}`" class="input w-full" required @paste="pasteKeys($event, index)" />
            <button v-if="keys.length > 1" type="button" class="btn btn-secondary" @click="keys.splice(index, 1)">{{ t('common.remove') }}</button>
          </div>
          <p class="input-hint">{{ t('supplierPortal.batchHint') }}</p>
          <p v-if="tooMany" role="alert" class="text-sm text-red-600">{{ t('supplierPortal.batchLimit') }}</p>
          <button type="button" class="btn btn-secondary" :disabled="keys.length >= 100" @click="keys.push('')">{{ t('supplierPortal.addKey') }}</button>
        </div>
        <label>{{ t('supplierPortal.base') }}<input v-model="form.base" class="input mt-1 w-full" /></label>
        <label>{{ t('supplierPortal.declaredRate') }}<input v-model.number="form.rate" type="number" min="0" step="0.01" class="input mt-1 w-full" required /></label>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.allow" type="checkbox" />{{ t('supplierPortal.allowDistillation') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.allowHint') }}</p></div>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.forbidDistillation" type="checkbox" />{{ t('supplierPortal.forbidDistillation') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.forbidDistillationHint') }}</p></div>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.forbidCoding" type="checkbox" />{{ t('supplierPortal.forbidCoding') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.forbidCodingHint') }}</p></div>
        <button class="btn btn-primary sm:col-span-full" :disabled="busy || tooMany">{{ t('supplierPortal.import') }}</button>
      </form>
      <input v-model.trim="search" type="search" class="input" :aria-label="t('supplierPortal.name')" />
      <div class="grid gap-4"><article v-for="account in filteredAccounts" :key="account.id" class="card space-y-4 p-5"><header class="flex justify-between"><div><h2 class="font-semibold">{{ account.name }}</h2><p class="text-sm text-gray-500">{{ account.platform }} · {{ account.status }} · {{ t(`supplierPortal.${account.pricing_status ?? account.review_status}`) }}</p></div><div class="text-right text-sm">{{ t('supplierPortal.settlementRate') }}: {{ account.applicable_rate ?? '—' }}</div></header>
        <p>{{ t(`supplierPortal.rateSources.${account.rate_source ?? 'none'}`) }}</p>
        <p v-if="!account.supplier_rate_accepted">{{ t('supplierPortal.pendingHint') }}</p>
        <p>{{ t('supplierPortal.hourRequests') }} {{ account.hour_requests }} · {{ account.hour_tokens }} {{ t('supplierPortal.tokens') }}</p>
        <p>{{ t('supplierPortal.todayRequests') }} {{ account.today_requests }} · {{ account.today_tokens }} {{ t('supplierPortal.tokens') }} · ${{ account.today_cost }}</p>
        <div class="grid gap-2 sm:grid-cols-3"><label class="flex gap-2"><input v-model="account.supply_allow_distillation_group" type="checkbox" @change="save(account)" />{{ t('supplierPortal.allowDistillation') }}</label><label class="flex gap-2"><input v-model="account.supply_forbid_distillation" type="checkbox" @change="save(account)" />{{ t('supplierPortal.forbidDistillation') }}</label><label class="flex gap-2"><input v-model="account.supply_forbid_coding_annotation" type="checkbox" @change="save(account)" />{{ t('supplierPortal.forbidCoding') }}</label></div>
        <div class="flex flex-wrap gap-2">
          <button v-if="account.pricing_status === 'awaiting_acceptance'" class="btn btn-primary" :disabled="busy" @click="acceptOne(account)">{{ t('supplierPortal.acceptRate') }}</button>
          <button v-if="account.review_status==='approved' && account.supplier_rate_accepted" class="btn btn-secondary" @click="toggle(account)">{{ t(account.schedulable?'supplierPortal.stop':'supplierPortal.start') }}</button>
          <button class="btn btn-secondary text-red-600" :disabled="busy" @click="deleting = account">{{ t('supplierPortal.deleteAccount') }}</button>
          <button class="btn btn-secondary" @click="statsAccount = account">{{ t('admin.accounts.usageStatistics') }}</button>
        </div>
      </article><p v-if="!filteredAccounts.length" class="card p-6 text-gray-500">{{ t('supplierPortal.empty') }}</p></div>
      <AccountStatsModal v-if="statsAccount" supplier :show="true" :account="statsAccount" @close="statsAccount = null" />
      <section v-if="rateChanges.length" class="card overflow-x-auto p-4"><h2 class="mb-3 font-semibold">{{ t('supplierPortal.rateHistory') }}</h2><table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.date') }}</th><th class="p-2">{{ t('supplierPortal.name') }}</th><th class="p-2">{{ t('supplierPortal.oldRate') }}</th><th class="p-2">{{ t('supplierPortal.settlementRate') }}</th></tr></thead><tbody><tr v-for="(change,index) in rateChanges" :key="index" class="border-t"><td class="p-2">{{ change.created_at }}</td><td class="p-2">{{ change.account_name }}</td><td class="p-2">{{ change.old_rate }}</td><td class="p-2">{{ change.new_rate }}</td></tr></tbody></table></section>
      <ConfirmDialog :show="!!deleting" :title="t('supplierPortal.deleteAccount')" :message="t('supplierPortal.deleteConfirm', { name: deleting?.name })" danger @cancel="deleting = null" @confirm="deleteAccount" />
    </section>
    <section v-else class="space-y-4">
      <article class="card p-5"><h2 class="font-semibold">{{ t('supplierPortal.supplierIdentity') }}</h2><p>{{ profile?.name }} · {{ t(`supplierPortal.${profile?.status ?? 'active'}`) }} · {{ t('supplierPortal.defaultRate') }}: {{ profile?.default_settlement_rate ?? t('supplierPortal.notSet') }}</p></article>
      <ProfileView embedded />
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import { supplierAccounts } from '@/api/supplierAccounts'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
const AccountStatsModal = defineAsyncComponent(() => import('@/components/admin/account/AccountStatsModal.vue'))
const ProfileView = defineAsyncComponent(() => import('@/views/user/ProfileView.vue'))

const { t } = useI18n()
const search = ref('')
const statsAccount = ref<any>(null)
const accounts = ref<any[]>([])
const rateChanges = ref<any[]>([])
const filteredAccounts = computed(() => accounts.value.filter(account => account.name.includes(search.value)))
const router = useRouter(); const authStore = useAuthStore()
async function handleLogout(){try{await authStore.logout()}catch{/* 与主框架一致：退出接口失败也照常回登录页 */}await router.push('/login')}
const form=reactive({name:'',platform:'openai',base:'',rate:1,allow:false,forbidDistillation:false,forbidCoding:false})
const keys = ref([''])
const tooMany = ref(false)
watch(keys, () => { tooMany.value = false }, { deep: true })
const deleting = ref<{ id: number; name: string } | null>(null)
function pasteKeys(event: ClipboardEvent, index: number) {
  const text = event.clipboardData?.getData('text') ?? ''
  if (!/[\r\n]/.test(text)) return
  event.preventDefault()
  const lines = text.split(/[\r\n]+/).map(line => line.trim()).filter(Boolean)
  tooMany.value = keys.value.length - 1 + lines.length > 100
  if (tooMany.value) return
  if (lines.length) keys.value.splice(index, 1, ...lines)
}
async function createAccount() {
  if (busy.value || tooMany.value || !form.name || keys.value.some(key => !key)) return
  const items = keys.value.map((key, index) => {
    const suffix = keys.value.length > 1 ? `-${index + 1}` : ''
    return {
      name: Array.from(form.name).slice(0, 100 - suffix.length).join('') + suffix,
      platform: form.platform, type: 'apikey', credentials: { api_key: key, base_url: form.base },
      declared_rate: form.rate, supply_allow_distillation_group: form.allow,
      supply_forbid_distillation: form.forbidDistillation, supply_forbid_coding_annotation: form.forbidCoding
    }
  })
  busy.value = true
  try {
    await api.post('/supplier/accounts', { items })
    keys.value = ['']
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
async function deleteAccount() {
  if (!deleting.value || busy.value) return
  const { id } = deleting.value
  deleting.value = null
  busy.value = true
  try {
    await api.delete(`/supplier/accounts/${id}`)
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
async function save(account:any){await api.put(`/supplier/accounts/${account.id}`,{supply_allow_distillation_group:account.supply_allow_distillation_group,supply_forbid_distillation:account.supply_forbid_distillation,supply_forbid_coding_annotation:account.supply_forbid_coding_annotation})}
async function toggle(account:any){await api.put(`/supplier/accounts/${account.id}`,{schedulable:!account.schedulable});account.schedulable=!account.schedulable}

const tab = ref(location.pathname.endsWith('/accounts') ? 'accounts' : 'dashboard')
const busy = ref(false)
const error = ref(false)
const profile = ref<any>(null)
const overview = ref<any[]>([])
const products = ref<any[]>([])
const myAccounts = ref<any[]>([])
const usageRows = ref<any[]>([])
const billingRows = ref<any[]>([])
const tabs = [{ key: 'dashboard' }, { key: 'accounts' }, { key: 'userManagement' }]
const pendingRates = computed(() => myAccounts.value.filter(account => account.pricing_status === 'awaiting_acceptance'))
const stats = computed(() => Object.entries(profile.value?.counts ?? {}).map(([key, value]) => ({ key, value })))
const periods = computed(() => ['today', 'week'].map(key => {
  const rows = usageRows.value.filter(row => key === 'week' || row.day.slice(0, 10) === new Date().toISOString().slice(0, 10))
  const requests = rows.reduce((sum, row) => sum + Number(row.requests), 0)
  const total = requests + rows.reduce((sum, row) => sum + Number(row.errors), 0)
  const tokens = rows.reduce((sum, row) => sum + row.input_tokens + row.output_tokens + row.cache_tokens, 0)
  return {key, requests, tokens, success: total ? `${(requests * 100 / total).toFixed(2)}%` : '—'}
}))
const usageSummary = computed(() => {
  const byAccount = new Map<number, any>()
  for (const row of usageRows.value) {
    const entry = byAccount.get(row.account_id) ?? { account_id: row.account_id, account_name: row.account_name, requests: 0, tokens: 0 }
    entry.requests += Number(row.requests || 0)
    entry.tokens += Number(row.input_tokens || 0) + Number(row.output_tokens || 0) + Number(row.cache_tokens || 0)
    byAccount.set(row.account_id, entry)
  }
  const top = [...byAccount.values()].sort((a, b) => b.requests - a.requests).slice(0, 5)
  return { top }
})
const billingSummary = computed(() => ({ today: profile.value?.today?.accrued_amount ?? 0, recent: billingRows.value.reduce((sum, row) => sum + Number(row.accrued_amount || 0), 0) }))

async function load() {
  busy.value = true
  error.value = false
  const end = new Date().toISOString().slice(0, 10)
  const start = new Date(Date.now() - 6 * 86400000).toISOString().slice(0, 10)
  try {
    if (tab.value === 'accounts') {
      const [list, changes] = await Promise.all([api.get('/supplier/accounts'), api.get('/supplier/rate-changes')])
      accounts.value = list.data.items ?? []
      rateChanges.value = changes.data.items ?? []
      return
    }
    if (tab.value === 'userManagement') {
      profile.value = (await api.get('/supplier/me')).data
      return
    }
    const [overviewResult, productResult, accountResult, usageResult, billingResult] = await Promise.all([
      api.get('/supplier/overview'), api.get('/supplier/rate-products'), api.get('/supplier/prices'),
      api.get('/supplier/usage', { params: { from: start, to: end } }), api.get('/supplier/billing', { params: { from: start, to: end } })
    ])
    profile.value = overviewResult.data.profile
    overview.value = overviewResult.data.items ?? []
    products.value = productResult.data.items ?? []
    myAccounts.value = accountResult.data.items ?? []
    usageRows.value = usageResult.data.items ?? []
    billingRows.value = billingResult.data.items ?? []
  } catch {
    error.value = true
  } finally {
    busy.value = false
  }
}
async function acceptOne(account: {id: number; rate_version: number}) {
  busy.value = true
  try {
    await supplierAccounts.acceptRate(account)
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
async function acceptAll() {
  busy.value = true
  try {
    await supplierAccounts.acceptAllRates(pendingRates.value)
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
watch(tab, load)
onMounted(load)
</script>
