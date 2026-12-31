<template>
  <BaseDialog
    :show="show"
    :title="t('usage.detail.title')"
    width="extra-wide"
    body-class="!p-0"
    :close-on-click-outside="true"
    @close="$emit('close')"
  >
    <!-- 1. Editorial Header -->
    <template #header="{ titleId }">
      <div class="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-3 pr-2">
        <div class="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
          <h3 :id="titleId" class="text-[15px] font-bold tracking-tight text-gray-900 dark:text-white">
            {{ t('usage.detail.title') }}
          </h3>
          <p v-if="record" class="flex flex-wrap items-center gap-x-2 font-mono text-xs text-gray-500 dark:text-gray-400">
            <span class="font-semibold text-gray-900 dark:text-gray-100">{{ displayModel }}</span>
            <span aria-hidden="true">·</span>
            <span class="tabular-nums">{{ formatDateTime(record.created_at) }}</span>
            <template v-if="record.account?.name">
              <span aria-hidden="true">·</span>
              <span class="truncate font-sans">{{ record.account.name }}</span>
            </template>
          </p>
        </div>
        <div v-if="record" class="flex flex-wrap items-center gap-1.5">
          <span class="inline-flex h-6 items-center rounded-md border border-gray-200 bg-gray-50 px-2 text-[11px] font-semibold text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
            {{ requestTypeLabel }}
          </span>
          <span v-if="timing?.upstream_transport" class="inline-flex h-6 items-center rounded-md border border-gray-200 bg-gray-50 px-2 font-mono text-[11px] font-semibold uppercase text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
            {{ timing.upstream_transport }}
          </span>
          <span v-if="timing?.upstream_reused != null" data-testid="usage-detail-conn-badge" class="inline-flex h-6 items-center gap-1.5 rounded-md border border-gray-200 bg-gray-50 px-2 text-[11px] font-semibold text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
            <span class="h-1.5 w-1.5 rounded-full" :class="timing.upstream_reused ? 'ud-pulse-dot bg-emerald-500' : 'bg-amber-500'" aria-hidden="true" />
            {{ timing.upstream_reused ? t('usage.detail.connectionReused') : t('usage.detail.connectionNew') }}
          </span>
          <span v-if="(timing?.upstream_attempts ?? 0) > 1" class="inline-flex h-6 items-center rounded-md border border-gray-200 bg-gray-50 px-2 text-[11px] font-semibold text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
            {{ t('usage.detail.attemptsCount', { count: timing?.upstream_attempts }) }}
          </span>
        </div>
      </div>
    </template>

    <div v-if="!record" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">
      {{ t('empty.noData') }}
    </div>

    <div v-else data-testid="usage-detail-modal">
      <!-- 2. Recessed 3-Node Route Band -->
      <div class="grid grid-cols-1 items-center gap-3 border-b border-gray-200 bg-gray-50/80 px-5 py-4 dark:border-dark-700 dark:bg-dark-800/40 sm:px-6 md:grid-cols-[1fr_auto_1.38fr_auto_1.15fr]">
        <div class="min-w-0 space-y-0.5">
          <div class="flex items-center justify-between gap-2 text-[10.5px] font-semibold uppercase tracking-wider text-gray-400 dark:text-gray-500">
            <span>{{ t('usage.detail.clientNode') }}</span>
            <span v-if="timing?.client_rtt_ms != null" class="font-mono normal-case text-gray-600 dark:text-gray-300">RTT {{ formatTransportMs(timing.client_rtt_ms) }}</span>
          </div>
          <div class="truncate font-mono text-sm font-bold tracking-tight text-gray-900 dark:text-white">{{ record.ip_address || '—' }}</div>
          <div v-if="record.user?.email" class="truncate text-xs text-gray-500 dark:text-gray-400" :title="record.user.email">
            {{ record.user.email }} <span class="text-gray-400">#{{ record.user_id }}</span>
          </div>
        </div>

        <div class="hidden flex-col items-center gap-1 px-1 md:flex" aria-hidden="true">
          <span class="rounded-full border border-gray-200 bg-white px-2.5 py-0.5 font-mono text-xs font-bold tabular-nums text-gray-900 dark:border-dark-700 dark:bg-dark-900 dark:text-white">
            {{ clientToSiteHeadline ?? '—' }}
          </span>
          <div class="flex items-center text-gray-400 dark:text-gray-500">
            <span class="h-px w-8 bg-current" /><Icon name="chevronRight" size="xs" class="-ml-1.5" />
          </div>
          <span class="text-[10px] text-gray-400 dark:text-gray-500">{{ t('usage.detail.segClientToSite') }}</span>
        </div>

        <div class="min-w-0 rounded-[10px] border border-gray-200 border-l-[3px] border-l-primary-600 bg-white px-3.5 py-2.5 shadow-xs dark:border-dark-700 dark:border-l-primary-400 dark:bg-dark-900">
          <div class="flex items-center justify-between gap-2 text-[10.5px] font-semibold uppercase tracking-wider">
            <span class="text-primary-700 dark:text-primary-300">{{ t('usage.detail.siteNode') }}</span>
            <span v-if="dispatchMs != null" class="font-mono normal-case text-gray-600 dark:text-gray-300">{{ t('usage.detail.siteDispatchShort') }} {{ formatTransportMs(dispatchMs) }}</span>
          </div>
          <div class="mt-0.5 truncate font-mono text-lg font-bold tracking-tight text-primary-700 dark:text-primary-300" data-testid="usage-detail-inbound-host" :title="record.inbound_host || ''">
            {{ record.inbound_host || '—' }}
          </div>
          <div class="mt-0.5 truncate font-mono text-xs text-gray-500 dark:text-gray-400">{{ record.inbound_endpoint || '—' }}</div>
        </div>

        <div class="hidden flex-col items-center gap-1 px-1 md:flex" aria-hidden="true">
          <span class="rounded-full border border-primary-300/80 bg-primary-50 px-2.5 py-0.5 font-mono text-xs font-bold tabular-nums text-primary-700 dark:border-primary-700/80 dark:bg-primary-900/30 dark:text-primary-300">
            {{ siteToUpstreamHeadline ?? '—' }}
          </span>
          <div class="flex items-center text-primary-600 dark:text-primary-400">
            <span class="h-px w-8 bg-current" /><Icon name="chevronRight" size="xs" class="-ml-1.5" />
          </div>
          <span class="text-[10px] text-gray-400 dark:text-gray-500">{{ t('usage.detail.siteToUpstreamTitle') }}</span>
        </div>

        <div class="min-w-0 space-y-0.5">
          <div class="flex items-center justify-between gap-2 text-[10.5px] font-semibold uppercase tracking-wider text-gray-400 dark:text-gray-500">
            <span>{{ t('usage.detail.upstreamNode') }}</span>
            <span v-if="timing?.upstream_connect_ms != null" class="font-mono normal-case text-gray-500 dark:text-gray-400">{{ t('usage.detail.upstreamConnect') }} {{ formatTransportMs(timing.upstream_connect_ms) }}</span>
          </div>
          <div class="truncate font-mono text-sm font-bold tracking-tight text-gray-900 dark:text-white" data-testid="usage-detail-upstream-host" :title="timing?.upstream_host || ''">
            {{ timing?.upstream_host || '—' }}
          </div>
          <div class="truncate font-mono text-xs text-gray-500 dark:text-gray-400" :title="record.upstream_endpoint || ''">{{ record.upstream_endpoint || '—' }}</div>
        </div>
      </div>

      <!-- 3. Typographic 5-Column KPI Strip -->
      <div class="grid grid-cols-2 border-b border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900 sm:grid-cols-3 lg:grid-cols-5">
        <div class="border-b border-r border-gray-200 px-5 py-3 dark:border-dark-700 sm:px-6 lg:border-b-0">
          <div class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t('usage.latencyDuration') }}</div>
          <div class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">{{ formatTransportMs(serverDurationMs) }}</div>
          <div class="mt-0.5 truncate text-[11px] text-gray-500 dark:text-gray-400">{{ bottleneckSubtitle }}</div>
        </div>

        <div class="border-b border-gray-200 px-5 py-3 dark:border-dark-700 sm:border-r lg:border-b-0">
          <div class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t('usage.latencyFirstToken') }}</div>
          <div class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-primary-700 dark:text-primary-300">{{ formatTransportMs(serverFirstTokenMs) }}</div>
          <div class="mt-0.5 truncate font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
            <template v-if="timing?.upstream_ttfb_ms != null">TTFB {{ formatTransportMs(timing.upstream_ttfb_ms) }}<template v-if="dispatchMs != null"> · {{ t('usage.detail.siteDispatchShort') }} {{ formatTransportMs(dispatchMs) }}</template></template>
            <template v-else>{{ t('usage.detail.siteDispatchShort') }} {{ formatTransportMs(dispatchMs) }}</template>
          </div>
        </div>

        <div class="border-b border-r border-gray-200 px-5 py-3 dark:border-dark-700 sm:border-r-0 lg:border-b-0 lg:border-r" data-testid="usage-detail-client-to-site">
          <div class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t('usage.detail.clientTransferSummary') }}</div>
          <div class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">{{ clientToSiteHeadline ?? '—' }}</div>
          <div class="mt-0.5 truncate font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">{{ clientBreakdownSubtitle }}</div>
        </div>

        <div class="border-r border-gray-200 px-5 py-3 dark:border-dark-700">
          <div class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t('usage.detail.speedAndCost') }}</div>
          <div class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">{{ tpsText || '—' }}</div>
          <div class="mt-0.5 truncate font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
            <template v-if="cacheRateText">{{ t('usage.latencyCacheRate') }} {{ cacheRateText }}</template>
            <template v-else>{{ (record.output_tokens ?? 0).toLocaleString() }} {{ t('usage.out') }}</template>
          </div>
        </div>

        <div class="col-span-2 border-t border-gray-200 px-5 py-3 dark:border-dark-700 sm:col-span-2 sm:border-t-0 lg:col-span-1">
          <div class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t('usage.cost') }}</div>
          <div class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">${{ (record.actual_cost ?? 0).toFixed(6) }}</div>
          <div class="mt-0.5 truncate font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
            {{ formatMultiplier(record.rate_multiplier ?? 1) }}x<template v-if="showAccountBilling && record.account_rate_multiplier != null"> · A ${{ accountBilled.toFixed(6) }}</template>
          </div>
        </div>
      </div>

      <!-- 4. Dual Calibrated Statistical Charts -->
      <UsageTimingCharts
        v-if="timing"
        :record="record"
        :timing="timing"
        :dispatch-ms="dispatchMs"
        :server-first-token-ms="serverFirstTokenMs"
        :server-duration-ms="serverDurationMs"
        :cache-rate-text="cacheRateText"
      />
      <div v-else data-testid="usage-detail-legacy-notice" class="flex items-center gap-2.5 border-b border-gray-200 bg-gray-50/70 px-6 py-5 text-xs text-gray-600 dark:border-dark-700 dark:bg-dark-900/60 dark:text-gray-400">
        <Icon name="infoCircle" size="sm" class="shrink-0 text-gray-400" />
        <span>{{ t('usage.detail.legacyNoTimingHint') }}</span>
      </div>

      <!-- 5. Minimal Single-Line Footer -->
      <div class="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 bg-gray-50/80 px-5 py-2.5 font-mono text-[11.5px] text-gray-500 dark:bg-dark-800/40 dark:text-gray-400 sm:px-6">
        <div class="flex flex-wrap items-center gap-x-5 gap-y-1">
          <div class="inline-flex items-center gap-1.5">
            <span class="text-[10px] font-bold tracking-wider text-gray-400 dark:text-gray-500">REQ</span>
            <span class="font-medium text-gray-700 dark:text-gray-200">{{ record.request_id || '—' }}</span>
            <button v-if="record.request_id" type="button" class="rounded p-0.5 text-gray-400 transition-colors hover:bg-gray-200/80 hover:text-gray-800 active:scale-95 dark:hover:bg-dark-700 dark:hover:text-white" :title="t('keys.copyToClipboard')" @click="copyText(record.request_id)">
              <Icon :name="copiedText === record.request_id ? 'check' : 'copy'" size="xs" />
            </button>
          </div>
          <div v-if="record.upstream_request_id" class="inline-flex items-center gap-1.5">
            <span class="text-[10px] font-bold tracking-wider text-gray-400 dark:text-gray-500">UP</span>
            <span class="font-medium text-gray-700 dark:text-gray-200">{{ record.upstream_request_id }}</span>
            <button type="button" class="rounded p-0.5 text-gray-400 transition-colors hover:bg-gray-200/80 hover:text-gray-800 active:scale-95 dark:hover:bg-dark-700 dark:hover:text-white" :title="t('keys.copyToClipboard')" @click="copyText(record.upstream_request_id)">
              <Icon :name="copiedText === record.upstream_request_id ? 'check' : 'copy'" size="xs" />
            </button>
          </div>
        </div>
        <div class="max-w-full truncate text-gray-400 dark:text-gray-500" :title="record.user_agent || ''">{{ record.user_agent || '—' }}</div>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import UsageTimingCharts from './UsageTimingCharts.vue'
import { computeTimingPhases, formatTransportMs } from './usageTimingModel'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import { formatMultiplier } from '@/utils/formatters'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import { formatUsageOutputTps } from '@/utils/usageTps'
import { formatUsageCacheRate } from '@/utils/usageCacheRate'
import type { AdminUsageLog } from '@/types'

const props = withDefaults(defineProps<{ show: boolean; record: AdminUsageLog | null; showAccountBilling?: boolean }>(), { showAccountBilling: true })
defineEmits<{ close: [] }>()

const { t } = useI18n()
const appStore = useAppStore()
const copiedText = ref<string | null>(null)
const timing = computed(() => props.record?.transport_timing ?? null)

const displayModel = computed(() => {
  const row = props.record
  if (!row) return '—'
  if (row.model_mapping_chain && row.model_mapping_chain.includes('→')) return row.model_mapping_chain
  if (row.upstream_model && row.upstream_model !== row.model) return `${row.model} → ${row.upstream_model}`
  return row.model || '—'
})

const serverFirstTokenMs = computed(() => {
  const row = props.record
  if (!row) return null
  return row.queue_timing?.status === 'measured' ? row.queue_timing.server_first_token_ms : row.first_token_ms
})

const serverDurationMs = computed(() => {
  const row = props.record
  if (!row) return null
  return row.queue_timing?.status === 'measured' ? row.queue_timing.server_duration_ms : row.duration_ms
})

const dispatchMs = computed(() => timing.value?.site_dispatch_ms ?? props.record?.queue_wait_ms ?? null)

const clientToSiteHeadline = computed(() => {
  if (!timing.value) return null
  const { edge_to_origin_ms: edge, client_body_read_ms: read } = timing.value
  return edge == null && read == null ? null : formatTransportMs((edge ?? 0) + (read ?? 0))
})

const siteToUpstreamHeadline = computed(() => (timing.value?.upstream_duration_ms != null ? formatTransportMs(timing.value.upstream_duration_ms) : null))

const clientBreakdownSubtitle = computed(() => {
  if (!timing.value) return '—'
  const parts: string[] = []
  if (timing.value.edge_to_origin_ms != null) parts.push(`${t('usage.detail.phaseEdgeShort')} ${formatTransportMs(timing.value.edge_to_origin_ms)}`)
  if (timing.value.client_body_read_ms != null) parts.push(`${t('usage.detail.phaseReadShort')} ${formatTransportMs(timing.value.client_body_read_ms)}`)
  if (timing.value.site_to_client_ms != null) parts.push(`${t('usage.detail.phaseWritebackShort')} ${formatTransportMs(timing.value.site_to_client_ms)}`)
  return parts.length > 0 ? parts.join(' · ') : '—'
})

const bottleneckSubtitle = computed(() => {
  if (!timing.value) return `${t('usage.detail.siteDispatchShort')} ${formatTransportMs(dispatchMs.value)}`
  const p = computeTimingPhases(timing.value, dispatchMs.value, serverDurationMs.value)
  const items = [
    { label: t('usage.detail.phaseStreamGenerate'), ms: p.streamGen },
    { label: t('usage.detail.phaseTtfbShort'), ms: p.write + p.ttfb },
    { label: t('usage.detail.phaseConnectShort'), ms: p.connect },
    { label: t('usage.detail.clientToSiteTitle'), ms: p.clientInbound + p.writeback },
    { label: t('usage.detail.phaseDispatchShort'), ms: p.dispatch }
  ]
  const sum = items.reduce((acc, i) => acc + i.ms, 0)
  if (sum <= 0) return '—'
  const top = items.reduce((best, cur) => (cur.ms > best.ms ? cur : best), items[0])
  return t('usage.detail.dominantBottleneck', { label: top.label, pct: ((top.ms / sum) * 100).toFixed(1) })
})

const tpsText = computed(() => (props.record ? formatUsageOutputTps(props.record) : null))
const cacheRateText = computed(() => (props.record ? formatUsageCacheRate(props.record) : null))

const accountBilled = computed(() => {
  const row = props.record
  if (!row) return 0
  const res = (row.account_stats_cost ?? row.total_cost ?? 0) * (row.account_rate_multiplier ?? 1)
  return Number.isNaN(res) ? 0 : res
})

const requestTypeLabel = computed(() => {
  if (!props.record) return ''
  const map = { cyber: 'usage.cyber', live: 'usage.live', ws_v2: 'usage.ws', stream: 'usage.stream', sync: 'usage.sync' } as const
  const rt = resolveUsageRequestType(props.record)
  return t(map[rt as keyof typeof map] ?? 'usage.unknown')
})

async function copyText(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copiedText.value = value
    appStore.showSuccess(t('keys.copied'))
    window.setTimeout(() => { if (copiedText.value === value) copiedText.value = null }, 2000)
  } catch {
    appStore.showError(t('common.copyFailed'))
  }
}
</script>

<style>
.ud-pulse-dot { animation: udSoftPulse 2.4s ease-in-out infinite; }
@keyframes udSoftPulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.4; } }
</style>
