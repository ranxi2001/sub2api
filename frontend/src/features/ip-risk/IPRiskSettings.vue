<template>
  <details id="ip-risk-settings" class="card" :open="initiallyOpen" data-testid="ip-risk-settings" @toggle="onToggle">
    <summary class="cursor-pointer px-6 py-4 font-semibold">{{ tr(view === 'records' ? 'events' : 'settingsTitle') }}</summary>
    <div class="space-y-5 border-t border-gray-100 p-4 sm:p-6 dark:border-dark-700">
      <p v-if="view === 'config'" class="text-sm text-gray-500">{{ tr('description') }}</p>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      <p v-if="notice" role="status" class="text-sm text-green-600">{{ notice }}</p>
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="view === 'records' ? refreshRecords() : load()">{{ tr(view === 'records' ? 'refreshRecords' : 'load') }}</button>
        <span v-if="snapshot" class="text-xs text-gray-500">{{ tr('currentIP') }}: {{ snapshot.current_ip }} · Redis: {{ snapshot.health.redis_available ? tr('available') : tr('unavailable') }}</span>
      </div>
      <template v-if="draft && snapshot">
        <p v-if="snapshot.health.emergency_disabled" class="rounded bg-amber-50 p-3 text-sm text-amber-800">{{ tr('emergencyActive') }}</p>
        <p v-if="!snapshot.trusted_proxies_configured" class="rounded bg-amber-50 p-3 text-sm text-amber-800">{{ tr('proxyWarning') }}</p>
        <p v-if="snapshot.health.config_error" class="text-sm text-amber-700">{{ tr('staleConfig') }}</p>
        <form v-show="view === 'config'" class="space-y-5" data-testid="risk-config-panel" @submit.prevent="save" @invalid.capture="revealInvalidField">
          <fieldset :disabled="busy" class="space-y-5">
            <div class="flex flex-wrap gap-5">
              <label class="flex items-center gap-2 text-sm"><input v-model="draft.enabled" type="checkbox" data-testid="risk-enabled" />{{ tr('enabled') }}</label>
              <label class="flex items-center gap-2 text-sm"><input v-model="draft.observe_only" type="checkbox" data-testid="risk-observe" />{{ tr('observeOnly') }}</label>
            </div>
            <p class="text-xs text-gray-500">{{ tr('scopeHint') }}</p>
            <div class="grid items-start gap-4 lg:grid-cols-2" data-testid="risk-rules-grid">
              <section class="flex h-full flex-col gap-3 rounded-xl border border-emerald-200 bg-emerald-50/30 p-4 dark:border-emerald-900 dark:bg-emerald-950/10" data-testid="risk-whitelist-summary">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h3 class="font-medium">{{ tr('whitelist') }}</h3>
                  <span class="text-xs text-gray-500">{{ tr('ruleCount', { count: whitelistRules.length }) }}</span>
                </div>
                <p class="text-xs text-gray-500">{{ tr('whitelistHint') }}</p>
                <div class="mt-auto flex flex-wrap items-center gap-2">
                  <button type="button" class="btn btn-secondary btn-sm" data-testid="risk-manage-whitelist" @click="openWhitelist()">{{ tr('manageWhitelist') }}</button>
                  <NewFeatureBadge v-if="adminId != null" :notice-id="NEW_FEATURE_NOTICES.ipRiskManagedWhitelist" :user-id="adminId" />
                  <button type="button" class="btn btn-secondary btn-sm" data-testid="risk-whitelist-current" @click="openWhitelist(snapshot.current_ip)">{{ tr('whitelistCurrent') }}</button>
                </div>
              </section>
              <section class="flex h-full flex-col gap-3 rounded-xl border border-red-200 bg-red-50/30 p-4 dark:border-red-900 dark:bg-red-950/10" data-testid="risk-blacklist-summary">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h3 class="font-medium">{{ tr('blacklist') }}</h3>
                  <span class="text-xs text-gray-500">{{ tr('ruleCount', { count: draft.blacklist.length }) }}</span>
                </div>
                <p class="text-xs text-gray-500">{{ tr('blacklistHint') }}</p>
                <div class="mt-auto"><button type="button" class="btn btn-secondary btn-sm" data-testid="risk-manage-blacklist" @click="showBlacklist = true">{{ tr('manageBlacklist') }}</button></div>
              </section>
            </div>
            <div class="rounded-xl bg-gray-50 p-4 text-xs text-gray-500 dark:bg-dark-800">
              <p class="font-medium text-gray-700 dark:text-gray-300">{{ tr('trustedIP') }}</p>
              <p class="mt-1">{{ tr('trustedIPHint') }}</p>
            </div>
            <div class="grid items-start gap-4 lg:grid-cols-2" data-testid="risk-settings-grid">
              <RiskSettingsSection :title="tr('countryRules')" data-testid="risk-country-settings">
                <label class="block text-sm">{{ tr('allowedCountries') }}<input v-model="allowedCountries" class="input mt-2 w-full" placeholder="CN" data-testid="risk-allowed-countries" /></label>
                <button type="button" class="btn btn-secondary btn-sm" data-testid="risk-china-only" @click="allowChinaOnly">{{ tr('chinaOnly') }}</button>
                <p class="text-xs text-gray-500">{{ tr('allowedCountriesHint') }}</p>
                <label class="block text-sm">{{ tr('countries') }}<input v-model="countries" class="input mt-2 w-full" placeholder="US, JP" data-testid="risk-countries" /></label>
                <div class="flex gap-2"><button type="button" class="btn btn-secondary btn-sm" @click="addCountry('US')">{{ tr('unitedStates') }}</button><button type="button" class="btn btn-secondary btn-sm" @click="addCountry('JP')">{{ tr('japan') }}</button></div>
                <label class="flex items-center gap-2 text-sm"><input v-model="draft.block_unknown_country" type="checkbox" />{{ tr('unknownCountry') }}</label>
                <p class="text-xs text-gray-500">{{ tr('geoHint') }}</p>
              </RiskSettingsSection>
              <RiskSettingsSection :title="tr('uaRules')" data-testid="risk-ua-settings">
                <label class="block text-sm">{{ tr('userAgents') }}<textarea v-model="userAgents" rows="4" class="input mt-2 w-full font-mono" data-testid="risk-user-agents" /></label>
                <label class="flex items-center gap-2 text-sm"><input v-model="draft.block_empty_ua" type="checkbox" />{{ tr('emptyUA') }}</label>
                <p class="text-xs text-gray-500">{{ tr('uaHint') }}</p>
              </RiskSettingsSection>
              <RiskSettingsSection :title="tr('automatic')" data-testid="risk-automatic-settings">
                <p class="text-xs text-gray-500">{{ tr('counterHint') }}</p>
                <div v-for="key in counterKeys" :key="key" class="grid items-end gap-3 sm:grid-cols-3">
                  <span class="text-sm">{{ tr(key) }}</span>
                  <label class="text-xs text-gray-500">{{ tr('limit') }}<input v-model.number="draft[key].limit" type="number" min="0" max="100000" step="1" required class="input mt-1 w-full" :data-testid="`risk-${key}-limit`" /></label>
                  <label class="text-xs text-gray-500">{{ tr('window') }}<input v-model.number="draft[key].window_seconds" type="number" min="1" max="86400" step="1" required class="input mt-1 w-full" /></label>
                </div>
                <div class="grid gap-3 sm:grid-cols-3">
                  <label class="text-sm">{{ tr('banDuration') }}<input v-model.number="draft.ban_seconds" type="number" min="60" max="604800" step="1" required class="input mt-1 w-full" /></label>
                  <label class="text-sm">{{ tr('ipv6Prefix') }}<input v-model.number="draft.ipv6_prefix" type="number" min="64" max="128" step="1" required class="input mt-1 w-full" /></label>
                  <label class="text-sm">{{ tr('retention') }}<input v-model.number="draft.event_retention_hours" type="number" min="1" max="720" step="1" required class="input mt-1 w-full" /></label>
                </div>
              </RiskSettingsSection>
              <RiskSettingsSection :title="tr('anonymousTitle')" :status="draft.anonymous_api.enabled ? tr('protectionEnabled') : tr('protectionDisabled')" data-testid="anonymous-settings">
                <p class="text-xs text-gray-500">{{ tr('anonymousHint') }}</p>
                <label class="flex items-center gap-2 text-sm"><input v-model="draft.anonymous_api.enabled" type="checkbox" data-testid="anonymous-enabled" />{{ tr('anonymousEnabled') }}</label>
                <div class="grid gap-3 sm:grid-cols-2">
                  <label class="text-sm">{{ tr('limit') }}<input v-model.number="draft.anonymous_api.threshold" type="number" min="2" max="1000" required class="input mt-1 w-full" data-testid="anonymous-threshold" /></label>
                  <label class="text-sm">{{ tr('window') }}<input v-model.number="draft.anonymous_api.window_seconds" type="number" min="1" max="3600" required class="input mt-1 w-full" /></label>
                  <label class="text-sm">{{ tr('banDuration') }}<input v-model.number="draft.anonymous_api.ban_seconds" type="number" min="1" max="86400" required class="input mt-1 w-full" /></label>
                  <label class="text-sm">{{ tr('anonymousCapacity') }}<input v-model.number="draft.anonymous_api.max_tracked_ips" type="number" min="100" max="50000" required class="input mt-1 w-full" /></label>
                </div>
                <label class="flex items-center gap-2 text-sm"><input v-model="draft.anonymous_api.reset_on_success" type="checkbox" />{{ tr('anonymousReset') }}</label>
                <p class="text-xs text-gray-500">{{ tr('anonymousFailurePolicy') }}</p>
              </RiskSettingsSection>
            </div>
            <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-800">
              <p class="text-xs text-gray-500">{{ tr('draftHint') }}</p>
              <button type="submit" class="btn btn-primary btn-sm" data-testid="risk-save">{{ tr('save') }}</button>
            </div>
          </fieldset>
        </form>
        <IPRuleDialog :show="showBlacklist" kind="blacklist" :entries="draft.blacklist" @close="showBlacklist = false" @apply="applyBlacklist" />
        <IPRuleDialog :show="showWhitelist" kind="whitelist" :entries="whitelistRules" :initial-network="whitelistInitialNetwork" @close="showWhitelist = false" @apply="applyWhitelist" />
        <RiskSettingsSection v-show="view === 'config'" :title="tr('checkTitle')" data-testid="risk-check-settings">
          <p class="text-xs text-gray-500">{{ tr('checkHint') }}</p>
          <div class="flex flex-wrap items-center gap-2">
            <input v-model="checkIP" class="input" :placeholder="tr('network')" :aria-label="tr('checkIP')" data-testid="risk-check-ip" />
            <input v-model="checkUA" class="input" placeholder="User-Agent" aria-label="User-Agent" />
            <label class="flex items-center gap-2 text-sm"><input v-model="checkAuth" type="checkbox" />{{ tr('authRequest') }}</label>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !checkIP.trim()" data-testid="risk-check" @click="check">{{ tr('check') }}</button>
          </div>
          <p v-if="checkResult" role="status" class="text-sm">{{ label(checkResult.decision) }} · {{ label(checkResult.reason) }} · {{ checkResult.country || '—' }} · {{ checkResult.network }}</p>
        </RiskSettingsSection>
        <div v-show="view === 'records'" class="space-y-5" data-testid="risk-records-panel">
          <div class="grid items-start gap-4 lg:grid-cols-2">
            <RiskSettingsSection :title="tr('anonymousBans')" :status="tr('banCount', { count: anonymousBans.length })" data-testid="anonymous-bans">
              <div class="flex justify-end"><button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="refreshRecords">{{ tr('refreshRecords') }}</button></div>
              <p class="text-xs text-gray-500">{{ tr('anonymousUnbanHint') }}</p>
              <div class="flex flex-wrap items-center gap-2">
                <input v-model="anonymousReleaseIP" class="input" :placeholder="tr('anonymousExactIP')" :aria-label="tr('anonymousExactIP')" data-testid="anonymous-release-ip" />
                <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !anonymousReleaseIP.trim()" data-testid="anonymous-release-manual" @click="unbanAnonymous(anonymousReleaseIP.trim())">{{ tr('anonymousUnban') }}</button>
              </div>
              <div v-for="ban in anonymousBans" :key="ban.network" class="flex flex-wrap items-center justify-between gap-2 rounded border p-3 text-sm">
                <span><code>{{ ban.network }}</code> · {{ label(ban.reason) }} · {{ tr('expiresAt') }} {{ date(ban.expires_at) }}</span>
                <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" data-testid="anonymous-unban" @click="unbanAnonymous(ban.network)">{{ tr('anonymousUnban') }}</button>
              </div>
              <p v-if="!anonymousBans.length" class="text-xs text-gray-500">{{ tr('noBans') }}</p>
            </RiskSettingsSection>
            <RiskSettingsSection :title="tr('bans')" :status="tr('banCount', { count: bans.length })" data-testid="risk-bans">
              <div class="flex justify-end"><button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="refreshRecords">{{ tr('refreshRecords') }}</button></div>
              <p class="text-xs text-gray-500">{{ tr('bansHint') }}</p>
              <div v-for="ban in bans" :key="`${ban.observe_only}-${ban.network}`" class="flex flex-wrap items-center justify-between gap-2 rounded border border-gray-200 p-3 text-sm dark:border-dark-700">
                <span><code>{{ ban.network }}</code> · {{ label(ban.reason) }} · {{ ban.observe_only ? tr('observeOnly') : tr('enforced') }} · {{ tr('expiresAt') }} {{ date(ban.expires_at) }}</span>
                <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="unban(ban.network)">{{ tr('unban') }}</button>
              </div>
              <p v-if="!bans.length" class="text-xs text-gray-500">{{ tr('noBans') }}</p>
            </RiskSettingsSection>
          </div>
          <section class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700">
            <h3 class="font-medium">{{ tr('events') }}</h3>
            <p class="text-xs text-gray-500">{{ tr('eventsHint') }}</p>
            <div class="flex flex-wrap items-center gap-2">
              <input v-model="filterIP" class="input" :placeholder="tr('filterIP')" :aria-label="tr('filterIP')" />
              <select v-model="filterCategory" class="input" :aria-label="tr('category')" data-testid="risk-category"><option value="">{{ tr('allCategories') }}</option><option v-for="category in ['login', 'register', 'verification']" :key="category" :value="category">{{ label(category) }}</option></select>
              <select v-model="filterReason" class="input" :aria-label="tr('filterReason')"><option value="">{{ tr('allReasons') }}</option><option v-for="reason in reasons" :key="reason" :value="reason">{{ label(reason) }}</option></select>
              <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="refreshRecords">{{ tr('filter') }}</button>
              <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !events.length" @click="confirmClear = !confirmClear">{{ tr('clearEvents') }}</button>
            </div>
            <div v-if="confirmClear" class="flex items-center gap-2 text-sm"><span>{{ tr('clearConfirm') }}</span><button type="button" class="btn btn-danger btn-sm" :disabled="busy" @click="clearEvents">{{ tr('confirm') }}</button><button type="button" class="btn btn-secondary btn-sm" @click="confirmClear = false">{{ tr('cancel') }}</button></div>
            <div class="overflow-x-auto"><table class="w-full min-w-[760px] text-left text-sm" data-testid="risk-events-table">
              <thead><tr><th class="p-2">{{ tr('time') }}</th><th class="p-2">IP / {{ tr('source') }}</th><th class="p-2">{{ tr('request') }}</th><th class="p-2">{{ tr('result') }}</th><th scope="col" class="sticky right-0 bg-white p-2 text-right dark:bg-dark-900">{{ tr('ruleActions') }}</th></tr></thead>
              <tbody><tr v-for="event in events" :key="event.id" class="border-t border-gray-100 align-top dark:border-dark-700">
                <td class="whitespace-nowrap p-2">{{ date(event.at) }}</td>
                <td class="p-2"><code>{{ event.ip }}</code><p class="text-xs text-gray-500">{{ event.country || '—' }} · {{ label(event.ip_source) }}</p></td>
                <td class="max-w-72 p-2"><p class="break-all font-mono text-xs">{{ event.method }} {{ event.path }}</p><p class="mt-1 text-xs text-gray-500">{{ label(event.category) }} · {{ event.status }}</p></td>
                <td class="p-2"><span class="inline-flex rounded-full px-2 py-1 text-xs" :class="decisionClass(event.decision)">{{ label(event.decision) }}</span><p class="mt-1 text-xs text-gray-500">{{ label(event.reason) }}</p></td>
                <td class="sticky right-0 bg-white p-2 text-right dark:bg-dark-900"><button type="button" class="whitespace-nowrap text-primary-600 hover:underline dark:text-primary-400" :aria-label="`${tr('viewDetails')} ${event.ip}`" :data-testid="`risk-event-details-${event.id}`" @click="selectedEvent = event">{{ tr('viewDetails') }}</button></td>
              </tr></tbody>
            </table></div>
            <p v-if="!events.length" class="text-xs text-gray-500">{{ tr('noEvents') }}</p>
            <fieldset v-if="eventsTotal > 0" :disabled="busy" :aria-busy="busy" class="min-w-0">
              <Pagination
                :total="eventsTotal"
                :page="eventsPage"
                :page-size="eventsPageSize"
                show-jump
                @update:page="changeEventsPage"
                @update:page-size="changeEventsPageSize"
              />
            </fieldset>
          </section>
        </div>
        <BaseDialog :show="selectedEvent !== null" :title="tr('eventDetails')" width="wide" @close="selectedEvent = null">
          <dl v-if="selectedEvent" class="grid gap-4 text-sm sm:grid-cols-2" data-testid="risk-event-detail">
            <div v-for="field in eventDetailFields(selectedEvent)" :key="field.label" :class="field.wide ? 'sm:col-span-2' : ''">
              <dt class="text-xs text-gray-500">{{ field.label }}</dt>
              <dd class="mt-1 whitespace-pre-wrap break-all">{{ field.value || '—' }}</dd>
            </div>
          </dl>
        </BaseDialog>
        <details class="text-sm"><summary class="cursor-pointer">{{ tr('recovery') }}</summary><p class="mt-2 text-xs text-gray-500">{{ tr('recoveryHint') }}</p></details>
      </template>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, onDeactivated, ref, toRaw, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Pagination from '@/components/common/Pagination.vue'
import IPRuleDialog from './IPRuleDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import RiskSettingsSection from './RiskSettingsSection.vue'
import { ipRiskAPI, type IPBan, type IPBlockRule, type IPRiskConfig, type IPRiskEvent, type IPRiskSnapshot } from './api'

const props = withDefaults(defineProps<{ expanded?: boolean; view?: 'config' | 'records'; adminId?: number }>(), { view: 'config' })
const initiallyOpen = props.expanded || (typeof window !== 'undefined' && window.location.hash === '#ip-risk-settings')
const { t, te } = useI18n()
const tr = (key: string, values: Record<string, number> = {}) => t(`admin.settings.ipRisk.${key}`, values)
const label = (key: string) => key && te(`admin.settings.ipRisk.labels.${key}`) ? tr(`labels.${key}`) : key || '—'
const snapshot = ref<IPRiskSnapshot | null>(null), draft = ref<IPRiskConfig | null>(null)
const busy = ref(false), error = ref(''), notice = ref(''), confirmClear = ref(false)
const countries = ref(''), allowedCountries = ref(''), userAgents = ref('')
const events = ref<IPRiskEvent[]>([]), bans = ref<IPBan[]>([]), anonymousBans = ref<IPBan[]>([])
const eventsPage = ref(1), eventsPageSize = ref(20), eventsTotal = ref(0)
let appliedEventFilters = { ip: '', reason: '', category: '' }
const filterIP = ref(''), filterReason = ref(''), filterCategory = ref(''), checkIP = ref(''), checkUA = ref(''), checkAuth = ref(true)
const checkResult = ref<IPRiskEvent | null>(null)
const anonymousReleaseIP = ref('')
const showBlacklist = ref(false), showWhitelist = ref(false), whitelistInitialNetwork = ref('')
const whitelistRules = computed(() => draft.value?.whitelist_rules ?? [])
const selectedEvent = ref<IPRiskEvent | null>(null)
function closeDialogs() { showBlacklist.value = false; showWhitelist.value = false; selectedEvent.value = null }
onDeactivated(closeDialogs)
watch(() => props.view, closeDialogs)
const counterKeys = ['login_attempts', 'login_failures', 'register_attempts', 'register_failures', 'verification_attempts'] as const
const reasons = [...counterKeys, 'ip_blacklist', 'country_blocked', 'country_not_allowed', 'country_unknown', 'user_agent_blocked', 'empty_user_agent', 'invalid_client_ip', 'risk_store_unavailable']
let disposed = false
onBeforeUnmount(() => { disposed = true })
onMounted(() => { if (initiallyOpen) void load() })
const lines = (value: string) => [...new Set(value.split(/[\n,]+/).map(v => v.trim()).filter(Boolean))]
const date = (seconds: number) => new Date(seconds * 1000).toLocaleString()
function revealInvalidField(event: Event) {
  let details = (event.target as HTMLElement).closest('details')
  while (details) {
    details.open = true
    details = details.parentElement?.closest('details') ?? null
  }
}
function applyBlacklist(rules: IPBlockRule[]) {
  if (!draft.value) return
  draft.value.blacklist = rules
  showBlacklist.value = false
  notice.value = tr('blacklistApplied')
}
function openWhitelist(network = '') { whitelistInitialNetwork.value = network; showWhitelist.value = true }
function applyWhitelist(rules: IPBlockRule[]) {
  if (!draft.value) return
  draft.value.whitelist_rules = rules
  showWhitelist.value = false
  notice.value = tr('whitelistApplied')
}
function decisionClass(decision: string) {
  if (['blocked', 'auto_banned', 'unavailable'].includes(decision)) return 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
  if (['would_block', 'would_ban'].includes(decision)) return 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
  return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
}
function eventDetailFields(event: IPRiskEvent) {
  return [
    { label: tr('time'), value: date(event.at) }, { label: tr('eventID'), value: event.id },
    { label: 'IP', value: event.ip }, { label: tr('network'), value: event.network },
    { label: tr('source'), value: label(event.ip_source) }, { label: tr('peer'), value: event.peer },
    { label: tr('country'), value: event.country }, { label: tr('category'), value: label(event.category) },
    { label: tr('request'), value: `${event.method} ${event.path}`, wide: true },
    { label: tr('httpStatus'), value: String(event.status) }, { label: tr('decision'), value: label(event.decision) },
    { label: tr('filterReason'), value: label(event.reason) }, { label: tr('errorReason'), value: event.error_reason },
    { label: 'User-Agent', value: event.user_agent, wide: true }
  ]
}
async function action(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try { await fn() } catch (cause: unknown) {
    if (!disposed) {
      const detail = cause as { response?: { data?: { message?: string } }; message?: string }
      error.value = detail.response?.data?.message || detail.message || tr('failed')
    }
  } finally { if (!disposed) busy.value = false }
}
function applyConfig(config: IPRiskConfig) {
  draft.value = structuredClone(config)
  draft.value.whitelist_rules = [
    ...new Set(config.whitelist || [])
  ].map(network => ({ network, note: '', enabled: true, expires_at: 0 })).concat(structuredClone(config.whitelist_rules || []))
  draft.value.whitelist = []
  countries.value = config.blocked_countries.join(', '); allowedCountries.value = (config.allowed_countries || []).join(', '); userAgents.value = config.deny_user_agents.join('\n')
}
async function loadEvents(page = eventsPage.value, pageSize = eventsPageSize.value, filters = appliedEventFilters) {
  const result = await ipRiskAPI.events(filters.ip, filters.reason, filters.category, page, pageSize)
  if (disposed) return
  events.value = result.items
  eventsTotal.value = result.total
  eventsPage.value = result.page
  eventsPageSize.value = result.page_size
  appliedEventFilters = filters
}
async function changeEventsPage(page: number) { await action(() => loadEvents(page)) }
async function changeEventsPageSize(pageSize: number) { await action(() => loadEvents(1, pageSize)) }
async function records() {
  const filters = { ip: filterIP.value.trim(), reason: filterReason.value, category: filterCategory.value }
  const result = await Promise.allSettled([loadEvents(1, eventsPageSize.value, filters), ipRiskAPI.bans(), ipRiskAPI.anonymousBans()])
  if (disposed) return
  if (result[1].status === 'fulfilled') bans.value = result[1].value
  if (result[2].status === 'fulfilled') anonymousBans.value = result[2].value
  const failed = result.find(item => item.status === 'rejected')
  if (failed?.status === 'rejected') throw failed.reason
}
async function load() {
  await action(async () => {
    const result = await ipRiskAPI.get()
    if (disposed) return
    snapshot.value = result; applyConfig(result.config)
    checkIP.value ||= result.current_ip
    await records()
  })
}
function onToggle(event: Event) { if ((event.target as HTMLDetailsElement).open && !snapshot.value) void load() }
function addCountry(code: string) { countries.value = [...new Set([...lines(countries.value).map(v => v.toUpperCase()), code])].join(', ') }
function allowChinaOnly() { allowedCountries.value = 'CN'; countries.value = lines(countries.value).map(v => v.toUpperCase()).filter(v => v !== 'CN').join(', ') }
async function save() {
  if (!draft.value) return
  await action(async () => {
    const payload = { ...structuredClone(toRaw(draft.value!)), allowed_countries: lines(allowedCountries.value).map(v => v.toUpperCase()), blocked_countries: lines(countries.value).map(v => v.toUpperCase()), deny_user_agents: lines(userAgents.value) }
    const result = await ipRiskAPI.save(payload)
    if (disposed) return
    applyConfig(result); notice.value = tr('saved'); checkResult.value = null
  })
}
async function refreshRecords() { await action(records) }
async function unban(network: string) { await action(async () => { await ipRiskAPI.unban(network); await records(); if (!disposed) notice.value = tr('unbanned') }) }
async function unbanAnonymous(network: string) { await action(async () => { await ipRiskAPI.unbanAnonymous(network); await records(); if (!disposed) notice.value = tr('unbanned') }) }
async function clearEvents() { await action(async () => { await ipRiskAPI.clearEvents(); if (!disposed) { events.value = []; eventsTotal.value = 0; eventsPage.value = 1; confirmClear.value = false; notice.value = tr('cleared') } }) }
async function check() { await action(async () => { const result = await ipRiskAPI.check(checkIP.value.trim(), checkUA.value, checkAuth.value); if (!disposed) checkResult.value = result }) }
</script>
