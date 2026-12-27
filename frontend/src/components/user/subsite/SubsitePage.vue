<template>
  <AppLayout>
    <div class="subsite-page space-y-6">
      <UserPageHeader :title="t(`companySites.${section}`)" :description="description" flush>
        <template #actions>
          <button class="btn btn-secondary" :disabled="loading || busy" @click="emit('refresh')">
            <Icon name="refresh" size="sm" />{{ t('common.refresh') }}
          </button>
        </template>
      </UserPageHeader>
      <nav class="inline-flex max-w-full flex-wrap gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-800" :aria-label="t('companySites.title')">
        <span v-for="item in links" :key="item.path" class="inline-flex items-center">
          <RouterLink
            :to="item.path"
            class="rounded-lg px-3 py-2 text-sm font-medium text-gray-600 transition hover:text-primary-700 dark:text-dark-300 dark:hover:text-primary-300"
            exact-active-class="bg-white !text-primary-700 shadow-sm dark:bg-dark-700 dark:!text-primary-300"
          >{{ t(`companySites.${item.key}`) }}</RouterLink>
          <NewFeatureBadge v-if="item.noticeId" class="ml-1 mr-2" :notice-id="item.noticeId" :user-id="auth.user?.id" />
        </span>
      </nav>
      <div v-if="loading" class="card flex justify-center py-16"><LoadingSpinner /></div>
      <div v-else-if="error" role="alert" class="card flex flex-wrap items-center justify-between gap-4 p-6">
        <p class="break-words text-error">{{ error }}</p>
        <button class="btn btn-secondary" @click="emit('refresh')">{{ t('common.retry') }}</button>
      </div>
      <div v-else-if="!site && section !== 'settings'" class="card">
        <EmptyState :title="t('companySites.apply')" :description="t('companySites.openFirst')"
          :action-text="t('companySites.settings')" action-to="/my-sites" :action-icon="false" />
      </div>
      <slot v-else />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { Subsite } from '@/api/subsites'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserPageHeader from '@/components/user/UserPageHeader.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'

defineProps<{
  section: 'settings' | 'groups' | 'customerLedger' | 'announcements'
  description: string
  site: Subsite | null
  busy: boolean
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const links = [
  { path: '/my-sites', key: 'settings' },
  { path: '/my-sites/pricing', key: 'groups' },
  { path: '/my-sites/customers', key: 'customerLedger' },
  { path: '/my-sites/announcements', key: 'announcements', noticeId: NEW_FEATURE_NOTICES.subsiteAnnouncements }
]
</script>

<style scoped>
.subsite-page :deep(.text-muted) { @apply text-gray-500 dark:text-dark-400; }
.subsite-page :deep(.text-highlighted) { @apply text-gray-900 dark:text-white; }
.subsite-page :deep(.text-primary) { @apply text-primary-700 dark:text-primary-300; }
.subsite-page :deep(.text-error) { @apply text-red-600 dark:text-red-400; }
.subsite-page :deep(.bg-elevated) { @apply bg-gray-50 dark:bg-dark-700/50; }
.subsite-page :deep(.border-default) { @apply border-gray-200 dark:border-dark-700; }
</style>
