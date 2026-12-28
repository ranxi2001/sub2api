<template>
  <AppLayout>
    <div class="space-y-5">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <h1 class="text-2xl font-bold">{{ t('supplierPortal.adminTitle') }}</h1>
        <button v-if="tab === 'suppliers'" class="btn btn-primary" :disabled="busy" @click="editor = null">+ {{ t('supplierPortal.create') }}</button>
      </header>
      <dl class="card grid grid-cols-2 gap-5 p-5 md:grid-cols-4">
        <div v-for="stat in stats" :key="stat.key" class="border-l-2 pl-4" :class="stat.color">
          <dt class="text-sm text-gray-500 dark:text-dark-400">{{ t(`supplierPortal.${stat.key}`) }}</dt>
          <dd class="mt-1 text-2xl font-semibold tabular-nums">{{ stat.value ?? '—' }}</dd>
        </div>
      </dl>
      <SupplierInvite />
      <section class="card overflow-hidden">
        <nav class="flex gap-5 overflow-x-auto border-b border-gray-100 px-5 dark:border-dark-700">
          <button v-for="section in tabs" :key="section" class="whitespace-nowrap border-b-2 py-4 text-sm font-medium"
            :aria-pressed="tab === section" :class="tab === section ? 'border-primary-500 text-primary-600 dark:text-primary-400' : 'border-transparent text-gray-500'"
            @click="tab = section">
            {{ t(`supplierPortal.${section}`) }}
            <span v-if="section === 'review' && queue?.length" class="badge badge-warning ml-1">{{ queue.length }}</span>
          </button>
        </nav>
        <div v-if="rows === null" role="alert" class="flex items-center gap-3 p-5 text-red-600">
          {{ t('supplierPortal.error') }}<button class="btn btn-secondary" @click="tab === 'groups' ? loadGroups() : reload()">{{ t('common.retry') }}</button>
        </div>
        <p v-else-if="!rows?.length" class="p-8 text-center text-sm text-gray-500">{{ t(rows ? 'common.noData' : 'common.loading') }}</p>
        <div v-else class="overflow-x-auto">
          <table v-if="tab === 'suppliers'" class="table whitespace-nowrap">
            <thead><tr>
              <th>{{ t('supplierPortal.supplierName') }}</th><th>{{ t('supplierPortal.contact') }}</th>
              <th>{{ t('supplierPortal.source') }}</th><th>{{ t('supplierPortal.defaultRate') }}</th>
              <th :title="t('supplierPortal.countHint')">{{ t('supplierPortal.accountCount') }}</th>
              <th>{{ t('common.status') }}</th><th>{{ t('common.actions') }}</th>
            </tr></thead>
            <tbody><tr v-for="item in suppliers ?? []" :key="item.id">
              <td class="font-semibold">{{ item.name }}
                <details v-if="accounts?.some(account => account.supplier_id === item.id)" class="text-xs font-normal">
                  <summary class="cursor-pointer">{{ t('supplierPortal.rateState') }}</summary>
                  <p v-for="account in accounts.filter(row => row.supplier_id === item.id)" :key="account.account_id">
                    {{ account.account_name }} · {{ account.effective_rate ?? '—' }} · {{ t(`supplierPortal.rateSources.${account.rate_source}`) }} · {{ t(`supplierPortal.${account.pricing_status}`) }}
                  </p>
                </details>
              </td><td>{{ item.contact_name || '—' }}</td>
              <td><span class="badge" :class="sourceColors[item.source]">{{ item.source ? t(`supplierPortal.sources.${item.source}`) : '—' }}</span></td>
              <td>{{ item.default_settlement_rate ?? '—' }}</td><td>{{ counts ? counts.get(item.id) ?? 0 : '—' }}</td>
              <td><span class="badge" :class="item.status === 'active' ? 'badge-success' : 'badge-gray'">{{ t(`supplierPortal.${item.status}`) }}</span></td>
              <td><div class="flex gap-3 font-medium">
                <button class="text-primary-600" :disabled="busy" @click="editor = item">{{ t('common.edit') }}</button>
                <button :class="item.status === 'active' ? 'text-red-600' : 'text-emerald-600'" :disabled="busy" @click="toggle(item)">
                  {{ t(item.status === 'active' ? 'supplierPortal.disable' : 'supplierPortal.enable') }}
                </button>
              </div></td>
            </tr></tbody>
          </table>
          <table v-else-if="tab === 'review'" class="table whitespace-nowrap">
            <thead><tr>
              <th>{{ t('supplierPortal.name') }}</th><th>{{ t('supplierPortal.supplier') }}</th>
              <th>{{ t('supplierPortal.platform') }}</th><th>{{ t('supplierPortal.declaredRate') }}</th>
              <th>{{ t('supplierPortal.rate') }}</th>
            </tr></thead>
            <tbody><tr v-for="account in queue ?? []" :key="account.id">
              <td class="font-semibold">{{ account.name }}</td><td>{{ account.supplier_name }}</td>
              <td>{{ account.platform }}</td><td>{{ account.declared_rate ?? '—' }}</td>
              <td><form class="flex items-center gap-3" @submit.prevent="review(account, 'approve')">
                <input v-model.number="account.rate" type="number" min="0" step="any" required class="input w-28" :aria-label="t('supplierPortal.rate')" />
                <button class="btn btn-primary" :disabled="busy">{{ t('supplierPortal.approve') }}</button>
                <button type="button" class="text-red-600" :disabled="busy" @click="rejecting = account; note = ''">{{ t('supplierPortal.reject') }}</button>
              </form></td>
            </tr></tbody>
          </table>
          <table v-else class="table whitespace-nowrap">
            <thead><tr>
              <th>{{ t('supplierPortal.groupName') }}</th><th>{{ t('supplierPortal.platform') }}</th>
              <th v-for="policy in policies" :key="policy.key">{{ t(`supplierPortal.${policy.label}`) }}</th>
            </tr></thead>
            <tbody><tr v-for="group in groups ?? []" :key="group.id">
              <td class="font-semibold">{{ group.name }}</td><td>{{ group.platform }}</td>
              <td v-for="policy in policies" :key="policy.key">
                <Toggle :model-value="group[policy.key]" :disabled="busy" :aria-label="`${group.name} ${t(`supplierPortal.${policy.label}`)}`"
                  @update:model-value="saveGroup(group, policy.key, $event)" />
              </td>
            </tr></tbody>
          </table>
        </div>
      </section>
    </div>
    <SupplierEditor v-if="editor !== undefined" :supplier="editor" @close="editor = undefined" @saved="editor = undefined; reload()" />
    <BaseDialog :show="!!rejecting" :title="t('supplierPortal.reject')" @close="rejecting = null">
      <form v-if="rejecting" class="space-y-4" @submit.prevent="review(rejecting, 'reject')">
        <label class="input-label">{{ rejecting.name }} · {{ t('supplierPortal.reason') }}
          <textarea v-model.trim="note" class="input mt-1" required maxlength="1000" />
        </label>
        <button class="btn btn-primary" :disabled="busy || !note">{{ t('supplierPortal.reject') }}</button>
      </form>
    </BaseDialog>
    <TotpStepUpDialog :controller="stepUp" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import { getSupplierBoard, listSuppliers, supplyState, type Supplier, type BoardAccount } from '@/api/admin/suppliers'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import SupplierEditor from '@/components/admin/supplier/SupplierEditor.vue'
import SupplierInvite from '@/components/admin/supplier/SupplierInvite.vue'
import { useSupplierMutation } from '@/components/admin/supplier/useSupplierMutation'

interface PendingAccount {
  id: number
  name: string
  supplier_id: number
  supplier_name: string
  platform: string
  declared_rate: number | null
  rate: number | ''
}

interface SupplyGroup {
  id: number
  name: string
  platform: string
  supply_distillation: boolean
  supply_coding_annotation: boolean
}

const { t } = useI18n()
const { busy, stepUp, run } = useSupplierMutation()
const tabs = ['suppliers', 'review', 'groups'] as const
const tab = ref<typeof tabs[number]>('suppliers')
const sourceColors = { admin: 'badge-gray', grant: 'badge-purple', invite: 'badge-primary' }
const policies = [
  { key: 'supply_distillation', label: 'distillationGroup' },
  { key: 'supply_coding_annotation', label: 'codingGroup' }
] as const
const suppliers = ref<Supplier[] | null>()
const queue = ref<PendingAccount[] | null>()
const groups = ref<SupplyGroup[] | null>()
const accounts = ref<BoardAccount[]>()
const editor = ref<Supplier | null>()
const rejecting = ref<PendingAccount | null>(null)
const note = ref('')
const rows = computed(() => ({ suppliers: suppliers.value, review: queue.value, groups: groups.value })[tab.value])
const counts = computed(() => {
  if (!accounts.value || !queue.value) return
  const owners = new Map(accounts.value.map(account => [account.account_id, account.supplier_id]))
  for (const pending of queue.value) owners.set(pending.id, pending.supplier_id)
  const result = new Map<number, number>()
  for (const id of owners.values()) result.set(id, (result.get(id) ?? 0) + 1)
  return result
})
const stats = computed(() => [
  { key: 'supplierCount', color: 'border-primary-500', value: suppliers.value?.length },
  { key: 'pendingCount', color: 'border-amber-400', value: queue.value?.length },
  { key: 'supplyingCount', color: 'border-emerald-500', value: accounts.value?.filter(account => supplyState(account) === 'supplying').length },
  { key: 'disabledCount', color: 'border-gray-400', value: suppliers.value?.filter(item => item.status === 'disabled').length }
])

async function loadGroups() {
  groups.value = undefined
  try { groups.value = (await api.get('/admin/supplier-groups')).data.items } catch { groups.value = null }
}

async function reload() {
  suppliers.value = undefined
  queue.value = undefined
  accounts.value = undefined
  await Promise.all([
    listSuppliers().then(items => { suppliers.value = items }).catch(() => { suppliers.value = null }),
    api.get<{ items: PendingAccount[] }>('/admin/supplier-accounts/pending').then(({ data }) => {
      queue.value = data.items.map(item => ({ ...item, rate: item.declared_rate ?? '' }))
    }).catch(() => { queue.value = null }),
    getSupplierBoard().then(board => {
      const all = [...board.unbound, ...board.groups.flatMap(group => group.accounts)]
      accounts.value = [...new Map(all.map(account => [account.account_id, account])).values()]
    }).catch(() => { accounts.value = undefined })
  ])
}

async function toggle(item: Supplier) {
  const status = item.status === 'active' ? 'disabled' : 'active'
  if (await run(() => api.put(`/admin/suppliers/${item.id}`, { status }))) await reload()
}

async function review(account: PendingAccount, action: 'approve' | 'reject') {
  if (action === 'approve' && (account.rate === '' || account.rate < 0)) return
  if (action === 'reject' && !note.value) return
  const input = action === 'approve' ? { action, rate: account.rate } : { action, note: note.value }
  if (await run(() => api.post(`/admin/supplier-accounts/${account.id}/review`, input))) {
    rejecting.value = null
    await reload()
  }
}

async function saveGroup(group: SupplyGroup, key: typeof policies[number]['key'], value: boolean) {
  const input = { supply_distillation: group.supply_distillation, supply_coding_annotation: group.supply_coding_annotation }
  input[key] = value
  if (await run(() => api.put(`/admin/supplier-groups/${group.id}`, input))) group[key] = value
}

watch(tab, section => { if (section === 'groups' && !groups.value) void loadGroups() })
onMounted(reload)
</script>
