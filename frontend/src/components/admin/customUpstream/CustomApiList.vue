<template>
  <section class="space-y-4">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <p class="max-w-3xl text-sm text-gray-600 dark:text-dark-200">{{ e('intro') }}</p>
      <button type="button" class="btn btn-primary" :disabled="!list" data-testid="api-new" @click="open()">{{ e('add') }}</button>
    </div>
    <p v-if="error && !editor" role="alert" class="alert-error" data-testid="apis-error">{{ error }}</p>
    <div v-if="list && !list.items.length" class="card px-6 py-10 text-center">
      <h2 class="font-medium">{{ e('emptyTitle') }}</h2>
      <p class="mx-auto mt-1 max-w-xl text-sm text-gray-500 dark:text-dark-300">{{ e('emptyText') }}</p>
    </div>
    <ul v-else-if="list" class="grid gap-3 xl:grid-cols-2">
      <li v-for="item in list.items" :key="item.id" class="card flex flex-col gap-3 p-4" :data-testid="'api-' + item.id">
        <div class="flex items-start gap-3">
          <div class="min-w-0 flex-1">
            <h2 class="truncate font-semibold" :class="{ 'text-gray-400 dark:text-dark-400': item.disabled }">{{ item.name }}</h2>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-300">{{ summary(item) }}</p>
          </div>
          <Toggle :model-value="!item.disabled" :disabled="busy" :aria-label="e('switch')" data-testid="api-switch" @update:model-value="on => replace(item, { ...item, disabled: !on })" />
        </div>
        <button type="button" class="address" :title="e('copyAddress')" data-testid="api-copy" @click="copyToClipboard(root + '/apis/' + item.id, e('copied'))">
          <span class="min-w-0 truncate">{{ root }}/apis/{{ item.id }}</span>
          <Icon name="copy" size="sm" class="shrink-0" aria-hidden="true" />
        </button>
        <div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
          <button type="button" class="link" :class="{ warn: accounts && !count(item) && !item.disabled }" data-testid="api-accounts" @click="serving = item">{{ !accounts ? e('accounts') : count(item) ? t('customUpstream.list.accountCount', { count: count(item) }) : e('noAccounts') }}</button>
          <button type="button" class="link" data-testid="api-tasks" :hidden="!item.async" @click="tasks = item">{{ e('tasks') }}</button>
          <span class="ml-auto" />
          <button type="button" class="link" data-testid="api-edit" @click="open({ existing: item })">{{ t('common.edit') }}</button>
          <button type="button" class="link" @click="open({ copy: item })">{{ e('copy') }}</button>
          <button type="button" class="link danger" data-testid="api-delete" @click="deleting = item">{{ t('common.delete') }}</button>
        </div>
      </li>
    </ul>

    <CustomApiEditor
      v-if="editor" :key="editor.key" :existing="editor.existing" :copy="editor.copy" :taken="list?.items.map(item => item.id) ?? []" :root="root" :busy="busy" :error="error"
      @save="save" @close="editor = undefined"
    />
    <CustomApiAccounts v-if="serving && accounts" v-model="accounts" :api="serving" @close="serving = undefined" />
    <CustomApiTasks v-if="tasks" :api="tasks" @close="tasks = undefined" />
    <ConfirmDialog
      :show="!!deleting" :title="t('customUpstream.list.deleteTitle', { name: deleting?.name })" :message="e('deleteText')" :confirm-text="t('common.delete')" danger
      @confirm="remove" @cancel="deleting = undefined"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { customUpstreamAPI, type CustomApi, type CustomApiAccount, type Revised } from '@/api/admin/customUpstream'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import { siteRoot } from '@/components/modelPlaza/plazaSamples'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import CustomApiAccounts from './CustomApiAccounts.vue'
import CustomApiEditor from './CustomApiEditor.vue'
import CustomApiTasks from './CustomApiTasks.vue'
import { upstreamErrorText } from './customApiText'

const { t } = useI18n()
const e = (key: string) => t('customUpstream.list.' + key)
const { copyToClipboard } = useClipboard()
const appStore = useAppStore()
const root = computed(() => siteRoot(appStore.cachedPublicSettings?.api_base_url, window.location.origin))

const list = ref<Revised<CustomApi>>()
const accounts = ref<CustomApiAccount[]>()
const busy = ref(false)
const error = ref('')
let opened = 0
const editor = ref<{ key: number; existing?: CustomApi; copy?: CustomApi }>()
const serving = ref<CustomApi>()
const tasks = ref<CustomApi>()
const deleting = ref<CustomApi>()

const count = (item: CustomApi) => accounts.value?.filter(account => account.apis.includes(item.id)).length ?? 0
const summary = (item: CustomApi) => t('customUpstream.list.summary', {
  kind: e(item.async ? 'async' : 'direct'),
  price: item.usage.kind === 'units' ? t('customUpstream.list.perUnit', { unit: t('customUpstream.units.' + (item.usage.unit || 'other')) }) : e(item.usage.kind)
})

function open(start: { existing?: CustomApi; copy?: CustomApi } = {}) {
  error.value = ''
  editor.value = { key: ++opened, ...start }
}

async function store(items: CustomApi[]): Promise<boolean> {
  if (!list.value || busy.value) return false
  busy.value = true
  error.value = ''
  try {
    list.value = await customUpstreamAPI.saveApis({ revision: list.value.revision, items })
    return true
  } catch (problem) {
    error.value = upstreamErrorText(problem, t)
    return false
  } finally {
    busy.value = false
  }
}
const replace = (item: CustomApi, next: CustomApi) => store(list.value!.items.map(other => other.id === item.id ? next : other))
async function save(api: CustomApi) {
  const existing = editor.value?.existing
  if (!await (existing ? replace(existing, api) : store([...list.value!.items, api]))) return
  editor.value = undefined
  appStore.showSuccess(e('saved'))
  // Nothing works until an account serves it.
  if (accounts.value && !count(api)) serving.value = api
}
async function remove() {
  const item = deleting.value
  deleting.value = undefined
  if (item) await store(list.value!.items.filter(other => other.id !== item.id))
}

onMounted(async () => {
  const [apis, offered] = await Promise.allSettled([customUpstreamAPI.apis(), customUpstreamAPI.accounts()])
  if (apis.status === 'fulfilled') list.value = apis.value
  if (offered.status === 'fulfilled') accounts.value = offered.value
  const failed = [apis, offered].find(result => result.status === 'rejected')
  if (failed?.status === 'rejected') error.value = upstreamErrorText(failed.reason, t)
})
</script>

<style scoped>
.alert-error { @apply rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950 dark:text-red-200; }
.address { @apply flex w-full items-center justify-between gap-3 rounded-lg bg-gray-50 px-3 py-2 text-left font-mono text-xs text-gray-700 transition hover:bg-gray-100 dark:bg-dark-900/50 dark:text-dark-100 dark:hover:bg-dark-700; }
.link { @apply font-medium text-primary-700 hover:underline dark:text-primary-300; }
.link.warn { @apply text-amber-700 dark:text-amber-300; }
.link.danger { @apply text-red-600 dark:text-red-300; }
</style>
