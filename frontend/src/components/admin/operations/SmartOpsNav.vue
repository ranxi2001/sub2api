<template>
  <nav
    ref="nav"
    :aria-label="t('accountOps.smartTitle')"
    class="flex w-fit max-w-full gap-1 overflow-x-auto rounded-xl border border-gray-200/70 bg-white/80 p-1 shadow-sm dark:border-dark-700 dark:bg-dark-900 sm:flex-wrap"
  >
    <div v-for="item in items" :key="item.path" class="flex shrink-0 items-center">
      <RouterLink
        :to="item.path"
        :aria-current="activePath === item.path ? 'page' : undefined"
        class="rounded-lg px-4 py-2 text-sm transition-colors"
        :class="activePath === item.path
          ? 'bg-gray-900 font-medium text-white dark:bg-gray-100 dark:text-gray-900'
          : 'text-gray-600 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-dark-800'"
      >
        {{ t(item.label) }}
      </RouterLink>
      <span v-if="item.path === '/admin/collaboration' && pendingCount > 0" class="rounded-full bg-red-600 px-2 py-0.5 text-xs font-semibold text-white" data-testid="subsite-pending-badge">{{ pendingCount > 99 ? '99+' : pendingCount }}</span>
      <NewFeatureBadge v-if="item.noticeId" :notice-id="item.noticeId" :user-id="authStore.user?.id" class="mx-1" />
    </div>
  </nav>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { RouterLink, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { useAuthStore } from '@/stores/auth'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { smartOpsMenuPath } from '@/utils/smartOpsSidebar'
import { PAOFU_OPS_MENU_ITEMS } from '@/constants/smartOpsMenu'
import { apiClient } from '@/api/client'

const { t, locale } = useI18n()
const route = useRoute()
const adminSettingsStore = useAdminSettingsStore()
const authStore = useAuthStore()
const activePath = computed(() => smartOpsMenuPath(route.path))
const nav = ref<HTMLElement>()
const pendingCount = ref(0)
onMounted(async () => {
  if (!authStore.isAdmin) return
  try { pendingCount.value = (await apiClient.get<{ count: number }>('/admin/collaboration/pending-count')).data.count } catch { pendingCount.value = 0 }
})

interface SmartOpsNavItem { path: string; label: string; noticeId?: string }
// Keep the order in sync with the 智能运维 group in AppSidebar.vue.
const items = computed((): SmartOpsNavItem[] => [
  { path: '/admin/lottery', label: 'lottery.adminTitle' },
  { path: '/admin/auto-config', label: 'autoConfig.title', noticeId: NEW_FEATURE_NOTICES.oauthInitialModelSelection },
  { path: '/admin/priority-scheduling', label: 'priorityScheduling.title', noticeId: NEW_FEATURE_NOTICES.prioritySchedulingDashboard },
  ...(authStore.isAdmin ? [{ path: '/admin/qqbot/overview', label: 'qqbot.title', noticeId: NEW_FEATURE_NOTICES.qqCommunity }] : []),
  { path: '/admin/channel-config', label: 'channelConfig.title', noticeId: NEW_FEATURE_NOTICES.channelConfig },
  { path: '/admin/profit-operations', label: 'profitOps.title' },
  { path: '/admin/account-quality', label: 'qualityOps.title', noticeId: NEW_FEATURE_NOTICES.qualityRetestRest },
  { path: '/admin/controlled-experiments', label: 'controlledExperiments.title' },
  { path: '/admin/token-guard-v2', label: 'tokenGuardV2.title' },
  { path: '/admin/pelican-tests', label: 'pelicanTests.title', noticeId: NEW_FEATURE_NOTICES.pelicanSelfTests },
  { path: '/admin/group-cache-tests', label: 'admin.groupCacheTest.title' },
  ...(adminSettingsStore.requestCaptureEnabled ? [{ path: '/admin/request-captures', label: 'admin.requestCapture.title' }] : []),
  ...(authStore.isAdmin ? [
    { path: '/admin/ai-ops', label: 'aiOps.title', noticeId: NEW_FEATURE_NOTICES.aiOpsCodex },
    ...(!authStore.isSimpleMode ? [{ path: '/admin/usage-discount', label: 'usageDiscount.title', noticeId: NEW_FEATURE_NOTICES.usageDiscountPreview }] : []),
    { path: '/admin/load-balancer', label: 'loadBalancer.title', noticeId: NEW_FEATURE_NOTICES.loadBalancer },
  ] : []),
  ...(authStore.isAdmin && !authStore.isSimpleMode ? [
    { path: '/admin/collaboration', label: 'companySites.adminTitle', noticeId: NEW_FEATURE_NOTICES.companyCollaboration },
  ] : []),
  ...(authStore.isAdmin ? [{ path: '/admin/oauth-apps', label: 'apps.title' }] : []),
  ...(authStore.isAdmin && adminSettingsStore.paofuOpsEnabled
    ? PAOFU_OPS_MENU_ITEMS.map(item => ({ ...item, noticeId: NEW_FEATURE_NOTICES.paofuOps })) : []),
])

// On narrow screens scroll only the tab strip, leaving the page scroll position alone.
function revealActiveTab() {
  const strip = nav.value
  if (!strip) return
  const current = strip.querySelector<HTMLElement>('a[aria-current="page"]')
  if (!current || strip.scrollWidth <= strip.clientWidth) return
  const bounds = strip.getBoundingClientRect()
  const tab = current.getBoundingClientRect()
  if (tab.left < bounds.left || tab.right > bounds.right) {
    strip.scrollLeft += tab.left - bounds.left - (bounds.width - tab.width) / 2
  }
}

watch([nav, activePath, items, locale], revealActiveTab, { flush: 'post' })
useResizeObserver(nav, revealActiveTab)
</script>

<style scoped>
@media (max-width: 639px) {
  nav {
    mask-image: linear-gradient(to right, transparent, black 14px, black calc(100% - 14px), transparent);
  }
}
</style>
