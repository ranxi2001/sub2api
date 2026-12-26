<template>
  <SubsitePage v-bind="page" section="customerLedger" :description="t('companySites.customerHint')" @refresh="refresh">
    <div v-if="ledger" class="grid gap-4 sm:grid-cols-3">
      <div v-for="metric in metrics" :key="metric.key" class="stat-card">
        <div class="stat-icon" :class="metric.color"><Icon :name="metric.icon" size="lg" /></div>
        <div class="min-w-0">
          <p class="stat-label">{{ t(`companySites.${metric.key}`) }}</p>
          <p class="stat-value mt-1 tabular-nums">{{ formatTeamUsd(ledger.totals[metric.key]) }}</p>
        </div>
      </div>
    </div>
    <section class="card overflow-hidden">
      <h2 class="card-header font-semibold text-highlighted">{{ t('companySites.customers') }}</h2>
      <div v-if="customers.length" class="overflow-x-auto">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('companySites.customer') }}</th>
              <th>{{ t('common.status') }}</th>
              <th class="!text-right">{{ t('companySites.balance') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="customer in customers" :key="customer.id">
              <td>
                <p class="font-medium text-highlighted">{{ customer.username || customer.email }}</p>
                <p class="text-xs text-muted">#{{ customer.id }} <span v-if="customer.username">· {{ customer.email }}</span></p>
              </td>
              <td>
                <span class="badge" :class="customer.status === 'active' ? 'badge-success' : 'badge-gray'">
                  {{ customer.status === 'active' ? t('common.active') : t('common.disabled') }}
                </span>
              </td>
              <td class="text-right font-mono tabular-nums">{{ formatTeamUsd(customer.balance) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else :title="t('companySites.noCustomers')" />
      <div v-if="customerPage > 1 || customers.length === 50" class="flex items-center justify-end gap-3 p-4">
        <button class="btn btn-secondary" :disabled="page.busy || customerPage === 1" @click="changePage(customerPage - 1)">{{ t('common.back') }}</button>
        <span class="tabular-nums">{{ customerPage }}</span>
        <button class="btn btn-secondary" :disabled="page.busy || customers.length < 50" @click="changePage(customerPage + 1)">{{ t('common.next') }}</button>
      </div>
    </section>
    <section class="card overflow-hidden">
      <div class="card-header">
        <h2 class="font-semibold text-highlighted">{{ t('companySites.ledger') }}</h2>
        <p class="mt-1 text-sm text-muted">{{ t('companySites.settlementHint') }}</p>
      </div>
      <div v-if="ledger?.entries.length" class="overflow-x-auto">
        <table class="table whitespace-nowrap">
          <thead>
            <tr>
              <th>{{ t('companySites.entryTime') }}</th>
              <th>{{ t('companySites.customer') }}</th>
              <th class="!text-right">{{ t('companySites.spend') }}</th>
              <th class="!text-right">{{ t('companySites.purchase') }}</th>
              <th class="!text-right">{{ t('companySites.commission') }}</th>
              <th>{{ t('common.status') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in ledger.entries" :key="entry.id">
              <td class="tabular-nums">{{ formatTeamDateTime(entry.created_at) }}</td>
              <td>#{{ entry.user_id }}</td>
              <td class="text-right font-mono tabular-nums">{{ formatTeamUsd(entry.actual_cost) }}</td>
              <td class="text-right font-mono tabular-nums">{{ formatTeamUsd(entry.purchase_amount) }}</td>
              <td class="text-right font-mono font-semibold tabular-nums">{{ formatTeamUsd(entry.commission_amount) }}</td>
              <td>
                <span class="badge" :class="entry.settlement_status === 'settled' ? 'badge-success' : 'badge-warning'">
                  {{ entry.settlement_status === 'settled' ? t('companySites.settled') : t('companySites.pending') }}
                </span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else :title="t('companySites.noEntries')" />
    </section>
    <CommissionPanel v-if="page.site" :site="page.site" @changed="refresh" />
  </SubsitePage>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import EmptyState from '@/components/common/EmptyState.vue'
import Icon from '@/components/icons/Icon.vue'
import CommissionPanel from '@/components/user/subsite/CommissionPanel.vue'
import SubsitePage from '@/components/user/subsite/SubsitePage.vue'
import { useSubsitePage } from '@/components/user/subsite/useSubsitePage'
import { subsitesAPI, type SubsiteCustomer, type SubsiteLedger } from '@/api/subsites'
import { formatTeamDateTime, formatTeamUsd } from '@/utils/teamFormat'

const { t } = useI18n()
const metrics = [
  { key: 'commission', icon: 'dollar', color: 'stat-icon-primary' },
  { key: 'pending', icon: 'clock', color: 'stat-icon-warning' },
  { key: 'settled', icon: 'checkCircle', color: 'stat-icon-success' }
] as const
const customers = ref<SubsiteCustomer[]>([])
const customerPage = ref(1)
const ledger = ref<SubsiteLedger>()
const { page, refresh, action } = useSubsitePage(async site => {
  if (!site) return
  const [members, summary] = await Promise.all([subsitesAPI.customers(site.id), subsitesAPI.ledger(site.id)])
  customers.value = members
  customerPage.value = 1
  ledger.value = summary
})

function changePage(number: number) {
  action(async id => {
    customers.value = await subsitesAPI.customers(id, number)
    customerPage.value = number
  }, false)
}
</script>
