<template>
  <section class="signal-recent">
    <header class="signal-recent-heading">
      <h2>{{ t('dashboard.recentUsage') }}</h2>
      <span v-if="startDate && endDate">{{ startDate }} – {{ endDate }}</span>
    </header>
    <div v-if="loading" class="signal-recent-loading"><LoadingSpinner size="lg" /></div>
    <div v-else-if="data.length === 0" class="signal-recent-empty">
      <Icon name="chart" size="lg" />
      <p>{{ t('dashboard.noUsageRecords') }}</p>
      <router-link to="/keys" class="signal-empty-action">{{ t('dashboard.createApiKey') }}<Icon name="arrowRight" size="sm" /></router-link>
    </div>
    <template v-else>
      <ol class="signal-request-list">
        <li v-for="log in data" :key="log.id" class="signal-request">
          <div class="signal-request-model">
            <Icon name="beaker" size="md" />
            <div>
              <p>{{ log.model }}</p>
              <p v-if="visibleResponseModel(log)" class="signal-response-model">{{ t('usage.upstreamResponseModel') }}: {{ visibleResponseModel(log) }}</p>
              <time :datetime="log.created_at">{{ formatDateTime(log.created_at) }}</time>
            </div>
          </div>
          <div class="signal-request-tokens">
            <span>{{ (log.input_tokens + log.output_tokens).toLocaleString() }}</span>
            <span class="signal-request-label">tokens</span>
          </div>
          <div class="signal-request-cost">
            <div><span class="signal-request-label">{{ t('dashboard.actual') }}</span><span class="signal-actual">{{ historicalAmountPrefix(appStore.cachedPublicSettings?.billing_settlement_currency) }}{{ formatCost(log.actual_cost) }}</span></div>
            <div><span class="signal-request-label">{{ t('dashboard.standard') }}</span><span class="signal-standard">{{ historicalAmountPrefix(appStore.cachedPublicSettings?.billing_settlement_currency) }}{{ formatCost(log.total_cost) }}</span></div>
          </div>
        </li>
      </ol>
      <router-link to="/usage" class="signal-view-all">{{ t('dashboard.viewAllUsage') }}<Icon name="arrowRight" size="sm" /></router-link>
    </template>
  </section>
</template>

<script setup lang="ts">
import { historicalAmountPrefix } from '@/utils/settlementCurrency'
import './signal-dashboard.css'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import { userVisibleUpstreamResponseModel } from '@/utils/upstreamResponseModel'
import type { UsageLog } from '@/types'

defineProps<{
  data: UsageLog[]
  loading: boolean
  startDate?: string
  endDate?: string
}>()
const { t } = useI18n()
const appStore = useAppStore()
const visibleResponseModel = (log: UsageLog) => userVisibleUpstreamResponseModel(appStore.cachedPublicSettings, log)
const formatCost = (c: number) => c.toFixed(4)
</script>

<style scoped>
.signal-recent { min-width: 0; padding: 18px; border: 1px solid var(--signal-line, var(--dashboard-line)); border-radius: 10px; background: var(--signal-surface, var(--dashboard-surface)); }
.signal-recent-heading { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-bottom: 12px; }
.signal-recent-heading h2 { font-size: 14px; font-weight: 600; }
.signal-recent-heading > span { font-size: 12px; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-recent-loading { display: flex; justify-content: center; padding: 48px 0; }
.signal-recent-empty { display: flex; flex-direction: column; align-items: center; gap: 10px; padding: 24px 0; font-size: 13px; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-empty-action { display: inline-flex; align-items: center; gap: 6px; color: var(--signal-accent, var(--dashboard-accent)); font-size: 12px; }
.signal-request-list { border-top: 1px solid var(--signal-line, var(--dashboard-line)); }
.signal-request { display: grid; grid-template-columns: minmax(0, 1.6fr) minmax(100px, .5fr) minmax(180px, .65fr); gap: 20px; align-items: center; padding: 14px 12px; border-bottom: 1px solid var(--signal-line, var(--dashboard-line)); font-variant-numeric: tabular-nums; }
.signal-request:hover { background: var(--signal-surface, var(--dashboard-surface)); }
.signal-request-model { display: flex; align-items: center; gap: 12px; min-width: 0; }
.signal-request-model > :deep(svg) { flex-shrink: 0; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-request-model > div { min-width: 0; }
.signal-request-model p { font-size: 13px; font-weight: 500; overflow-wrap: anywhere; }
.signal-request-model .signal-response-model { font-size: 11px; color: var(--signal-muted, var(--dashboard-muted)); font-weight: 400; }
.signal-request-model time { display: block; margin-top: 4px; font-size: 11px; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-request-tokens { display: flex; align-items: baseline; justify-content: flex-end; flex-wrap: wrap; gap: 5px; font-size: 13px; overflow-wrap: anywhere; min-width: 0; }
.signal-request-label { font-size: 11px; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-request-cost { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
.signal-request-cost > div { display: flex; justify-content: flex-end; align-items: baseline; gap: 12px; font-size: 13px; }
.signal-request-cost > div > span:last-child { min-width: 88px; text-align: right; overflow-wrap: anywhere; }
.signal-actual { color: var(--signal-text, var(--dashboard-text)); font-weight: 600; }
.signal-standard { color: var(--signal-muted, var(--dashboard-muted)); }
.signal-view-all { display: flex; align-items: center; justify-content: flex-end; gap: 8px; min-height: 44px; padding-top: 8px; font-size: 12px; font-weight: 500; color: var(--signal-accent, var(--dashboard-accent)); }
.signal-view-all:focus-visible { outline: 2px solid var(--signal-accent, var(--dashboard-accent)); outline-offset: 2px; }
@media (max-width: 640px) {
  .signal-request { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 8px 12px; padding: 14px 0; }
  .signal-request-model { grid-column: 1 / -1; align-items: flex-start; }
  .signal-request-model > :deep(svg) { margin-top: 2px; }
  .signal-request-tokens { justify-content: flex-start; padding-left: 32px; }
  .signal-request-cost > div { gap: 6px; }
  .signal-request-cost > div > span:last-child { min-width: 0; }
}
</style>
