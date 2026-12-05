// Fictional stores only; every visual component, locale and stylesheet comes from the archived tree.
export const stores = `
import { defineStore } from 'pinia';
export const useAuthStore = defineStore('fixture-auth', {state:()=>({user:{id:1177,role:'user',balance:12.5},isSimpleMode:false}),getters:{isAuthenticated:()=>true,isAdmin:s=>s.user.role==='admin',isObserver:s=>s.user.role==='observer'}});
export const useAppStore = defineStore('fixture-app', {state:()=>({sidebarCollapsed:false,mobileOpen:true,sidebarScrollTop:0,siteName:'Navigation preview',siteVersion:'2.27.1',publicSettingsLoaded:true,siteLogo:'',docUrl:'https://example.com/docs',cachedPublicSettings:{server_timezone:'Asia/Shanghai',server_utc_offset:'+08:00',payment_enabled:true,subscription_enabled:true,support_ticket_enabled:true,channel_monitor_enabled:true,available_channels_enabled:true},currentVersion:'2.27.1'}),getters:{backendModeEnabled:s=>s.cachedPublicSettings.backend_mode_enabled===true},actions:{setMobileOpen(v){this.mobileOpen=v},toggleSidebar(){this.sidebarCollapsed=!this.sidebarCollapsed},async fetchVersion(){},async fetchPublicSettings(){},showError(){},showSuccess(){}}});
export const useAdminSettingsStore=defineStore('fixture-admin',{state:()=>({customMenuItems:[],smartOpsHiddenMenuItems:[],paymentEnabled:true}),actions:{async fetch(){}}});
export const useOnboardingStore=()=>({isCurrentStep:()=>false});
export const useSupportTicketStore=()=>({userUnread:2,adminPending:2});
export const useAnnouncementStore=defineStore('fixture-announcements',{state:()=>({announcements:[],loading:false,currentPopup:null,unreadCount:0}),actions:{async markAllAsRead(){},async markAsRead(){return true}}});
export const useLotteryStore=defineStore('fixture-lottery',{state:()=>({available:0,pendingPools:[]}),actions:{async refresh(){}}});
`
export const batchAccess = `import {ref} from 'vue';export const useBatchImageAccess=()=>({canUseBatchImage:ref(false),refreshBatchImageAccess:async()=>false})`
export const html = `<!doctype html><html><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module">
import {createApp,h} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import {createRouter,createMemoryHistory} from 'vue-router';
import Sidebar from '/src/components/layout/AppSidebar.vue';import zh from '/src/i18n/locales/zh/index.ts';import en from '/src/i18n/locales/en/index.ts';import {useAppStore,useAuthStore} from 'virtual:customer-stores';import '/src/style.css';
const paths=['/dashboard','/keys','/usage','/connect','/billing','/purchase','/orders','/redeem','/profile','/subscriptions','/available-channels','/monitor','/support-tickets','/support-tickets/:id','/security-records'];
const router=createRouter({history:createMemoryHistory(),routes:[...paths.map(path=>({path,component:{render:()=>null}})),{path:'/:pathMatch(.*)*',component:{render:()=>null}}]});await router.push('/dashboard');await router.isReady();
const pinia=createPinia();const app=createApp({render:()=>h('div',[h(Sidebar),h('main',{class:'p-6 lg:ml-64',style:'max-width:100%;overflow-wrap:anywhere'},[h('h1',{class:'text-xl font-semibold'},'Customer navigation · fictional component preview'),h('p',{class:'mt-3 text-gray-500'},'Actual AppSidebar and children. Destination pages and API services are outside this preview.'),h('output',{id:'route'},router.currentRoute.value.path)])])});
app.use(pinia).use(router).use(createI18n({legacy:false,locale:new URLSearchParams(location.search).get('lang')||'zh',messages:{zh,en}}));window.__nav={app:useAppStore(pinia),auth:useAuthStore(pinia),router};app.mount('#app');
</script></body></html>`

export const usage = `export const usageAPI={async getDashboardStats(){window.__summaryRequests=(window.__summaryRequests||0)+1;if(window.__summaryFailure)throw new Error('Synthetic summary failure');return {today_actual_cost:1.25}}}`
