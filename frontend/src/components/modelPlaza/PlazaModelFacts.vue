<template>
  <section class="text-sm">
    <h3 class="mb-2 flex items-center gap-1.5 font-semibold"><Icon name="cpu" size="sm" />{{ t('modelPlaza.facts.title') }}</h3>
    <dl class="flex flex-wrap overflow-hidden rounded-2xl border border-gray-200 dark:border-dark-700">
      <div v-for="row in rows" :key="row.label" class="cell">
        <dt>{{ row.label }}</dt>
        <dd class="[overflow-wrap:anywhere]">{{ row.value }}</dd>
      </div>
      <div v-if="entry.facts?.capabilities?.length" class="cell w-full">
        <dt>{{ t('modelPlaza.facts.capabilities') }}</dt>
        <dd class="flex flex-wrap gap-1.5">
          <span v-for="value in entry.facts.capabilities" :key="value" class="chip">
            <Icon name="check" size="xs" class="text-emerald-600 dark:text-emerald-400" />{{ t('modelPlaza.facts.abilities.' + value) }}
          </span>
        </dd>
      </div>
      <div v-if="profile?.tags?.length" class="cell w-full">
        <dt>{{ t('modelPlaza.filters.tagLabel') }}</dt>
        <dd class="flex flex-wrap gap-1.5">
          <span v-for="tag in profile.tags" :key="tag" class="chip">{{ tag }}</span>
        </dd>
      </div>
      <div v-if="profile?.endpoints?.length" class="cell w-full">
        <dt>{{ t('modelPlaza.catalog.supportedEndpoints') }}</dt>
        <dd class="flex flex-wrap gap-1.5">
          <code v-for="endpoint in profile.endpoints" :key="endpoint" class="chip">{{ endpoint }}</code>
        </dd>
      </div>
    </dl>
    <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t(known ? 'modelPlaza.facts.note' : 'modelPlaza.facts.empty') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { CatalogEntry } from './plazaCatalog'
import { formatTokens } from './plazaFacts'

const props = defineProps<{ entry: CatalogEntry }>()
const { t } = useI18n()

const profile = computed(() => props.entry.offers[0]?.model.profile)
const list = (values: string[] | undefined, kind: string) =>
  values?.map(value => t(`modelPlaza.facts.${kind}.${value}`)).join(t('modelPlaza.facts.separator')) ?? ''
const tokens = (count?: number) => count ? `${formatTokens(count)} (${count.toLocaleString('en-US')})` : ''
const specs = computed(() => {
  const { facts } = props.entry
  return [
    { label: t('modelPlaza.facts.context'), value: tokens(facts?.context_tokens) },
    { label: t('modelPlaza.facts.maxOutput'), value: tokens(facts?.max_output_tokens) },
    { label: t('modelPlaza.facts.input'), value: list(facts?.input, 'modalities') },
    { label: t('modelPlaza.facts.output'), value: list(facts?.output, 'modalities') },
    { label: t('modelPlaza.facts.strengths'), value: list(facts?.strengths, 'strengthNames') },
    { label: t('modelPlaza.facts.weights'), value: facts?.open_weights ? t('modelPlaza.facts.openWeights') : '' }
  ].filter(row => row.value)
})
const known = computed(() => specs.value.length > 0 || !!props.entry.facts?.capabilities?.length)
const rows = computed(() => [
  { label: t('modelPlaza.facts.modelId'), value: props.entry.name },
  { label: t('modelPlaza.facts.vendor'), value: props.entry.vendor },
  ...specs.value
].filter(row => row.value))
</script>

<style scoped>
.cell { @apply min-w-0 px-3 py-2.5 shadow-[0_0_0_0.5px] shadow-gray-200 dark:shadow-dark-700 sm:px-4; }
.cell:not(.w-full) { @apply flex-1 basis-1/2 sm:basis-1/3; }
.cell dt { @apply text-xs text-gray-500 dark:text-dark-300; }
.cell dd { @apply mt-1 font-medium text-gray-900 dark:text-white; }
.chip {
  @apply inline-flex min-w-0 items-center gap-1 rounded-full bg-gray-100 px-2.5 py-1 text-xs dark:bg-dark-700;
}
</style>
