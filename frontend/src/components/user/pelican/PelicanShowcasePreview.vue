<template>
  <div class="flex min-h-0 flex-1 flex-col gap-3" data-testid="showcase-preview">
    <!-- Chips instead of "·" separators, so a wrapped line never starts with a dot on phones. -->
    <div class="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-2 text-xs text-gray-500 dark:text-gray-400">
      <span class="inline-flex items-center rounded-md px-1.5 py-0.5 font-medium" :class="platformBadgeLightClass(platform || '')">
        {{ groupName }}
      </span>
      <span>{{ formatDateTimeToMinute(item.generated_at) }}</span>
      <span v-if="previewEffort" class="rounded-md bg-gray-100 px-1.5 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
        {{ previewEffort }}
      </span>
      <span class="tabular-nums">{{ pelicanDurationLabel(t, item.latency_ms) }}</span>
      <div role="group" :aria-label="t('pelicanShowcase.previewSizing')" class="ml-auto flex shrink-0 gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-900/60">
        <button
          v-for="mode in (['fit', 'actual'] as const)"
          :key="mode"
          type="button"
          class="rounded-md px-2.5 py-1.5 font-medium transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500"
          :class="previewMode === mode ? 'bg-white text-gray-900 shadow-sm dark:bg-dark-700 dark:text-white' : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-100'"
          :aria-pressed="previewMode === mode"
          :data-testid="`showcase-preview-${mode}`"
          @click="previewMode = mode"
        >
          {{ t(mode === 'fit' ? 'pelicanShowcase.fitArtwork' : 'pelicanShowcase.actualSize') }}
        </button>
      </div>
    </div>
    <div class="min-h-0 flex-1 overflow-hidden rounded-xl border border-gray-200 bg-gray-100 dark:border-dark-700 dark:bg-dark-900" data-testid="showcase-preview-stage">
      <PelicanArtworkPreview
        v-if="body?.status === 'ready'"
        :html="body.html"
        :mode="previewMode"
        :title="title"
      />
      <div v-else class="flex h-full items-center justify-center p-6 text-sm text-gray-500">
        <span v-if="!body || body.status === 'loading'" class="animate-pulse">{{ t('pelicanShowcase.itemLoading') }}</span>
        <span v-else-if="body.status === 'invalid'">{{ t('pelicanShowcase.invalidHtml') }}</span>
        <span v-else class="text-red-500">{{ t('pelicanShowcase.itemLoadError') }}</span>
      </div>
    </div>
    <p class="shrink-0 text-xs text-gray-400 dark:text-gray-500">{{ t('pelicanShowcase.sandboxNote') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PelicanShowcaseItem } from '@/api/pelicanShowcase'
import { formatDateTimeToMinute } from '@/utils/format'
import { platformBadgeLightClass } from '@/utils/platformColors'
import PelicanArtworkPreview from './PelicanArtworkPreview.vue'
import { pelicanDurationLabel, pelicanEffortLabel, type PelicanBody } from './pelicanShowcaseFormat'

const props = defineProps<{ item: PelicanShowcaseItem; groupName: string; platform?: string; body?: PelicanBody; title: string }>()
const { t } = useI18n()
const previewMode = ref<'fit' | 'actual'>('fit')
const previewEffort = computed(() => pelicanEffortLabel(t, props.item.reasoning_effort))
</script>
