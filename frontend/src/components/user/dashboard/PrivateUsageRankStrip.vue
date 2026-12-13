<template>
  <section v-if="snapshot.rank > 0" class="card px-4 py-3 text-sm">
    <p class="font-medium">{{ t('usageDiscount.rankSummary', { group: snapshot.group_id, rank: snapshot.rank }) }}</p>
    <p class="mt-1 text-xs text-gray-500">{{ t('usageDiscount.rateHint') }}</p>
  </section>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PrivateUsageRank } from '@/api/usage'
defineProps<{ snapshot: PrivateUsageRank }>()
const { t } = useI18n()
</script>
