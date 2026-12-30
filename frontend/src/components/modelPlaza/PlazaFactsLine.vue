<template>
  <section v-if="measured && (group || (compact && tps != null))" class="min-w-0 flex-1" :class="group ? 'overview' : 'compact'" :title="t('modelPlaza.facts.measuredHint')">
    <div class="heading">
      <Icon name="bolt" size="sm" class="shrink-0" />
      <h3 class="truncate font-semibold">
        {{ t('modelPlaza.performance.measured') }}<template v-if="group"> · {{ group }}</template>
      </h3>
      <span class="ml-auto shrink-0 text-xs font-normal">{{ t('modelPlaza.facts.measuredShort') }}</span>
    </div>
    <dl class="metrics">
      <div v-if="measured.success_rate != null">
        <dt>{{ t('modelPlaza.performance.success_rate') }}</dt>
        <dd class="inline-flex items-center gap-1">
          <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="tone" aria-hidden="true"></span>
          {{ rate }}%
        </dd>
      </div>
      <div v-if="measured.avg_ttft_ms != null" :title="t('modelPlaza.performance.avg_ttft_ms')">
        <dt>{{ t('modelPlaza.performance.ttft') }}</dt>
        <dd>{{ duration(measured.avg_ttft_ms) }}</dd>
      </div>
      <div v-if="group && measured.avg_latency_ms != null" :title="t('modelPlaza.performance.avg_latency_ms')">
        <dt>{{ t('modelPlaza.performance.duration') }}</dt>
        <dd>{{ duration(measured.avg_latency_ms) }}</dd>
      </div>
      <div v-if="tps != null" data-measured-tps :title="t('modelPlaza.performance.throughputHint')">
        <dt>TPS</dt>
        <dd>{{ tps }}</dd>
      </div>
    </dl>
  </section>
  <div v-else-if="facts?.context_tokens || media.length || abilityText || stats || tps != null" class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-600 dark:text-dark-200" data-plaza-facts>
    <span v-if="facts?.context_tokens" class="font-medium tabular-nums" :title="contextTitle">
      {{ t('modelPlaza.facts.contextShort', { count: formatTokens(facts.context_tokens) }) }}
    </span>
    <span v-for="text in media" :key="text" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ text }}</span>
    <span v-if="abilityText" class="min-w-0 truncate text-gray-500 dark:text-dark-300" :title="abilityText">{{ abilityText }}</span>
    <span v-if="tps != null && measured" class="inline-flex flex-wrap items-center gap-x-2 gap-y-1 tabular-nums" :title="t('modelPlaza.facts.measuredHint')">
      <span v-if="measured.success_rate != null" class="inline-flex items-center gap-1" :title="t('modelPlaza.performance.success_rate')">
        <span class="h-1.5 w-1.5 rounded-full" :class="tone" aria-hidden="true"></span>{{ rate }}%
      </span>
      <span v-if="measured.avg_ttft_ms != null" class="whitespace-nowrap">{{ t('modelPlaza.performance.ttft') }} {{ duration(measured.avg_ttft_ms) }}</span>
      <span data-measured-tps class="whitespace-nowrap font-medium text-teal-700 dark:text-teal-300" :title="t('modelPlaza.performance.throughputHint')">{{ tps }} TPS</span>
    </span>
    <span v-else-if="stats" class="inline-flex items-center gap-1.5 text-gray-500 dark:text-dark-300" :title="t('modelPlaza.facts.measuredHint')">
      <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="tone" aria-hidden="true"></span>
      <span>{{ t('modelPlaza.facts.measuredShort') }} · {{ stats }}</span>
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useI18n } from 'vue-i18n'
import type { ModelFacts, PlazaPerformanceMetrics } from '@/api/modelPlaza'
import { formatTokens, modalities } from './plazaFacts'

const props = defineProps<{ facts?: ModelFacts; measured?: PlazaPerformanceMetrics; compact?: boolean; group?: string }>()
const { t } = useI18n()

const names = (list: string[], kind: 'modalities' | 'abilities') =>
  list.map(value => t(`modelPlaza.facts.${kind}.${value}`)).join(t('modelPlaza.facts.separator'))
const contextTitle = computed(() => t('modelPlaza.facts.contextFull', { count: props.facts!.context_tokens!.toLocaleString('en-US') }))
// Text is assumed. Everything else is worth naming, results first.
const media = computed(() => (['output', 'input'] as const).flatMap(side => {
  const list = modalities.filter(value => value !== 'text' && props.facts?.[side]?.includes(value))
  return list.length ? t(`modelPlaza.facts.${side}Short`, { list: names(list, 'modalities') }) : []
}))
const abilityText = computed(() => names((props.facts?.capabilities ?? []).filter(value => value !== 'prompt_caching'), 'abilities'))
const rate = computed(() => Math.floor((props.measured?.success_rate ?? 0) * 10) / 10)
const tps = computed(() => props.measured?.output_tokens_per_second?.toFixed(1))
const duration = (ms: number) => ms < 1000 ? `${Math.round(ms)} ms` : `${Number((ms / 1000).toFixed(2))} s`
const stats = computed(() => {
  const { success_rate, avg_ttft_ms: ttft } = props.measured ?? {}
  return [
    success_rate == null ? '' : t('modelPlaza.facts.successRate', { rate: rate.value }),
    ttft == null ? '' : t('modelPlaza.facts.firstToken', { seconds: Number((ttft / 1000).toFixed(2)) })
  ].filter(Boolean).join(' · ')
})
const tone = computed(() => {
  const rate = props.measured?.success_rate
  return rate == null ? 'bg-gray-400' : rate >= 98 ? 'bg-emerald-500' : rate >= 90 ? 'bg-amber-500' : 'bg-red-500'
})
</script>

<style scoped>
.metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 3.8rem), 1fr));
  font-variant-numeric: tabular-nums;
}
.metrics dt { @apply text-xs text-gray-600 dark:text-dark-300; }
.metrics dd { @apply mt-0.5 font-semibold text-gray-900 dark:text-dark-50; }
.heading { @apply mb-2 flex items-center gap-1.5 text-teal-800 dark:text-teal-200; }
.overview {
  @apply rounded-2xl border border-teal-200/80 bg-teal-50/70 px-3 py-3 dark:border-teal-500/25 dark:bg-teal-500/10 sm:p-4;
}
.overview .metrics { @apply flex gap-x-1; }
.overview .metrics > div { @apply min-w-0 flex-1; }
.overview dd { @apply text-sm sm:text-lg; }
.overview [data-measured-tps] dd { @apply text-teal-800 dark:text-teal-200; }
.compact { @apply rounded-xl bg-teal-50 px-2.5 py-2 dark:bg-teal-500/10; }
.compact .heading { @apply mb-1 text-xs; }
.compact .metrics { @apply grid-cols-3 gap-x-1 text-xs; }
.compact dt { @apply text-[11px]; }
</style>
