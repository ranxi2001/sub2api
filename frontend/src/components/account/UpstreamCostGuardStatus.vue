<template>
  <span v-if="enabled" class="mt-1 flex items-center gap-1 text-xs text-amber-700 dark:text-amber-300" data-testid="cost-guard-status">
    {{ t('admin.accounts.costGuard.title') }}: {{ t(held ? 'admin.accounts.costGuard.held' : 'admin.accounts.costGuard.notHeld') }}
    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamCostGuard" :user-id="userId" />
  </span>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
const props = defineProps<{ extra?: Record<string, unknown> | null; userId?: number }>()
const { t } = useI18n()
const enabled = computed(() => (props.extra?.upstream_cost_guard as { enabled?: boolean } | undefined)?.enabled)
const held = computed(() => (props.extra?.upstream_cost_guard_state as { held?: boolean } | undefined)?.held)
</script>
