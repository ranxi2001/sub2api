<template>
  <div
    class="ud-charts grid grid-cols-1 border-b border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900 lg:grid-cols-[1.58fr_1fr]"
    data-testid="usage-detail-waterfall"
  >
    <!-- Left Main Chart Pane: Architectural Log-Scale Column Bar Chart / Staggered Waterfall -->
    <div class="flex min-w-0 flex-col gap-3.5 px-5 py-4 sm:px-6">
      <div class="flex flex-wrap items-start justify-between gap-2.5">
        <div class="min-w-0">
          <h4 class="text-sm font-bold tracking-tight text-gray-900 dark:text-white">
            {{ leftMode === 'bar' ? t('usage.detail.chartsTitle') : t('usage.detail.waterfallChartTitle') }}
          </h4>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            {{ leftMode === 'bar' ? t('usage.detail.barChartDesc') : t('usage.detail.waterfallChartDesc') }}
          </p>
        </div>
        <div class="inline-flex shrink-0 rounded-lg border border-gray-200 bg-gray-50 p-0.5 dark:border-dark-700 dark:bg-dark-800" role="tablist">
          <button
            type="button"
            role="tab"
            :aria-selected="leftMode === 'bar'"
            data-testid="usage-detail-tab-bar"
            class="rounded-md px-2.5 py-1 text-[11px] font-semibold transition-colors"
            :class="leftMode === 'bar' ? 'bg-white text-gray-900 shadow-xs dark:bg-dark-700 dark:text-white' : 'text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            @click="leftMode = 'bar'"
          >
            {{ t('usage.detail.barViewTab') }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="leftMode === 'waterfall'"
            data-testid="usage-detail-tab-waterfall"
            class="rounded-md px-2.5 py-1 text-[11px] font-semibold transition-colors"
            :class="leftMode === 'waterfall' ? 'bg-white text-gray-900 shadow-xs dark:bg-dark-700 dark:text-white' : 'text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            @click="leftMode = 'waterfall'"
          >
            {{ t('usage.detail.waterfallViewTab') }}
          </button>
        </div>
      </div>

      <!-- Mode 1: Log-Scale Column Bar Chart -->
      <div v-if="leftMode === 'bar'" data-testid="usage-detail-barchart">
        <svg viewBox="0 0 600 256" class="ud-svg-color block h-[248px] w-full" role="img" :aria-label="t('usage.detail.chartsTitle')">
          <defs>
            <pattern :id="hatchPatternId" width="6" height="6" patternTransform="rotate(45 0 0)" patternUnits="userSpaceOnUse">
              <line x1="0" y1="0" x2="0" y2="6" stroke="var(--ud-bar-2)" stroke-width="2" />
            </pattern>
          </defs>
          <g>
            <line
              v-for="tick in barLayout.yTicks"
              :key="tick.label"
              x1="44"
              :y1="tick.y"
              x2="590"
              :y2="tick.y"
              :stroke="tick.ms === 0 ? 'var(--ud-hairline)' : 'var(--ud-hairline-soft)'"
              stroke-width="1"
            />
            <text
              v-for="tick in barLayout.yTicks"
              :key="`lbl-${tick.label}`"
              x="38"
              :y="tick.y + 3.5"
              text-anchor="end"
              font-size="10"
              fill="var(--ud-ink-muted)"
              class="font-mono tabular-nums"
            >
              {{ tick.label }}
            </text>
          </g>
          <line v-for="divX in barLayout.dividers" :key="divX" :x1="divX" y1="16" :x2="divX" y2="188" stroke="var(--ud-hairline)" stroke-dasharray="2 3" stroke-width="1" />
          <g
            v-for="bar in barLayout.columns"
            :key="bar.key"
            class="cursor-pointer transition-opacity duration-150"
            :opacity="hoveredGroup && hoveredGroup !== bar.groupKey ? 0.35 : 1"
            @mouseenter="hoveredGroup = bar.groupKey"
            @mouseleave="hoveredGroup = null"
          >
            <title>{{ bar.fullLabel }}: {{ formatTransportMs(bar.ms) }} ({{ bar.pct.toFixed(1) }}%){{ bar.extraHint ? ` · ${bar.extraHint}` : '' }}</title>
            <rect v-if="bar.hatched" :x="bar.x" y="180" :width="bar.width" height="8" rx="2" :fill="`url(#${hatchPatternId})`" stroke="var(--ud-bar-2)" stroke-width="1" />
            <path v-else :d="roundedTopRectPath(bar.x, bar.y, bar.width, Math.max(6, 188 - bar.y), 4)" :fill="bar.fill" />
            <text :x="bar.cx" :y="bar.hatched ? 173 : bar.y - 7" text-anchor="middle" :font-size="bar.isBottleneck ? 11.5 : 10.5" :font-weight="bar.isBottleneck ? 800 : 700" :fill="bar.valueFill" class="font-mono tabular-nums">
              {{ bar.hatched ? t('usage.detail.connectReusedZero') : formatTransportMs(bar.ms) }}
            </text>
            <text :x="bar.cx" y="206" text-anchor="middle" font-size="10.5" :font-weight="bar.isBottleneck ? 700 : 500" :fill="bar.isBottleneck ? 'var(--ud-accent-strong)' : 'var(--ud-ink-sub)'">
              {{ bar.shortLabel }}
            </text>
          </g>
          <g v-for="bracket in barLayout.brackets" :key="bracket.key">
            <path :d="`M${bracket.x1} 220 v5 h${bracket.x2 - bracket.x1} v-5`" fill="none" :stroke="bracket.accent ? 'var(--ud-accent-strong)' : 'var(--ud-hairline)'" stroke-width="1.2" />
            <text :x="(bracket.x1 + bracket.x2) / 2" y="242" text-anchor="middle" font-size="10.5" font-weight="600" :fill="bracket.accent ? 'var(--ud-accent-text)' : 'var(--ud-ink-sub)'" class="font-mono tabular-nums">
              {{ bracket.label }}
            </text>
          </g>
        </svg>
      </div>

      <!-- Mode 2: Staggered Network Timing Gantt Waterfall -->
      <div v-else class="flex flex-1 flex-col justify-between" data-testid="usage-detail-gantt">
        <div>
          <div class="grid grid-cols-[118px_minmax(0,1fr)_96px] items-center gap-2.5 pb-1.5 font-mono text-[10px] tabular-nums text-gray-400 dark:text-gray-500 sm:grid-cols-[132px_minmax(0,1fr)_100px]">
            <span class="truncate">{{ t('usage.detail.timingSection') }}</span>
            <div class="flex justify-between">
              <span v-for="tick in waterfallLayout.axisTicks" :key="tick.pct">{{ tick.label }}</span>
            </div>
            <span class="text-right">{{ t('usage.duration') }} / %</span>
          </div>
          <div class="relative space-y-1 pt-0.5">
            <div class="pointer-events-none absolute inset-y-0 left-[128px] right-[106px] sm:left-[142px] sm:right-[110px]" aria-hidden="true">
              <div v-for="pct in [0, 25, 50, 75, 100]" :key="pct" class="absolute inset-y-0 border-l border-dashed border-gray-200 dark:border-dark-700" :style="{ left: `${pct}%` }" />
              <div v-if="waterfallLayout.ttftMarkerPct != null" class="absolute inset-y-0 z-10 border-l-2 border-dashed border-primary-600/80 dark:border-primary-400/80" :style="{ left: `${waterfallLayout.ttftMarkerPct}%` }" />
            </div>
            <div
              v-for="row in waterfallLayout.rows"
              :key="row.key"
              class="relative grid grid-cols-[118px_minmax(0,1fr)_96px] items-center gap-2.5 rounded-md py-1 transition-colors sm:grid-cols-[132px_minmax(0,1fr)_100px]"
              :class="hoveredGroup === row.groupKey ? 'bg-gray-100/90 dark:bg-dark-800' : 'hover:bg-gray-50 dark:hover:bg-dark-800/60'"
              :title="`${row.label}: +${formatTransportMs(row.startMs)} → +${formatTransportMs(row.startMs + row.ms)} (${formatTransportMs(row.ms)}, ${row.pct.toFixed(1)}%)`"
              @mouseenter="hoveredGroup = row.groupKey"
              @mouseleave="hoveredGroup = null"
            >
              <div class="flex min-w-0 items-center gap-2 pl-1">
                <span class="ud-svg-color h-2 w-2 shrink-0 rounded-xs" :style="{ backgroundColor: row.color }" aria-hidden="true" />
                <span class="truncate text-xs font-medium text-gray-700 dark:text-gray-200">{{ row.label }}</span>
              </div>
              <div class="relative flex h-4 items-center rounded bg-gray-100/90 dark:bg-dark-800">
                <div class="ud-svg-color absolute top-0.5 bottom-0.5 rounded-[3px]" :style="{ left: `${row.leftPct}%`, width: `${row.widthPct}%`, minWidth: '6px', backgroundColor: row.color }" />
                <span v-if="row.inlineNote" class="pointer-events-none absolute whitespace-nowrap font-mono text-[10px] font-medium text-gray-500 dark:text-gray-400" :style="{ left: `calc(${Math.min(56, row.leftPct + row.widthPct)}% + 10px)` }">
                  {{ row.inlineNote }}
                </span>
              </div>
              <div class="flex items-baseline justify-end gap-1.5 pr-1 font-mono text-xs tabular-nums">
                <span class="font-semibold text-gray-900 dark:text-white">{{ formatTransportMs(row.ms) }}</span>
                <span class="w-10 text-right text-[10px] text-gray-400 dark:text-gray-500">{{ row.pct.toFixed(1) }}%</span>
              </div>
            </div>
          </div>
        </div>
        <div v-if="waterfallLayout.ttftMarkerPct != null && serverFirstTokenMs != null" class="mt-2.5 flex items-center justify-end gap-1.5 font-mono text-[11px] font-semibold text-primary-700 dark:text-primary-300">
          <span class="inline-block h-2.5 w-0.5 bg-primary-600 dark:bg-primary-400" aria-hidden="true" />
          {{ t('usage.detail.ttftLineLabel', { time: formatTransportMs(serverFirstTokenMs) }) }}
        </div>
      </div>

      <!-- Compact Telemetry Footnote -->
      <div class="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 pt-2.5 font-mono text-[11px] text-gray-500 dark:border-dark-800 dark:text-gray-400" data-testid="usage-detail-site-to-upstream">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span>{{ t('usage.detail.upstreamTotal') }} <strong class="font-semibold text-gray-900 dark:text-white">{{ formatTransportMs(timing.upstream_duration_ms) }}</strong></span>
          <span v-if="connectBreakdown" class="text-gray-600 dark:text-gray-300">{{ connectBreakdown }}</span>
        </div>
        <span v-if="timing.client_rtt_ms != null">{{ t('usage.detail.clientRtt') }} <strong class="font-semibold text-gray-900 dark:text-white">{{ formatTransportMs(timing.client_rtt_ms) }}</strong></span>
      </div>
    </div>

    <!-- Right Companion Chart Pane: Precision Ring + Hairline Breakdown + Token Strip -->
    <div class="flex min-w-0 flex-col justify-between gap-3.5 border-t border-gray-200 px-5 py-4 dark:border-dark-700 sm:px-6 lg:border-l lg:border-t-0" data-testid="usage-detail-donut">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div class="min-w-0">
          <h4 class="text-sm font-bold tracking-tight text-gray-900 dark:text-white">
            {{ rightMode === 'share' ? t('usage.detail.shareChartTitle') : t('usage.detail.tokenTab') }}
          </h4>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            {{ rightMode === 'share' ? t('usage.detail.shareChartDesc') : t('usage.detail.tokenChartDesc') }}
          </p>
        </div>
        <div class="inline-flex shrink-0 rounded-lg border border-gray-200 bg-gray-50 p-0.5 dark:border-dark-700 dark:bg-dark-800" role="tablist">
          <button
            type="button"
            role="tab"
            :aria-selected="rightMode === 'share'"
            data-testid="usage-detail-tab-share"
            class="rounded-md px-2.5 py-1 text-[11px] font-semibold transition-colors"
            :class="rightMode === 'share' ? 'bg-white text-gray-900 shadow-xs dark:bg-dark-700 dark:text-white' : 'text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            @click="rightMode = 'share'"
          >
            {{ t('usage.detail.shareTab') }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="rightMode === 'tokens'"
            data-testid="usage-detail-tab-tokens"
            class="rounded-md px-2.5 py-1 text-[11px] font-semibold transition-colors"
            :class="rightMode === 'tokens' ? 'bg-white text-gray-900 shadow-xs dark:bg-dark-700 dark:text-white' : 'text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            @click="rightMode = 'tokens'"
          >
            {{ t('usage.detail.tokenTab') }}
          </button>
        </div>
      </div>

      <div class="flex flex-col items-center gap-4 sm:flex-row">
        <div class="relative h-[142px] w-[142px] shrink-0">
          <svg viewBox="0 0 180 180" class="ud-svg-color block h-full w-full -rotate-90" role="img" :aria-label="rightMode === 'share' ? t('usage.detail.shareChartTitle') : t('usage.detail.tokenTab')">
            <circle cx="90" cy="90" :r="DONUT_RADIUS" fill="none" stroke="var(--ud-track)" :stroke-width="DONUT_STROKE" />
            <circle
              v-for="arc in activeDonutArcs"
              :key="arc.key"
              cx="90"
              cy="90"
              :r="DONUT_RADIUS"
              fill="none"
              :stroke="arc.color"
              :stroke-width="hoveredGroup === arc.key && rightMode === 'share' ? DONUT_STROKE + 3 : DONUT_STROKE"
              :stroke-dasharray="`${arc.dashLength} ${DONUT_CIRCUMFERENCE}`"
              :stroke-dashoffset="-arc.dashOffset"
              class="cursor-pointer transition-all duration-150"
              :opacity="hoveredGroup && rightMode === 'share' && hoveredGroup !== arc.key ? 0.35 : 1"
              @mouseenter="rightMode === 'share' && (hoveredGroup = arc.key)"
              @mouseleave="hoveredGroup = null"
            >
              <title>{{ arc.label }}: {{ arc.formatted }} ({{ arc.pct.toFixed(1) }}%)</title>
            </circle>
          </svg>
          <div class="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-5 text-center">
            <span class="max-w-[84px] truncate text-[10px] font-medium text-gray-500 dark:text-gray-400">{{ activeDonutCenter.title }}</span>
            <span class="mt-0.5 font-mono text-xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">{{ activeDonutCenter.value }}</span>
            <span class="mt-0.5 max-w-[90px] truncate font-mono text-[10.5px] font-semibold tabular-nums text-primary-700 dark:text-primary-300">{{ activeDonutCenter.sub }}</span>
          </div>
        </div>

        <dl class="w-full min-w-0 flex-1 divide-y divide-gray-100 text-xs dark:divide-dark-800">
          <div
            v-for="item in activeDonutItems"
            :key="item.key"
            class="flex items-center justify-between gap-2 py-1.5 transition-colors"
            :class="rightMode === 'share' ? 'cursor-pointer hover:text-gray-900 dark:hover:text-white' : ''"
            @mouseenter="rightMode === 'share' && (hoveredGroup = item.key)"
            @mouseleave="hoveredGroup = null"
          >
            <dt class="flex min-w-0 items-center gap-2 text-gray-600 dark:text-gray-300">
              <span class="ud-svg-color h-2 w-2 shrink-0 rounded-[2px]" :style="{ backgroundColor: item.color }" aria-hidden="true" />
              <span class="truncate">{{ item.label }}</span>
            </dt>
            <dd class="flex shrink-0 items-baseline gap-2 font-mono tabular-nums">
              <strong class="font-bold text-gray-900 dark:text-white">{{ item.formatted }}</strong>
              <span class="w-10 text-right text-[11px] text-gray-400 dark:text-gray-500">{{ item.pct.toFixed(1) }}%</span>
            </dd>
          </div>
        </dl>
      </div>

      <div class="mt-auto border-t border-gray-200 pt-3 dark:border-dark-700">
        <div class="flex items-baseline justify-between gap-2 text-xs">
          <span class="font-semibold text-gray-700 dark:text-gray-200">
            {{ t('usage.detail.tokenTab') }} <span class="ml-1 font-mono font-normal text-gray-400 dark:text-gray-500">· {{ totalTokens.toLocaleString() }}</span>
          </span>
          <span v-if="cacheRateText" class="font-mono font-bold tabular-nums text-primary-700 dark:text-primary-300">
            {{ t('usage.latencyCacheRate') }} {{ cacheRateText }}
          </span>
        </div>
        <div v-if="tokenSlices.length > 0" class="my-2 flex h-1.5 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-800">
          <span v-for="slice in tokenSlices" :key="slice.key" class="ud-svg-color h-full" :style="{ width: `${Math.max(2, slice.pct)}%`, backgroundColor: slice.color }" :title="`${slice.label}: ${slice.formatted}`" />
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
          <span>
            {{ t('usage.in') }} {{ (record.input_tokens ?? 0).toLocaleString() }} · {{ t('usage.out') }} {{ (record.output_tokens ?? 0).toLocaleString() }}
            <template v-if="(record.cache_read_tokens ?? 0) > 0"> · {{ t('usage.cacheRead') }} {{ formatCompactTokens(record.cache_read_tokens) }}</template>
          </span>
          <span v-if="timing.request_bytes != null || timing.response_bytes != null">↑ {{ formatTransportBytes(timing.request_bytes) }} / ↓ {{ formatTransportBytes(timing.response_bytes) }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminUsageLog, UsageTransportTiming } from '@/types'
import {
  buildBarChartLayout,
  buildConnectBreakdown,
  buildDonutArcs,
  buildLatencyDonutItems,
  buildTokenDonutItems,
  buildWaterfallLayout,
  computeTimingPhases,
  formatCompactTokens,
  formatTransportBytes,
  formatTransportMs,
  roundedTopRectPath,
  type UsageTimingLabels
} from './usageTimingModel'

const props = defineProps<{
  record: AdminUsageLog
  timing: UsageTransportTiming
  dispatchMs: number | null
  serverFirstTokenMs: number | null
  serverDurationMs: number | null
  cacheRateText: string | null
}>()

const { t } = useI18n()
const leftMode = ref<'bar' | 'waterfall'>('bar')
const rightMode = ref<'share' | 'tokens'>('share')
const hoveredGroup = ref<string | null>(null)
const hatchPatternId = `ud-hatch-${Math.random().toString(36).slice(2, 8)}`
const DONUT_RADIUS = 72
const DONUT_STROKE = 14
const DONUT_CIRCUMFERENCE = 2 * Math.PI * DONUT_RADIUS

const labels = computed<UsageTimingLabels>(() => ({
  edgeShort: t('usage.detail.phaseEdgeShort'),
  edgeFull: t('usage.detail.edgeToOrigin'),
  readShort: t('usage.detail.phaseReadShort'),
  readFull: t('usage.detail.clientBodyRead'),
  dispatchShort: t('usage.detail.phaseDispatchShort'),
  dispatchFull: t('usage.detail.siteDispatchTitle'),
  connectShort: t('usage.detail.phaseConnectShort'),
  connectFull: t('usage.detail.upstreamConnect'),
  writeFull: t('usage.detail.upstreamWrite'),
  ttfbShort: t('usage.detail.phaseTtfbShort'),
  ttfbFull: t('usage.detail.upstreamTtfb'),
  stream: t('usage.detail.phaseStreamGenerate'),
  writebackShort: t('usage.detail.phaseWritebackShort'),
  writebackFull: t('usage.detail.siteToClient'),
  clientToSite: t('usage.detail.clientToSiteTitle'),
  segClientToSite: t('usage.detail.segClientToSite'),
  siteDispatchShort: t('usage.detail.siteDispatchShort'),
  connectionReused: t('usage.detail.connectionReused'),
  upstreamBracket: (time, pct) => t('usage.detail.upstreamGroupBracket', { time, pct }),
  tokenIn: t('usage.in'),
  tokenOut: t('usage.out'),
  tokenCacheRead: t('usage.cacheRead'),
  tokenCacheWrite: t('usage.cacheWrite')
}))

const phases = computed(() => computeTimingPhases(props.timing, props.dispatchMs, props.serverDurationMs))
const connectBreakdown = computed(() => buildConnectBreakdown(props.timing))
const barLayout = computed(() => buildBarChartLayout(props.timing, phases.value, props.dispatchMs, labels.value))
const waterfallLayout = computed(() => buildWaterfallLayout(props.timing, phases.value, props.dispatchMs, props.serverFirstTokenMs, labels.value))
const latencyItems = computed(() => buildLatencyDonutItems(phases.value, labels.value))
const tokenSlices = computed(() => buildTokenDonutItems(props.record, labels.value))
const totalTokens = computed(() => (props.record.input_tokens ?? 0) + (props.record.output_tokens ?? 0) + (props.record.cache_read_tokens ?? 0) + (props.record.cache_creation_tokens ?? 0))
const activeDonutItems = computed(() => (rightMode.value === 'share' ? latencyItems.value : tokenSlices.value))
const activeDonutArcs = computed(() => buildDonutArcs(activeDonutItems.value, DONUT_RADIUS))

const activeDonutCenter = computed(() => {
  if (rightMode.value === 'tokens') {
    return { title: t('usage.detail.totalTokensShort'), value: formatCompactTokens(totalTokens.value), sub: props.cacheRateText ? `${t('usage.latencyCacheRate')} ${props.cacheRateText}` : '100%' }
  }
  if (hoveredGroup.value) {
    const hit = latencyItems.value.find((i) => i.key === hoveredGroup.value)
    if (hit) return { title: hit.label, value: hit.formatted, sub: `${hit.pct.toFixed(1)}%` }
  }
  const top = latencyItems.value[0]
  return { title: t('usage.detail.totalLabel'), value: formatTransportMs(props.serverDurationMs ?? phases.value.timelineTotal), sub: top ? t('usage.detail.dominantShort', { pct: top.pct.toFixed(1) }) : '100%' }
})
</script>

<style>
.ud-charts {
  --ud-accent-strong: rgb(var(--c-primary-600, 15 118 110));
  --ud-accent-soft: rgb(var(--c-primary-300, 94 234 212));
  --ud-accent-text: rgb(var(--c-primary-700, 17 94 89));
  --ud-bar-1: rgb(var(--c-neutral-300, 212 212 216));
  --ud-bar-2: rgb(var(--c-neutral-400, 161 161 170));
  --ud-bar-3: rgb(var(--c-neutral-500, 113 113 122));
  --ud-track: rgb(var(--c-neutral-100, 244 244 245));
  --ud-hairline: rgb(var(--c-neutral-200, 228 228 231));
  --ud-hairline-soft: rgb(var(--c-neutral-100, 244 244 245));
  --ud-ink-sub: rgb(var(--c-neutral-600, 82 82 91));
  --ud-ink-muted: rgb(var(--c-neutral-400, 161 161 170));
}
.dark .ud-charts {
  --ud-accent-strong: rgb(var(--c-primary-400, 45 212 191));
  --ud-accent-soft: rgb(var(--c-primary-700, 17 94 89));
  --ud-accent-text: rgb(var(--c-primary-300, 153 246 228));
  --ud-bar-1: rgb(var(--c-neutral-700, 63 63 70));
  --ud-bar-2: rgb(var(--c-neutral-600, 82 82 91));
  --ud-bar-3: rgb(var(--c-neutral-500, 113 113 122));
  --ud-track: rgb(var(--c-neutral-800, 39 39 42));
  --ud-hairline: rgb(var(--c-neutral-800, 39 39 42));
  --ud-hairline-soft: rgb(var(--c-neutral-800, 39 39 42) / 0.55);
  --ud-ink-sub: rgb(var(--c-neutral-400, 161 161 170));
  --ud-ink-muted: rgb(var(--c-neutral-500, 113 113 122));
}
.ud-svg-color { forced-color-adjust: none; }
</style>
