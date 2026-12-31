<script setup lang="ts">
import { RouterView, useRouter, useRoute } from 'vue-router'
import { flushWorkspaceLogout } from '@/api/webChatSync'
import { computed, onMounted, onBeforeUnmount, watch } from 'vue'
import Toast from '@/components/common/Toast.vue'
import NavigationProgress from '@/components/common/NavigationProgress.vue'
import AdminComplianceDialog from '@/components/admin/AdminComplianceDialog.vue'
import { resolveRouteDocumentTitle } from '@/router/title'
import AnnouncementPopup from '@/components/common/AnnouncementPopup.vue'
import { useAppStore, useAuthStore, useSubscriptionStore, useAnnouncementStore, useAdminComplianceStore, useAdminSettingsStore, useSupportTicketStore } from '@/stores'
import { getSetupStatus } from '@/api/setup'
import { updateFavicon } from '@/utils/branding'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'
import { lotteryAPI } from '@/api/lottery'
import { useLotteryStore } from '@/stores/lottery'
import { applySiteTheme, normalizeSiteTheme, useSiteTheme } from '@/composables/useSiteTheme'

const router = useRouter()
const route = useRoute()
const appStore = useAppStore()
const authStore = useAuthStore()
const subscriptionStore = useSubscriptionStore()
const announcementStore = useAnnouncementStore()
const adminComplianceStore = useAdminComplianceStore()
const supportTicketStore = useSupportTicketStore()
const adminSettingsStore = useAdminSettingsStore()
let claimingLotteryInvitation = false
async function claimLotteryInvitation() {
  if (claimingLotteryInvitation || !authStore.isAuthenticated) return
  try {
    if (!localStorage.getItem('lottery_invitation_pending')) return
    claimingLotteryInvitation = true
    await lotteryAPI.claimInvitation()
    localStorage.removeItem('lottery_invitation_pending')
    await useLotteryStore().refresh(true)
  } catch {
    // Keep the receipt marker for the next login or foreground retry.
  } finally { claimingLotteryInvitation = false }
}

function updateDocumentTitle() {
  const customMenuItems = [
    ...(appStore.cachedPublicSettings?.custom_menu_items ?? []),
    ...(authStore.isAdmin ? adminSettingsStore.customMenuItems : []),
  ]
  document.title = resolveRouteDocumentTitle(route, appStore.siteName, customMenuItems, {
    billingMode: resolveSiteBillingMode(appStore.cachedPublicSettings),
  })
}

// main.ts applies the site theme before mounting. Apply it again when the public
// settings bring a different one (first fetch without injected config, or a save).
// An unchanged theme is left alone so an admin's live preview is not overwritten;
// the light/dark class is only reset when the site default mode itself changed.
const { theme: appliedSiteTheme } = useSiteTheme()
watch(
  () => JSON.stringify(normalizeSiteTheme(appStore.cachedPublicSettings)),
  (next) => {
    if (next === JSON.stringify(appliedSiteTheme.value)) return
    const theme = normalizeSiteTheme(appStore.cachedPublicSettings)
    applySiteTheme(theme, { colorMode: theme.theme_default_mode !== appliedSiteTheme.value.theme_default_mode })
  }
)

// Watch for site settings changes and update favicon/title
watch(
  () => appStore.siteLogo,
  (newLogo) => {
    if (newLogo) {
      updateFavicon(newLogo)
    }
  },
  { immediate: true }
)

watch(
  [
    () => route.fullPath,
    () => route.meta.title,
    () => route.meta.titleKey,
    () => appStore.siteName,
    () => appStore.cachedPublicSettings?.custom_menu_items,
    () => appStore.cachedPublicSettings?.subscription_enabled,
    () => appStore.cachedPublicSettings?.payment_balance_disabled,
    () => authStore.isAdmin,
    () => adminSettingsStore.customMenuItems,
  ],
  updateDocumentTitle,
  { deep: true }
)

// Watch for authentication state and manage subscription data + announcements
function onVisibilityChange() {
  if (document.visibilityState === 'visible' && authStore.isAuthenticated) {
    void claimLotteryInvitation()
    announcementStore.fetchAnnouncements(false, 60_000)
    supportTicketStore.refresh()
  }
}

// Public settings may arrive after login; fetch the ticket badge once they say the feature is on.
watch(
  () => appStore.cachedPublicSettings?.support_ticket_enabled,
  (enabled) => {
    if (enabled && authStore.isAuthenticated) supportTicketStore.refresh(true)
  }
)

function onAdminComplianceRequired(event: Event) {
  const detail = (event as CustomEvent<Record<string, string>>).detail || {}
  adminComplianceStore.requireAcknowledgement(detail)
}

// 订阅功能开关（opt-out）。关闭后不再预加载/轮询订阅接口；开关在登录后才到达时补启动，反向则清空。
const subscriptionFeatureEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.subscription))

function startSubscriptionSync() {
  subscriptionStore.fetchActiveSubscriptions().catch((error) => {
    console.error('Failed to preload subscriptions:', error)
  })
  subscriptionStore.startPolling()
}

watch(subscriptionFeatureEnabled, (enabled) => {
  if (!authStore.isAuthenticated) return
  if (enabled) {
    startSubscriptionSync()
  } else {
    subscriptionStore.clear()
  }
})

watch(
  () => authStore.isAuthenticated,
  (isAuthenticated, oldValue) => {
    if (isAuthenticated) {
      void claimLotteryInvitation()
      if (authStore.isAdmin) {
        adminComplianceStore.fetchStatus().catch((error) => {
          console.error('Failed to fetch admin compliance status:', error)
        })
      }

      // User logged in: preload subscriptions and start polling (skipped when the
      // subscription feature is switched off; see the flag watcher below)
      if (subscriptionFeatureEnabled.value) {
        startSubscriptionSync()
      }

      // Announcements: new login vs page refresh restore
      if (oldValue === false) {
        // New login: delay 3s then force fetch
        setTimeout(() => announcementStore.fetchAnnouncements(true), 3000)
      } else {
        // Page refresh restore (oldValue was undefined)
        announcementStore.fetchAnnouncements()
      }

      // Support ticket badge (skips itself while the feature is off)
      supportTicketStore.refresh(true)

      // Register visibility change listener
      document.addEventListener('visibilitychange', onVisibilityChange)
    } else {
      // User logged out: clear data and stop polling
      subscriptionStore.clear()
      announcementStore.reset()
      adminComplianceStore.reset()
      supportTicketStore.reset()
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  },
  { immediate: true }
)

// Route change trigger (throttled by store)
router.afterEach(() => {
  if (authStore.isAuthenticated) {
    announcementStore.fetchAnnouncements()
    supportTicketStore.refresh()
  }
})

const retryWorkspaceLogout = () => { void flushWorkspaceLogout() }
onBeforeUnmount(() => {
  window.removeEventListener('online', retryWorkspaceLogout)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  window.removeEventListener('admin-compliance-required', onAdminComplianceRequired)
})

onMounted(async () => {
  retryWorkspaceLogout()
  window.addEventListener('online', retryWorkspaceLogout)
  window.addEventListener('admin-compliance-required', onAdminComplianceRequired)

  // Check if setup is needed
  try {
    const status = await getSetupStatus()
    if (status.needs_setup && route.path !== '/setup') {
      router.replace('/setup')
      return
    }
  } catch {
    // If setup endpoint fails, assume normal mode and continue
  }

  // Load public settings into appStore (will be cached for other components)
  await appStore.fetchPublicSettings()

  // Re-resolve document title now that site settings are available
  updateDocumentTitle()
})
</script>

<template>
  <NavigationProgress />
  <RouterView />
  <Toast />
  <AnnouncementPopup />
  <AdminComplianceDialog />
</template>
