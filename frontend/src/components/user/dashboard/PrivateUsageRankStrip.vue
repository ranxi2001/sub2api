<template>
  <section v-if="snapshot.rank > 0" class="card px-4 py-3 text-sm">
    <p class="font-medium">{{ snapshot.group_id ? t('usageDiscount.rankSummary', { group: snapshot.group_id, rank: snapshot.rank }) : t('usageDiscount.siteRankSummary', { rank: snapshot.rank }) }}</p>
    <figure v-if="plot" class="mt-3 max-w-md rounded-lg border border-gray-200 p-3 dark:border-dark-700">
      <figcaption class="flex flex-wrap items-center justify-between gap-1">
        <span>{{ t('usageDiscount.distribution') }}</span>
        <strong class="text-teal-700 dark:text-teal-300">{{ t('usageDiscount.topBand', { percent: snapshot.chart?.top_percent }) }}</strong>
      </figcaption>
      <svg role="img" :aria-label="chartDescription" viewBox="0 0 300 94" class="mt-2 w-full">
        <g v-for="(bin, i) in plot" :key="i">
          <rect :x="bin.x-bin.width/2" :y="bin.y" :width="bin.width" :height="86-bin.y" rx="3"
            :class="bin.mine ? 'fill-teal-600 dark:fill-teal-400' : 'fill-slate-200 dark:fill-slate-600'" />
        </g>
        <polyline :points="plot.map(bin => `${bin.x},${bin.point}`).join(' ')" fill="none" stroke-width="2" class="stroke-amber-600 dark:stroke-amber-400" />
        <circle v-for="(bin, i) in plot" :key="i" :cx="bin.x" :cy="bin.point" :r="bin.mine ? 4 : 2.5" class="fill-amber-600 dark:fill-amber-400" />
      </svg>
      <div class="flex justify-between text-xs text-gray-500"><span>{{ t('usageDiscount.lowSpend') }}</span><span>{{ t('usageDiscount.highSpend') }}</span></div>
      <p class="mt-2 text-xs text-gray-500">{{ t('usageDiscount.chartLegend') }}</p>
    </figure>
    <p class="mt-2 text-xs text-gray-500">{{ t('usageDiscount.rateHint') }}</p>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PrivateUsageRank } from '@/api/usage'
const props = defineProps<{ snapshot: PrivateUsageRank }>()
const { t } = useI18n()
const plot = computed(() => {
  const chart = props.snapshot.chart
  if (!chart || chart.bars.length < 2 || chart.bars.length > 4 || chart.bars.length !== chart.points.length ||
      !Number.isInteger(chart.own_bin) || chart.own_bin < 0 || chart.own_bin >= chart.bars.length) return null
  const step = 276 / chart.bars.length
  return chart.bars.map((height, i) => ({ x: 12 + (i + 0.5) * step, width: step * 0.62, y: 86 - height * 7.4,
    point: 78 - chart.points[i] * 17, mine: i === chart.own_bin }))
})
const chartDescription = computed(() => t('usageDiscount.chartAlt', { bin: (props.snapshot.chart?.own_bin ?? 0) + 1, total: plot.value?.length ?? 0 }))
</script>
