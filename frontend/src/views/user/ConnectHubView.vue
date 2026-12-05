<template>
  <AppLayout>
    <div class="mx-auto w-full min-w-0 max-w-4xl space-y-6 pb-8" data-testid="connect-hub">
      <header class="space-y-2">
        <div class="flex flex-wrap items-center gap-3">
          <h1 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ t('connectHub.title') }}</h1>
          <NewFeatureBadge v-if="auth.isAdmin" :notice-id="NEW_FEATURE_NOTICES.connectHub" :user-id="auth.user?.id" />
        </div>
        <p class="text-sm leading-6 text-gray-600 dark:text-gray-400">{{ t('connectHub.description') }}</p>
      </header>

      <section class="card p-4 sm:p-6" aria-labelledby="connect-client-heading">
        <h2 id="connect-client-heading" class="mb-4 font-semibold">{{ t('connectHub.chooseClient') }}</h2>
        <ConnectAgentGrid v-model="selectedClient" :items="clientCards" />
      </section>

      <section class="card space-y-4 p-4 sm:p-6" aria-labelledby="connect-key-heading" :aria-busy="loading">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 id="connect-key-heading" class="font-semibold">{{ t('connectHub.chooseKey') }}</h2>
          <RouterLink :to="{ path: '/keys', query: { create: '1', returnTo: 'connect' } }" class="btn btn-primary min-h-11" data-testid="connect-create">
            {{ t('connectHub.createKey') }}
          </RouterLink>
        </div>
        <form class="flex gap-2" @submit.prevent="page = 1; loadKeys()">
          <label for="connect-search" class="sr-only">{{ t('connectHub.search') }}</label>
          <input id="connect-search" v-model="search" type="search" class="input min-w-0 flex-1" :placeholder="t('connectHub.search')" />
          <button type="submit" class="btn btn-secondary min-h-11" :disabled="loading">{{ t('connectHub.searchButton') }}</button>
        </form>
        <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('connectHub.loading') }}</p>
        <div v-else-if="error" role="alert" class="space-y-2 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-800 dark:border-red-800 dark:bg-red-950/30 dark:text-red-200">
          <p>{{ t('connectHub.loadError') }}</p>
          <button type="button" class="btn btn-secondary" @click="loadKeys()">{{ t('connectHub.retry') }}</button>
        </div>
        <template v-else>
          <p v-if="keys.length === 0" class="text-sm text-gray-600 dark:text-gray-400" data-testid="connect-empty">{{ t('connectHub.empty') }}</p>
          <div v-else>
            <label for="connect-key" class="mb-2 block text-sm">{{ t('connectHub.keyLabel') }}</label>
            <select id="connect-key" v-model="selectedKeyId" class="input w-full min-w-0" data-testid="connect-key-select">
              <option :value="null">{{ t('connectHub.selectKey') }}</option>
              <option v-for="key in keys" :key="key.id" :value="key.id" :disabled="!isConnectKeyUsable(key) || !supportsConnectClient(key, selectedClient)">
                {{ key.name }} · {{ key.group?.name || t('connectHub.noGroup') }}{{ !isConnectKeyUsable(key) || !supportsConnectClient(key, selectedClient) ? ` — ${t('connectHub.unavailable')}` : '' }}
              </option>
            </select>
          </div>
          <div v-if="total > pageSize" class="flex flex-wrap items-center justify-between gap-2 text-sm">
            <button class="btn btn-secondary" :disabled="page <= 1" @click="page--; loadKeys()">{{ t('connectHub.previous') }}</button>
            <span>{{ t('connectHub.page', { page, pages: Math.ceil(total / pageSize) }) }}</span>
            <button class="btn btn-secondary" :disabled="page * pageSize >= total" @click="page++; loadKeys()">{{ t('connectHub.next') }}</button>
          </div>
        </template>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.compatibility') }}</p>
        <RouterLink to="/keys" class="inline-block text-sm text-primary-600 underline dark:text-primary-400">{{ t('connectHub.manageKeys') }}</RouterLink>
      </section>

      <section v-if="guide" class="card space-y-3 p-4 sm:p-6" aria-labelledby="connect-install-heading">
        <h2 id="connect-install-heading" class="font-semibold">{{ t('connectHub.install') }}</h2>
        <a :href="guide.officialDocsUrl" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">{{ t('connectHub.officialDocs') }}</a>
        <div v-for="tab in guide.installTabs" :key="tab.id" class="min-w-0">
          <p class="mb-1 text-xs text-gray-500">{{ tab.label }}</p>
          <pre class="max-w-full overflow-x-auto rounded-lg bg-gray-900 p-3 text-xs text-gray-100"><code>{{ tab.command }}</code></pre>
        </div>
        <p class="text-sm text-gray-600 dark:text-gray-400">{{ t('connectHub.launch') }} <code>{{ guide.launchCommand }}</code></p>
      </section>

      <section class="card space-y-4 p-4 sm:p-6" aria-labelledby="connect-config-heading">
        <h2 id="connect-config-heading" class="font-semibold">{{ t('connectHub.configure') }}</h2>
        <template v-if="selectedKey && canConfigure">
          <dl class="grid min-w-0 gap-3 text-sm sm:grid-cols-2">
            <div class="min-w-0"><dt class="text-gray-500">{{ t('connectHub.keyLabel') }}</dt><dd class="break-words font-medium">{{ selectedKey.name }}</dd></div>
            <div class="min-w-0"><dt class="text-gray-500">{{ t('connectHub.group') }}</dt><dd class="break-words font-medium">{{ selectedKey.group?.name }} · {{ selectedKey.group?.platform }}</dd></div>
          </dl>
          <p v-if="(selectedKey.group_ids?.length || 0) > 1" class="text-sm text-amber-700 dark:text-amber-300">{{ t('connectHub.multiGroup') }}</p>
          <template v-if="selectedClient === 'ccswitch'">
            <label v-if="selectedKey.group?.platform === 'antigravity'" class="block text-sm">
              {{ t('connectHub.importClient') }}
              <select v-model="ccClient" class="input mt-2 w-full"><option value="claude">Claude Code</option><option value="gemini">Gemini CLI</option></select>
            </label>
            <p class="text-sm leading-6 text-gray-600 dark:text-gray-400">{{ t('connectHub.importConsent') }}</p>
            <button type="button" class="btn btn-primary min-h-11" data-testid="connect-import" @click="importKey">{{ t('connectHub.import') }}</button>
            <p v-if="importAttempted" role="status" class="text-sm leading-6 text-gray-600 dark:text-gray-400" data-testid="connect-import-help">{{ t('connectHub.importHelp') }}</p>
          </template>
          <button type="button" class="btn btn-secondary min-h-11" data-testid="connect-manual" @click="openManual">{{ t('connectHub.manual') }}</button>
        </template>
        <p v-else class="text-sm text-gray-600 dark:text-gray-400">{{ t('connectHub.selectHint') }}</p>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.secretHint') }}</p>
      </section>
      <UseKeyModal v-if="showManual && selectedKey && canConfigure" :show="showManual"
        :api-key="selectedKey.key" :base-url="settings?.api_base_url || origin" :site-name="settings?.site_name"
        :platform="selectedKey.group?.platform || null" :allow-messages-dispatch="selectedKey.group?.allow_messages_dispatch || false"
        :initial-client="selectedClient === 'ccswitch' ? undefined : selectedClient" @close="showManual = false" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import ConnectAgentGrid from '@/components/connect/ConnectAgentGrid.vue'
import { CONNECT_GUIDES } from '@/data/connectHubGuides'
import AppLayout from '@/components/layout/AppLayout.vue'
import UseKeyModal from '@/components/keys/UseKeyModal.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { keysAPI } from '@/api/keys'
import { authAPI } from '@/api/auth'
import type { ApiKey } from '@/types'
import { CONNECT_CLIENTS, isConnectKeyUsable, supportsConnectClient, type ConnectClient } from '@/data/connectHub'
import { buildCcSwitchImportDeeplink, CC_SWITCH_USAGE_SCRIPT, type CcSwitchClientType } from '@/utils/ccswitchImport'
import { resolveSiteProviderName } from '@/utils/codexQuickConfig'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const origin = window.location.origin
const keys = ref<ApiKey[]>([])
const settings = ref<Awaited<ReturnType<typeof authAPI.getPublicSettings>> | null>(null)
const selectedClient = ref<ConnectClient>('claude')
const clientCards = computed(() => CONNECT_CLIENTS.filter(client => client !== 'ccswitch' || (settings.value && !settings.value.hide_ccs_import_button)).map(id => ({ id, name: t(`connectHub.clients.${id}`), summary: t(`connectHub.clientHints.${id}`) })))
const guide = computed(() => CONNECT_GUIDES[selectedClient.value])
const selectedKeyId = ref<number | null>(null)
const selectedKey = computed(() => keys.value.find(key => key.id === selectedKeyId.value))
const canConfigure = computed(() => !loading.value && !error.value && !!settings.value && (selectedClient.value !== 'ccswitch' || !settings.value.hide_ccs_import_button) && !!selectedKey.value && isConnectKeyUsable(selectedKey.value) && supportsConnectClient(selectedKey.value, selectedClient.value))
const showManual = ref(false)
const ccClient = ref<CcSwitchClientType>('claude')
const importAttempted = ref(false)
const search = ref('')
const page = ref(1)
const pageSize = 20
const total = ref(0)
const loading = ref(false)
const error = ref(false)
let controller: AbortController | undefined
let sequence = 0
let preferredKeyId = Number(route.query.key) || null

async function loadKeys() {
  if (!auth.user?.id) return
  const returnKeyId = preferredKeyId
  const request = ++sequence
  controller?.abort()
  controller = new AbortController()
  loading.value = true
  error.value = false
  showManual.value = false
  importAttempted.value = false
  try {
    const [result, publicSettings] = await Promise.all([
      keysAPI.list(page.value, pageSize, { search: search.value.trim() }, { signal: controller.signal }),
      authAPI.getPublicSettings()
    ])
    if (request !== sequence) return
    // The return path contains an ID only; fetch it through the authenticated API.
    const preferred = returnKeyId ? await keysAPI.getById(returnKeyId) : null
    if (request !== sequence) return
    settings.value = publicSettings
    if (publicSettings.hide_ccs_import_button && selectedClient.value === 'ccswitch') selectedClient.value = 'claude'
    keys.value = preferred && !result.items.some(key => key.id === preferred.id) ? [preferred, ...result.items] : result.items
    total.value = result.total
    if (preferred) {
      selectedKeyId.value = preferred.id
      if (!supportsConnectClient(preferred, selectedClient.value)) {
        selectedClient.value = CONNECT_CLIENTS.find(client => supportsConnectClient(preferred, client)) || 'claude'
      }
    }
    preferredKeyId = null
    if (!keys.value.some(key => key.id === selectedKeyId.value && isConnectKeyUsable(key) && supportsConnectClient(key, selectedClient.value))) selectedKeyId.value = null
  } catch {
    if (request !== sequence) return
    keys.value = []
    selectedKeyId.value = null
    settings.value = null
    error.value = true
    preferredKeyId = null
  } finally {
    if (request === sequence) loading.value = false
  }
}

watch(selectedClient, () => {
  if (selectedKey.value && !supportsConnectClient(selectedKey.value, selectedClient.value)) selectedKeyId.value = null
  showManual.value = false
  importAttempted.value = false
})
watch(selectedKeyId, () => { showManual.value = false; importAttempted.value = false; ccClient.value = 'claude' })
watch(() => auth.user?.id, (_userId, previousUserId) => {
  if (previousUserId !== undefined) preferredKeyId = null
  sequence++
  controller?.abort()
  keys.value = []
  settings.value = null
  selectedKeyId.value = null
  showManual.value = false
  importAttempted.value = false
  page.value = 1
  search.value = ''
  loading.value = false
  error.value = false
  total.value = 0
  if (auth.user?.id) void loadKeys()
}, { immediate: true })
onUnmounted(() => { sequence++; controller?.abort(); keys.value = []; settings.value = null })

function openManual() {
  if (canConfigure.value && selectedKey.value && isConnectKeyUsable(selectedKey.value)) showManual.value = true
}
function importKey() {
  const key = selectedKey.value
  if (!canConfigure.value || !key || !isConnectKeyUsable(key) || selectedClient.value !== 'ccswitch') return
  const deeplink = buildCcSwitchImportDeeplink({
    baseUrl: settings.value?.api_base_url || origin,
    platform: key.group?.platform,
    clientType: key.group?.platform === 'gemini' ? 'gemini' : ccClient.value,
    providerName: resolveSiteProviderName(settings.value?.site_name),
    apiKey: key.key,
    usageScript: CC_SWITCH_USAGE_SCRIPT
  })
  // This is an explicit secret export to the local client, never a web fallback.
  importAttempted.value = true
  try { window.open(deeplink, '_self') } catch { /* The persistent help also covers unsupported handlers. */ }
}
</script>
