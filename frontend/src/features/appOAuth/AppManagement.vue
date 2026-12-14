<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ admin?: boolean }>()
const { t } = useI18n()
const base = '/admin/oauth-apps'
const scopes = ['profile', 'email', 'models:read', 'inference:invoke', 'usage:read', 'balance:read', 'offline_access']
const lists = ['redirect_uris', 'allowed_parent_origins', 'allowed_models'] as const
const fields = ['name', 'icon', 'description', 'launch_url', 'default_model'] as const
function blank() {
  return {
    client_id: '', name: '', icon: '', description: '', launch_url: '', default_model: '',
    group_id: 0, quota: 0, display_mode: 'window', consent_mode: 'confirm', status: 'disabled',
    allowed_scopes: ['profile'], required_scopes: ['profile'], auto_create_key: false,
    allowed_models: [] as string[], redirect_uris: [] as string[], allowed_parent_origins: [] as string[]
  }
}
type App = ReturnType<typeof blank>
interface Row { app: App; grants: number; requests: number; app_actual_cost: string }
interface Grant {
  id: number; user_id: number; client_id: string; name: string; scope: string
  key_name: string; key_last4: string; last_used_at: string; app_actual_cost: string
}
const rows = ref<Row[]>([])
const grants = ref<Grant[]>([])
const selected = ref('')
const form = ref(blank())
const editing = ref(false)
const creating = ref(false)
const busy = ref(false)
const error = ref('')
const secret = ref('')
const grantPath = () => props.admin ? `${base}/${selected.value}/grants` : '/user/app-grants'

async function perform(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await fn() }
  catch (e) { error.value = (e as {message?: string})?.message || t('apps.error') }
  finally { busy.value = false }
}
async function load() {
  if (props.admin) rows.value = (await apiClient.get<Row[]>(base)).data
  if (!props.admin || selected.value) grants.value = (await apiClient.get<Grant[]>(grantPath())).data
}
onMounted(() => perform(load))
function edit(app?: App) {
  error.value = ''
  creating.value = !app
  form.value = app ? JSON.parse(JSON.stringify(app)) : blank()
  for (const key of [...lists, 'allowed_scopes', 'required_scopes'] as const) form.value[key] ??= []
  editing.value = true
}
function save() {
  void perform(async () => {
    const data = { ...form.value }
    data.required_scopes = data.required_scopes.filter(s => data.allowed_scopes.includes(s))
    for (const key of lists) data[key] = data[key].map(v => v.trim()).filter(Boolean)
    if (creating.value) secret.value = (await apiClient.post(base, data)).data.client_secret
    else await apiClient.put(`${base}/${data.client_id}`, data)
    editing.value = false
    selected.value = ''
    await load()
  })
}
function action(app: App, op: 'rotate' | 'delete' | 'toggle') {
  if (!window.confirm(`${app.name}: ${t('apps.confirm')} ${op === 'toggle' ? t('apps.change') : ''}`)) return
  void perform(async () => {
    const path = `${base}/${app.client_id}`
    if (op === 'rotate') secret.value = (await apiClient.post(`${path}/rotate`)).data.client_secret
    else if (op === 'delete') await apiClient.delete(path)
    else await apiClient.put(path, { ...app, status: app.status === 'active' ? 'disabled' : 'active' })
    selected.value = ''
    await load()
  })
}
function showGrants(client: string) {
  if (busy.value) return
  grants.value = []
  selected.value = client
  void perform(load)
}
function revoke(g: Grant) {
  if (!window.confirm(`${t('apps.revoke')} ${g.name} (#${g.user_id})?`)) return
  void perform(async () => { await apiClient.delete(`${grantPath()}/${g.id}`); await load() })
}
</script>

<template>
  <AppLayout>
    <section class="space-y-4 text-sm text-gray-900 dark:text-gray-100" :aria-busy="busy">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <h1 class="text-xl font-semibold">{{ t(admin ? 'apps.title' : 'apps.grants') }}</h1>
        <button v-if="admin" class="btn btn-primary gap-2" :disabled="busy" @click="edit()"><Icon name="plus" size="sm" />{{ t('apps.create') }}</button>
      </header>
      <p v-if="error && !editing" role="alert" class="text-red-600">{{ error }}</p>
      <div v-if="admin" class="overflow-x-auto">
        <table class="w-full whitespace-nowrap text-left">
          <thead class="text-gray-500"><tr>
            <th>{{ t('apps.name') }}</th><th>{{ t('apps.grants') }}</th><th>{{ t('apps.calls') }}</th><th>{{ t('apps.spend') }}</th><th />
          </tr></thead>
          <tbody><tr v-for="{ app, grants: count, requests, app_actual_cost } in rows" :key="app.client_id">
            <td><strong>{{ app.name }}</strong><div class="font-mono text-xs text-gray-500">{{ app.client_id }}</div></td>
            <td><button class="btn btn-secondary gap-2" :title="t('apps.grants')" @click="showGrants(app.client_id)"><Icon name="users" size="sm" />{{ count }}</button></td>
            <td>{{ requests }}</td><td>{{ app_actual_cost }}</td>
            <td><div class="flex items-center justify-end gap-3">
              <label class="flex items-center gap-2"><input type="checkbox" :checked="app.status === 'active'" :disabled="busy" @click.prevent="action(app, 'toggle')">{{ t('apps.active') }}</label>
              <button :title="t('common.edit')" @click="edit(app)"><Icon name="edit" size="sm" /></button>
              <button :title="t('apps.rotate')" @click="action(app, 'rotate')"><Icon name="key" size="sm" /></button>
              <button :title="t('common.delete')" @click="action(app, 'delete')"><Icon name="trash" size="sm" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <h2 v-if="selected" class="font-semibold">{{ selected }} · {{ t('apps.grants') }}</h2>
      <template v-if="!admin || selected">
        <article v-for="g in grants" :key="g.id" class="flex flex-wrap items-center justify-between gap-4 border-b py-4 dark:border-dark-700">
          <div class="min-w-0 space-y-1 break-words">
            <strong>{{ g.name }} · {{ g.client_id }}</strong> <span v-if="admin">{{ t('apps.user') }} #{{ g.user_id }}</span>
            <p>{{ g.scope.split(/\s+/).map(s => t(`apps.scopes.${s}`)).join(' · ') }}</p>
            <p v-if="g.key_name" class="font-mono">{{ g.key_name }} · ****{{ g.key_last4 }}</p>
            <p class="text-gray-500">{{ t('apps.last') }}: {{ g.last_used_at ? new Date(g.last_used_at).toLocaleString() : '-' }} · {{ t('apps.spend') }}: {{ g.app_actual_cost }}</p>
          </div>
          <button class="btn btn-secondary text-red-600" :disabled="busy" @click="revoke(g)">{{ t('apps.revoke') }}</button>
        </article>
      </template>
      <p v-if="!busy && !error && !(admin && !selected ? rows : grants).length" class="py-8 text-center text-gray-500">{{ t('apps.empty') }}</p>
    </section>
    <BaseDialog :show="editing" :title="t(creating ? 'apps.create' : 'common.edit')" @close="editing = false">
      <form class="grid gap-4 text-sm sm:grid-cols-2" @submit.prevent="save">
        <label>Client ID<input v-model.trim="form.client_id" class="input" :disabled="!creating" required pattern="[a-zA-Z0-9_\-]{1,64}"></label>
        <label v-for="key in fields" :key="key">{{ t(`apps.${key}`) }}
          <input v-model.trim="form[key]" class="input" :required="key === 'name'" :type="key === 'launch_url' ? 'url' : 'text'">
        </label>
        <label v-for="key in lists" :key="key" class="sm:col-span-2">{{ t(`apps.${key}`) }}
          <textarea class="input" rows="2" :value="form[key].join('\n')" @input="form[key] = ($event.target as HTMLTextAreaElement).value.split('\n')" />
        </label>
        <label>{{ t('apps.group_id') }}<input v-model.number="form.group_id" type="number" class="input" required min="0"></label>
        <label>{{ t('apps.quota') }}<input v-model.number="form.quota" type="number" class="input" required min="0" step="any"></label>
        <select v-model="form.display_mode" class="input"><option value="window">{{ t('apps.window') }}</option><option value="iframe">{{ t('apps.iframe') }}</option></select>
        <select v-model="form.consent_mode" class="input"><option value="confirm">{{ t('apps.manual') }}</option><option value="auto">{{ t('apps.auto') }}</option></select>
        <label><input v-model="form.auto_create_key" type="checkbox"> {{ t('apps.auto_create_key') }}</label>
        <label><input v-model="form.status" type="checkbox" true-value="active" false-value="disabled"> {{ t('apps.active') }}</label>
        <table class="w-full text-left sm:col-span-2">
          <thead><tr><th>{{ t('apps.permission') }}</th><th>{{ t('apps.allowed') }}</th><th>{{ t('apps.required') }}</th></tr></thead>
          <tbody><tr v-for="s in scopes" :key="s">
            <td>{{ t(`apps.scopes.${s}`) }}</td>
            <td><input v-model="form.allowed_scopes" :aria-label="`${s} ${t('apps.allowed')}`" type="checkbox" :value="s"></td>
            <td><input v-model="form.required_scopes" :aria-label="`${s} ${t('apps.required')}`" type="checkbox" :value="s" :disabled="!form.allowed_scopes.includes(s)"></td>
          </tr></tbody>
        </table>
        <p v-if="!creating" class="text-amber-600 sm:col-span-2">{{ t('apps.change') }}</p>
        <p v-if="error" role="alert" class="text-red-600 sm:col-span-2">{{ error }}</p>
        <button class="btn btn-primary sm:col-span-2" :disabled="busy">{{ t('common.save') }}</button>
      </form>
    </BaseDialog>
    <BaseDialog :show="!!secret" title="Client secret" @close="secret = ''">
      <p>{{ t('apps.once') }}</p><code class="my-4 block select-all break-all">{{ secret }}</code>
      <button class="btn btn-primary" @click="secret = ''">{{ t('common.close') }}</button>
    </BaseDialog>
  </AppLayout>
</template>

<style scoped>
th, td { @apply border-b border-gray-200 px-2 py-3 dark:border-dark-700; }
td button:hover { @apply text-primary-600; }
</style>
