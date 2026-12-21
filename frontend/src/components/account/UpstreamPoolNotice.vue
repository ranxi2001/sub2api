<template>
  <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamPools" :user-id="userId" />
</template>

<script setup lang="ts">
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId: number | null | undefined }>()
</script>
