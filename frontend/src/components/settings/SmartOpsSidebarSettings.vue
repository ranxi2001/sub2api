<template>
  <section class="card" data-testid="smart-ops-sidebar-settings">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="settings-section-smart-ops-sidebar" tabindex="-1" class="flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
        {{ t('admin.settings.features.smartOpsSidebar.title') }}
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.sidebarVisibility" :user-id="authStore.user?.id" />
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.settings.features.smartOpsSidebar.description') }}</p>
    </div>
    <div class="grid divide-y divide-gray-100 dark:divide-dark-700 md:grid-cols-2 md:divide-x md:divide-y-0">
      <div v-for="group in groups" :key="group.title" class="px-6 py-4">
        <h3 class="mb-2 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
          <Icon :name="group.icon" size="sm" class="text-primary-600 dark:text-primary-400" />
          {{ t(group.title) }}
        </h3>
        <div v-for="item in group.items" :key="item.path" class="flex min-h-10 items-center justify-between gap-4">
          <label :for="toggleId(item.path)" :data-settings-field="item.label" class="text-sm text-gray-700 dark:text-gray-300">{{ t(item.label) }}</label>
          <Toggle :id="toggleId(item.path)" :aria-label="t(item.label)" :model-value="!hidden.includes(item.path)"
            @update:model-value="hidden = setVisible(hidden, item.path, $event)" />
        </div>
      </div>
    </div>
    <details class="group border-t border-gray-100 px-6 dark:border-dark-700">
      <summary class="flex cursor-pointer list-none flex-wrap items-center gap-2 py-4 text-sm font-semibold text-gray-900 dark:text-white">
        <Icon name="monitorPulse" size="sm" class="text-primary-600 dark:text-primary-400" />
        {{ t('accountOps.smartTitle') }}
        <span class="ml-auto text-xs font-normal text-gray-500 dark:text-gray-400" aria-live="polite">
          {{ t('admin.settings.features.smartOpsSidebar.count', { visible: visibleCount, total: SMART_OPS_MENU_ITEMS.length }) }}
        </span>
        <Icon name="chevronDown" size="sm" class="text-gray-400 group-open:rotate-180" />
      </summary>
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.features.smartOpsSidebar.hint') }}</p>
        <div class="flex gap-2">
          <button type="button" class="btn btn-secondary" @click="showAll">{{ t('admin.settings.features.smartOpsSidebar.showAll') }}</button>
          <button type="button" class="btn btn-secondary" @click="hideAll">{{ t('admin.settings.features.smartOpsSidebar.hideAll') }}</button>
        </div>
      </div>
      <div class="grid gap-x-8 gap-y-4 pb-6 md:grid-cols-2 xl:grid-cols-3">
        <div v-for="item in SMART_OPS_MENU_ITEMS" :key="item.path" class="flex items-center justify-between gap-4">
          <label :for="toggleId(item.path)" :data-settings-field="item.label" class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t(item.label) }}</label>
          <Toggle :id="toggleId(item.path)" :aria-label="t(item.label)" :model-value="!modelValue.includes(item.path)"
            @update:model-value="emit('update:modelValue', setVisible(modelValue, item.path, $event))" />
        </div>
      </div>
    </details>
    <div class="border-t border-gray-100 px-6 py-4 dark:border-dark-700">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.settings.features.smartOpsSidebar.linked') }}</h3>
        <router-link to="/admin/settings?tab=general#settings-section-custom-menu" class="inline-flex items-center gap-1 text-xs font-medium text-primary-600 hover:underline dark:text-primary-400">
          {{ t('admin.settings.customMenu.title') }}
          <Icon name="arrowRight" size="xs" />
        </router-link>
      </div>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.features.smartOpsSidebar.linkedHint') }}</p>
      <div class="mt-3 grid gap-x-10 lg:grid-cols-2">
        <div v-for="item in linked" :key="item.label" class="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1 py-1 text-sm text-gray-700 dark:text-gray-300">
          <span>{{ t(item.label) }}</span>
          <span class="ml-auto inline-flex items-center gap-1.5 text-xs" :class="item.enabled ? 'text-emerald-700 dark:text-emerald-400' : 'text-gray-500 dark:text-gray-400'">
            <span class="h-1.5 w-1.5 rounded-full bg-current" />
            {{ t(item.enabled ? 'common.enabled' : 'admin.settings.features.smartOpsSidebar.off') }}
          </span>
          <router-link :to="item.to" :target="item.external ? '_blank' : undefined" rel="noopener"
            class="inline-flex items-center gap-1 text-xs font-medium text-primary-600 hover:underline dark:text-primary-400"
            :aria-label="t('admin.settings.features.smartOpsSidebar.configure') + ' · ' + t(item.label)">
            {{ t('admin.settings.features.smartOpsSidebar.configure') }}
            <Icon :name="item.external ? 'externalLink' : 'arrowRight'" size="xs" />
          </router-link>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { ADMIN_SIDEBAR_ITEMS, SMART_OPS_MENU_ITEMS, USER_SIDEBAR_ITEMS } from '@/constants/smartOpsMenu'
import type { SystemSettings } from '@/api/admin/settings'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

type FeatureSettings = Pick<SystemSettings, 'catfk_enabled' | 'affiliate_enabled' | 'agent_reseller_enabled'
  | 'support_ticket_enabled' | 'channel_monitor_enabled' | 'available_channels_enabled' | 'payment_enabled'
  | 'subscription_enabled' | 'plugin_management_enabled' | 'risk_control_enabled' | 'request_capture_enabled'>
const props = defineProps<{ modelValue: string[]; settings: FeatureSettings }>()
const hidden = defineModel<string[]>('hidden', { required: true })
const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()
const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const groups = [
  { title: 'admin.settings.features.smartOpsSidebar.user', icon: 'users', items: USER_SIDEBAR_ITEMS },
  { title: 'admin.settings.features.smartOpsSidebar.admin', icon: 'userCog', items: ADMIN_SIDEBAR_ITEMS },
] as const

// Same-page links keep the settings draft. Separate admin pages open in a new tab.
const linked = computed(() => {
  const s = props.settings
  const site = appStore.cachedPublicSettings
  return [
    { label: 'billing.catfk.title', enabled: s.catfk_enabled, to: '/admin/settings?tab=payment&field=payment.catfkEnabled' },
    { label: 'nav.pelicanShowcase', enabled: site?.pelican_showcase_enabled, to: '/admin/pelican-tests', external: true },
    { label: 'nav.affiliate', enabled: s.affiliate_enabled || s.agent_reseller_enabled,
      to: s.agent_reseller_enabled && !s.affiliate_enabled ? '/admin/settings?tab=features&field=features.affiliate.agentReseller' : '/admin/settings?tab=features&field=features.affiliate.enabled' },
    { label: 'nav.supportTickets', enabled: s.support_ticket_enabled, to: '/admin/settings?tab=features&field=features.supportTickets.enabled' },
    { label: 'nav.availableChannels', enabled: s.available_channels_enabled, to: '/admin/settings?tab=features&field=features.availableChannels.enabled' },
    { label: 'nav.channelStatus', enabled: s.channel_monitor_enabled, to: '/admin/settings?tab=features&field=features.channelMonitor.enabled' },
    { label: 'admin.settings.payment.title', enabled: s.payment_enabled, to: '/admin/settings?tab=payment&field=payment.enabled' },
    { label: 'nav.mySubscriptions', enabled: s.subscription_enabled, to: '/admin/settings?tab=features#settings-section-features-site-billing-mode' },
    { label: 'nav.plugins', enabled: s.plugin_management_enabled, to: '/admin/settings?tab=features&field=features.pluginManagement.enabled' },
    { label: 'admin.settings.features.riskControl.title', enabled: s.risk_control_enabled, to: '/admin/settings?tab=features&field=features.riskControl.enabled' },
    { label: 'admin.requestCapture.title', enabled: s.request_capture_enabled, to: '/admin/settings?tab=features&field=admin.requestCapture.enabled' },
    { label: 'lottery.title', enabled: site?.lottery_enabled, to: '/admin/lottery', external: true },
    { label: 'teams.title', enabled: site?.teams_enabled, to: '/admin/collaboration', external: true },
    { label: 'companySites.title', enabled: site?.subsites_enabled, to: '/admin/collaboration', external: true },
  ]
})
const visibleCount = computed(() => SMART_OPS_MENU_ITEMS.filter(item => !props.modelValue.includes(item.path)).length)
const toggleId = (path: string) => `smart-ops-sidebar-${path.split('/').pop()}`
function setVisible(items: string[], path: string, visible: boolean) {
  return visible ? items.filter(item => item !== path) : [...items, path]
}
function showAll() {
  emit('update:modelValue', props.modelValue.filter(path => !SMART_OPS_MENU_ITEMS.some(item => item.path === path)))
}
function hideAll() {
  emit('update:modelValue', [...new Set([...props.modelValue, ...SMART_OPS_MENU_ITEMS.map(item => item.path)])])
}
</script>
