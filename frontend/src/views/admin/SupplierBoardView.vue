<template>
  <AppLayout>
    <div class="space-y-5">
      <h1 class="text-2xl font-bold">{{ t('supplierPortal.board') }}</h1>
      <p v-if="failed" role="alert" class="text-red-600">{{ t('supplierPortal.error') }}</p>
      <p v-else-if="!board" role="status">{{ t('common.loading') }}</p>
      <section v-for="block in blocks" :key="block.group_id" class="card overflow-hidden">
        <h2 class="flex items-center gap-3 p-4 font-semibold">
          {{ block.group_name }}
          <span class="badge" :class="block.group_id ? 'badge-primary' : 'badge-warning'">{{ block.accounts.length }}</span>
        </h2>
        <div v-if="block.accounts.length" class="overflow-x-auto">
          <table class="table whitespace-nowrap">
            <thead><tr>
              <th>{{ t('supplierPortal.supplier') }}</th><th>{{ t('supplierPortal.name') }}</th>
              <th>{{ t('supplierPortal.platform') }}</th>
              <th v-if="!block.group_id">{{ t('supplierPortal.reason') }}</th>
              <template v-else><th>{{ t('common.status') }}</th><th>{{ t('supplierPortal.effectiveRate') }}</th></template>
              <th>{{ t('supplierPortal.rateState') }}</th><th>{{ t('supplierPortal.rateSource') }}</th><th>{{ t('supplierPortal.product') }}</th>
            </tr></thead>
            <tbody><tr v-for="account in block.accounts" :key="account.account_id">
              <td>{{ account.supplier_name }}</td><td class="font-medium">{{ account.account_name }}</td>
              <td>{{ account.platform }}</td>
              <td v-if="!block.group_id">{{ reasonLabel(account.reason) }}</td>
              <template v-else>
                <td><span class="badge" :class="colors[supplyState(account)]">{{ t(`supplierPortal.${supplyState(account)}`) }}</span></td>
                <td class="tabular-nums">{{ account.effective_rate ?? '—' }}</td>
              </template>
              <td>{{ t(`supplierPortal.${account.pricing_status}`) }} · {{ account.effective_rate ?? '—' }}</td><td>{{ t(`supplierPortal.rateSources.${account.rate_source}`) }}</td>
              <td><button class="btn btn-secondary" @click="changeRate(account.account_id)">{{ t('supplierPortal.rate') }}</button><select class="input min-w-40" :value="account.product_id ?? 0" @change="assignProduct(account, $event)"><option value="0">{{ t('supplierPortal.automaticMatch') }}</option><option v-for="product in products" :key="product.id" :value="product.id">{{ product.name }}</option></select></td>
            </tr></tbody>
          </table>
        </div>
        <p v-else class="px-4 pb-4 text-sm text-gray-500">{{ t('common.noData') }}</p>
      </section>
      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import { getSupplierBoard, supplyState, type SupplierBoard } from '@/api/admin/suppliers'
import { assignSupplierAccountProduct } from '@/api/admin/suppliers'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useSupplierMutation } from '@/components/admin/supplier/useSupplierMutation'
import api from '@/api/client'

const { t } = useI18n()
const board = ref<SupplierBoard>()
const { stepUp, run } = useSupplierMutation()
const failed = ref(false)
const products = ref<{ id: number; name: string }[]>([])
const colors = { paused: 'badge-warning', supplying: 'badge-success', unscheduled: 'badge-gray' }
const blocks = computed(() => board.value ? [
  ...board.value.groups,
  { group_id: 0, group_name: t('supplierPortal.unbound'), accounts: board.value.unbound }
] : [])

const reasons = ['pending_rate', 'no_rule_matched', 'policy', 'supplier_binding_forbidden', 'group_unavailable']
function reasonLabel(reason = '') {
  return reason.split('; ').map(part => {
    const prefix = part.match(/^\d+:\s*/)?.[0] ?? ''
    const code = part.slice(prefix.length)
    return reasons.includes(code) ? prefix + t(`supplierPortal.reasons.${code}`) : part
  }).join('; ') || '—'
}

onMounted(async () => {
  try {
    const [nextBoard, catalog] = await Promise.all([getSupplierBoard(), api.get('/admin/supplier-rate-products')])
    board.value = nextBoard
    products.value = catalog.data?.items?.filter((item: {enabled: boolean}) => item.enabled) ?? []
  } catch { failed.value = true }
})

async function assignProduct(account: import('@/api/admin/suppliers').BoardAccount, event: Event) {
  const productId = Number((event.target as HTMLSelectElement).value)
  try {
    await run(() => assignSupplierAccountProduct(account.account_id, productId))
    board.value = await getSupplierBoard()
  } catch { failed.value = true }
}
async function changeRate(id: number) {
  const value = window.prompt(t('supplierPortal.rate'))
  if (value === null || !Number.isFinite(Number(value)) || Number(value) < 0) return
  if (await run(() => api.put(`/admin/supplier-accounts/${id}/rate`, { rate: value.trim() ? Number(value) : null }))) board.value = await getSupplierBoard()
}
</script>
