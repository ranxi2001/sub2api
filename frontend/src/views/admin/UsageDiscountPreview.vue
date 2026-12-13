<template>
  <AppLayout>
    <SmartOpsNav />
    <section class="card space-y-4 p-5">
      <header><p class="text-xs font-semibold text-amber-700 dark:text-amber-300">{{ t('usageDiscount.off') }}</p><h1 class="mt-2 text-2xl font-semibold">{{ t('usageDiscount.title') }}</h1></header>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.scope') }}</p>
      <form class="flex flex-wrap items-end gap-4" @submit.prevent="preview">
        <label>{{ t('usageDiscount.group') }}<select v-model="groupId" class="input mt-1" required><option value="">—</option><option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option></select></label>
        <label>{{ t('usageDiscount.minimum') }}<input v-model="minSpend" class="input mt-1" type="number" step="0.00000001" min="0" required /></label>
        <label>{{ t('usageDiscount.top') }}<input v-model.number="topN" type="number" min="1" max="100" required class="input mt-1" /></label>
        <label>{{ t('usageDiscount.cap') }}<input v-model.number="cap" type="number" min="0.01" max="10" step="0.01" required class="input mt-1" /></label>
        <button class="btn btn-primary" :disabled="busy || !groupId">{{ t(busy ? 'usageDiscount.loading' : 'usageDiscount.preview') }}</button>
      </form>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ t('usageDiscount.error') }}</p>
    </section>
    <section v-if="report" class="card mt-5 space-y-3 p-5" aria-live="polite">
      <h2 class="text-lg font-semibold">{{ report.day }} · {{ t('usageDiscount.receipts') }}</h2>
      <p class="text-sm">{{ t('usageDiscount.metrics', {group: report.group_id, paid: report.paid, pending: report.pending, missing: report.unproven, known: report.known_costs, total: report.accounts}) }}</p>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.caveat') }}</p>
      <div class="overflow-x-auto"><table class="w-full text-left text-sm tabular-nums"><thead><tr><th v-for="key in columns" :key="key" class="p-2">{{ t('usageDiscount.' + key) }}</th></tr></thead>
        <tbody><tr v-for="r in report.rows" :key="r.user_id" class="border-t dark:border-dark-700"><td class="p-2">{{ r.rank }}</td><td>#{{ r.user_id }}</td><td>{{ r.spent }}</td><td>{{ r.target_percent }}%</td><td>{{ r.manual_rate ?? '—' }}</td><td>{{ r.estimated_rate ?? '—' }}</td></tr></tbody></table></div>
      <p v-if="!report.rows.length" class="text-sm text-gray-500">{{ t('usageDiscount.empty') }}</p>
    </section>
  </AppLayout>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'
import { apiClient } from '@/api/client'
import { getAll } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
interface Report { day:string; group_id:number; paid:number; pending:number; unproven:number; known_costs:number; accounts:number; rows:{rank:number;user_id:number;spent:number;target_percent:number;manual_rate:number|null;estimated_rate:number|null}[] }
const { t } = useI18n()
const columns = ['rank','user','spend','discount','manual','estimate']
const groups=ref<AdminGroup[]>([]), groupId=ref<number|''>(''), minSpend=ref(''), topN=ref(40), cap=ref(10)
const report=ref<Report|null>(null), error=ref(false), busy=ref(false)
let controller:AbortController|undefined
const mountController=new AbortController()
onMounted(async()=>{try {groups.value=(await getAll(undefined,mountController.signal)).filter(g=>g.subscription_type==='standard')} catch {if(!mountController.signal.aborted) error.value=true}})
function clear(){controller?.abort(); controller=undefined; busy.value=false; report.value=null; error.value=false}
watch([groupId,minSpend,topN,cap],clear)
onUnmounted(()=>{clear(); mountController.abort()})
async function preview(){clear(); const req=new AbortController();controller=req;busy.value=true
  try {const {data}=await apiClient.get<Report>('/admin/usage/discount-preview',{params:{group_id:groupId.value,min_spend:String(minSpend.value),top_n:topN.value,max_bps:Math.round(cap.value*100)},signal:req.signal,timeout:30000}); if(!req.signal.aborted) report.value=data}
  catch {if(!req.signal.aborted) error.value=true} finally {if(controller===req) busy.value=false}
}
</script>
