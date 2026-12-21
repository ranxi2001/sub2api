<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { appRequest, embeddedRequest, type AppLaunch } from '@/utils/embedded-url'
import AppIcon from './AppIcon.vue'

interface Preview {
  name: string
  icon?: string
  description: string
  scope: string
  quota: number
  default_model: string
  group_id: number
  request_id: string
  billing_mode: string
  needs_confirmation: boolean
}
const props = defineProps<{ client?: string }>()
const auth = useAuthStore()
const locationOrigin = window.location.origin
const user = auth.user?.id
const route = useRoute()
const { t } = useI18n()
const app = ref<AppLaunch>()
const frame = ref<HTMLIFrameElement>()
const preview = ref<Preview>()
const busy = ref(false)
const failed = ref(false)
const ready = ref(false)
const errorKey = ref('apps.error')
function fail(error: unknown) {
  const reason = (error as { reason?: string })?.reason
  if (reason && ['group_unavailable', 'model_unavailable', 'app_disabled', 'invalid_scope'].includes(reason)) {
    errorKey.value = `apps.${reason}`
  }
  failed.value = true
}
let closed = false
let callback = ''
let state = ''
let pendingNavigation = ''

function loaded() {
  if (current() && pendingNavigation && frame.value?.src === pendingNavigation) {
    ready.value = true
    pendingNavigation = ''
  }
}

function current() {
  return !closed && !!user && auth.user?.id === user
}
async function decide(approved: boolean) {
  if (!current() || !preview.value || busy.value) return
  busy.value = true
  try {
    const { data } = await apiClient.post<{callback_url: string}>('/app-oauth/decision', {
      request_id: preview.value.request_id, approved
    })
    if (!current()) return
    const target = new URL(data.callback_url)
    if (target.searchParams.get('state') !== state || data.callback_url.split('?')[0] !== callback) throw Error()
    preview.value = undefined
    if (!props.client) window.location.replace(target.href)
    else if (frame.value && app.value?.redirect_uris.includes(callback)) {
      pendingNavigation = target.href
      frame.value.src = target.href
    }
    else throw Error()
  } catch (error) { fail(error) }
  finally { busy.value = false }
}
async function start(req: ReturnType<typeof appRequest>) {
  if (!req || !current()) { failed.value = true; return }
  if (busy.value || preview.value || failed.value) return
  ready.value = false
  pendingNavigation = ''
  busy.value = true
  callback = req.redirect_uri
  state = req.state
  try {
    const { data } = await apiClient.post<Preview>('/app-oauth/preview', req)
    if (!current()) return
    preview.value = data
    if (!data.needs_confirmation) {
      busy.value = false
      await decide(true)
    }
  } catch (error) { fail(error) }
  finally { busy.value = false }
}
function receive(event: MessageEvent) {
  if (!app.value || !frame.value) return
  const request = embeddedRequest(event, frame.value.contentWindow, app.value)
  if (request) void start(request)
}
function close() {
  closed = true
  if (app.value && frame.value) {
    frame.value.contentWindow?.postMessage({ type: 'app.oauth.logout', client_id: app.value.client_id }, new URL(app.value.launch_url).origin)
    frame.value.src = 'about:blank'
  }
  app.value = undefined
  preview.value = undefined
}
function storage(e: StorageEvent) {
  if (!e.key || e.key === 'auth_token' && !e.newValue) return close()
  if (e.key !== 'auth_user') return
  try {
    if (!e.newValue || JSON.parse(e.newValue).id !== user) close()
  } catch { close() }
}
onMounted(async () => {
  window.addEventListener('storage', storage)
  if (window.top !== window.self) { failed.value = true; return }
  if (!props.client) return start(appRequest(route.query))
  window.addEventListener('message', receive)
  try {
    const { data } = await apiClient.get<AppLaunch>(`/app-oauth/apps/${encodeURIComponent(props.client)}`)
    if (current() && data.client_id === props.client) app.value = data
  } catch (error) { fail(error) }
})
onBeforeUnmount(() => {
  window.removeEventListener('message', receive)
  window.removeEventListener('storage', storage)
  close()
})
</script>

<template>
  <main class="flex flex-col text-gray-900 dark:text-white" :class="client ? 'h-full' : 'min-h-screen bg-gray-50 dark:bg-dark-950'">
    <a v-if="app" class="btn btn-secondary m-2 gap-2 self-end" :href="app.launch_url" target="_blank" rel="noopener noreferrer"><AppIcon :value="app.icon" size="sm" />{{ t('apps.open') }} {{ app.name }}</a>
    <p v-if="failed" role="alert" class="m-auto p-6 text-red-600">{{ t(errorKey) }}</p>
    <section v-else-if="preview?.needs_confirmation" class="m-auto w-full max-w-lg space-y-4 p-6 text-sm">
      <div class="flex items-center gap-3">
        <AppIcon :value="preview.icon" size="md" />
        <h1 class="min-w-0 break-words text-xl font-semibold">{{ t('apps.authorize') }} {{ preview.name }}</h1>
      </div>
      <p class="break-all">{{ auth.user?.email }} · {{ callback }}</p>
      <p class="break-words">{{ preview.description }}</p>
      <ul class="divide-y dark:divide-dark-700">
        <li v-for="scope in preview.scope.split(/\s+/)" :key="scope" class="py-2">{{ t(`apps.scopes.${scope}`) }}</li>
      </ul>
      <div v-if="preview.scope.split(/\s+/).some(s => s === 'inference:invoke' || s === 'channel:read')" class="border-l-2 border-amber-500 pl-3">
        <p>{{ t('apps.cost') }}</p>
        <p>{{ t(`apps.${preview.billing_mode}`) }} · #{{ preview.group_id }} · {{ preview.default_model }}</p>
        <p>{{ t('apps.quota') }}: {{ preview.quota || t('apps.unlimited') }}</p>
      </div>
      <div class="flex justify-end gap-3">
        <button class="btn btn-secondary" :disabled="busy" @click="decide(false)">{{ t('mcp.deny') }}</button>
        <button class="btn btn-primary" :disabled="busy" @click="decide(true)">{{ t('apps.authorize') }}</button>
      </div>
    </section>
    <iframe v-if="app?.display_mode === 'iframe' && app.allowed_parent_origins.includes(locationOrigin)"
      v-show="ready && !preview && !failed" ref="frame" class="min-h-0 w-full flex-1 border-0" :title="app.name" @load="loaded"
      referrerpolicy="no-referrer" :src="app.launch_url" sandbox="allow-forms allow-scripts allow-same-origin allow-downloads allow-popups" />
  </main>
</template>
