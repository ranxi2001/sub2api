<template>
  <details v-if="mine" :open="expanded" class="card px-4 py-3">
    <summary class="cursor-pointer text-sm font-medium">
      {{ t('usageDiscount.rankSummary', { group: snapshot.group_id, rank: mine.rank, amount: snapshot.own_spend }) }}
      <time class="ml-2 text-xs font-normal text-gray-500">{{ snapshot.day }}</time>
    </summary>
    <p class="mt-3 text-xs text-gray-500">{{ t('usageDiscount.relativeHint') }}</p>
    <ol class="mt-2 divide-y divide-gray-100 text-sm tabular-nums dark:divide-dark-700">
      <li v-for="row in snapshot.rows" :key="row.rank" class="flex justify-between py-1.5">
        <span>#{{ row.rank }}</span><strong v-if="row.self">{{ t('usageDiscount.mine') }}</strong>
        <span v-else-if="row.band">{{ t(`usageDiscount.bands.${row.band}`) }}</span>
      </li>
    </ol>
  </details>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PrivateUsageRank } from '@/api/usage'
const props = defineProps<{ snapshot: PrivateUsageRank; expanded?: boolean }>()
const mine = computed(() => props.snapshot.rows.find(row => row.self))
const { t } = useI18n()
</script>
