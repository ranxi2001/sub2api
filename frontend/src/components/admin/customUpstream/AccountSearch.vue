<template>
  <div ref="root" class="relative" @focusout="leave">
    <input
      v-model="query" type="search" class="input w-full" autocomplete="off" role="combobox" :aria-expanded="open" :aria-controls="listId"
      :placeholder="placeholder" :aria-label="placeholder" data-testid="account-search" @focus="search(0)" @input="search(250)" @keydown.esc="open = false"
    />
    <ul v-if="open" :id="listId" class="results" data-testid="account-results">
      <li v-for="account in shown" :key="account.id">
        <button type="button" class="result" :data-testid="'account-' + account.id" @click="choose(account)">
          <span class="text-xs tabular-nums text-gray-400">#{{ account.id }}</span>
          <span class="min-w-0 truncate">{{ account.name }}</span>
          <span class="ml-auto shrink-0 text-xs text-gray-500 dark:text-dark-300">{{ account.platform }}</span>
        </button>
      </li>
      <li v-if="!shown.length" class="px-3 py-2 text-sm text-gray-500 dark:text-dark-300">{{ t(loading ? 'common.loading' : failed ? 'customUpstream.accounts.searchFailed' : 'customUpstream.accounts.noMatch') }}</li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { list } from '@/api/admin/accounts'

export interface FoundAccount { id: number; name: string; platform: string }
const props = defineProps<{ placeholder: string; platform?: string; type?: string; exclude?: number[] }>()
const emit = defineEmits<{ choose: [account: FoundAccount] }>()
const { t } = useI18n()
const listId = useId()
const root = ref<HTMLElement>()
const query = ref('')
const open = ref(false)
const loading = ref(false)
const failed = ref(false)
const found = ref<FoundAccount[]>([])
const shown = computed(() => found.value.filter(account => !props.exclude?.includes(account.id)))

let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
function search(delay: number) {
  open.value = true
  clearTimeout(timer)
  timer = setTimeout(async () => {
    request?.abort()
    const current = request = new AbortController()
    loading.value = true
    failed.value = false
    try {
      const page = await list(1, 20, { search: query.value.trim(), platform: props.platform, type: props.type, lite: '1' }, { signal: current.signal })
      if (request === current) found.value = page.items.map(({ id, name, platform }) => ({ id, name, platform }))
    } catch {
      if (request === current) {
        found.value = []
        failed.value = true
      }
    } finally {
      if (request === current) loading.value = false
    }
  }, delay)
}
function choose(account: FoundAccount) {
  open.value = false
  query.value = ''
  emit('choose', account)
}
function leave(event: FocusEvent) {
  if (!root.value?.contains(event.relatedTarget as Node | null)) open.value = false
}
onBeforeUnmount(() => {
  clearTimeout(timer)
  request?.abort()
})
</script>

<style scoped>
.results { @apply absolute inset-x-0 top-full z-20 mt-1 max-h-60 overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800; }
.result { @apply flex w-full items-baseline gap-2 px-3 py-1.5 text-left text-sm hover:bg-gray-50 focus-visible:bg-gray-50 focus-visible:outline-none dark:hover:bg-dark-700 dark:focus-visible:bg-dark-700; }
</style>
