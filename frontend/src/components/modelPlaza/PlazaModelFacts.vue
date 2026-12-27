<template>
  <div class="space-y-6 text-sm text-gray-700 dark:text-dark-200">
    <dl class="grid grid-cols-2 gap-x-4 gap-y-4 sm:grid-cols-3">
      <div v-for="row in rows" :key="row.label" class="min-w-0">
        <dt class="text-xs text-gray-500 dark:text-dark-300">{{ row.label }}</dt>
        <dd class="mt-1 font-medium text-gray-900 [overflow-wrap:anywhere] dark:text-white">{{ row.value }}</dd>
      </div>
    </dl>

    <section v-if="entry.facts?.capabilities?.length">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('modelPlaza.facts.capabilities') }}</h3>
      <ul class="mt-2 flex flex-wrap gap-2">
        <li v-for="value in entry.facts.capabilities" :key="value" class="inline-flex items-center gap-1.5 rounded-lg bg-gray-100 px-2.5 py-1 dark:bg-dark-700">
          <Icon name="check" size="xs" class="text-emerald-600 dark:text-emerald-400" />{{ t('modelPlaza.facts.abilities.' + value) }}
        </li>
      </ul>
    </section>
    <p v-if="known" class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('modelPlaza.facts.note') }}</p>
    <p v-else>{{ t('modelPlaza.facts.empty') }}</p>

    <section v-if="scores.length && source" data-plaza-scores>
      <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('modelPlaza.facts.scores') }}</h3>
      <div class="mt-2 overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-700">
        <table class="w-full text-left">
          <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900/60 dark:text-dark-300">
            <tr>
              <th v-if="hasEffort" scope="col">{{ t('modelPlaza.facts.effort') }}</th>
              <th v-for="column in columns" :key="column" scope="col" class="text-right">{{ t('modelPlaza.facts.scoreColumns.' + column) }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="(score, index) in scores" :key="index">
              <th v-if="hasEffort" scope="row" class="whitespace-nowrap font-normal">{{ effortLabel(score.effort) }}</th>
              <td v-for="column in columns" :key="column" class="whitespace-nowrap text-right tabular-nums text-gray-900 dark:text-white">{{ scoreText(column, score[column]) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-dark-300">
        {{ t('modelPlaza.facts.sourceNote', { version: source.version, date: source.updated }) }}
        <a :href="source.url" target="_blank" rel="noopener noreferrer" class="text-primary-700 underline underline-offset-2 dark:text-primary-300">{{ source.name }}</a>
      </p>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { ModelScoreSource } from '@/api/modelPlaza'
import type { CatalogEntry } from './plazaCatalog'
import { formatTokens } from './plazaFacts'

const props = defineProps<{ entry: CatalogEntry; source?: ModelScoreSource }>()
const { t, te } = useI18n()

const list = (values: string[] | undefined, kind: string) =>
  values?.map(value => t(`modelPlaza.facts.${kind}.${value}`)).join(t('modelPlaza.facts.separator')) ?? ''
const tokens = (count?: number) => count ? `${formatTokens(count)} (${count.toLocaleString('en-US')})` : ''
const rows = computed(() => {
  const { facts, vendor, name } = props.entry
  return [
    { label: t('modelPlaza.facts.modelId'), value: name },
    { label: t('modelPlaza.facts.vendor'), value: vendor ?? '' },
    { label: t('modelPlaza.facts.context'), value: tokens(facts?.context_tokens) },
    { label: t('modelPlaza.facts.maxOutput'), value: tokens(facts?.max_output_tokens) },
    { label: t('modelPlaza.facts.input'), value: list(facts?.input, 'modalities') },
    { label: t('modelPlaza.facts.output'), value: list(facts?.output, 'modalities') },
    { label: t('modelPlaza.facts.strengths'), value: list(facts?.strengths, 'strengthNames') },
    { label: t('modelPlaza.facts.weights'), value: facts?.open_weights ? t('modelPlaza.facts.openWeights') : '' }
  ].filter(row => row.value)
})
const known = computed(() => rows.value.length > 2 || !!props.entry.facts?.capabilities?.length)

const allColumns = ['intelligence', 'coding', 'agentic', 'tokens_per_second'] as const
const scores = computed(() => props.entry.facts?.scores ?? [])
const columns = computed(() => allColumns.filter(column => scores.value.some(score => score[column] != null)))
const scoreText = (column: typeof allColumns[number], value?: number) =>
  value == null ? '-' : column === 'tokens_per_second' ? String(Math.round(value)) : value.toFixed(1)
const hasEffort = computed(() => scores.value.some(score => score.effort))
const effortLabel = (effort?: string) => {
  if (!effort) return t('modelPlaza.facts.defaultEffort')
  const key = 'modelPlaza.facts.efforts.' + effort
  return te(key) ? t(key) : effort
}
</script>

<style scoped>
th, td {
  @apply px-2 py-2.5 sm:px-3;
}
</style>
