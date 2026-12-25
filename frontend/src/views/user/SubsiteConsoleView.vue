<template>
<AppLayout><div class="collaboration-page space-y-6">
 <UserPageHeader :title="t('companySites.title')" :description="t('companySites.description')"><template #actions><button class="btn btn-secondary" :disabled="busy" @click="load">{{t('common.refresh')}}</button></template></UserPageHeader>
 <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-red-700 dark:bg-red-950">{{error}}</p>

 <!-- 分站中心开通页（未开通时） -->
 <template v-if="!site">
  <div class="card p-6 sm:p-8">
   <h2 class="text-2xl font-bold">{{t('companySites.opening.heroTitle')}}</h2>
   <p class="mt-2 text-gray-500">{{t('companySites.opening.heroSubtitle')}}</p>
  </div>
  <div class="grid items-start gap-6 lg:grid-cols-2">
   <div class="space-y-6">
    <section class="card p-6">
     <h3 class="text-sm font-medium text-gray-500">{{t('companySites.opening.preview')}}</h3>
     <div class="mt-4 overflow-hidden rounded-xl border dark:border-dark-700">
      <div class="flex items-center gap-2 border-b bg-gray-50 px-4 py-2 dark:bg-dark-800"><span class="h-2.5 w-2.5 rounded-full bg-red-400"></span><span class="h-2.5 w-2.5 rounded-full bg-yellow-400"></span><span class="h-2.5 w-2.5 rounded-full bg-green-400"></span><span class="ml-2 truncate text-xs text-gray-500">{{previewAddress || t('companySites.opening.previewAddressPending')}}</span></div>
      <div class="flex items-center gap-4 p-5">
       <img v-if="logo" :src="logo" alt="" class="h-14 w-14 rounded-xl object-contain"/>
       <span v-else class="flex h-14 w-14 items-center justify-center rounded-xl bg-primary-100 text-xl font-bold text-primary-700 dark:bg-dark-700">{{previewInitial}}</span>
       <div class="min-w-0"><p class="truncate text-lg font-semibold">{{name || t('companySites.opening.previewNamePlaceholder')}}</p><p class="truncate text-sm text-gray-500">{{previewAddress || t('companySites.opening.previewAddressPending')}}</p></div>
      </div>
     </div>
    </section>
    <section class="card p-6">
     <h3 class="font-semibold">{{t('companySites.opening.capabilities')}}</h3>
     <ul class="mt-4 space-y-4">
      <li v-for="cap in capabilities" :key="cap.title" class="flex gap-3"><span class="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-primary-100 text-xs font-bold text-primary-700 dark:bg-dark-700">✓</span><div><p class="font-medium">{{cap.title}}</p><p class="text-sm text-gray-500">{{cap.desc}}</p></div></li>
     </ul>
    </section>
   </div>

   <form class="card space-y-5 p-6" @submit.prevent="submitOpening">
    <h3 class="font-semibold">{{t('companySites.opening.formTitle')}}</h3>
    <label class="block">{{t('companySites.name')}}<input v-model="name" required maxlength="100" class="input mt-2 w-full"/></label>
    <div>
     <span class="mb-2 block">{{t('companySites.opening.logoUpload')}}</span>
     <ImageUpload v-model="logo" mode="image" size="sm" :max-size="300 * 1024" :hint="t('companySites.opening.logoHint')"/>
     <input v-model="logo" type="url" class="input mt-2 w-full" :placeholder="t('companySites.opening.logoUrlPlaceholder')"/>
    </div>
    <fieldset>
     <legend class="mb-2">{{t('companySites.opening.domainMode')}}</legend>
     <div class="flex flex-wrap gap-2">
      <label v-if="suffixes.length" class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2" :class="domainMode==='platform' ? 'border-primary-500' : 'dark:border-dark-700'"><input v-model="domainMode" type="radio" value="platform"/>{{t('companySites.opening.domainPlatform')}}</label>
      <label class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2" :class="domainMode==='custom' ? 'border-primary-500' : 'dark:border-dark-700'"><input v-model="domainMode" type="radio" value="custom"/>{{t('companySites.opening.domainCustom')}}</label>
      <label class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2" :class="domainMode==='none' ? 'border-primary-500' : 'dark:border-dark-700'"><input v-model="domainMode" type="radio" value="none"/>{{t('companySites.opening.domainLater')}}</label>
     </div>
     <div v-if="domainMode==='platform'" class="mt-3 space-y-3">
      <div class="flex flex-wrap items-end gap-2">
       <label class="min-w-0 flex-1">{{t('companySites.opening.prefix')}}<input v-model="prefix" class="input mt-2 w-full" placeholder="my-site" autocomplete="off"/></label>
       <span class="pb-3 text-gray-400">.</span>
       <label>{{t('companySites.opening.suffix')}}<select v-model="suffix" class="input mt-2 w-full"><option v-for="s in suffixes" :key="s" :value="s">{{s}}</option></select></label>
      </div>
      <p class="text-xs text-gray-500">{{t('companySites.opening.prefixHint',{min:prefixMinLength})}}</p>
      <p v-if="prefixError" class="text-xs text-red-600">{{prefixError}}</p>
     </div>
     <div v-else-if="domainMode==='custom'" class="mt-3 space-y-2">
      <input v-model="customDomain" class="input w-full" placeholder="ai.example.com" :aria-label="t('companySites.opening.customDomain')" autocomplete="off"/>
      <p class="text-xs text-gray-500">{{t('companySites.opening.customDomainHint')}}</p>
     </div>
    </fieldset>
    <label class="block">{{t('companySites.opening.adminPassword')}}<input v-model="adminPassword" type="password" required autocomplete="new-password" class="input mt-2 w-full"/><span class="mt-1 block text-xs text-gray-500">{{t('companySites.opening.adminPasswordHint')}}</span></label>
    <div v-if="openingConfig" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-800">
     <p v-if="openingConfig.opening_fee > 0"><span class="font-medium">{{t('companySites.opening.feeLabel')}}：{{formatTeamUsd(openingConfig.opening_fee)}}</span><span class="mt-1 block text-sm text-gray-500">{{t('companySites.opening.feeHint')}}</span></p>
     <p v-else class="font-medium">{{t('companySites.opening.feeFree')}}</p>
    </div>
    <fieldset>
     <legend class="mb-2 font-medium">{{t('companySites.opening.declarationTitle')}}</legend>
     <label v-for="(text, i) in declarations" :key="i" class="mb-2 flex items-start gap-2 text-sm"><input v-model="declarationChecks[i]" type="checkbox" class="mt-0.5"/><span>{{text}}</span></label>
    </fieldset>
    <CaptchaChallenge v-if="captchaEnabled" ref="captchaRef" :turnstile-enabled="turnstileEnabled" :turnstile-site-key="turnstileSiteKey" :tencent-enabled="tencentEnabled" :tencent-app-id="tencentAppId" :tencent-region="tencentRegion" :aliyun-enabled="aliyunEnabled" :aliyun-scene-id="aliyunSceneId" :aliyun-prefix="aliyunPrefix" :aliyun-region="aliyunRegion" @verify="onCaptchaVerify" @expire="onCaptchaExpire" @error="onCaptchaExpire"/>
    <button class="btn btn-primary w-full" :disabled="busy || !canSubmit">{{t('companySites.opening.submit')}}</button>
   </form>
  </div>
  <div v-if="receipt" class="card p-6"><p>{{t('companySites.dnsHint')}}</p><code class="mt-2 block break-all">_sub2api-verification.{{receipt.domain}} TXT {{receipt.verification_token}}</code></div>
 </template>

 <template v-else>
 <div class="card flex flex-wrap items-center justify-between gap-4 p-5"><div><h2 class="font-semibold">{{site.site_name}}</h2><p class="text-sm text-gray-500">{{t(`companySites.status.${site.status}`)}}<span v-if="site.opening_fee_status==='charged'"> · {{t('companySites.feeStatus.charged')}} {{formatTeamUsd(site.opening_fee_amount)}}</span><span v-else-if="site.opening_fee_status==='refunded'"> · {{t('companySites.feeStatus.refunded')}}</span></p></div><router-link class="btn btn-secondary" to="/teams">{{t('teams.title')}}</router-link></div>
 <ConsoleTabs id="subsite-console" v-model="tab" :label="t('companySites.title')" :items="tabs"/>
 <form v-if="tab==='brand'" class="card grid gap-4 p-6 sm:grid-cols-2" @submit.prevent="saveBrand">
  <label>{{t('companySites.name')}}<input v-model="site.site_name" required maxlength="100" class="input mt-2 w-full"/></label>
  <label>{{t('companySites.subtitle')}}<input v-model="site.site_subtitle" maxlength="200" class="input mt-2 w-full"/></label>
  <div><span class="mb-2 block">{{t('companySites.logo')}}</span><ImageUpload v-model="site.logo_url" mode="image" size="sm" :max-size="300 * 1024" :hint="t('companySites.opening.logoHint')"/><input v-model="site.logo_url" type="url" class="input mt-2 w-full" placeholder="https://"/></div>
  <label>{{t('companySites.contact')}}<input v-model="site.contact_url" type="url" class="input mt-2 w-full" placeholder="https://"/></label>
  <label class="sm:col-span-2">{{t('companySites.footer')}}<input v-model="site.footer_text" maxlength="500" class="input mt-2 w-full"/></label>
  <button class="btn btn-primary sm:col-span-2" :disabled="busy">{{t('common.save')}}</button>
 </form>
 <section v-if="tab==='domains'" class="card space-y-5 p-6">
  <form class="flex flex-wrap gap-3" @submit.prevent="addDomain"><input v-model="domain" required class="input min-w-0 flex-1" placeholder="ai.example.com" :aria-label="t('companySites.domain')"/><button class="btn btn-primary" :disabled="busy">{{t('companySites.addDomain')}}</button></form>
  <div v-if="receipt" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-800"><p>{{t('companySites.dnsHint')}}</p><code class="mt-2 block break-all">_sub2api-verification.{{receipt.domain}} TXT {{receipt.verification_token}}</code></div>
  <ul class="space-y-3"><li v-for="d in domains" :key="d.id" class="flex flex-wrap items-center justify-between gap-3 border-b pb-3"><div><span class="font-medium">{{d.domain}}</span><p class="text-xs text-gray-500">{{d.status}}<span v-if="d.kind==='platform'"> · {{t('companySites.opening.domainPlatform')}}</span><span v-else-if="d.kind==='custom'"> · {{t('companySites.opening.domainCustom')}}</span></p></div><button class="btn btn-secondary" :disabled="busy||d.status==='revoked'" @click="verify(d.id)">{{t('companySites.verify')}}</button></li></ul>
  <SubsiteDomainGuidePanel variant="provider-steps" :provider="provider" :domain="domain||domains[0]?.domain||'ai.example.com'" cname-target="" @select-provider="provider=$event"/>
  <p class="text-sm text-gray-500">{{t('companySites.tlsHint')}}</p>
 </section>
 <section v-if="tab==='groups'" class="card space-y-4 p-6">
  <p class="text-sm text-gray-500">{{ t('companySites.pricingHint') }}</p>
  <form v-for="g in groups" :key="g.group_id" class="grid items-end gap-3 border-b pb-4 sm:grid-cols-4" @submit.prevent="saveGroup(g)">
   <p v-if="g.floor != null">{{ g.display_name || g.group_name }}</p>
   <label v-else>{{ g.group_name }}<input v-model="g.display_name" class="input mt-2 w-full"/></label>
   <p>{{ t('companySites.purchase') }} {{ g.floor ?? g.purchase_multiplier }}×</p>
   <label>
    {{ t('companySites.sale') }}
    <span v-if="g.effective_sell_multiplier != null" class="font-medium">{{ g.effective_sell_multiplier }}×</span>
    <input v-model.number="g.sell_multiplier" type="number" required
      :min="g.floor ?? g.purchase_multiplier" max="100" step="0.000001" class="input mt-2 w-full"/>
   </label>
   <div class="flex items-center gap-3">
    <input v-if="g.enabled != null" v-model="g.enabled" type="checkbox" :aria-label="t('companySites.enabled')"/>
    <button class="btn btn-primary" :disabled="busy">{{ t('common.save') }}</button>
   </div>
  </form>
 </section>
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
import ImageUpload from '@/components/common/ImageUpload.vue'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import SubsiteDomainGuidePanel from '@/components/user/subsite/SubsiteDomainGuidePanel.vue'
import {subsitesAPI,type Subsite,type SubsiteDomain,type SubsiteGroup,type SubsiteCustomer,type SubsiteLedger,type SubsiteOpeningConfig} from '@/api/subsites'
import {useAppStore} from '@/stores'
import {extractTeamErrorMessage,formatTeamUsd} from '@/utils/teamFormat'
const {t}=useI18n();const appStore=useAppStore();const site=ref<Subsite|null>(null);const tab=ref('brand');const name=ref('');const domain=ref('');const busy=ref(false);const error=ref('');const domains=ref<SubsiteDomain[]>([]);const groups=ref<SubsiteGroup[]>([]);const customers=ref<SubsiteCustomer[]>([]);const ledger=ref<SubsiteLedger|null>(null);const receipt=ref<SubsiteDomain|null>(null);const provider=ref<'cloudflare'|'aliyun'|'dnspod'|'other'>('other')
const tabs=computed(()=>['brand','domains','groups','customers','ledger'].map(key=>({key,label:t(`companySites.${key}`)})))
// Opening form state
const openingConfig=ref<SubsiteOpeningConfig|null>(null);const logo=ref('');const domainMode=ref<'platform'|'custom'|'none'>('custom');const prefix=ref('');const suffix=ref('');const customDomain=ref('');const adminPassword=ref('');const declarationChecks=ref<boolean[]>([false,false,false])
const suffixes=computed(()=>openingConfig.value?.platform_domain_suffixes??[])
const prefixMinLength=computed(()=>openingConfig.value?.platform_prefix_min_length??5)
const reservedPrefixes=computed(()=>openingConfig.value?.platform_reserved_prefixes??[])
const prefixError=computed(()=>{
 if(domainMode.value!=='platform')return ''
 const p=prefix.value.trim().toLowerCase()
 if(!p)return ''
 if(p.length<prefixMinLength.value)return t('companySites.opening.prefixTooShort',{min:prefixMinLength.value})
 if(reservedPrefixes.value.includes(p))return t('companySites.opening.prefixReserved')
 return ''
})
const declarations=computed(()=>[t('companySites.opening.declaration1'),t('companySites.opening.declaration2'),t('companySites.opening.declaration3')])
const capabilities=computed(()=>[
 {title:t('companySites.opening.capHosting'),desc:t('companySites.opening.capHostingDesc')},
 {title:t('companySites.opening.capBranding'),desc:t('companySites.opening.capBrandingDesc')},
 {title:t('companySites.opening.capAI'),desc:t('companySites.opening.capAIDesc')},
 {title:t('companySites.opening.capDomain'),desc:t('companySites.opening.capDomainDesc')},
])
const previewAddress=computed(()=>{
 if(domainMode.value==='platform'&&suffix.value)return `${prefix.value.trim()||'my-site'}.${suffix.value}`
 if(domainMode.value==='custom')return customDomain.value.trim()
 return ''
})
const previewInitial=computed(()=> (name.value.trim()||t('companySites.opening.previewNamePlaceholder')).slice(0,1).toUpperCase())
const passwordBytes=computed(()=>new TextEncoder().encode(adminPassword.value).length)
const canSubmit=computed(()=> name.value.trim()!=='' && passwordBytes.value>=12 && passwordBytes.value<=72 && declarationChecks.value.every(Boolean)
 && (domainMode.value!=='platform' || (/^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(prefix.value.trim()) && prefix.value.trim().length>=prefixMinLength.value && !reservedPrefixes.value.includes(prefix.value.trim().toLowerCase()) && suffix.value!==''))
 && (domainMode.value!=='custom' || customDomain.value.trim()!==''))
// Captcha (platform-wide mechanism, same wiring as registration)
const pub=computed(()=>appStore.cachedPublicSettings)
const turnstileEnabled=computed(()=>Boolean(pub.value?.turnstile_enabled&&pub.value?.turnstile_site_key))
const turnstileSiteKey=computed(()=>pub.value?.turnstile_site_key??'')
const tencentEnabled=computed(()=>Boolean(pub.value?.tencent_captcha_enabled&&pub.value?.tencent_captcha_app_id))
const tencentAppId=computed(()=>pub.value?.tencent_captcha_app_id??'')
const tencentRegion=computed(()=>pub.value?.tencent_captcha_region??'cn')
const aliyunEnabled=computed(()=>Boolean(pub.value?.aliyun_captcha_enabled&&pub.value?.aliyun_captcha_scene_id&&pub.value?.aliyun_captcha_prefix))
const aliyunSceneId=computed(()=>pub.value?.aliyun_captcha_scene_id??'')
const aliyunPrefix=computed(()=>pub.value?.aliyun_captcha_prefix??'')
const aliyunRegion=computed(()=>pub.value?.aliyun_captcha_region??'cn')
const actionCaptchaEnabled=computed(()=>tencentEnabled.value||aliyunEnabled.value)
const captchaEnabled=computed(()=>turnstileEnabled.value||actionCaptchaEnabled.value)
const captchaRef=ref<InstanceType<typeof CaptchaChallenge>|null>(null);const captchaToken=ref('');const captchaRandstr=ref('')
function onCaptchaVerify(token:string,randstr=''){captchaToken.value=token;captchaRandstr.value=randstr}
function onCaptchaExpire(){captchaToken.value='';captchaRandstr.value=''}
async function action(fn:()=>Promise<unknown>){if(busy.value)return;busy.value=true;error.value='';try{await fn()}catch(e){error.value=extractTeamErrorMessage(e,t('common.error'))}finally{busy.value=false}}
async function refresh(){const rows=await subsitesAPI.list();site.value=rows[0]??null;if(site.value){const id=site.value.id;const results=await Promise.all([subsitesAPI.domains(id),subsitesAPI.groups(id),subsitesAPI.customers(id),subsitesAPI.ledger(id)]);[domains.value,groups.value,customers.value,ledger.value]=results}else{openingConfig.value=await subsitesAPI.openingConfig().catch(()=>null);if(suffixes.value.length){if(!suffix.value)suffix.value=suffixes.value[0];if(domainMode.value==='custom'&&!customDomain.value)domainMode.value='platform'}}}
const load=()=>action(async()=>{await appStore.fetchPublicSettings().catch(()=>undefined);await refresh()})
const submitOpening=()=>action(async()=>{
 let turnstileToken='';let tencentTicket='';let tencentRandstr=''
 if(actionCaptchaEnabled.value){
  const proof=await captchaRef.value?.verifyAction()
  if(!proof){error.value=t('companySites.opening.captchaRequired');return}
  if(tencentEnabled.value){tencentTicket=proof.token;tencentRandstr=proof.randstr}else{turnstileToken=proof.token}
 }else if(turnstileEnabled.value){
  if(!captchaToken.value){error.value=t('companySites.opening.captchaRequired');return}
  turnstileToken=captchaToken.value
 }
 const result=await subsitesAPI.create({site_name:name.value.trim(),logo_url:logo.value||undefined,domain_mode:domainMode.value,platform_prefix:domainMode.value==='platform'?prefix.value.trim():undefined,platform_suffix:domainMode.value==='platform'?suffix.value:undefined,custom_domain:domainMode.value==='custom'?customDomain.value.trim():undefined,admin_password:adminPassword.value,turnstile_token:turnstileToken||undefined,tencent_ticket:tencentTicket||undefined,tencent_randstr:tencentRandstr||undefined})
 receipt.value=result.domain?.verification_token?result.domain:null
 captchaRef.value?.reset();onCaptchaExpire()
 await refresh()
})
const saveBrand=()=>action(async()=>{if(site.value)await subsitesAPI.brand(site.value.id,site.value)})
const addDomain=()=>action(async()=>{if(!site.value)return;receipt.value=await subsitesAPI.addDomain(site.value.id,domain.value);domains.value=await subsitesAPI.domains(site.value.id)})
const verify=(id:number)=>action(async()=>{if(!site.value)return;await subsitesAPI.verify(site.value.id,id);domains.value=await subsitesAPI.domains(site.value.id)})
const saveGroup = (group: SubsiteGroup) => action(async () => {
  if (!site.value) return
  const id = site.value.id
  await subsitesAPI.saveGroup(id, group)
  groups.value = await subsitesAPI.groups(id)
})
onMounted(load)
</script>
