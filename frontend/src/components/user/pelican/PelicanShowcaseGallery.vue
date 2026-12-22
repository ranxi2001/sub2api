<template>
  <section class="flex justify-between gap-3" :class="[$slots.tools ? 'flex-col md:flex-row md:items-center' : 'items-center', !groups.length && 'pt-3 md:pt-4']">
    <div
      v-if="groups.length > 1"
      role="tablist"
      :aria-label="t('pelicanShowcase.title')"
      class="flex min-w-0 flex-wrap gap-1 self-start rounded-xl border border-gray-200/60 bg-gray-100 p-0.5 text-xs dark:border-dark-700/60 dark:bg-dark-800"
    >
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        role="tab"
        :aria-selected="activeGroup === tab.key"
        class="max-w-full truncate rounded-lg px-3 py-1 transition-colors"
        :class="activeGroup === tab.key
          ? 'bg-white font-semibold text-gray-900 shadow-sm dark:bg-dark-700 dark:text-white'
          : 'text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
        :data-testid="`showcase-tab-${tab.key}`"
        @click="activeGroup = tab.key"
      >
        {{ tab.label }}<span v-if="tab.count !== undefined" class="ml-1 tabular-nums opacity-60">{{ tab.count }}</span>
      </button>
    </div>
    <div class="ml-auto flex flex-wrap items-center gap-2 md:justify-end">
      <slot name="tools" />
      <button
        type="button"
        class="flex h-8 w-8 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-700 disabled:opacity-50 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-200"
        :disabled="loading"
        :title="t('common.refresh')"
        :aria-label="t('common.refresh')"
        @click="emit('refresh')"
      >
        <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
      </button>
    </div>
  </section>

  <slot name="state" />

  <!-- One section per showcased group -->
  <section
    v-for="group in shownGroups"
    :key="group.id"
    class="space-y-4"
    :data-testid="`showcase-group-${group.id}`"
  >
    <header class="flex min-w-0 items-center gap-3">
      <span
        class="grid h-9 w-9 flex-shrink-0 place-items-center rounded-xl ring-1 ring-black/5 dark:ring-white/10"
        :class="platformBadgeLightClass(group.platform)"
      >
        <PlatformIcon :platform="group.platform as GroupPlatform" size="sm" />
      </span>
      <div class="min-w-0">
        <h2 class="truncate text-base font-semibold text-gray-900 dark:text-white">{{ group.name }}</h2>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ platformLabel(group.platform) }}
          · {{ t('pelicanShowcase.itemCount', { count: group.count ?? group.items.length }) }}
          <template v-if="group.items.length">
            · {{ t('pelicanShowcase.latestAt', { time: formatRelativeTime(group.items[0].generated_at) }) }}
          </template>
        </p>
      </div>
      <button v-if="group.count && group.items.length < group.count" type="button"
        class="ml-auto shrink-0 text-sm font-medium text-primary-700 hover:underline disabled:opacity-50 dark:text-primary-300"
        :disabled="loading || group.loading" :data-testid="'self-more-' + group.id" @click="emit('more', group)">
        {{ t(group.loading ? 'common.loading' : 'pelicanTests.self.moreWorks') }}
      </button>
    </header>

    <div
      v-if="!group.items.length"
      class="rounded-2xl border border-dashed border-gray-300 px-4 py-10 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-gray-400"
    >
      {{ t('pelicanShowcase.groupEmpty') }}
    </div>
    <!-- Items arrive newest first, so the newest card is on the left and older ones continue to the right. -->
    <PelicanShowcaseRow v-else :label="t('pelicanShowcase.scrollLabel', { group: group.name })">
      <slot :group="group" />
    </PelicanShowcaseRow>
  </section>
</template>

<script setup lang="ts" generic="T extends PelicanShowcaseGroup & { count?: number; loading?: boolean }">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PelicanShowcaseGroup } from '@/api/pelicanShowcase'
import type { GroupPlatform } from '@/types'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatRelativeTime } from '@/utils/format'
import { platformBadgeLightClass, platformLabel } from '@/utils/platformColors'
import PelicanShowcaseRow from './PelicanShowcaseRow.vue'

const props = defineProps<{ groups: T[]; loading: boolean }>()
const emit = defineEmits<{ refresh: []; more: [group: T] }>()
const { t } = useI18n()
const activeGroup = ref<number | 'all'>('all')
const tabs = computed(() => [
  { key: 'all', label: t('pelicanShowcase.allGroups'), count: undefined } as const,
  ...props.groups.map(g => ({ key: g.id, label: g.name, count: g.count ?? g.items.length })),
])
const shownGroups = computed(() => props.groups.filter(g => activeGroup.value === 'all' || g.id === activeGroup.value))
watch(() => props.groups, groups => {
  if (!groups.some(g => g.id === activeGroup.value)) activeGroup.value = 'all'
})
</script>
