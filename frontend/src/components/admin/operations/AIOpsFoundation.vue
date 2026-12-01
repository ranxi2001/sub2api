<template>
 <section v-if="auth.isAdmin" class="card space-y-5 p-5" data-testid="ai-foundation">
  <div class="flex flex-wrap items-center gap-3"><h2 class="font-semibold">{{ t('aiOpsFoundation.title') }}</h2><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.aiOpsFoundation" :user-id="auth.user?.id" /></div>
  <p class="text-sm text-gray-500">{{ t('aiOpsFoundation.description') }}</p>
  <form class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto_auto] sm:items-end" @submit.prevent="refresh">
   <label class="min-w-0 flex-1 text-sm">{{ t('aiOpsFoundation.group') }}<select v-model.number="groupId" class="input mt-1 w-full" data-testid="ai-foundation-group"><option :value="0">—</option><option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option></select></label>
   <label class="min-w-0 flex-1 text-sm">{{ t('aiOpsFoundation.model') }}<input v-model.trim="model" class="input mt-1 w-full" maxlength="128" required data-testid="ai-foundation-model" /></label>
   <label class="text-sm">{{ t('aiOpsFoundation.window') }}<select v-model.number="minutes" class="input mt-1"><option v-for="n in [5,15,60]" :key="n" :value="n">{{ n }} min</option></select></label>
   <button class="btn btn-secondary" :disabled="loading || !groupId || !model" data-testid="ai-foundation-refresh">{{ t('aiOps.refresh') }}</button>
  </form>
  <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
  <p v-if="loading" role="status" class="text-sm">{{ t('aiOps.loading') }}</p>
  <template v-if="snapshot">
   <p class="text-xs text-gray-500">{{ snapshot.group_name }} · {{ snapshot.scope.model }} · {{ formatTime(snapshot.observed_at) }}</p>
   <div class="grid gap-3 sm:grid-cols-3">
    <div class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800"><p class="text-xs">{{ t('aiOpsFoundation.sla') }}</p><strong>{{ snapshot.sla && snapshot.sla.request_count_sla > 0 ? `${(snapshot.sla.sla * 100).toFixed(2)}%` : '—' }}</strong><p class="text-xs">{{ t('aiOpsFoundation.slaSamples', { n: snapshot.sla?.request_count_sla ?? 0 }) }}</p></div>
    <div class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800"><p class="text-xs">{{ t('aiOpsFoundation.capacityErrors') }}</p><strong>{{ snapshot.capacity_errors }}</strong></div>
    <div class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800"><p class="text-xs">{{ t('aiOpsFoundation.eligible') }}</p><strong>{{ snapshot.eligible_count }} / {{ snapshot.candidates.length }}</strong></div>
   </div>
   <p class="text-xs text-amber-700 dark:text-amber-300">{{ t('aiOpsFoundation.limits') }}</p>
   <div class="flex flex-wrap gap-2 text-xs"><span v-for="(state,source) in snapshot.sources" :key="source" class="rounded border px-2 py-1">{{ t(`aiOpsFoundation.sources.${source}`) }}: {{ t(`aiOpsFoundation.sourceStates.${state}`) }}</span></div>
   <details open><summary class="cursor-pointer text-sm font-semibold">{{ t('aiOpsFoundation.candidates') }}</summary><div class="mt-3 overflow-x-auto"><table class="w-full text-left text-sm"><thead><tr><th>{{ t('aiOpsFoundation.account') }}</th><th>{{ t('aiOpsFoundation.model') }}</th><th>{{ t('aiOpsFoundation.state') }}</th></tr></thead><tbody><tr v-for="account in snapshot.candidates" :key="account.account_id" class="border-t border-gray-100 dark:border-dark-700"><td class="py-2">{{ account.name }} <span class="text-xs text-gray-500">#{{ account.account_id }}</span></td><td>{{ t(account.model_supported?'aiOpsFoundation.supported':'aiOpsFoundation.unsupported') }}</td><td><span v-if="!account.reasons.length">{{ t('aiOpsFoundation.configEligible') }}</span><span v-for="reason in account.reasons" :key="reason" class="mr-2">{{ reasonText(reason) }}</span></td></tr></tbody></table></div></details>
   <details><summary class="cursor-pointer text-sm font-semibold">{{ t('aiOpsFoundation.requests') }}</summary><p class="my-2 text-xs text-gray-500">{{ t('aiOpsFoundation.requestLimit') }}</p><div class="overflow-x-auto"><table class="w-full text-left text-xs"><tbody><tr v-for="request in snapshot.requests" :key="`${request.kind}:${request.id}`" class="border-t border-gray-100 dark:border-dark-700"><td class="py-2">{{ formatTime(request.created_at) }}</td><td>{{ request.status || '—' }} · {{ reasonText(request.category) }}</td><td>{{ request.account_id ? `#${request.account_id}` : t('aiOpsFoundation.noAccount') }}</td><td class="max-w-52 break-all">{{ request.request_id }}</td><td v-if="request.usage_recorded">{{ t('aiOpsFoundation.usageRecorded') }}</td></tr></tbody></table></div></details>
   <details><summary class="cursor-pointer text-sm font-semibold">{{ t('aiOpsFoundation.policy') }}</summary>
    <div class="mt-3 space-y-3 text-sm">
     <p>{{ t('aiOpsFoundation.policyScope') }}</p><p v-if="!controlEnabled" class="text-amber-700">{{ t('aiOpsFoundation.controlOff') }}</p>
     <p>{{ t('aiOpsFoundation.backupOrder') }}</p>
     <label v-for="account in snapshot.candidates.filter(a=>a.backup_eligible && a.group_ids.length===1)" :key="account.account_id" class="flex items-center gap-2"><input v-model="selected" type="checkbox" :value="account.account_id" />{{ account.name }} #{{ account.account_id }}</label>
     <p v-if="!snapshot.candidates.some(a=>a.backup_eligible && a.group_ids.length===1)">{{ t('aiOpsFoundation.noBackup') }}</p>
     <label class="block">{{ t('aiOpsFoundation.mode') }} <select v-model="mode" class="input" data-testid="ai-foundation-mode"><option value="disabled">{{ t('aiOpsFoundation.disabled') }}</option><option value="observe">{{ t('aiOpsFoundation.observe') }}</option><option value="automatic" :disabled="!controlEnabled">{{ t('aiOpsFoundation.automatic') }}</option></select></label>
     <div class="grid gap-3 sm:grid-cols-2"><label>{{ t('aiOpsFoundation.minErrors') }}<input v-model.number="minErrors" type="number" min="1" max="10000" class="input w-full" /></label><label>{{ t('aiOpsFoundation.confirmSeconds') }}<input v-model.number="confirmationSeconds" type="number" min="15" max="600" class="input w-full" /></label><label>{{ t('aiOpsFoundation.cooldownSeconds') }}<input v-model.number="cooldownSeconds" type="number" min="60" max="86400" class="input w-full" /></label><label>{{ t('aiOpsFoundation.dailyLimit') }}<input v-model.number="dailyLimit" type="number" min="1" max="100" class="input w-full" /></label></div>
     <p class="text-xs text-gray-500">{{ t('aiOpsFoundation.defaults' , { errors: minErrors, confirm: confirmationSeconds, cooldown: cooldownSeconds, limit: dailyLimit }) }}</p>
     <label class="flex gap-2"><input v-model="consent" type="checkbox" data-testid="ai-foundation-consent" />{{ t('aiOpsFoundation.consent') }}</label>
     <button type="button" class="btn btn-primary" :disabled="saving || !consent || staleScope || policyReadFailed" data-testid="ai-foundation-save" @click="save">{{ t('aiOpsFoundation.save') }}</button>
     <p v-if="saved" role="status">{{ t('aiOpsFoundation.saved') }}</p>
    </div>
   </details>
  </template>
  <div><div class="flex items-center justify-between gap-3"><h3 class="text-sm font-semibold">{{ t('aiOpsFoundation.incidents') }}</h3><button type="button" class="btn btn-secondary btn-sm" :disabled="refreshingIncidents" @click="refreshIncidents">{{ t('aiOps.refresh') }}</button></div><p v-if="!incidents.length" class="mt-2 text-sm text-gray-500">{{ t('aiOpsFoundation.empty') }}</p>
   <details v-for="incident in incidents" :key="incident.id" class="mt-3 rounded-lg border border-gray-200 p-3 dark:border-dark-700"><summary class="cursor-pointer text-sm">#{{ incident.scope.group_id }} · {{ incident.scope.model }} · {{ stateText(incident.status) }} · {{ formatTime(incident.last_observed) }}</summary>
    <div class="mt-3 space-y-2 text-xs"><p>{{ reasonText(incident.reason) }}</p><p>{{ t('aiOpsFoundation.evidenceCount',{ n:incident.capacity_errors }) }}</p><p v-if="incident.account_id">{{ t('aiOpsFoundation.enabledAccount',{ id:incident.account_id }) }} · {{ formatTime(incident.activated_at ?? '') }}</p><p v-if="incident.propagated_at">{{ t('aiOpsFoundation.propagated') }} · {{ formatTime(incident.propagated_at) }}</p><p>{{ t('aiOpsFoundation.recoveryUsage',{ n:incident.recovery_usage }) }}</p><details v-if="incident.evidence"><summary class="cursor-pointer font-semibold">{{ t('aiOpsFoundation.incidentEvidence') }}</summary><p class="mt-2">{{ formatTime(incident.evidence.observed_at) }}</p><ul class="ml-4 mt-2 list-disc space-y-1"><li v-for="account in incident.evidence.candidates" :key="account.account_id">#{{ account.account_id }} · {{ account.reasons.map(reasonText).join(' / ') || t('aiOpsFoundation.configEligible') }}</li></ul><p v-for="request in incident.evidence.requests" :key="`${request.kind}:${request.id}`" class="mt-2 break-all">{{ formatTime(request.created_at) }} · {{ request.status || '—' }} · {{ request.request_id }} · {{ request.account_id ? `#${request.account_id}` : t('aiOpsFoundation.noAccount') }}</p></details>
     <label class="flex items-center gap-2"><input v-model="investigationConsent[incident.id]" type="checkbox" />{{ t('aiOps.costConsent') }}</label><button type="button" class="btn btn-secondary btn-sm" :disabled="investigating || !investigationConsent[incident.id]" @click="investigate(incident.id)">{{ t('aiOps.runDiagnostic') }}</button><p class="break-all">{{ incident.id }} · {{ incident.evidence_id }}</p></div>
   </details>
  </div>
 </section>
</template>
<script setup lang="ts">
import { computed,onBeforeUnmount,onMounted,ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { getAll } from '@/api/admin/groups'
import { aiOpsFoundationAPI,type Foundation,type FallbackPolicy,type CapacityIncident } from '@/api/admin/aiOpsFoundation'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
const emit=defineEmits<{diagnosis:[id:string]}>()
const investigationConsent=ref<Record<string,boolean>>({}),investigating=ref(false)
const { t,te }=useI18n(); const auth=useAuthStore()
const groups=ref<{id:number;name:string}[]>([]),groupId=ref(0),model=ref(''),minutes=ref(15),snapshot=ref<Foundation|null>(null)
const policies=ref<FallbackPolicy[]>([]),incidents=ref<CapacityIncident[]>([]),selected=ref<number[]>([]),mode=ref<FallbackPolicy['mode']>('observe')
const minErrors=ref(3),confirmationSeconds=ref(30),cooldownSeconds=ref(300),dailyLimit=ref(10)
const loading=ref(false),saving=ref(false),error=ref(''),consent=ref(false),saved=ref(false),controlEnabled=ref(false),policyReadFailed=ref(true)
let alive=true;let controller:AbortController|undefined
const refreshingIncidents=ref(false),editingPolicy=ref<FallbackPolicy|null>(null)
const staleScope=computed(()=>!snapshot.value||snapshot.value.scope.group_id!==groupId.value||snapshot.value.scope.model!==model.value)
const reasonText=(v:string)=>te(`aiOpsFoundation.reasons.${v}`)?t(`aiOpsFoundation.reasons.${v}`):v
const stateText=(v:string)=>te(`aiOpsFoundation.states.${v}`)?t(`aiOpsFoundation.states.${v}`):v
const formatTime=(v:string)=>v?new Date(v).toLocaleString(undefined,{timeZoneName:'short'}): '—'
async function investigate(id:string){
 if(!investigationConsent.value[id]||investigating.value)return
 investigationConsent.value[id]=false;investigating.value=true;error.value=''
 try{const run=await aiOpsFoundationAPI.investigate(id);if(alive)emit('diagnosis',run.id)}catch{if(alive)error.value=t('aiOpsFoundation.investigationUnknown')}finally{if(alive)investigating.value=false}
}
async function refreshIncidents(){
 if(refreshingIncidents.value)return
 refreshingIncidents.value=true
 try{const data=await aiOpsFoundationAPI.incidents();if(alive)incidents.value=data.items}catch{if(alive)error.value=t('aiOpsFoundation.failed')}finally{if(alive)refreshingIncidents.value=false}
}
async function loadMeta(signal?:AbortSignal){
 const [p,i]=await Promise.allSettled([aiOpsFoundationAPI.policies(signal),aiOpsFoundationAPI.incidents(signal)])
 if(!alive||signal?.aborted)return
 if(p.status==='fulfilled'){policies.value=p.value.items;controlEnabled.value=p.value.control_enabled;policyReadFailed.value=false}else{policyReadFailed.value=true;error.value=t('aiOpsFoundation.failed')}
 if(i.status==='fulfilled')incidents.value=i.value.items;else error.value=t('aiOpsFoundation.failed')
}
async function refresh(){
 controller?.abort();controller=new AbortController();const current=controller;loading.value=true;error.value='';saved.value=false;consent.value=false;snapshot.value=null
 try{const value=await aiOpsFoundationAPI.read(groupId.value,model.value,minutes.value,current.signal);if(!alive||current.signal.aborted)return;snapshot.value=value;await loadMeta(current.signal)
 const p=policies.value.find(p=>p.group_id===value.scope.group_id&&p.model===value.scope.model);selected.value=p?.backups.map(b=>b.account_id)??[];editingPolicy.value=p?{...p,backups:p.backups.map(b=>({...b}))}:null;mode.value=p?.mode??'observe';minErrors.value=p?.min_errors??3;confirmationSeconds.value=p?.confirmation_seconds??30;cooldownSeconds.value=p?.cooldown_seconds??300;dailyLimit.value=p?.daily_limit??10
 }catch{if(alive&&!current.signal.aborted)error.value=t('aiOpsFoundation.failed')}finally{if(alive&&!current.signal.aborted)loading.value=false}
}
async function save(){
 if(!snapshot.value||staleScope.value||!consent.value||policyReadFailed.value)return
 const previous=editingPolicy.value
 const p:FallbackPolicy={id:previous?.id??0,revision:previous?.revision??0,group_id:snapshot.value.scope.group_id,model:snapshot.value.scope.model,mode:mode.value,
 backups:selected.value.map(id=>({account_id:id,revision:snapshot.value!.candidates.find(a=>a.account_id===id)?.revision??previous?.backups.find(b=>b.account_id===id)?.revision??-1})),min_errors:minErrors.value,confirmation_seconds:confirmationSeconds.value,cooldown_seconds:cooldownSeconds.value,daily_limit:dailyLimit.value}
 saving.value=true;error.value='';consent.value=false
 try{const result=await aiOpsFoundationAPI.save(p);if(alive){editingPolicy.value=result;saved.value=true;await loadMeta()}}catch{if(alive){policyReadFailed.value=true;error.value=t('aiOpsFoundation.saveUnknown')}}finally{if(alive)saving.value=false}
}
onMounted(async()=>{if(!auth.isAdmin)return;controller=new AbortController();const signal=controller.signal;await loadMeta(signal);try{const list=await getAll(undefined,signal);if(alive&&!signal.aborted)groups.value=list}catch{if(alive&&!signal.aborted)error.value=t('aiOpsFoundation.failed')}})
onBeforeUnmount(()=>{alive=false;controller?.abort()})
</script>
