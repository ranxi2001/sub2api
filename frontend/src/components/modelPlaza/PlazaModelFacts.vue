<template>
  <div class="space-y-6 text-sm text-gray-700 dark:text-dark-200">
    <PlazaBenchmarks v-if="source" :facts="entry.facts" :source="source" layout="full" />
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
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import PlazaBenchmarks from './PlazaBenchmarks.vue'
import Icon from '@/components/icons/Icon.vue'
import type { ModelScoreSource } from '@/api/modelPlaza'
import type { CatalogEntry } from './plazaCatalog'
import { formatTokens } from './plazaFacts'

const props = defineProps<{ entry: CatalogEntry; source?: ModelScoreSource }>()
const { t } = useI18n()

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
</script>
