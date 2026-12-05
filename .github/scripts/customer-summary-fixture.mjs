import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { Chart } from 'chart.js'
// Disable only animation so evidence captures the complete real chart.
Chart.defaults.animation = false
import Dashboard from './src/views/user/DashboardView.vue'
import zh from './src/i18n/locales/zh'
import en from './src/i18n/locales/en'
import './src/style.css'

const query = new URLSearchParams(location.search)
const locale = query.get('locale') || 'zh'
document.documentElement.classList.toggle('dark', query.get('dark') === '1')
const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }] })
const app = createApp({ render: () => h(Dashboard) })
app.use(createPinia()).use(router).use(createI18n({ legacy: false, locale, messages: { zh, en } }))
await router.isReady()
app.mount('#app')
window.__unmount = () => app.unmount()
