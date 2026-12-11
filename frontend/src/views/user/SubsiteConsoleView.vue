<template>
<AppLayout><div class="collaboration-page space-y-6">
 <UserPageHeader :title="t('companySites.title')" :description="t('companySites.description')"><template #actions><button class="btn btn-secondary" :disabled="busy" @click="load">{{t('common.refresh')}}</button></template></UserPageHeader>
 <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-red-700 dark:bg-red-950">{{error}}</p>
 <form v-if="!site" class="card space-y-4 p-6" @submit.prevent="create"><label class="block">{{t('companySites.name')}}<input v-model="name" required maxlength="100" class="input mt-2 w-full"/></label><button class="btn btn-primary" :disabled="busy">{{t('companySites.apply')}}</button></form>
 <template v-else>
 <div class="card flex flex-wrap items-center justify-between gap-4 p-5"><div><h2 class="font-semibold">{{site.site_name}}</h2><p class="text-sm text-gray-500">{{t(`companySites.status.${site.status}`)}}</p></div><router-link class="btn btn-secondary" to="/teams">{{t('teams.title')}}</router-link></div>
 <ConsoleTabs id="subsite-console" v-model="tab" :label="t('companySites.title')" :items="tabs"/>
 <form v-if="tab==='brand'" class="card grid gap-4 p-6 sm:grid-cols-2" @submit.prevent="saveBrand">
  <label>{{t('companySites.name')}}<input v-model="site.site_name" required maxlength="100" class="input mt-2 w-full"/></label>
  <label>{{t('companySites.subtitle')}}<input v-model="site.site_subtitle" maxlength="200" class="input mt-2 w-full"/></label>
  <label>{{t('companySites.logo')}}<input v-model="site.logo_url" type="url" class="input mt-2 w-full" placeholder="https://"/></label>
  <label>{{t('companySites.contact')}}<input v-model="site.contact_url" type="url" class="input mt-2 w-full" placeholder="https://"/></label>
  <label class="sm:col-span-2">{{t('companySites.footer')}}<input v-model="site.footer_text" maxlength="500" class="input mt-2 w-full"/></label>
  <button class="btn btn-primary sm:col-span-2" :disabled="busy">{{t('common.save')}}</button>
 </form>
 <section v-if="tab==='domains'" class="card space-y-5 p-6">
  <form class="flex flex-wrap gap-3" @submit.prevent="addDomain"><input v-model="domain" required class="input min-w-0 flex-1" placeholder="ai.example.com" :aria-label="t('companySites.domain')"/><button class="btn btn-primary" :disabled="busy">{{t('companySites.addDomain')}}</button></form>
  <div v-if="receipt" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-800"><p>{{t('companySites.dnsHint')}}</p><code class="mt-2 block break-all">_sub2api-verification.{{receipt.domain}} TXT {{receipt.verification_token}}</code></div>
  <ul class="space-y-3"><li v-for="d in domains" :key="d.id" class="flex flex-wrap items-center justify-between gap-3 border-b pb-3"><div><span class="font-medium">{{d.domain}}</span><p class="text-xs text-gray-500">{{d.status}}</p></div><button class="btn btn-secondary" :disabled="busy||d.status==='revoked'" @click="verify(d.id)">{{t('companySites.verify')}}</button></li></ul>
  <SubsiteDomainGuidePanel variant="provider-steps" :provider="provider" :domain="domain||domains[0]?.domain||'ai.example.com'" cname-target="" @select-provider="provider=$event"/>
  <p class="text-sm text-gray-500">{{t('companySites.tlsHint')}}</p>
 </section>
 <section v-if="tab==='groups'" class="card space-y-4 p-6"><p class="text-sm text-gray-500">{{t('companySites.pricingHint')}}</p><form v-for="g in groups" :key="g.group_id" class="grid items-end gap-3 border-b pb-4 sm:grid-cols-4" @submit.prevent="saveGroup(g)"><label>{{g.group_name}}<input v-model="g.display_name" class="input mt-2 w-full"/></label><p>{{t('companySites.purchase')}} {{g.purchase_multiplier}}×</p><label>{{t('companySites.sale')}}<input v-model.number="g.sell_multiplier" type="number" :min="g.purchase_multiplier" max="100" step="0.000001" class="input mt-2 w-full"/></label><div class="flex items-center gap-3"><input v-model="g.enabled" type="checkbox" :aria-label="t('companySites.enabled')"/><button class="btn btn-primary" :disabled="busy">{{t('common.save')}}</button></div></form></section>
 <section v-if="tab==='customers'" class="card overflow-x-auto p-5"><table class="w-full text-left text-sm"><thead><tr><th>{{t('companySites.customer')}}</th><th>{{t('companySites.balance')}}</th><th>{{t('common.status')}}</th></tr></thead><tbody><tr v-for="u in customers" :key="u.id" class="border-t"><td class="py-3">{{u.username||u.email}}</td><td>{{formatTeamUsd(u.balance)}}</td><td>{{u.status}}</td></tr></tbody></table></section>
 <section v-if="tab==='ledger'" class="space-y-4"><div class="grid gap-4 sm:grid-cols-3"><div v-for="key in ['commission','pending','settled'] as const" :key="key" class="card p-5"><p>{{t(`companySites.${key}`)}}</p><strong class="mt-2 block text-2xl">{{formatTeamUsd(ledger?.totals[key])}}</strong></div></div><div class="card overflow-x-auto p-5"><p class="mb-4 text-sm text-gray-500">{{t('companySites.settlementHint')}}</p><table class="w-full text-left text-sm"><thead><tr><th>{{t('companySites.customer')}}</th><th>{{t('companySites.spend')}}</th><th>{{t('companySites.purchase')}}</th><th>{{t('companySites.commission')}}</th></tr></thead><tbody><tr v-for="entry in ledger?.entries" :key="entry.id" class="border-t"><td class="py-3">#{{entry.user_id}}</td><td>{{formatTeamUsd(entry.actual_cost)}}</td><td>{{formatTeamUsd(entry.purchase_amount)}}</td><td>{{formatTeamUsd(entry.commission_amount)}}</td></tr></tbody></table></div></section>
 </template>
</div></AppLayout>
</template>
<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {useI18n} from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserPageHeader from '@/components/user/UserPageHeader.vue'
import ConsoleTabs from '@/components/common/ConsoleTabs.vue'
import SubsiteDomainGuidePanel from '@/components/user/subsite/SubsiteDomainGuidePanel.vue'
import {subsitesAPI,type Subsite,type SubsiteDomain,type SubsiteGroup,type SubsiteCustomer,type SubsiteLedger} from '@/api/subsites'
import {extractTeamErrorMessage,formatTeamUsd} from '@/utils/teamFormat'
const {t}=useI18n();const site=ref<Subsite|null>(null);const tab=ref('brand');const name=ref('');const domain=ref('');const busy=ref(false);const error=ref('');const domains=ref<SubsiteDomain[]>([]);const groups=ref<SubsiteGroup[]>([]);const customers=ref<SubsiteCustomer[]>([]);const ledger=ref<SubsiteLedger|null>(null);const receipt=ref<SubsiteDomain|null>(null);const provider=ref<'cloudflare'|'aliyun'|'dnspod'|'other'>('other')
const tabs=computed(()=>['brand','domains','groups','customers','ledger'].map(key=>({key,label:t(`companySites.${key}`)})))
async function action(fn:()=>Promise<unknown>){if(busy.value)return;busy.value=true;error.value='';try{await fn()}catch(e){error.value=extractTeamErrorMessage(e,t('common.error'))}finally{busy.value=false}}
async function refresh(){const rows=await subsitesAPI.list();site.value=rows[0]??null;if(site.value){const id=site.value.id;const results=await Promise.all([subsitesAPI.domains(id),subsitesAPI.groups(id),subsitesAPI.customers(id),subsitesAPI.ledger(id)]);[domains.value,groups.value,customers.value,ledger.value]=results}}
const load=()=>action(refresh)
const create=()=>action(async()=>{await subsitesAPI.create(name.value);await refresh()})
const saveBrand=()=>action(async()=>{if(site.value)await subsitesAPI.brand(site.value.id,site.value)})
const addDomain=()=>action(async()=>{if(!site.value)return;receipt.value=await subsitesAPI.addDomain(site.value.id,domain.value);domains.value=await subsitesAPI.domains(site.value.id)})
const verify=(id:number)=>action(async()=>{if(!site.value)return;await subsitesAPI.verify(site.value.id,id);domains.value=await subsitesAPI.domains(site.value.id)})
const saveGroup=(g:SubsiteGroup)=>action(async()=>{if(site.value)await subsitesAPI.saveGroup(site.value.id,g)})
onMounted(load)
</script>
