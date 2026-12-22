<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import Pagination from '@/components/common/Pagination.vue'
import type { PaginatedResponse } from '@/types'
import AppEditor from './AppEditor.vue'
import AppIcon from './AppIcon.vue'
import { appPayload, blank, type OAuthApp as App } from './appForm'

const props = defineProps<{ admin?: boolean }>()
const { t } = useI18n()
const stepUp = useStepUp()
const base = '/admin/oauth-apps'
const lists = ['redirect_uris', 'allowed_parent_origins', 'allowed_models'] as const
interface Row { app: App; grants: number; requests: number; app_actual_cost: string }
interface Grant {
  icon?: string
  id: number; user_id: number; client_id: string; name: string; scope: string
  key_name: string; key_last4: string; last_used_at: string; app_actual_cost: string
}
const pageSize = 20
const apps = ref({ items: [] as Row[], page: 1, total: 0 })
const grants = ref({ items: [] as Grant[], page: 1, total: 0 })
const selected = ref('')
const form = ref(blank())
const initialForm = ref(blank())
const editing = ref(false)
const creating = ref(false)
const sameSettings = computed(() => !creating.value &&
  JSON.stringify({ ...initialForm.value, icon: '' }) === JSON.stringify({ ...form.value, icon: '' }))
const busy = ref(false)
const error = ref('')
const secret = ref('')
const grantPath = (client = selected.value) => props.admin ? `${base}/${client}/grants` : '/user/app-grants'

async function perform(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await fn() }
  catch (e) {
    if (isStepUpCancelled(e)) return
    if (isStepUpBlocked(e)) {
      error.value = t(stepUpBlockReason(e) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
        ? 'stepUp.adminApiKeyForbidden' : 'stepUp.notEnabled')
      return
    }
    error.value = (e as {message?: string})?.message || t('apps.error')
  }
  finally { busy.value = false }
}
async function fetchPage<T>(path: string, page: number): Promise<PaginatedResponse<T>> {
  const { data } = await apiClient.get<PaginatedResponse<T> | T[]>(path, { params: { page, page_size: pageSize } })
  if (Array.isArray(data)) {
    const pages = Math.ceil(data.length / pageSize)
    page = Math.min(page, Math.max(1, pages))
    return { items: data.slice((page - 1) * pageSize, page * pageSize), total: data.length, page, page_size: pageSize, pages }
  }
  if (page > 1 && page > data.pages) return fetchPage<T>(path, Math.max(1, data.pages))
  return data
}
async function load() {
  if (props.admin) apps.value = await fetchPage<Row>(base, apps.value.page)
  if (!props.admin || selected.value) grants.value = await fetchPage<Grant>(grantPath(), grants.value.page)
}
function showApps(page: number) {
  void perform(async () => {
    apps.value = await fetchPage<Row>(base, page)
    selected.value = ''
  })
}
onMounted(() => perform(load))
function edit(app?: App) {
  error.value = ''
  creating.value = !app
  form.value = app ? JSON.parse(JSON.stringify(app)) : blank()
  for (const key of [...lists, 'allowed_scopes', 'required_scopes'] as const) form.value[key] ??= []
  initialForm.value = JSON.parse(JSON.stringify(form.value))
  editing.value = true
}
function save() {
  void perform(async () => {
    if (sameSettings.value) {
      const { client_id, icon } = form.value
      if (icon !== initialForm.value.icon) {
        await stepUp.run(() => apiClient.put(`${base}/${client_id}/icon`, { icon }))
      }
    } else {
      const data = appPayload(form.value, initialForm.value.quota)
      data.required_scopes = data.required_scopes.filter(s => data.allowed_scopes.includes(s))
      for (const key of lists) data[key] = data[key].map(v => v.trim()).filter(Boolean)
      if (creating.value) secret.value = (await stepUp.run(() => apiClient.post(base, data))).data.client_secret
      else await stepUp.run(() => apiClient.put(`${base}/${data.client_id}`, data))
    }
    editing.value = false
    selected.value = ''
    await load()
  })
}
function action(app: App, op: 'rotate' | 'delete' | 'toggle') {
  if (!window.confirm(`${app.name}: ${t('apps.confirm')} ${op === 'toggle' ? t('apps.change') : ''}`)) return
  void perform(async () => {
    const path = `${base}/${app.client_id}`
    if (op === 'rotate') secret.value = (await stepUp.run(() => apiClient.post(`${path}/rotate`))).data.client_secret
    else if (op === 'delete') await stepUp.run(() => apiClient.delete(path))
    else await stepUp.run(() => apiClient.put(path, { ...app, status: app.status === 'active' ? 'disabled' : 'active' }))
    selected.value = ''
    await load()
  })
}
function showGrants(client: string, page = 1) {
  void perform(async () => {
    grants.value = await fetchPage<Grant>(grantPath(client), page)
    selected.value = client
  })
}
function revoke(g: Grant) {
  if (!window.confirm(`${t('apps.revoke')} ${g.name} (#${g.user_id})?`)) return
  const path = `${grantPath()}/${g.id}`
  void perform(async () => {
    if (props.admin) await stepUp.run(() => apiClient.delete(path))
    else await apiClient.delete(path)
    await load()
  })
}
</script>

<template>
  <AppLayout>
    <section class="space-y-4 text-sm text-gray-900 dark:text-gray-100" :aria-busy="busy">
      <SmartOpsPageHeader v-if="admin" :title="t('apps.title')" :description="t('apps.adminDescription')">
        <template #actions>
          <button class="btn btn-primary gap-2" :disabled="busy" @click="edit()"><Icon name="plus" size="sm" />{{ t('apps.create') }}</button>
        </template>
      </SmartOpsPageHeader>
      <header v-else class="flex flex-wrap items-center justify-between gap-3">
        <h1 class="text-xl font-semibold">{{ t('apps.grants') }}</h1>
      </header>
      <p v-if="error && !editing" role="alert" class="text-red-600">{{ error }}</p>
      <p class="text-xs text-gray-500">{{ t('apps.retention') }}</p>
      <div v-if="admin" class="overflow-x-auto">
        <table class="w-full whitespace-nowrap text-left">
          <thead class="text-gray-500"><tr>
            <th>{{ t('apps.name') }}</th><th>{{ t('apps.grants') }}</th><th>{{ t('apps.calls') }}</th><th>{{ t('apps.spend') }}</th><th />
          </tr></thead>
          <tbody><tr v-for="{ app, grants: count, requests, app_actual_cost } in apps.items" :key="app.client_id">
            <td><div class="flex items-center gap-3"><AppIcon :value="app.icon" size="sm" /><div><strong>{{ app.name }}</strong><div class="font-mono text-xs text-gray-500">{{ app.client_id }}</div></div></div></td>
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
      <Pagination v-if="admin && apps.total > pageSize" :page="apps.page" :total="apps.total" :page-size="pageSize"
        :show-page-size-selector="false" @update:page="showApps" />
      <h2 v-if="selected" class="font-semibold">{{ selected }} · {{ t('apps.grants') }}</h2>
      <template v-if="!admin || selected">
        <article v-for="g in grants.items" :key="g.id" class="flex flex-wrap items-center justify-between gap-4 border-b py-4 dark:border-dark-700">
          <AppIcon :value="g.icon" />
          <div class="min-w-0 flex-1 space-y-1 break-words">
            <strong>{{ g.name }} · {{ g.client_id }}</strong> <span v-if="admin">{{ t('apps.user') }} #{{ g.user_id }}</span>
            <p>{{ g.scope.split(/\s+/).map(s => t(`apps.scopes.${s}`)).join(' · ') }}</p>
            <p v-if="g.key_name" class="font-mono">{{ g.key_name }} · ****{{ g.key_last4 }}</p>
            <p class="text-gray-500">{{ t('apps.last') }}: {{ g.last_used_at ? new Date(g.last_used_at).toLocaleString() : '-' }} · {{ t('apps.spend') }}: {{ g.app_actual_cost }}</p>
          </div>
          <button class="btn btn-secondary text-red-600" :disabled="busy" @click="revoke(g)">{{ t('apps.revoke') }}</button>
        </article>
        <Pagination v-if="grants.total > pageSize" :page="grants.page" :total="grants.total" :page-size="pageSize"
          :show-page-size-selector="false" @update:page="showGrants(selected, $event)" />
      </template>
      <p v-if="!busy && !error && !(admin && !selected ? apps : grants).items.length" class="py-8 text-center text-gray-500">{{ t('apps.empty') }}</p>
    </section>
    <AppEditor v-if="editing" v-model="form" :creating="creating" :busy="busy" :error="error" :same-settings="sameSettings"
      @save="save" @clear="error = ''" @close="editing = false" />
    <BaseDialog :show="!!secret" title="Client secret" @close="secret = ''">
      <p>{{ t('apps.once') }}</p><code class="my-4 block select-all break-all">{{ secret }}</code>
      <button class="btn btn-primary" @click="secret = ''">{{ t('common.close') }}</button>
    </BaseDialog>
  </AppLayout>
  <TotpStepUpDialog v-if="admin" :controller="stepUp" />
</template>

<style scoped>
th, td { @apply border-b border-gray-200 px-2 py-3 dark:border-dark-700; }
td button:hover { @apply text-primary-600; }
</style>
