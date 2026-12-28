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
      <button class="btn btn-secondary" @click="handleLogout">{{ t("nav.logout") }}</button>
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

    <AccountsView v-else-if="tab === 'accounts'" supplier :initial-search="search" />
    <section v-else class="space-y-4">
      <article class="card p-5"><h2 class="font-semibold">{{ t('supplierPortal.supplierIdentity') }}</h2><p>{{ profile?.name }} · {{ t(`supplierPortal.${profile?.status ?? 'active'}`) }} · {{ t('supplierPortal.defaultRate') }}: {{ profile?.default_settlement_rate ?? t('supplierPortal.notSet') }}</p></article>
      <ProfileView embedded />
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import { supplierAccounts } from '@/api/supplierAccounts'
import AccountsView from '@/views/admin/AccountsView.vue'
import ProfileView from '@/views/user/ProfileView.vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

const router = useRouter()
const authStore = useAuthStore()
async function handleLogout() {
  try {
    await authStore.logout()
  } catch {
    // 退出请求失败时也返回登录页。
  }
  await router.push('/login')
}

const { t } = useI18n()
const search = ref('')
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
  if (tab.value !== 'dashboard') {
    if (!profile.value) profile.value = (await api.get('/supplier/me')).data
    return
  }
  busy.value = true
  error.value = false
  const end = new Date().toISOString().slice(0, 10)
  const start = new Date(Date.now() - 6 * 86400000).toISOString().slice(0, 10)
  try {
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
