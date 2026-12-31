<template>
  <BaseDialog
    :show="show"
    :title="t('usage.detail.title')"
    width="extra-wide"
    :close-on-click-outside="true"
    @close="$emit('close')"
  >
    <div v-if="!record" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">
      {{ t('empty.noData') }}
    </div>

    <div v-else class="space-y-5" data-testid="usage-detail-modal">
      <!-- 1. Route & Domain Flow (Client -> Site Domain -> Upstream) -->
      <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/70">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h4 class="text-xs font-semibold uppercase tracking-wider text-gray-500 dark:text-gray-400">
            {{ t('usage.detail.routeSection') }}
          </h4>
          <div class="flex flex-wrap items-center gap-1.5">
            <span
              class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium"
              :class="requestTypeBadgeClass"
            >
              {{ requestTypeLabel }}
            </span>
            <span
              v-if="timing?.upstream_transport"
              class="inline-flex items-center rounded bg-slate-200/80 px-2 py-0.5 font-mono text-[11px] font-medium uppercase text-slate-700 dark:bg-dark-700 dark:text-slate-200"
            >
              {{ timing.upstream_transport }}
            </span>
            <span
              v-if="timing?.upstream_reused != null"
              data-testid="usage-detail-conn-badge"
              class="inline-flex items-center rounded px-2 py-0.5 text-[11px] font-medium"
              :class="timing.upstream_reused
                ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300'
                : 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300'"
            >
              {{ timing.upstream_reused ? t('usage.detail.connectionReused') : t('usage.detail.connectionNew') }}
            </span>
            <span
              v-if="(timing?.upstream_attempts ?? 0) > 1"
              class="inline-flex items-center rounded bg-orange-100 px-2 py-0.5 text-[11px] font-medium text-orange-700 dark:bg-orange-500/20 dark:text-orange-300"
            >
              {{ t('usage.detail.attemptsCount', { count: timing?.upstream_attempts }) }}
            </span>
          </div>
        </div>

        <div class="grid grid-cols-1 items-stretch gap-3 md:grid-cols-[1fr_auto_1.2fr_auto_1.2fr]">
          <!-- Client Node -->
          <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-dark-700 dark:bg-dark-800">
            <div class="text-[11px] font-medium text-gray-400 dark:text-gray-500">
              {{ t('usage.detail.clientNode') }}
            </div>
            <div class="mt-1 break-all font-mono text-sm font-semibold text-gray-900 dark:text-white">
              {{ record.ip_address || '—' }}
            </div>
            <div v-if="record.user?.email" class="mt-1 truncate text-xs text-gray-500 dark:text-gray-400" :title="record.user.email">
              {{ record.user.email }} <span class="text-gray-400">#{{ record.user_id }}</span>
            </div>
            <div v-if="timing?.client_rtt_ms != null" class="mt-1.5 text-[11px] text-sky-600 dark:text-sky-400">
              RTT {{ formatMs(timing.client_rtt_ms) }}
            </div>
          </div>

          <div class="hidden items-center justify-center text-gray-400 md:flex" aria-hidden="true">
            <div class="flex flex-col items-center gap-0.5">
              <span class="font-mono text-[11px] font-medium text-sky-600 dark:text-sky-400">
                {{ clientToSiteHeadline ?? '→' }}
              </span>
              <span class="text-base leading-none">⟶</span>
            </div>
          </div>

          <!-- Site Ingress Node -->
          <div class="rounded-lg border border-primary-300/80 bg-primary-50/40 p-3 dark:border-primary-700/60 dark:bg-primary-900/15">
            <div class="text-[11px] font-medium text-primary-700 dark:text-primary-300">
              {{ t('usage.detail.siteNode') }}
            </div>
            <div
              class="mt-1 break-all font-mono text-sm font-bold text-primary-800 dark:text-primary-200"
              data-testid="usage-detail-inbound-host"
            >
              {{ record.inbound_host || '—' }}
            </div>
            <div class="mt-1 break-all font-mono text-xs text-gray-600 dark:text-gray-300">
              {{ record.inbound_endpoint || '—' }}
            </div>
            <div v-if="dispatchMs != null" class="mt-1.5 text-[11px] text-violet-600 dark:text-violet-300">
              {{ t('usage.detail.siteDispatchShort') }} {{ formatMs(dispatchMs) }}
            </div>
          </div>

          <div class="hidden items-center justify-center text-gray-400 md:flex" aria-hidden="true">
            <div class="flex flex-col items-center gap-0.5">
              <span class="font-mono text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
                {{ siteToUpstreamHeadline ?? '→' }}
              </span>
              <span class="text-base leading-none">⟶</span>
            </div>
          </div>

          <!-- Upstream Node -->
          <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-dark-700 dark:bg-dark-800">
            <div class="text-[11px] font-medium text-gray-400 dark:text-gray-500">
              {{ t('usage.detail.upstreamNode') }}
            </div>
            <div
              class="mt-1 break-all font-mono text-sm font-semibold text-gray-900 dark:text-white"
              data-testid="usage-detail-upstream-host"
            >
              {{ timing?.upstream_host || '—' }}
            </div>
            <div class="mt-1 break-all font-mono text-xs text-gray-500 dark:text-gray-400">
              {{ record.upstream_endpoint || '—' }}
            </div>
            <div v-if="record.account?.name" class="mt-1.5 truncate text-[11px] text-gray-500 dark:text-gray-400" :title="record.account.name">
              {{ t('admin.usage.account') }}: {{ record.account.name }}
            </div>
          </div>
        </div>
      </div>

      <!-- 2. Latency & Transport Breakdown -->
      <div class="rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800/60">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h4 class="text-xs font-semibold uppercase tracking-wider text-gray-500 dark:text-gray-400">
            {{ t('usage.detail.timingSection') }}
          </h4>
          <div class="flex flex-wrap items-center gap-3 text-xs tabular-nums">
            <span class="text-gray-500 dark:text-gray-400">
              {{ t('usage.latencyFirstToken') }}:
              <strong class="font-semibold text-gray-900 dark:text-white">{{ formatMs(serverFirstTokenMs) }}</strong>
            </span>
            <span class="text-gray-500 dark:text-gray-400">
              {{ t('usage.latencyDuration') }}:
              <strong class="font-semibold text-gray-900 dark:text-white">{{ formatMs(serverDurationMs) }}</strong>
            </span>
            <span v-if="tpsText" class="text-gray-500 dark:text-gray-400">
              {{ t('usage.latencyTps') }}:
              <strong class="font-semibold text-gray-900 dark:text-white">{{ tpsText }}</strong>
            </span>
          </div>
        </div>

        <template v-if="timing">
          <!-- 3 Phase Summary Cards -->
          <div class="grid grid-cols-1 gap-3 md:grid-cols-3">
            <!-- Client <-> Site -->
            <div class="rounded-lg bg-sky-50/60 p-3.5 ring-1 ring-inset ring-sky-200/70 dark:bg-sky-900/15 dark:ring-sky-700/40" data-testid="usage-detail-client-to-site">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-sky-800 dark:text-sky-300">
                  {{ t('usage.detail.clientToSiteTitle') }}
                </span>
                <span class="font-mono text-sm font-bold tabular-nums text-sky-900 dark:text-sky-200">
                  {{ clientToSiteHeadline ?? '—' }}
                </span>
              </div>
              <dl class="mt-2.5 space-y-1.5 text-xs">
                <div v-if="timing.edge_to_origin_ms != null" class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.edgeToOrigin') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.edge_to_origin_ms) }}</dd>
                </div>
                <div v-if="timing.client_rtt_ms != null" class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.clientRtt') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.client_rtt_ms) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.clientBodyRead') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.client_body_read_ms) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.siteToClient') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.site_to_client_ms) }}</dd>
                </div>
                <div v-if="timing.request_bytes != null || timing.response_bytes != null" class="flex items-center justify-between gap-2 border-t border-sky-200/60 pt-1.5 dark:border-sky-800/50">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.transferSize') }}</dt>
                  <dd class="font-mono text-[11px] font-medium tabular-nums text-gray-700 dark:text-gray-300">
                    ↑ {{ formatBytes(timing.request_bytes) }} / ↓ {{ formatBytes(timing.response_bytes) }}
                  </dd>
                </div>
              </dl>
            </div>

            <!-- Site Internal Dispatch -->
            <div class="rounded-lg bg-violet-50/60 p-3.5 ring-1 ring-inset ring-violet-200/70 dark:bg-violet-900/15 dark:ring-violet-700/40" data-testid="usage-detail-site-dispatch">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-violet-800 dark:text-violet-300">
                  {{ t('usage.detail.siteDispatchTitle') }}
                </span>
                <span class="font-mono text-sm font-bold tabular-nums text-violet-900 dark:text-violet-200">
                  {{ formatMs(dispatchMs) }}
                </span>
              </div>
              <dl class="mt-2.5 space-y-1.5 text-xs">
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.siteDispatchHint') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(dispatchMs) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.latencyFirstToken') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(serverFirstTokenMs) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.latencyDuration') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(serverDurationMs) }}</dd>
                </div>
              </dl>
            </div>

            <!-- Site <-> Upstream -->
            <div class="rounded-lg bg-emerald-50/60 p-3.5 ring-1 ring-inset ring-emerald-200/70 dark:bg-emerald-900/15 dark:ring-emerald-700/40" data-testid="usage-detail-site-to-upstream">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-emerald-800 dark:text-emerald-300">
                  {{ t('usage.detail.siteToUpstreamTitle') }}
                </span>
                <span class="font-mono text-sm font-bold tabular-nums text-emerald-900 dark:text-emerald-200">
                  {{ siteToUpstreamHeadline ?? '—' }}
                </span>
              </div>
              <dl class="mt-2.5 space-y-1.5 text-xs">
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.upstreamConnect') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">
                    {{ formatMs(timing.upstream_connect_ms) }}
                    <span v-if="connectBreakdown" class="ml-1 text-[10px] text-gray-500 dark:text-gray-400">({{ connectBreakdown }})</span>
                  </dd>
                </div>
                <div v-if="timing.upstream_write_ms != null" class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.upstreamWrite') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.upstream_write_ms) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.upstreamTtfb') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.upstream_ttfb_ms) }}</dd>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.upstreamTotal') }}</dt>
                  <dd class="font-mono font-medium tabular-nums text-gray-900 dark:text-gray-100">{{ formatMs(timing.upstream_duration_ms) }}</dd>
                </div>
              </dl>
            </div>
          </div>

          <!-- Stacked Waterfall Distribution Bar -->
          <div v-if="waterfallSegments.length > 0" class="mt-4" data-testid="usage-detail-waterfall">
            <div class="flex h-3 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
              <div
                v-for="seg in waterfallSegments"
                :key="seg.key"
                class="usage-detail-bar-seg h-full transition-all"
                :class="seg.barClass"
                :style="{ width: `${seg.pct}%` }"
                :title="`${seg.label}: ${formatMs(seg.ms)} (${seg.pct.toFixed(1)}%)`"
              />
            </div>
            <div class="mt-2 flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-gray-600 dark:text-gray-300">
              <div v-for="seg in waterfallSegments" :key="seg.key" class="inline-flex items-center gap-1.5">
                <span class="usage-detail-bar-seg h-2.5 w-2.5 rounded-full" :class="seg.barClass" aria-hidden="true" />
                <span>{{ seg.label }}</span>
                <span class="font-mono font-medium tabular-nums text-gray-900 dark:text-white">{{ formatMs(seg.ms) }}</span>
              </div>
            </div>
          </div>
        </template>

        <div
          v-else
          data-testid="usage-detail-legacy-notice"
          class="rounded-lg border border-dashed border-gray-200 bg-gray-50 px-3.5 py-3 text-xs text-gray-500 dark:border-dark-600 dark:bg-dark-900/60 dark:text-gray-400"
        >
          {{ t('usage.detail.legacyNoTimingHint') }}
        </div>
      </div>

      <!-- 3. Request Metadata, Tokens & Cost -->
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('usage.model') }}</div>
          <div class="mt-1 break-all font-mono text-xs font-semibold text-gray-900 dark:text-white">
            <template v-if="record.model_mapping_chain && record.model_mapping_chain.includes('→')">
              {{ record.model_mapping_chain }}
            </template>
            <template v-else-if="record.upstream_model && record.upstream_model !== record.model">
              {{ record.model }} → {{ record.upstream_model }}
            </template>
            <template v-else>
              {{ record.model || '—' }}
            </template>
          </div>
          <div v-if="record.upstream_response_model" class="mt-1 break-all font-mono text-[11px] text-gray-500 dark:text-gray-400">
            {{ t('usage.upstreamResponseModel') }}: {{ record.upstream_response_model }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('usage.tokens') }}</div>
          <div class="mt-1 flex flex-wrap gap-x-3 gap-y-1 font-mono text-xs tabular-nums text-gray-900 dark:text-white">
            <span>{{ t('usage.in') }} {{ (record.input_tokens ?? 0).toLocaleString() }}</span>
            <span>{{ t('usage.out') }} {{ (record.output_tokens ?? 0).toLocaleString() }}</span>
            <span v-if="(record.cache_read_tokens ?? 0) > 0" class="text-sky-600 dark:text-sky-400">
              {{ t('usage.cacheRead') }} {{ record.cache_read_tokens.toLocaleString() }}
            </span>
            <span v-if="(record.cache_creation_tokens ?? 0) > 0" class="text-amber-600 dark:text-amber-400">
              {{ t('usage.cacheWrite') }} {{ record.cache_creation_tokens.toLocaleString() }}
            </span>
          </div>
          <div v-if="cacheRateText" class="mt-1 text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
            {{ t('usage.latencyCacheRate') }}: {{ cacheRateText }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('usage.cost') }}</div>
          <div class="mt-1 flex flex-wrap items-baseline gap-x-3 gap-y-1 font-mono text-xs tabular-nums">
            <span class="font-semibold text-green-600 dark:text-green-400">
              ${{ (record.actual_cost ?? 0).toFixed(6) }}
            </span>
            <span class="text-gray-500 dark:text-gray-400">
              {{ formatMultiplier(record.rate_multiplier ?? 1) }}x
            </span>
            <span v-if="showAccountBilling && record.account_rate_multiplier != null" class="text-orange-500 dark:text-orange-400">
              A ${{ accountBilled.toFixed(6) }}
            </span>
          </div>
          <div class="mt-1 text-[11px] text-gray-500 dark:text-gray-400">
            {{ formatDateTime(record.created_at) }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('admin.usage.requestId') }}</div>
          <div class="mt-1 flex items-center gap-1.5">
            <span class="min-w-0 flex-1 break-all font-mono text-xs text-gray-900 dark:text-white">{{ record.request_id || '—' }}</span>
            <button
              v-if="record.request_id"
              type="button"
              class="shrink-0 rounded p-1 text-gray-400 hover:bg-gray-200/70 hover:text-gray-700 dark:hover:bg-dark-700 dark:hover:text-gray-200"
              :title="t('keys.copyToClipboard')"
              @click="copyText(record.request_id)"
            >
              <Icon :name="copiedText === record.request_id ? 'check' : 'copy'" size="xs" />
            </button>
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('admin.usage.upstreamRequestId') }}</div>
          <div class="mt-1 flex items-center gap-1.5">
            <span class="min-w-0 flex-1 break-all font-mono text-xs text-gray-900 dark:text-white">{{ record.upstream_request_id || '—' }}</span>
            <button
              v-if="record.upstream_request_id"
              type="button"
              class="shrink-0 rounded p-1 text-gray-400 hover:bg-gray-200/70 hover:text-gray-700 dark:hover:bg-dark-700 dark:hover:text-gray-200"
              :title="t('keys.copyToClipboard')"
              @click="copyText(record.upstream_request_id)"
            >
              <Icon :name="copiedText === record.upstream_request_id ? 'check' : 'copy'" size="xs" />
            </button>
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">{{ t('usage.userAgent') }}</div>
          <div class="mt-1 break-all font-mono text-xs text-gray-700 dark:text-gray-300">
            {{ record.user_agent || '—' }}
          </div>
        </div>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import { formatMultiplier } from '@/utils/formatters'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import { formatUsageOutputTps } from '@/utils/usageTps'
import { formatUsageCacheRate } from '@/utils/usageCacheRate'
import type { AdminUsageLog } from '@/types'

const props = withDefaults(defineProps<{
  show: boolean
  record: AdminUsageLog | null
  showAccountBilling?: boolean
}>(), {
  showAccountBilling: true
})

defineEmits<{
  close: []
}>()

const { t } = useI18n()
const appStore = useAppStore()
const copiedText = ref<string | null>(null)

const timing = computed(() => props.record?.transport_timing ?? null)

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

const dispatchMs = computed(() => {
  if (timing.value?.site_dispatch_ms != null) return timing.value.site_dispatch_ms
  if (props.record?.queue_wait_ms != null) return props.record.queue_wait_ms
  return null
})

const clientToSiteTotalMs = computed<number | null>(() => {
  if (!timing.value) return null
  const edge = timing.value.edge_to_origin_ms
  const read = timing.value.client_body_read_ms
  if (edge == null && read == null) return null
  return (edge ?? 0) + (read ?? 0)
})

const clientToSiteHeadline = computed(() =>
  clientToSiteTotalMs.value != null ? formatMs(clientToSiteTotalMs.value) : null
)

const siteToUpstreamHeadline = computed(() =>
  timing.value?.upstream_duration_ms != null ? formatMs(timing.value.upstream_duration_ms) : null
)

const connectBreakdown = computed(() => {
  if (!timing.value) return ''
  const parts: string[] = []
  if (timing.value.upstream_dns_ms != null) parts.push(`DNS ${formatMs(timing.value.upstream_dns_ms)}`)
  if (timing.value.upstream_tcp_ms != null) parts.push(`TCP ${formatMs(timing.value.upstream_tcp_ms)}`)
  if (timing.value.upstream_tls_ms != null) parts.push(`TLS ${formatMs(timing.value.upstream_tls_ms)}`)
  return parts.join(' · ')
})

const waterfallSegments = computed(() => {
  if (!timing.value) return []
  const clientMs = clientToSiteTotalMs.value ?? 0
  const siteMs = dispatchMs.value ?? 0
  const connectMs = timing.value.upstream_connect_ms ?? 0
  const ttfbWaitMs = (timing.value.upstream_write_ms ?? 0) + (timing.value.upstream_ttfb_ms ?? 0)
  const upstreamTotal = timing.value.upstream_duration_ms ?? 0
  const streamRestMs = Math.max(0, upstreamTotal - connectMs - ttfbWaitMs)
  const backMs = timing.value.site_to_client_ms ?? 0

  const raw = [
    { key: 'client', label: t('usage.detail.segClientToSite'), ms: clientMs, barClass: 'bg-sky-500' },
    { key: 'dispatch', label: t('usage.detail.segSiteDispatch'), ms: siteMs, barClass: 'bg-violet-500' },
    { key: 'connect', label: t('usage.detail.segUpstreamConnect'), ms: connectMs, barClass: 'bg-amber-500' },
    { key: 'ttfb', label: t('usage.detail.segUpstreamTtfb'), ms: ttfbWaitMs, barClass: 'bg-emerald-500' },
    { key: 'transfer', label: t('usage.detail.segUpstreamTransfer'), ms: streamRestMs + backMs, barClass: 'bg-teal-500' }
  ].filter((item) => item.ms > 0)

  const total = raw.reduce((sum, item) => sum + item.ms, 0)
  if (total <= 0) return []
  return raw.map((item) => ({
    ...item,
    pct: Math.max(2, (item.ms / total) * 100)
  }))
})

const tpsText = computed(() => (props.record ? formatUsageOutputTps(props.record) : null))
const cacheRateText = computed(() => (props.record ? formatUsageCacheRate(props.record) : null))

const accountBilled = computed(() => {
  const row = props.record
  if (!row) return 0
  const base = row.account_stats_cost != null ? row.account_stats_cost : (row.total_cost ?? 0)
  const res = base * (row.account_rate_multiplier ?? 1)
  return Number.isNaN(res) ? 0 : res
})

const requestTypeLabel = computed(() => {
  if (!props.record) return ''
  const requestType = resolveUsageRequestType(props.record)
  if (requestType === 'cyber') return t('usage.cyber')
  if (requestType === 'live') return t('usage.live')
  if (requestType === 'ws_v2') return t('usage.ws')
  if (requestType === 'stream') return t('usage.stream')
  if (requestType === 'sync') return t('usage.sync')
  return t('usage.unknown')
})

const requestTypeBadgeClass = computed(() => {
  if (!props.record) return ''
  const requestType = resolveUsageRequestType(props.record)
  if (requestType === 'cyber') return 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200'
  if (requestType === 'live') return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900 dark:text-emerald-200'
  if (requestType === 'ws_v2') return 'bg-violet-100 text-violet-800 dark:bg-violet-900 dark:text-violet-200'
  if (requestType === 'stream') return 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200'
  if (requestType === 'sync') return 'bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200'
  return 'bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200'
})

function formatMs(ms: number | null | undefined): string {
  if (ms == null) return '—'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(2)}s`
  const sec = Math.round(ms / 1000)
  return `${Math.floor(sec / 60)}m ${sec % 60}s`
}

function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

async function copyText(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copiedText.value = value
    appStore.showSuccess(t('keys.copied'))
    window.setTimeout(() => {
      if (copiedText.value === value) copiedText.value = null
    }, 2000)
  } catch {
    appStore.showError(t('common.copyFailed'))
  }
}
</script>

<style>
.usage-detail-bar-seg {
  forced-color-adjust: none;
}
</style>
