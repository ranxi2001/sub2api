// Fixture mounts production Vue components and production styles; all values are synthetic.
import { createApp, h, ref, nextTick } from 'vue'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createRouter, createMemoryHistory } from 'vue-router'
import Stats from '/src/components/user/dashboard/UserDashboardStats.vue'
import Charts from '/src/components/user/dashboard/UserDashboardCharts.vue'
import Recent from '/src/components/user/dashboard/UserDashboardRecentUsage.vue'
import Actions from '/src/components/user/dashboard/UserDashboardQuickActions.vue'
import { apiClient } from '/src/api/client.ts'
import { useAuthStore } from '/src/stores/auth'
import { useAppStore } from '/src/stores/app'
import zh from '/src/i18n/locales/zh/index'
import en from '/src/i18n/locales/en/index'
import '/src/style.css'
const query = new URLSearchParams(location.search)
document.documentElement.classList.toggle('dark', query.has('dark'))
const simple = query.has('simple'), lang = query.get('lang') || 'zh'
window.fixtureErrors = []
window.fixtureRequests = []
window.fixtureEvents = []
window.fixtureReady = false
/* THEME_SETUP */
apiClient.defaults.adapter = async config => {
  window.fixtureRequests.push(config.url)
  if (config.method !== 'get' || config.url !== '/keys') throw new Error('Unexpected API ' + config.url)
  return { data: {code:0, data:{items:[{id:1,status:'active',group:{platform:'gemini',allow_batch_image_generation:true}}],pages:1}}, status:200, statusText:'OK', headers:{}, config }
}
const pinia = createPinia()
const auth = useAuthStore(pinia)
auth.user = {id:1,role:'user',balance:128.34,status:'active',email:'fixture@example.invalid'}
auth.token = 'synthetic-fixture'
useAppStore(pinia).cachedPublicSettings = {usage_show_upstream_response_model_to_users:true}
const router = createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]})
await router.push('/dashboard')
router.afterEach(to => window.fixtureEvents.push(to.path))
const stats = {
 total_api_keys:8,active_api_keys:6,today_requests:127,total_requests:3820,
 today_tokens:125000,today_input_tokens:40000,today_output_tokens:25000,today_cache_creation_tokens:10000,today_cache_read_tokens:50000,
 total_tokens:3500000,total_input_tokens:900000,total_output_tokens:600000,total_cache_creation_tokens:200000,total_cache_read_tokens:1800000,
 today_actual_cost:1.2345,today_cost:2.3456,total_actual_cost:32.56,total_cost:64.23,average_duration_ms:1234,rpm:7,tpm:12500,
 by_platform:[{platform:'openai',today_actual_cost:1.2345,total_actual_cost:32.56,total_requests:3820,total_tokens:3500000}]
}
const quotas = [{platform:'gemini',daily_limit_usd:0,weekly_limit_usd:null,monthly_limit_usd:100,monthly_usage_usd:76,monthly_window_resets_at:'2026-12-31T00:00:00Z'}]
const models = [{model:'example-long-model-revision-2026-12',requests:127,total_tokens:125000,actual_cost:1.2345,cost:2.3456}]
const trend = Array.from({length:7},(_,i)=>({date:'2026-12-0'+(i+1),input_tokens:1000*(i+1),output_tokens:500*(i+1),cache_creation_tokens:100,cache_read_tokens:1500*(i+1),actual_cost:.1,cost:.2}))
const logs = [{id:1,model:models[0].model,upstream_response_model:'example-upstream-revision',created_at:'2026-12-06T08:00:00Z',input_tokens:12000,output_tokens:3400,actual_cost:.123456,total_cost:.234567}]
const start = ref('2026-12-01'), end = ref('2026-12-07'), granularity = ref('day')
const app = createApp({setup:()=>()=>h('main',{class:'p-4 mx-auto max-w-7xl space-y-6'},[
 h('h1',{class:'text-xl font-semibold'},lang==='zh'?'客户仪表盘 · 真实组件 / 虚构数据':'Customer dashboard · Real components / Synthetic data'),
 h(Stats,{stats,balance:128.34,isSimple:simple,platformQuotas:quotas}),
 h(Actions),
 h(Charts,{loading:false,startDate:start.value,endDate:end.value,granularity:granularity.value,trend,models,
 'onUpdate:startDate':v=>start.value=v,'onUpdate:endDate':v=>end.value=v,'onUpdate:granularity':v=>granularity.value=v,
 onRefresh:()=>window.fixtureEvents.push('refresh'),onGranularityChange:()=>window.fixtureEvents.push('granularity')}),
 h(Recent,{data:logs,loading:false,startDate:start.value,endDate:end.value})
])}).use(pinia).use(router).use(createI18n({legacy:false,locale:lang,messages:{zh,en}}))
app.config.errorHandler = error => window.fixtureErrors.push(String(error))
app.mount('#app')
await nextTick()
window.fixtureReady = true
