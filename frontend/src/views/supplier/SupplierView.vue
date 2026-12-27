<template>
  <main class="mx-auto max-w-7xl space-y-6 p-6">
    <header class="flex flex-wrap items-center justify-between gap-4"><div><h1 class="text-2xl font-bold">{{ t('supplierPortal.title') }}</h1><p v-if="profile?.name" class="text-sm text-gray-500">{{ profile.name }}</p></div>
      <nav class="flex gap-2"><button v-for="item in tabs" :key="item.key" class="btn" :class="tab===item.key?'btn-primary':'btn-secondary'" @click="tab=item.key">{{ t(`supplierPortal.${item.key}`) }}</button><button class="btn btn-secondary" @click="handleLogout">{{ t('common.logout') }}</button></nav>
    </header>
    <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-red-700">{{ t('supplierPortal.error') }}</p>
    <section v-if="tab==='overview'" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <article v-for="stat in stats" :key="stat.label" class="card p-5"><p class="text-sm text-gray-500">{{ stat.label }}</p><strong class="mt-2 block text-2xl">{{ stat.value }}</strong></article>
      <article v-for="item in overview" :key="item.platform" class="card space-y-2 p-5"><h2 class="font-semibold">{{ item.platform }}</h2><p>{{ t('supplierPortal.rpm') }}: {{ item.rpm }}</p><p>{{ t('supplierPortal.concurrency') }}: {{ item.concurrency }}</p><p>{{ t('supplierPortal.tpm') }}: {{ item.tpm }}</p></article>
      <section v-if="rateChanges.length" class="card overflow-x-auto p-4"><h2 class="mb-3 font-semibold">{{ t('supplierPortal.rateHistory') }}</h2><table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.date') }}</th><th class="p-2">{{ t('supplierPortal.name') }}</th><th class="p-2">{{ t('supplierPortal.oldRate') }}</th><th class="p-2">{{ t('supplierPortal.settlementRate') }}</th></tr></thead><tbody><tr v-for="(change,index) in rateChanges" :key="index" class="border-t"><td class="p-2">{{ change.created_at }}</td><td class="p-2">{{ change.account_name }}</td><td class="p-2">{{ change.old_rate }}</td><td class="p-2">{{ change.new_rate }}</td></tr></tbody></table></section>
    </section>
    <section v-else-if="tab==='accounts'" class="space-y-5">
      <form class="card grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-3" @submit.prevent="createAccount"><h2 class="text-lg font-semibold sm:col-span-full">{{ t('supplierPortal.import') }}</h2>
        <label>{{ t('supplierPortal.name') }}<input v-model.trim="form.name" class="input mt-1 w-full" maxlength="100" required /></label>
        <label>{{ t('supplierPortal.platform') }}<select v-model="form.platform" class="input mt-1 w-full"><option>openai</option><option>anthropic</option><option>gemini</option></select></label>
        <div class="space-y-2">
          <p>{{ t('supplierPortal.key') }}</p>
          <div v-for="(_, index) in keys" :key="index" class="flex items-center gap-2">
            <input v-model.trim="keys[index]" type="password" autocomplete="new-password" :aria-label="`${t('supplierPortal.key')} ${index + 1}`" class="input w-full" required @paste="pasteKeys($event, index)" />
            <button v-if="keys.length > 1" type="button" class="btn btn-secondary" @click="keys.splice(index, 1)">{{ t('common.remove') }}</button>
          </div>
          <p class="input-hint">{{ t('supplierPortal.batchHint') }}</p>
          <p v-if="tooMany" role="alert" class="text-sm text-red-600">{{ t('supplierPortal.batchLimit') }}</p>
          <button type="button" class="btn btn-secondary" :disabled="keys.length >= 100" @click="keys.push('')">{{ t('supplierPortal.addKey') }}</button>
        </div>
        <label>{{ t('supplierPortal.base') }}<input v-model="form.base" class="input mt-1 w-full" /></label>
        <label>{{ t('supplierPortal.declaredRate') }}<input v-model.number="form.rate" type="number" min="0" step="0.01" class="input mt-1 w-full" required /></label>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.allow" type="checkbox" />{{ t('supplierPortal.allowDistillation') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.allowHint') }}</p></div>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.forbidDistillation" type="checkbox" />{{ t('supplierPortal.forbidDistillation') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.forbidDistillationHint') }}</p></div>
        <div class="space-y-2"><label class="flex gap-2"><input v-model="form.forbidCoding" type="checkbox" />{{ t('supplierPortal.forbidCoding') }}</label><p class="text-xs text-gray-500">{{ t('supplierPortal.forbidCodingHint') }}</p></div>
        <button class="btn btn-primary sm:col-span-full" :disabled="busy || tooMany">{{ t('supplierPortal.import') }}</button>
      </form>
      <div class="grid gap-4"><article v-for="account in accounts" :key="account.id" class="card space-y-4 p-5"><header class="flex justify-between"><div><h2 class="font-semibold">{{ account.name }}</h2><p class="text-sm text-gray-500">{{ account.platform }} · {{ account.status }} · {{ t(`supplierPortal.${account.review_status}`) }}</p></div><div class="text-right text-sm">{{ t('supplierPortal.settlementRate') }}: {{ account.settlement_rate ?? '—' }}</div></header>
        <div class="grid gap-2 sm:grid-cols-3"><label class="flex gap-2"><input v-model="account.supply_allow_distillation_group" type="checkbox" @change="save(account)" />{{ t('supplierPortal.allowDistillation') }}</label><label class="flex gap-2"><input v-model="account.supply_forbid_distillation" type="checkbox" @change="save(account)" />{{ t('supplierPortal.forbidDistillation') }}</label><label class="flex gap-2"><input v-model="account.supply_forbid_coding_annotation" type="checkbox" @change="save(account)" />{{ t('supplierPortal.forbidCoding') }}</label></div>
        <div class="flex flex-wrap gap-2">
          <button v-if="account.review_status==='approved'" class="btn btn-secondary" @click="toggle(account)">{{ t(account.schedulable?'supplierPortal.stop':'supplierPortal.start') }}</button>
          <button class="btn btn-secondary text-red-600" :disabled="busy" @click="deleting = account">{{ t('supplierPortal.deleteAccount') }}</button>
        </div>
      </article><p v-if="!accounts.length" class="card p-6 text-gray-500">{{ t('supplierPortal.empty') }}</p></div>
      <ConfirmDialog :show="!!deleting" :title="t('supplierPortal.deleteAccount')" :message="t('supplierPortal.deleteConfirm', { name: deleting?.name })" danger @cancel="deleting = null" @confirm="deleteAccount" />
    </section>
    <section v-else class="card space-y-4 overflow-x-auto p-4"><form class="flex flex-wrap items-end gap-3" @submit.prevent="load"><label>{{ t('supplierPortal.from') }}<input v-model="from" type="date" class="input mt-1 block" /></label><label>{{ t('supplierPortal.to') }}<input v-model="to" type="date" class="input mt-1 block" /></label><button class="btn btn-secondary">{{ t('supplierPortal.apply') }}</button></form><table class="w-full text-left text-sm"><thead><tr><th class="p-3">{{ t('supplierPortal.date') }}</th><th class="p-3">{{ t('supplierPortal.name') }}</th><th v-if="tab==='usage'" class="p-3">{{ t('supplierPortal.model') }}</th><th class="p-3">{{ t('supplierPortal.requests') }}</th><th class="p-3">{{ t('supplierPortal.accrued') }}</th></tr></thead><tbody><tr v-for="(row,index) in report" :key="index" class="border-t"><td class="p-3">{{ row.day }}</td><td class="p-3">{{ row.account_name }}</td><td v-if="tab==='usage'" class="p-3">{{ row.model }}</td><td class="p-3">{{ row.requests }}</td><td class="p-3">{{ row.accrued_amount }}</td></tr></tbody></table></section>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import api from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
const { t } = useI18n(); const router = useRouter(); const authStore = useAuthStore()
async function handleLogout(){try{await authStore.logout()}catch{/* 与主框架一致：退出接口失败也照常回登录页 */}await router.push('/login')}
const tab=ref('overview'); const busy=ref(false);const error=ref(false)
const profile=ref<any>(null);const overview=ref<any[]>([]);const accounts=ref<any[]>([]);const report=ref<any[]>([]);const rateChanges=ref<any[]>([]);const from=ref(new Date(Date.now()-29*86400000).toISOString().slice(0,10));const to=ref(new Date().toISOString().slice(0,10))
const form=reactive({name:'',platform:'openai',base:'',rate:1,allow:false,forbidDistillation:false,forbidCoding:false})
const keys = ref([''])
const tooMany = ref(false)
watch(keys, () => { tooMany.value = false }, { deep: true })
const deleting = ref<{ id: number; name: string } | null>(null)
const tabs=[{key:'overview'},{key:'accounts'},{key:'usage'},{key:'billing'}]
const stats=computed(()=>[{label:t('supplierPortal.requests'),value:profile.value?.today?.requests??0},{label:t('supplierPortal.accrued'),value:profile.value?.today?.accrued_amount??0},...Object.entries(profile.value?.counts??{}).map(([key,value])=>({label:t(`supplierPortal.${key}`),value}))])
async function load(){busy.value=true;error.value=false;try{if(tab.value==='overview'){const r=await api.get('/supplier/overview');profile.value=r.data.profile;overview.value=r.data.items}else if(tab.value==='accounts'){const [a,r]=await Promise.all([api.get('/supplier/accounts'),api.get('/supplier/rate-changes')]);accounts.value=a.data.items;rateChanges.value=r.data.items}else{const r=await api.get(`/supplier/${tab.value}`,{params:{from:from.value,to:to.value}});report.value=r.data.items}}catch{error.value=true}finally{busy.value=false}}
function pasteKeys(event: ClipboardEvent, index: number) {
  const text = event.clipboardData?.getData('text') ?? ''
  if (!/[\r\n]/.test(text)) return
  event.preventDefault()
  const lines = text.split(/[\r\n]+/).map(line => line.trim()).filter(Boolean)
  tooMany.value = keys.value.length - 1 + lines.length > 100
  if (tooMany.value) return
  if (lines.length) keys.value.splice(index, 1, ...lines)
}
async function createAccount() {
  if (busy.value || tooMany.value || !form.name || keys.value.some(key => !key)) return
  const items = keys.value.map((key, index) => {
    const suffix = keys.value.length > 1 ? `-${index + 1}` : ''
    return {
      name: Array.from(form.name).slice(0, 100 - suffix.length).join('') + suffix,
      platform: form.platform, type: 'apikey', credentials: { api_key: key, base_url: form.base },
      declared_rate: form.rate, supply_allow_distillation_group: form.allow,
      supply_forbid_distillation: form.forbidDistillation, supply_forbid_coding_annotation: form.forbidCoding
    }
  })
  busy.value = true
  try {
    await api.post('/supplier/accounts', { items })
    keys.value = ['']
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
async function deleteAccount() {
  if (!deleting.value || busy.value) return
  const { id } = deleting.value
  deleting.value = null
  busy.value = true
  try {
    await api.delete(`/supplier/accounts/${id}`)
    await load()
  } catch { error.value = true } finally { busy.value = false }
}
async function save(account:any){await api.put(`/supplier/accounts/${account.id}`,{supply_allow_distillation_group:account.supply_allow_distillation_group,supply_forbid_distillation:account.supply_forbid_distillation,supply_forbid_coding_annotation:account.supply_forbid_coding_annotation})}
async function toggle(account:any){await api.put(`/supplier/accounts/${account.id}`,{schedulable:!account.schedulable});account.schedulable=!account.schedulable}
watch(tab,load);onMounted(load)
</script>
