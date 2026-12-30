<template>
  <div v-if="facts?.context_tokens || media.length || abilityText || stats || scores.length" class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-600 dark:text-dark-200" data-plaza-facts>
    <span v-if="facts?.context_tokens" class="font-medium tabular-nums" :title="contextTitle">
      {{ t('modelPlaza.facts.contextShort', { count: formatTokens(facts.context_tokens) }) }}
    </span>
    <span v-for="text in media" :key="text" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ text }}</span>
    <span v-if="abilityText" class="min-w-0 truncate text-gray-500 dark:text-dark-300" :title="abilityText">{{ abilityText }}</span>
    <div v-if="scores.length" data-score-summary class="flex w-full flex-wrap items-center gap-x-3 gap-y-1 rounded-lg bg-primary-50 px-2 py-1.5 dark:bg-primary-400/10">
      <span class="font-medium text-primary-700 dark:text-primary-200">{{ t('modelPlaza.facts.bestScores') }}</span>
      <span v-for="score in scores" :key="score.key">
        {{ t('modelPlaza.facts.scoreColumns.' + score.key) }}
        <strong class="tabular-nums text-gray-900 dark:text-white">{{ score.text }}</strong>
      </span>
    </div>
    <span v-if="stats" class="inline-flex w-full items-center gap-1.5 text-gray-500 dark:text-dark-300" :title="t('modelPlaza.facts.measuredHint')">
      <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="tone" aria-hidden="true"></span>{{ stats }}
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelFacts, PlazaPerformanceMetrics } from '@/api/modelPlaza'
import { bestScore, formatTokens, modalities } from './plazaFacts'

const props = defineProps<{ showScores?: boolean; facts?: ModelFacts; measured?: PlazaPerformanceMetrics }>()
const { t } = useI18n()

const metrics = ['intelligence', 'coding', 'agentic', 'tokens_per_second'] as const
const scores = computed(() => !props.showScores ? [] : metrics.flatMap(key => {
  const value = bestScore(props.facts, key)
  return value == null ? [] : [{ key, text: value.toFixed(key === 'tokens_per_second' ? 0 : 1) }]
}))

const names = (list: string[], kind: 'modalities' | 'abilities') =>
  list.map(value => t(`modelPlaza.facts.${kind}.${value}`)).join(t('modelPlaza.facts.separator'))
const contextTitle = computed(() => t('modelPlaza.facts.contextFull', { count: props.facts!.context_tokens!.toLocaleString('en-US') }))
// Text is assumed. Everything else is worth naming, results first.
const media = computed(() => (['output', 'input'] as const).flatMap(side => {
  const list = modalities.filter(value => value !== 'text' && props.facts?.[side]?.includes(value))
  return list.length ? t(`modelPlaza.facts.${side}Short`, { list: names(list, 'modalities') }) : []
}))
const abilityText = computed(() => names((props.facts?.capabilities ?? []).filter(value => value !== 'prompt_caching'), 'abilities'))
const stats = computed(() => {
  const { success_rate: rate, avg_ttft_ms: ttft } = props.measured ?? {}
  return [
    rate == null ? '' : t('modelPlaza.facts.successRate', { rate: Math.floor(rate * 10) / 10 }),
    ttft == null ? '' : t('modelPlaza.facts.firstToken', { seconds: (ttft / 1000).toFixed(ttft < 10_000 ? 1 : 0) })
  ].filter(Boolean).join(' · ')
})
const tone = computed(() => {
  const rate = props.measured?.success_rate
  return rate == null ? 'bg-gray-400' : rate >= 98 ? 'bg-emerald-500' : rate >= 90 ? 'bg-amber-500' : 'bg-red-500'
})
</script>
