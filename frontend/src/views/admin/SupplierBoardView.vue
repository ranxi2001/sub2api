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
            </tr></thead>
            <tbody><tr v-for="account in block.accounts" :key="account.account_id">
              <td>{{ account.supplier_name }}</td><td class="font-medium">{{ account.account_name }}</td>
              <td>{{ account.platform }}</td>
              <td v-if="!block.group_id">{{ reasonLabel(account.reason) }}</td>
              <template v-else>
                <td><span class="badge" :class="colors[supplyState(account)]">{{ t(`supplierPortal.${supplyState(account)}`) }}</span></td>
                <td class="tabular-nums">{{ account.effective_rate ?? '—' }}</td>
              </template>
            </tr></tbody>
          </table>
        </div>
        <p v-else class="px-4 pb-4 text-sm text-gray-500">{{ t('common.noData') }}</p>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import { getSupplierBoard, supplyState, type SupplierBoard } from '@/api/admin/suppliers'

const { t } = useI18n()
const board = ref<SupplierBoard>()
const failed = ref(false)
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
  try { board.value = await getSupplierBoard() } catch { failed.value = true }
})
</script>
