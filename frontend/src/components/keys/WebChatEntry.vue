<template>
  <template v-if="enabled">
    <div v-if="dashboard" class="flex flex-wrap items-center gap-3 rounded-xl border border-gray-200 bg-white px-4 py-3 dark:border-dark-700 dark:bg-dark-800">
      <Icon name="chat" class="text-primary-600 dark:text-primary-400" size="lg" />
      <div class="min-w-0 flex-1">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('webChat.title') }}</h2>
        <p class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ t('webChat.hint') }}</p>
      </div>
      <NewFeatureBadge v-if="auth.isAdmin" :user-id="auth.user?.id" :notice-id="NEW_FEATURE_NOTICES.webChat" />
      <button class="btn btn-primary btn-sm" data-testid="dashboard-chat" :disabled="busy" @click="choose('chat')">{{ t('webChat.start') }}</button>
    </div>
    <div v-else class="grid gap-2 sm:grid-cols-3">
      <div v-for="action in actions" :key="action" class="relative">
      <button type="button" :disabled="busy" :data-testid="'keys-top-' + action"
        class="flex w-full items-center gap-3 rounded-xl border border-gray-200 bg-white px-4 py-3 text-left text-sm font-medium text-gray-800 hover:border-primary-500 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-100 dark:hover:border-primary-400"
        @click="choose(action)">
        <Icon :name="action === 'chat' ? 'chat' : action === 'cc' ? 'upload' : 'externalLink'" size="md" class="text-primary-600 dark:text-primary-400" />
        <span class="flex-1">{{ t(labels[action]) }}</span>
        <span aria-hidden="true">→</span>
      </button>
      <NewFeatureBadge v-if="action === 'chat' && auth.isAdmin" class="absolute right-1 top-1" compact :user-id="auth.user?.id" :notice-id="NEW_FEATURE_NOTICES.webChat" />
      </div>
    </div>
    <BaseDialog :show="!!mode" :title="mode ? t(labels[mode]) : ''" width="normal" @close="close">
      <p class="mb-3 text-sm text-gray-500 dark:text-dark-300">{{ t('webChat.select') }}</p>
      <p v-if="error" role="alert" class="text-sm text-red-500">{{ t('webChat.error') }}</p>
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <template v-else>
        <div class="max-h-80 space-y-2 overflow-auto">
          <button v-for="key in choices" :key="key.id" type="button" class="btn btn-secondary w-full justify-between" :disabled="busy" @click="select(key)">
            <span class="truncate">{{ key.name }} · #{{ key.id }}</span>
            <span class="truncate text-xs">{{ key.group?.name }}</span>
          </button>
        </div>
        <RouterLink v-if="!choices.length && !error" to="/keys" class="btn btn-secondary" @click="close">{{ t('webChat.empty') }}</RouterLink>
        <div v-if="pages > 1" class="mt-3 flex items-center justify-between">
          <button class="btn btn-secondary" :disabled="busy || page === 1" @click="load(page - 1)">{{ t('pagination.previous') }}</button>
          {{ page }} / {{ pages }}
          <button class="btn btn-secondary" :disabled="busy || page === pages" @click="load(page + 1)">{{ t('pagination.next') }}</button>
        </div>
      </template>
    </BaseDialog>
  </template>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { apiClient } from '@/api/client'
import { list } from '@/api/keys'
import type { ApiKey } from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { openChat } from '@/api/webChat'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ dashboard?: boolean; hideCc?: boolean; importsDisabled?: boolean }>()
const emit = defineEmits<{ cc: [key: ApiKey]; magpie: [key: ApiKey] }>()
const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const labels = { cc: 'webChat.cc', magpie: 'keys.importToMagpie', chat: 'webChat.try' }
type Action = keyof typeof labels
const actions = computed<Action[]>(() => props.hideCc ? ['magpie', 'chat'] : ['cc', 'magpie', 'chat'])
const enabled = ref(false)
const mode = ref<Exclude<Action, 'chat'>>()
const choices = ref<ApiKey[]>([])
const loading = ref(false)
const busy = ref(false)
const error = ref(false)
const page = ref(1)
const pages = ref(1)
let request = 0

onMounted(async () => {
  try {
    enabled.value = (await apiClient.get('/web-chat/status')).data?.enabled === true
  } catch { /* Optional integration. */ }
})
function close() {
  request++
  choices.value = []
  mode.value = undefined
}
onUnmounted(close)
async function load(n: number) {
  const id = ++request
  loading.value = true
  error.value = false
  choices.value = []
  try {
    const result = await list(n, 50, { status: 'active' })
    if (id !== request) return
    choices.value = result.items.filter(k => !!k.key && k.status === 'active')
    page.value = n
    pages.value = result.pages
  } catch {
    if (id === request) error.value = true
  } finally {
    if (id === request) loading.value = false
  }
}
function choose(action: Action) {
  if (busy.value) return
  if (action === 'chat') return start()
  mode.value = action
  void load(1)
}
async function start(key?: Pick<ApiKey, 'id'>) {
  if (busy.value || !enabled.value) return
  busy.value = true
  try {
    await openChat(key?.id)
    close()
  } catch {
    app.showError(t('webChat.error'))
  } finally {
    busy.value = false
  }
}
function select(key: ApiKey) {
  if (props.importsDisabled) return app.showInfo(t('common.loading'))
  if (mode.value === 'cc') emit('cc', key)
  else emit('magpie', key)
  close()
}
defineExpose({ enabled, busy, start })
</script>
