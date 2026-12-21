<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import {
  addCustomModelAllowlistItem,
  clearModelAllowlistSelection,
  invertModelAllowlistSelection,
  matchesModelAllowlistSearch,
  moveModelAllowlistItem,
  previewModelAllowlist,
  selectAllModelAllowlistItems,
  toggleModelAllowlistItem,
  type ModelAllowlistAddError,
  type ModelAllowlistState,
} from './groupModelAllowlist'

const props = defineProps<{ state: ModelAllowlistState, loading: boolean, unavailable: boolean }>()
defineEmits<{ retry: [] }>()
const { t } = useI18n()
const search = ref('')
const entry = ref('')
const error = ref<ModelAllowlistAddError | null>(null)
const selected = computed(() => props.state.items.filter(item => item.selected))
const preview = computed(() => previewModelAllowlist(props.state))
// Use the same item references as the form, so a bulk action never affects a hidden row.
const visible = computed(() => ({
  items: search.value.trim()
    ? props.state.items.filter(item => matchesModelAllowlistSearch(item.id, search.value))
    : props.state.items,
}))
const addEntry = () => {
  error.value = addCustomModelAllowlistItem(props.state, entry.value)
  if (error.value) return
  search.value = ''
  entry.value = ''
}
</script>

<template>
  <div class="overflow-hidden rounded-lg border border-gray-200 bg-white text-xs text-gray-600 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300">
    <div class="space-y-2.5 border-b border-gray-200 p-3 dark:border-dark-600">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 font-medium" aria-live="polite">
        <span class="text-sm text-gray-900 dark:text-gray-100">
          {{ t('admin.groups.modelAllowlist.selectedSummary', { selected: selected.length }) }}
        </span>
        <span v-if="!loading && !unavailable" class="text-primary-700 dark:text-primary-300">
          {{ t('admin.groups.modelAllowlist.matchedSummary', { matched: preview.matches.length }) }}
        </span>
      </div>
      <p>{{ t('admin.groups.modelAllowlist.publicationHint') }}</p>
      <div v-if="unavailable" class="flex flex-wrap items-center gap-2 rounded-md bg-amber-50 px-3 py-2 text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">
        <p role="status" class="min-w-0 flex-1">{{ t('admin.groups.modelAllowlist.unavailable') }}</p>
        <button type="button" class="font-medium underline" @click="$emit('retry')">
          {{ t('admin.groups.modelAllowlist.retry') }}
        </button>
      </div>
      <p v-else-if="loading" role="status">{{ t('admin.groups.modelAllowlist.loading') }}</p>
      <details>
        <summary class="w-fit cursor-pointer font-medium text-primary-700 dark:text-primary-300">
          {{ t('admin.groups.modelAllowlist.preview') }}
        </summary>
        <div class="mt-2 grid grid-cols-1 gap-3 rounded-md bg-gray-50 p-3 dark:bg-dark-700 sm:grid-cols-2">
          <div class="min-w-0">
            <h4 class="mb-1.5 font-medium">{{ t('admin.groups.modelAllowlist.selectedRules') }}</h4>
            <p v-if="!selected.length">{{ t('admin.groups.modelAllowlist.previewEmpty') }}</p>
            <ul v-else class="flex max-h-32 flex-wrap gap-1.5 overflow-y-auto">
              <li v-for="item in selected" :key="item.id" class="min-w-0">
                <button
                  type="button"
                  class="flex max-w-full items-center gap-1 rounded border border-gray-200 bg-white px-2 py-1 hover:border-primary-400 dark:border-dark-600 dark:bg-dark-800"
                  :aria-label="t('admin.groups.modelAllowlist.removeRule', { rule: item.id })"
                  @click="toggleModelAllowlistItem(state, item.id)"
                >
                  <span class="break-all">{{ item.id }}</span>
                  <span aria-hidden="true" class="text-gray-500 dark:text-gray-400">×</span>
                </button>
              </li>
            </ul>
          </div>
          <div v-if="!loading && !unavailable" class="min-w-0">
            <h4 class="mb-1.5 font-medium">{{ t('admin.groups.modelAllowlist.candidatePreview') }}</h4>
            <p v-if="!preview.matches.length">{{ t('admin.groups.modelAllowlist.noCandidates') }}</p>
            <ul v-else class="flex max-h-32 flex-wrap gap-1.5 overflow-y-auto">
              <li v-for="model in preview.matches" :key="model" class="min-w-0 break-all rounded bg-primary-50 px-2 py-1 text-primary-800 dark:bg-primary-900/40 dark:text-primary-200">
                {{ model }}
              </li>
            </ul>
          </div>
          <p class="leading-relaxed text-gray-500 dark:text-gray-400 sm:col-span-2">{{ t('admin.groups.modelAllowlist.previewHint') }}</p>
        </div>
      </details>
      <div class="flex flex-wrap items-center gap-2">
        <input
          v-model="search"
          type="search"
          @keydown.enter.prevent
          :placeholder="t('admin.groups.modelAllowlist.search')"
          :aria-label="t('admin.groups.modelAllowlist.search')"
          class="input min-w-0 flex-1 basis-48"
        />
        <span v-if="search.trim()">{{ t('admin.groups.modelAllowlist.filteredScope', { count: visible.items.length }) }}</span>
        <fieldset :disabled="!visible.items.length" class="flex flex-wrap items-center gap-1 disabled:opacity-50">
          <button type="button" class="rounded px-2 py-1.5 font-medium text-primary-700 hover:bg-primary-50 dark:text-primary-300 dark:hover:bg-dark-700" @click="selectAllModelAllowlistItems(visible)">
            {{ t('admin.groups.modelAllowlist.selectAll') }}
          </button>
          <button type="button" class="rounded px-2 py-1.5 font-medium hover:bg-gray-100 dark:hover:bg-dark-700" @click="invertModelAllowlistSelection(visible)">
            {{ t('admin.groups.modelAllowlist.invertSelection') }}
          </button>
          <button type="button" class="rounded px-2 py-1.5 font-medium hover:bg-gray-100 dark:hover:bg-dark-700" @click="clearModelAllowlistSelection(visible)">
            {{ t('admin.groups.modelAllowlist.clearAll') }}
          </button>
        </fieldset>
      </div>
    </div>
    <div class="max-h-64 space-y-2 overflow-y-auto p-2 bg-gray-50 dark:bg-dark-900/40">
      <p v-if="!state.items.length && !loading && !unavailable" class="p-2">{{ t('admin.groups.modelAllowlist.empty') }}</p>
      <p v-else-if="search.trim() && !visible.items.length" class="p-2">{{ t('admin.groups.modelAllowlist.noSearchMatches') }}</p>
      <div
        v-for="(item, index) in visible.items"
        :key="item.id"
        class="flex items-center gap-2 rounded-md border border-gray-200 bg-white px-3 py-2 dark:border-dark-600 dark:bg-dark-800"
      >
        <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5">
          <input
            :checked="item.selected"
            type="checkbox"
            class="h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            @change="toggleModelAllowlistItem(state, item.id)"
          />
          <span class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 break-all">
            <span class="text-sm text-gray-800 dark:text-gray-200">{{ item.id }}</span>
            <span v-if="item.id.includes('*')" class="rounded bg-primary-50 px-1.5 py-0.5 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">
              {{ t('admin.groups.modelAllowlist.wildcardTag') }}
            </span>
            <span v-else-if="preview.covered.has(item.id.toLowerCase())" class="text-emerald-700 dark:text-emerald-300">
              {{ t('admin.groups.modelAllowlist.coveredBy', { rule: preview.covered.get(item.id.toLowerCase()) }) }}
            </span>
          </span>
        </label>
        <template v-if="!search.trim()">
          <button type="button" :disabled="index === 0" :aria-label="t('admin.groups.modelAllowlist.moveUp', { rule: item.id })" class="rounded p-1 hover:bg-gray-100 disabled:opacity-40 dark:hover:bg-dark-600" @click="moveModelAllowlistItem(state, index, index - 1)">
            <Icon name="arrowUp" size="sm" />
          </button>
          <button type="button" :disabled="index === state.items.length - 1" :aria-label="t('admin.groups.modelAllowlist.moveDown', { rule: item.id })" class="rounded p-1 hover:bg-gray-100 disabled:opacity-40 dark:hover:bg-dark-600" @click="moveModelAllowlistItem(state, index, index + 1)">
            <Icon name="arrowDown" size="sm" />
          </button>
        </template>
      </div>
    </div>
    <div class="border-t border-gray-200 p-3 dark:border-dark-600">
      <div class="flex items-center gap-2">
        <input
          v-model="entry"
          type="text"
          :placeholder="t('admin.groups.modelAllowlist.customPlaceholder')"
          :aria-label="t('admin.groups.modelAllowlist.customPlaceholder')"
          class="input min-w-0 flex-1"
          @input="error = null"
          @keydown.enter.prevent="addEntry"
        />
        <button type="button" class="btn btn-primary shrink-0" @click="addEntry">
          {{ t('admin.groups.modelAllowlist.addCustom') }}
        </button>
      </div>
      <p v-if="error" role="alert" class="mt-1 text-red-600 dark:text-red-400">
        {{ t(`admin.groups.modelAllowlist.errors.${error}`) }}
      </p>
    </div>
  </div>
</template>
