<template>
  <fieldset :disabled="disabled" class="min-w-0 space-y-2">
    <legend class="input-label mb-0">
      {{ t('apiKeyModelPolicy.allowedAccounts') }}
      <slot />
    </legend>
    <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('apiKeyModelPolicy.accountsHint') }}</p>
    <div class="flex flex-wrap items-center gap-3 text-sm">
      <button type="button" class="btn btn-secondary" data-test="choose-accounts" :aria-expanded="expanded" @click="expanded = !expanded">
        {{ t('apiKeyModelPolicy.chooseAccounts') }}
        <Icon :name="expanded ? 'chevronUp' : 'chevronDown'" size="sm" />
      </button>
      <span aria-live="polite">{{ t('apiKeyModelPolicy.accountsSelected', { count: selected.length, max: maxAccounts }) }}</span>
      <button v-if="selected.length" type="button" class="text-primary-600" data-test="clear-accounts" @click="selected = []">
        {{ t('qualityOps.clearAccountSelection') }}
      </button>
    </div>
    <div v-if="selected.length" class="flex max-h-28 flex-wrap gap-2 overflow-auto">
      <button
        v-for="id in selected" :key="id" type="button"
        class="inline-flex max-w-full items-center gap-1 rounded bg-primary-50 px-2 py-1 text-xs text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        :aria-label="t('apiKeyModelPolicy.removeAccount', { id })" :data-selected-id="id"
        @click="selected = selected.filter(value => value !== id)"
      >
        <span class="truncate">{{ names.get(id) }}</span>
        <span>#{{ id }}</span>
        <Icon name="x" size="xs" />
      </button>
    </div>
    <div v-if="expanded" class="space-y-2 text-sm">
      <input v-model="search" type="search" class="input" :placeholder="t('apiKeyModelPolicy.accountSearch')"
        :aria-label="t('apiKeyModelPolicy.accountSearch')" @keydown.enter.prevent />
      <p v-if="loading" role="status">{{ t('qualityOps.loading') }}</p>
      <p v-else-if="failed" role="alert" class="text-red-600">
        {{ t('apiKeyModelPolicy.accountsLoadFailed') }}
        <button type="button" class="underline" @click="loadPage(page)">{{ t('common.retry') }}</button>
      </p>
      <p v-else-if="!accounts.length" class="text-gray-500">{{ t('qualityOps.noMatchingAccounts') }}</p>
      <div v-else class="grid max-h-52 gap-2 overflow-auto sm:grid-cols-2">
        <label v-for="account in accounts" :key="account.id" class="flex min-w-0 items-center gap-2">
          <input v-model="selected" type="checkbox" :value="account.id" :data-account-id="account.id"
            :disabled="selected.length >= maxAccounts && !selected.includes(account.id)" />
          <span class="min-w-0 truncate" :title="account.name">{{ account.name }}</span>
          <span class="shrink-0 text-xs text-gray-500">#{{ account.id }} · {{ account.platform }}</span>
        </label>
      </div>
      <div v-if="pages > 1" class="flex items-center justify-end gap-3">
        <button type="button" :aria-label="t('qualityOps.previousAccountPage')" :disabled="loading || page <= 1" @click="loadPage(page - 1)">
          <Icon name="chevronLeft" size="sm" />
        </button>
        <span>{{ page }} / {{ pages }}</span>
        <button type="button" :aria-label="t('qualityOps.nextAccountPage')" :disabled="loading || page >= pages" @click="loadPage(page + 1)">
          <Icon name="chevronRight" size="sm" />
        </button>
      </div>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import Icon from '@/components/icons/Icon.vue'
import type { AccountListItem } from '@/types'

defineProps<{ disabled: boolean }>()
const selected = defineModel<number[]>({ required: true })
const { t } = useI18n()
const maxAccounts = 200
const expanded = ref(false)
const search = ref('')
const page = ref(1)
const pages = ref(1)
const accounts = ref<AccountListItem[]>([])
const names = ref(new Map<number, string>())
const loading = ref(false)
const failed = ref(false)
let request: AbortController | undefined

async function loadPage(target: number) {
  request?.abort()
  request = new AbortController()
  const { signal } = request
  loading.value = true
  failed.value = false
  page.value = target
  try {
    const result = await adminAPI.accounts.list(target, 20, { search: search.value.trim(), lite: 'true' }, { signal })
    if (signal.aborted) return
    accounts.value = result.items
    pages.value = result.pages
    for (const account of result.items) names.value.set(account.id, account.name)
  } catch {
    if (!signal.aborted) failed.value = true
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch([expanded, search], ([open], [wasOpen], onCleanup) => {
  request?.abort()
  if (!open) return
  loading.value = true
  pages.value = 1
  if (!wasOpen) return void loadPage(1)
  const timer = setTimeout(() => loadPage(1), 250)
  onCleanup(() => clearTimeout(timer))
})
onBeforeUnmount(() => request?.abort())
</script>
