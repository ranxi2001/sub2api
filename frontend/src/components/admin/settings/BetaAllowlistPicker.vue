<template>
  <fieldset :disabled="disabled" :data-kind="kind" class="min-w-0 space-y-2">
    <button type="button" class="input flex items-center justify-between gap-2 text-sm"
      :aria-expanded="open" @click="open = !open">
      <span>{{ label }} ({{ selected.length }})</span>
      <Icon :name="open ? 'chevronUp' : 'chevronDown'" size="sm" />
    </button>
    <div v-if="selected.length" class="flex max-h-28 flex-wrap items-center gap-1.5 overflow-auto">
      <button v-for="id in selected" :key="id" type="button" :data-selected-id="id"
        :aria-label="[t('common.remove'), label, names.get(id), '#' + id].join(' ')"
        class="inline-flex max-w-full items-center gap-1 rounded bg-primary-50 px-2 py-1 text-xs text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
        @click="selected = selected.filter(item => item !== id)">
        <span v-if="names.has(id)" class="truncate">{{ names.get(id) }}</span>
        <span>#{{ id }}</span>
        <Icon name="x" size="xs" />
      </button>
      <button type="button" class="text-xs text-primary-600 dark:text-primary-300" @click="selected = []">
        {{ t('common.clear') }}
      </button>
    </div>
    <div v-if="open" class="space-y-2 rounded-md border border-gray-200 bg-white p-2 text-sm dark:border-dark-600 dark:bg-dark-700">
      <input v-model="search" type="search" class="input" :placeholder="placeholder"
        :aria-label="placeholder" @keydown.enter.prevent />
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <p v-else-if="failed" role="alert">
        {{ t('admin.settings.betaPolicy.pickerFailed') }}
        <button type="button" class="underline" @click="load(page)">{{ t('common.retry') }}</button>
      </p>
      <p v-else-if="!options.length">{{ t('admin.settings.betaPolicy.noMatches') }}</p>
      <div v-else class="max-h-44 space-y-1 overflow-auto">
        <label v-for="option in options" :key="option.id" class="flex cursor-pointer items-center gap-2 rounded p-1 hover:bg-gray-50 dark:hover:bg-dark-600">
          <input v-model="selected" type="checkbox" :value="option.id" />
          <span class="min-w-0 truncate" :title="option.name">{{ option.name }}</span>
          <span class="ml-auto shrink-0 text-xs text-gray-500 dark:text-gray-400">#{{ option.id }} · {{ option.platform }}</span>
        </label>
      </div>
      <div v-if="pages > 1" class="flex items-center justify-end gap-3">
        <button type="button" :disabled="loading || page <= 1"
          :aria-label="t('admin.settings.betaPolicy.previousPage')" @click="load(page - 1)">
          <Icon name="chevronLeft" size="sm" />
        </button>
        <span>{{ page }} / {{ pages }}</span>
        <button type="button" :disabled="loading || page >= pages"
          :aria-label="t('admin.settings.betaPolicy.nextPage')" @click="load(page + 1)">
          <Icon name="chevronRight" size="sm" />
        </button>
      </div>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ kind: 'account' | 'group', disabled: boolean }>()
const selected = defineModel<number[]>({ default: () => [] })
const { t } = useI18n()
const label = computed(() => props.kind === 'account'
  ? t('admin.settings.betaPolicy.accountAllowlist') : t('admin.settings.betaPolicy.groupAllowlist'))
const placeholder = computed(() => props.kind === 'account'
  ? t('admin.settings.betaPolicy.searchAccounts') : t('admin.settings.betaPolicy.searchGroups'))
const open = ref(false)
const search = ref('')
const loading = ref(false)
const failed = ref(false)
const page = ref(1)
const pages = ref(1)
const options = ref<{ id: number, name: string, platform: string }[]>([])
const names = ref(new Map<number, string>())
let request: AbortController | undefined

async function load(target: number) {
  request?.abort()
  request = new AbortController()
  const { signal } = request
  page.value = target
  loading.value = true
  failed.value = false
  const filters = { search: search.value.trim() }
  try {
    const result = props.kind === 'account'
      ? await adminAPI.accounts.list(target, 20, { ...filters, lite: 'true', include_scheduler_score: '0' }, { signal })
      : await adminAPI.groups.list(target, 20, filters, { signal })
    if (signal.aborted) return
    pages.value = result.pages
    options.value = result.items.map(({ id, name, platform }) => ({ id, name, platform }))
    for (const option of options.value) names.value.set(option.id, option.name)
  } catch {
    if (!signal.aborted) failed.value = true
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch([open, search], ([visible], [wasOpen], onCleanup) => {
  request?.abort()
  if (!visible) return
  loading.value = true
  pages.value = 1
  if (!wasOpen) return void load(1)
  const timer = setTimeout(() => load(1), 250)
  onCleanup(() => clearTimeout(timer))
})
onBeforeUnmount(() => request?.abort())
</script>
