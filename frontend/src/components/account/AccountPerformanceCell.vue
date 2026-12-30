<template>
  <div class="sm:min-w-[300px] max-sm:whitespace-normal max-sm:[overflow-wrap:anywhere] text-xs" :title="t('accountPerformance.semantics', { minutes: windowMinutes })">
    <div v-for="line in lines" :key="line.key" :data-metric="line.key" class="flex justify-between sm:gap-3 max-sm:flex-col max-sm:items-end py-0.5">
      <span class="inline-flex items-center max-sm:flex-wrap max-sm:justify-end text-gray-500 dark:text-gray-400">
        {{ line.label }}
        <template v-if="line.key === 'cache'">
          <NewFeatureBadge v-if="noticeUserId != null" :notice-id="NEW_FEATURE_NOTICES.accountPerformanceDistribution" :user-id="noticeUserId" compact />
          <HelpTooltip :content="cacheTooltip" trigger="click" width-class="w-80">
            <template #trigger><button type="button" data-testid="cache-help" class="rounded px-1 text-gray-400" :aria-label="t('accountPerformance.avgCache')">ⓘ</button></template>
          </HelpTooltip>
        </template>
        <HelpTooltip v-if="'note' in line" :content="line.note" trigger="click" width-class="w-80">
          <template #trigger><button type="button" class="rounded px-1 text-gray-400" :aria-label="line.label">ⓘ</button></template>
        </HelpTooltip>
        <template v-if="line.key === 'upstream'">
          <NewFeatureBadge v-if="noticeUserId != null" :notice-id="NEW_FEATURE_NOTICES.accountUpstreamHTTPErrorRate" :user-id="noticeUserId" compact />
          <HelpTooltip :content="upstreamTooltip" trigger="click" width-class="w-80">
            <template #trigger><button type="button" data-testid="upstream-error-help" class="rounded px-1 text-gray-400" :aria-label="t('accountPerformance.upstreamErrorRate')">ⓘ</button></template>
          </HelpTooltip>
        </template>
      </span>
      <span v-if="'parts' in line && line.parts" class="sm:whitespace-nowrap font-mono tabular-nums">
        <span :class="line.parts[0].color">{{ line.parts[0].text }}</span><span :class="uncollectedClass"> / </span><span :class="line.parts[1].color">{{ line.parts[1].text }}</span>
      </span>
      <span v-else class="sm:whitespace-nowrap font-mono tabular-nums" :class="unavailable ? uncollectedClass : line.color">{{ metricValue(line.key, line.value) }}</span>
    </div>
    <span v-if="!unavailable && metrics?.statistics_updated_at" data-testid="performance-snapshot" class="block text-gray-500" :title="metrics.statistics_updated_at">
      {{ t(metrics.statistics_status === 'stale' ? 'accountPerformance.snapshotRefreshing' : 'accountPerformance.snapshotTime', { time: snapshotTime }) }}
    </span>
    <button v-if="canConfigure" type="button" data-testid="performance-configure" class="mt-1 text-primary-600 hover:underline dark:text-primary-400" @click="emit('configure')">
      {{ metrics?.paused ? t('accountPerformance.paused') : t('accountPerformance.configure') }}
    </button>
    <span v-else-if="metrics?.paused" class="text-amber-600">{{ t('accountPerformance.paused') }}</span>
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { performanceWindowMinutes, type AccountPerformance } from '@/types/accountPerformance'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { firstTokenSeverity, tpsSeverity, cacheRateSeverity, LATENCY_TEXT_CLASSES, type LatencySeverity } from '@/utils/latencyHealth'
import { upstreamErrorRateColorClass } from '@/utils/opsMetricThresholds'
const props = withDefaults(defineProps<{ metrics?: Partial<AccountPerformance>; unavailable?: boolean; canConfigure?: boolean; noticeUserId?: number | null; upstreamWindowMinutes?: number; upstreamErrorThreshold?: number | null }>(), {canConfigure:true})
const emit = defineEmits<{configure: []}>()
const {t}=useI18n()
const windowMinutes = computed(() => performanceWindowMinutes(props.metrics))
const snapshotTime = computed(() => {
 const at = new Date(props.metrics?.statistics_updated_at ?? '')
 return Number.isNaN(at.getTime()) ? '—' : at.toLocaleTimeString()
})
const metricValue = (key: string, value: string) => {
 if (props.unavailable) return t('accountPerformance.unavailable')
 if (key !== 'upstream') {
  if (props.metrics?.statistics_status === 'pending') return t('accountPerformance.preparing')
  if (props.metrics?.statistics_status === 'unavailable') return t('accountPerformance.unavailable')
 }
 return value
}
const uncollectedClass = 'text-gray-500 dark:text-gray-400'
const metricColor = (value: number | null | undefined, classify: (value: number) => LatencySeverity) =>
 value == null || !Number.isFinite(value) || value < 0 ? uncollectedClass : LATENCY_TEXT_CLASSES[classify(value)]
// A collected probe result is either healthy (0%) or contains degradation (>0%),
// matching the quality monitor's healthy/degraded colors.
const degradationColor = (value: number | null | undefined) =>
 value != null && value > 100 ? uncollectedClass : metricColor(value, n => n > 0 ? 'critical' : 'good')
const format=(n: number | null | undefined,unit:string,divisor=1) => n == null || !Number.isFinite(n) ? t('accountPerformance.uncollected') : (n/divisor).toFixed(divisor===1000?2:1)+unit
const upstream = computed(() => props.metrics?.upstream_error)
const upstreamPercent = computed(() => {
 const e = upstream.value
 if (!e || e.source !== 'process_local_http_responses' || !Number.isSafeInteger(e.total) || e.total <= 0 || !Number.isSafeInteger(e.failures) || e.failures < 0 || e.failures > e.total || e.percent == null || !Number.isFinite(e.percent)) return null
 return 100 * e.failures / e.total
})
const upstreamValue = computed(() => upstreamPercent.value == null
 ? t('accountPerformance.uncollected')
 : format(upstreamPercent.value, '%') + ' · ' + t('accountPerformance.localSample'))
const upstreamColor = computed(() => {
 if (upstreamPercent.value == null || props.upstreamErrorThreshold === undefined) return uncollectedClass
 return upstreamErrorRateColorClass(upstreamPercent.value, props.upstreamErrorThreshold)
})
const upstreamTooltip = computed(() => {
 const e = upstream.value
 return t('accountPerformance.upstreamHTTPNote', { minutes: props.upstreamWindowMinutes || windowMinutes.value, failures: e?.failures ?? 0, total: e?.total ?? 0, since: e?.observed_since ?? '—', validity: t(e?.window_complete ? 'accountPerformance.localWindowComplete' : 'accountPerformance.partialHistory') })
})
const valid = (value?: number | null, max = Infinity) =>
 value != null && Number.isFinite(value) && value >= 0 && value <= max ? value : null
const percent = (value?: number | null, samples?: number) =>
 Number.isSafeInteger(samples) && (samples ?? 0) > 0 ? valid(value, 100) : null
const metricPair = (
 avg: number | null, percentile: number | null, classify: (value: number) => LatencySeverity,
 empty: string, unit: string, divisor = 1,
) => {
 const status = props.metrics?.statistics_status
 const hidden = props.unavailable || status === 'pending' || status === 'unavailable'
 const parts = hidden || (avg == null && percentile == null) ? null : [avg, percentile].map(n => ({
  text: n == null ? '—' : format(n, unit, divisor),
  color: metricColor(n, classify),
 }))
 return {parts, value: empty, color: uncollectedClass}
}
const cache = computed(() => {
 const m = props.metrics
 const avg = percent(m?.avg_cache_percent, m?.cache_samples)
 const p95 = percent(m?.cache_p95_percent, m?.cache_samples)
 return metricPair(avg, p95, cacheRateSeverity, t('accountPerformance.preparing'), '%')
})
const ttft = computed(() => {
 const avg = valid(props.metrics?.avg_ttft_ms)
 const p25 = valid(props.metrics?.p25_ttft_ms)
 return metricPair(avg, p25, firstTokenSeverity, t('accountPerformance.uncollected'), 's', 1000)
})
const degradation = computed(() => {
 const m = props.metrics
 const rates = [
  percent(m?.degradation_percent_30m, m?.quality_samples_30m),
  percent(m?.degradation_percent_60m, m?.quality_samples_60m),
  percent(m?.degradation_percent_180m, m?.quality_samples_180m),
 ]
 const measured = rates.filter((n): n is number => n != null)
 const value = rates.map(n => n == null ? '—' : `${Number(n.toFixed(1))}%`).join(' / ')
 return {value, color: degradationColor(measured.length ? Math.max(...measured) : null)}
})
const cacheTooltip = computed(() => t('accountPerformance.cacheNote', { minutes: windowMinutes.value, samples: props.metrics?.cache_samples ?? 0 }))
const lines=computed(()=>[
 {key:'tps',label:t('accountPerformance.tps'),value:format(props.metrics?.avg_tps,' t/s'),color:metricColor(props.metrics?.avg_tps,tpsSeverity)},
 {key:'degradation',label:t('accountPerformance.degradation'),note:t('accountPerformance.degradationNote'),...degradation.value},
 {key:'ttft',label:t('accountPerformance.ttft'),note:t('accountPerformance.ttftNote'),...ttft.value},
 {key:'cache',label:t('accountPerformance.avgCache'),...cache.value},
 {key:'upstream',label:t('accountPerformance.upstreamErrorRate'),value:upstreamValue.value,color:upstreamColor.value}
])
</script>
