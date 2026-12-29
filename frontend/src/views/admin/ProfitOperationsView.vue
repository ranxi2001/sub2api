<template>
  <AppLayout>
    <div class="min-w-0 space-y-5">
      <SmartOpsNav />
      <header>
        <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white">{{ t('profitOps.title') }}</h1>
        <p class="mt-1.5 text-sm leading-6 text-gray-500 dark:text-gray-400">{{ t('profitOps.description') }}</p>
      </header>
      <ConsoleTabs id="profit" v-model="basis" :label="t('profitOps.title')" :items="[
        { key: 'usage', label: t('profitOps.usageTab') }, { key: 'cash', label: t('profitOps.cashTab') },
        { key: 'reconciliation', label: locale?.startsWith('en') ? 'Daily reconciliation' : '自动对账' }
      ]">
        <template #after-tab="{ item }">
          <NewFeatureBadge v-if="item.key === 'reconciliation'" :notice-id="NEW_FEATURE_NOTICES.profitReconciliation" :user-id="auth.user?.id" />
        </template>
      </ConsoleTabs>
      <section v-if="basis === 'reconciliation'" id="profit-panel-reconciliation" role="tabpanel" aria-labelledby="profit-tab-reconciliation">
        <ProfitReconciliation />
      </section>
      <section v-show="basis === 'usage'" id="profit-panel-usage" role="tabpanel" aria-labelledby="profit-tab-usage">
        <ProfitAnalytics embedded dashboard />
      </section>
      <section v-show="basis === 'cash'" id="profit-panel-cash" role="tabpanel" aria-labelledby="profit-tab-cash">
        <ProfitRecharge v-if="cashOpened" />
      </section>
    </div>
  </AppLayout>
</template>
<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConsoleTabs from '@/components/common/ConsoleTabs.vue'
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'
import ProfitAnalytics from '@/components/admin/operations/ProfitAnalytics.vue'
import ProfitRecharge from '@/components/admin/operations/ProfitRecharge.vue'

import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'

const ProfitReconciliation = defineAsyncComponent(() => import('@/components/admin/operations/ProfitReconciliation.vue'))
const auth = useAuthStore()
const { t, locale } = useI18n()
const basis = ref('usage')
const cashOpened = ref(false)
watch(basis, value => { if (value === 'cash') cashOpened.value = true })
</script>
