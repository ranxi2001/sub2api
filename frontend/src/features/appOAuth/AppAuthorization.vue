<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { allowsParent, appRequest, embeddedRequest, fromEmbeddedApp, type AppLaunch } from '@/utils/embedded-url'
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
const user = auth.user?.id
const route = useRoute()
const { t } = useI18n()
const app = ref<AppLaunch>()
const frame = ref<HTMLIFrameElement>()
const preview = ref<Preview>()
const busy = ref(false)
const phase = ref<'loading' | 'window' | 'connecting' | 'authorizing' | 'confirm' | 'entering' | 'running' | 'failed'>('loading')
const errorKey = ref('apps.requestError')
let timer: number | undefined
function waitForFrame(step: 'connecting' | 'entering') {
  phase.value = step
  timer = window.setTimeout(() => fail({ reason: 'launchTimeout' }), 15000)
}
function reload() {
  window.location.reload()
}
function fail(error: unknown = { reason: 'error' }) {
  if (closed) return
  window.clearTimeout(timer)
  const reason = (error as { reason?: string })?.reason
  if (reason && ['group_unavailable', 'model_unavailable', 'app_disabled', 'invalid_scope',
    'error', 'app_not_found', 'embedError', 'accountChanged', 'launchTimeout', 'startupFailed'].includes(reason)) {
    errorKey.value = `apps.${reason}`
  }
  phase.value = 'failed'
}
let closed = false
let callback = ''
let state = ''
let waitForReady = false
let pendingNavigation = ''

function finishLaunch() {
  if (current() && phase.value === 'entering' && pendingNavigation && frame.value?.src === pendingNavigation) {
    window.clearTimeout(timer)
    phase.value = 'running'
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
      waitForReady = waitForReady && approved
      waitForFrame('entering')
      pendingNavigation = target.href
      frame.value.src = target.href
    }
    else throw Error()
  } catch (error) { fail(error) }
  finally { busy.value = false }
}
async function start(req: ReturnType<typeof appRequest>) {
  if (!req || !current()) return fail()
  if (busy.value || preview.value) return
  window.clearTimeout(timer)
  phase.value = 'authorizing'
  pendingNavigation = ''
  busy.value = true
  callback = req.redirect_uri
  state = req.state
  try {
    const { data } = await apiClient.post<Preview>('/app-oauth/preview', req)
    if (!current()) return
    preview.value = data
    if (data.needs_confirmation) phase.value = 'confirm'
    else {
      busy.value = false
      await decide(true)
    }
  } catch (error) { fail(error) }
  finally { busy.value = false }
}
function receive(event: MessageEvent) {
  if (!app.value || !frame.value || !current()) return
  if (phase.value === 'entering' && waitForReady) {
    if (!fromEmbeddedApp(event, frame.value.contentWindow, app.value) ||
        event.data?.client_id !== app.value.client_id || event.data.state !== state) return
    if (event.data.type === 'app.oauth.ready') finishLaunch()
    if (event.data.type === 'app.oauth.failed') fail({ reason: 'startupFailed' })
    return
  }
  if (phase.value !== 'connecting' && phase.value !== 'running') return
  const request = embeddedRequest(event, frame.value.contentWindow, app.value)
  if (request) {
    waitForReady = event.data.wait_for_ready === true
    void start(request)
  }
}
function close() {
  window.clearTimeout(timer)
  closed = true
  if (app.value && frame.value) {
    frame.value.contentWindow?.postMessage({ type: 'app.oauth.logout', client_id: app.value.client_id }, new URL(app.value.launch_url).origin)
    frame.value.src = 'about:blank'
  }
  app.value = undefined
  preview.value = undefined
}
function accountChanged() {
  fail({ reason: 'accountChanged' })
  close()
}
watch(() => auth.user?.id, accountChanged)
function storage(e: StorageEvent) {
  if (!e.key || e.key === 'auth_token' && !e.newValue) return accountChanged()
  if (e.key !== 'auth_user') return
  try {
    if (!e.newValue || JSON.parse(e.newValue).id !== user) accountChanged()
  } catch { accountChanged() }
}
onMounted(async () => {
  window.addEventListener('storage', storage)
  if (window.top !== window.self || !current()) return fail()
  if (props.client === undefined) return start(appRequest(route.query))
  if (!props.client) return fail({ reason: 'app_not_found' })
  try {
    const { data } = await apiClient.get<AppLaunch>(`/app-oauth/apps/${encodeURIComponent(props.client)}`)
    if (!current()) return
    if (data.client_id !== props.client) return fail({ reason: 'app_not_found' })
    if (new URL(data.launch_url).protocol !== 'https:') return fail()
    app.value = data
    if (data.display_mode === 'window') {
      phase.value = 'window'
      return
    }
    if (data.display_mode !== 'iframe' || !allowsParent(data) || !data.redirect_uris?.length) {
      return fail({ reason: 'embedError' })
    }
    window.addEventListener('message', receive)
    waitForFrame('connecting')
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
    <div v-if="app && phase !== 'window' && phase !== 'failed'" class="m-2 flex flex-wrap justify-end gap-2">
      <button v-if="phase === 'running'" class="btn btn-secondary" @click="reload">{{ t('apps.reloadPage') }}</button>
      <a class="btn btn-secondary gap-2" :href="app.launch_url" target="_blank" rel="noopener noreferrer">
        <AppIcon :value="app.icon" size="sm" />{{ t('apps.open') }} {{ app.name }}
      </a>
    </div>
    <section v-if="phase === 'window' || phase === 'failed'" class="card m-auto flex max-w-md flex-col items-center gap-4 p-6 text-center">
      <template v-if="app">
        <AppIcon :value="app.icon" size="lg" />
        <h1 class="max-w-full break-words text-xl font-semibold">{{ app.name }}</h1>
      </template>
      <p v-if="phase === 'failed'" role="alert" class="text-red-600">{{ t(errorKey) }}</p>
      <p v-else>{{ t('apps.windowHint') }}</p>
      <div class="flex flex-wrap justify-center gap-2">
        <button v-if="phase === 'failed' && client" class="btn btn-secondary" @click="reload">{{ t('apps.reloadPage') }}</button>
        <a v-if="app" class="btn btn-primary" :href="app.launch_url" target="_blank" rel="noopener noreferrer">↗ {{ t('apps.open') }}</a>
      </div>
    </section>
    <section v-else-if="phase === 'confirm' && preview" class="m-auto w-full max-w-lg space-y-4 p-6 text-sm">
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
        <p>{{ t(`apps.${preview.billing_mode}`) }} · #{{ preview.group_id }}<span v-if="preview.default_model"> · {{ preview.default_model }}</span></p>
        <p>{{ t('apps.quota') }}: {{ preview.quota || t('apps.unlimited') }}</p>
      </div>
      <div class="flex justify-end gap-3">
        <button class="btn btn-secondary" :disabled="busy" @click="decide(false)">{{ t('mcp.deny') }}</button>
        <button class="btn btn-primary" :disabled="busy" @click="decide(true)">{{ t('apps.authorize') }}</button>
      </div>
    </section>
    <p v-else-if="phase !== 'running'" role="status" class="m-auto p-6">{{ t(`apps.${phase}`, { name: app?.name }) }}</p>
    <iframe v-if="app?.display_mode === 'iframe' && phase !== 'failed'"
      v-show="phase === 'running'" ref="frame" class="min-h-0 w-full flex-1 border-0" :title="app.name" @load="!waitForReady && finishLaunch()"
      referrerpolicy="no-referrer" :src="app.launch_url" sandbox="allow-forms allow-scripts allow-same-origin allow-downloads allow-popups" />
  </main>
</template>
