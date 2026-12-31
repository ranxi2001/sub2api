<template>
  <div class="grid min-w-0 gap-5 lg:grid-cols-[230px_minmax(0,1fr)] lg:gap-7">
    <aside
      class="min-w-0 border-b border-gray-200 pb-3 dark:border-dark-700 lg:sticky lg:top-4 lg:h-[calc(100vh-2rem)] lg:overflow-y-auto lg:border-b-0 lg:border-r lg:pb-0 lg:pr-4"
    >
      <header class="hidden pb-5 lg:block">
        <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('qqbot.title') }}</h1>
        <p class="mt-1 text-xs leading-5 text-gray-500">{{ t('qqbot.adminDescription') }}</p>
      </header>
      <h2 class="sr-only lg:hidden">{{ t('qqbot.title') }}</h2>
      <nav
        :aria-label="t('qqbot.title')"
        class="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible"
      >
        <div v-for="item in items" :key="item.path" class="shrink-0 lg:shrink">
          <div class="flex items-center gap-1">
            <RouterLink
              :to="`/admin/qqbot/${item.path}`"
              class="flex min-h-9 items-center gap-2 whitespace-nowrap rounded-md px-2.5 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-800 dark:hover:text-white lg:w-full"
              :class="isActive(item) ? 'bg-primary-50 font-medium text-primary-700 dark:bg-primary-950/40 dark:text-primary-300' : ''"
              :aria-current="isActive(item) ? 'page' : undefined"
            >
              <Icon :name="item.icon" size="sm" aria-hidden="true" />
              <span>{{ t(item.label) }}</span>
            </RouterLink>
            <NewFeatureBadge v-if="item.path === 'overview'" :notice-id="NEW_FEATURE_NOTICES.qqCommunity" :user-id="auth.user?.id" />
            <NewFeatureBadge v-if="item.path === 'config'" :notice-id="NEW_FEATURE_NOTICES.qqAdvertisingModeration" :user-id="auth.user?.id" />
            <NewFeatureBadge v-if="item.path === 'groups'" :notice-id="NEW_FEATURE_NOTICES.qqAdVision" :user-id="auth.user?.id" />
          </div>
          <ul
            v-if="isActive(item) && item.children?.length"
            class="ml-5 mt-1 space-y-0.5 border-l border-gray-200 pl-2 dark:border-dark-700"
          >
            <li v-for="child in item.children" :key="child.key" class="flex items-center">
              <button
                :id="`qqbot-subtab-${child.key}`"
                type="button"
                class="w-full rounded-md px-2 py-1.5 text-left text-xs transition-colors hover:bg-gray-100 dark:hover:bg-dark-800"
                :class="child.key === selectedChild ? 'bg-primary-50 font-medium text-primary-700 dark:bg-primary-950/40 dark:text-primary-300' : 'text-gray-500 dark:text-gray-400'"
                :aria-current="child.key === selectedChild ? 'page' : undefined"
                @click="$emit('select', child.key)"
              >{{ t(child.label) }}</button>
              <NewFeatureBadge v-if="child.key === 'tickets'" :notice-id="NEW_FEATURE_NOTICES.qqTickets" :user-id="auth.user?.id" />
            </li>
          </ul>
        </div>
        <RouterLink
          to="/admin/orders/coupons"
          class="flex min-h-9 shrink-0 items-center gap-2 whitespace-nowrap rounded-md px-2.5 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-800 lg:shrink"
        >
          <Icon name="document" size="sm" aria-hidden="true" />{{ t('coupon.adminTitle') }}
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.qqRewardCoupons" :user-id="auth.user?.id" />
        </RouterLink>
      </nav>
    </aside>
    <main class="min-w-0"><slot /></main>
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import Icon from '@/components/icons/Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ selectedChild?: string }>()
defineEmits<{ select: [key: string] }>()
const { t } = useI18n()
const route = useRoute()
const auth = useAuthStore()
type WorkspaceNavItem = { path: string; label: string; icon: InstanceType<typeof Icon>['$props']['name']; children?: { key: string; label: string }[] }
const items: WorkspaceNavItem[] = [
  { path: 'overview', label: 'qqbot.workspace.overview', icon: 'chartBar' },
  { path: 'setup', label: 'qqbot.simple.setup', icon: 'sparkles' },
  {
    path: 'groups', label: 'qqbot.workspace.groups', icon: 'users',
    children: [
      { key: 'groups', label: 'qqbot.workspace.groups' },
      { key: 'group-admins', label: 'qqbot.groupAdmins.title' },
      { key: 'moderation', label: 'qqbot.moderation.title' }
    ]
  },
  {
    path: 'config', label: 'qqbot.basicConfig', icon: 'cog',
    children: [
      { key: 'connection', label: 'qqbot.connection' },
      { key: 'groups', label: 'qqbot.workspace.groups' },
      { key: 'notifications', label: 'qqbot.priceNotifications.title' },
      { key: "tickets", label: "qqbot.tickets.title" },
      { key: 'commands', label: 'qqbot.customCommands' },
      { key: 'chat', label: 'qqbot.ai' },
      { key: 'autonomous', label: 'qqbot.autonomous.workspaceTitle' },
      { key: 'images', label: 'qqbot.images' },
      { key: 'limits', label: 'qqbot.limits' }
    ]
  },
  {
    path: 'activities', label: 'qqbot.activitiesTitle', icon: 'monitorPulse',
    children: [
      { key: 'checkin', label: 'qqbot.checkinTitle' },
      { key: 'growth', label: 'qqbot.growth.tab' },
      { key: 'rankings', label: 'qqbot.rankings.tab' },
      { key: 'lottery', label: 'qqbot.lotteryTitle' },
      { key: 'invite', label: 'qqbot.inviteTitle' },
      { key: 'preview', label: 'qqbot.workspace.preview' },
      { key: 'templates', label: 'qqbot.simple.templates' },
      { key: 'rewards', label: 'qqbot.redemption.title' }
    ]
  },
  {
    path: 'bindings', label: 'qqbot.bindingsTitle', icon: 'link',
    children: [
      { key: 'members', label: 'qqbot.bindingsTitle' },
      { key: 'transfer', label: 'qqbot.transferTitle' },
      { key: 'history', label: 'qqbot.workspace.transferHistory' }
    ]
  },
  {
    path: 'records', label: 'qqbot.recordsTitle', icon: 'clipboard',
    children: [
      { key: 'diagnostics', label: 'qqbot.workspace.diagnostics' },
      { key: 'history', label: 'qqbot.workspace.history' },
      { key: 'tasks', label: 'qqbot.workspace.records' },
      { key: 'notifications', label: 'qqbot.priceNotifications.title' },
      { key: 'moderation', label: 'qqbot.moderation.title' },
      { key: 'checkin', label: 'qqbot.checkinRecords' },
      { key: 'lottery', label: 'qqbot.drawRecords' },
      { key: 'invite', label: 'qqbot.inviteRecords' }
    ]
  }
]
const current = computed(() => items.find(item => route.path === `/admin/qqbot/${item.path}`))
function isActive(item: typeof items[number]) { return current.value?.path === item.path }
</script>
