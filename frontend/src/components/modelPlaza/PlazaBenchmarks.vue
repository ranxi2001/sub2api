<template>
  <section v-if="columns.length && layout === 'full' && source" data-plaza-scores>
    <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('modelPlaza.facts.scores') }}</h3>
    <div class="mt-2 overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-700">
      <table class="w-full text-left">
        <thead class="bg-gray-50 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-dark-300">
          <tr>
            <th v-if="hasEffort" scope="col">{{ t('modelPlaza.facts.effort') }}</th>
            <th v-for="key in columns" :key="key" scope="col" class="text-right">{{ label(key) }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr v-for="(score, index) in scores" :key="index">
            <th v-if="hasEffort" scope="row" class="whitespace-nowrap font-normal">{{ effortLabel(score.effort) }}</th>
            <td v-for="key in columns" :key="key" class="text-right font-medium tabular-nums text-gray-900 dark:text-white">
              {{ format(key, score[key]) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-dark-300">
      {{ t('modelPlaza.facts.sourceNote', { version: source.version, date: source.updated }) }}
      <a :href="source.url" target="_blank" rel="noopener noreferrer" class="credit">{{ source.name }}</a>
    </p>
  </section>

  <section v-else-if="columns.length" data-score-summary :class="'bench-' + layout" :aria-label="t('modelPlaza.facts.bestScores')">
    <div v-if="layout !== 'table'" class="mb-2 flex flex-wrap items-center justify-between gap-x-2 text-xs text-gray-600 dark:text-dark-300">
      <span class="font-medium">{{ t('modelPlaza.facts.bestScores') }}</span>
      <a v-if="source" :href="source.url" target="_blank" rel="noopener noreferrer" class="credit">
        {{ source.name }} · {{ source.version }} · {{ source.updated }}
      </a>
    </div>
    <dl class="grid grid-cols-4 gap-1">
      <div v-for="key in metrics" :key="key" :title="label(key)">
        <dt class="text-xs text-gray-600 dark:text-dark-300">
          <span class="sr-only">{{ label(key) }}</span>
          <span aria-hidden="true">{{ t('modelPlaza.facts.shortScores.' + key) }}</span>
        </dt>
        <dd class="mt-0.5 font-semibold tabular-nums text-gray-900 dark:text-dark-50">
          {{ format(key, bestScore(facts, key)) }}
        </dd>
      </div>
    </dl>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelFacts, ModelScoreSource } from '@/api/modelPlaza'
import { bestScore } from './plazaFacts'

const props = defineProps<{
  facts?: ModelFacts
  source?: ModelScoreSource
  layout: 'card' | 'table' | 'detail' | 'full'
}>()
const { t, te } = useI18n()
const metrics = ['intelligence', 'coding', 'agentic', 'tokens_per_second'] as const
type Metric = typeof metrics[number]
const scores = computed(() => props.facts?.scores ?? [])
// Keep the same four positions across summaries. Only the full table omits empty columns.
const columns = computed(() => metrics.filter(key => scores.value.some(score => score[key] != null)))
const label = (key: Metric) => t('modelPlaza.facts.scoreColumns.' + key)
const format = (key: Metric, value?: number | null) =>
  value == null ? '—' : value.toFixed(key === 'tokens_per_second' ? 0 : 1)
const hasEffort = computed(() => scores.value.some(score => score.effort))
function effortLabel(effort?: string) {
  if (!effort) return t('modelPlaza.facts.defaultEffort')
  const key = 'modelPlaza.facts.efforts.' + effort
  return te(key) ? t(key) : effort
}
</script>

<style scoped>
th, td {
  @apply px-2 py-2.5 sm:px-3;
}
.credit {
  @apply text-primary-700 underline underline-offset-2 dark:text-primary-300;
}
.bench-card, .bench-detail {
  @apply rounded-xl bg-gray-50 px-3 py-2.5 text-base dark:bg-dark-900/60;
}
.bench-detail {
  @apply mt-4 sm:px-4 sm:py-3 sm:text-xl;
}
.bench-table dl {
  @apply min-w-36 grid-cols-2 gap-x-3 gap-y-1;
}
</style>
