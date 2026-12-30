<template>
  <div class="card p-4">
    <h3 class="mb-4 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
      {{ t('admin.dashboard.tokenUsageTrend') }}
      <NewFeatureBadge
        v-if="showRate && noticeUserId != null"
        :notice-id="NEW_FEATURE_NOTICES.usageTrendRate"
        :user-id="noticeUserId"
      />
    </h3>
    <div v-if="loading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <div v-else-if="trendData.length > 0 && chartData" class="h-48">
      <Line :data="chartData" :options="lineOptions" />
    </div>
    <div
      v-else
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-gray-400"
    >
      {{ t('admin.dashboard.noDataAvailable') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { useThemeChartColors } from '@/composables/useThemeChartColors'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Title,
  Tooltip,
  Legend,
  Filler
} from 'chart.js'
import { Line } from 'vue-chartjs'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { TrendDataPoint } from '@/types'
import { formatUsageRate, usageTrendRates, type UsageTrendRateContext } from '@/utils/usageRate'

ChartJS.register(
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Title,
  Tooltip,
  Legend,
  Filler
)

const { t } = useI18n()

const props = withDefaults(defineProps<{
  trendData: TrendDataPoint[]
  costPrefix?: string
  loading?: boolean
  animationDuration?: number
  /** Add each bucket's average RPM/TPM to the tooltip, using rateContext. */
  showRate?: boolean
  /** The range and granularity trendData was loaded for. */
  rateContext?: UsageTrendRateContext | null
  /** Admin who owns the new-feature badge dismissal; omit to hide the badge. */
  noticeUserId?: number | null
}>(), {
  loading: false,
  animationDuration: 1000,
  costPrefix: '$',
  showRate: false,
  rateContext: null,
  noticeUserId: null,
})

const themeColors = useThemeChartColors()
const chartColors = computed(() => ({
  text: themeColors.value.text,
  grid: themeColors.value.grid,
  ...themeColors.value.tokens
}))

const chartData = computed(() => {
  if (!props.trendData?.length) return null

  return {
    labels: props.trendData.map((d) => d.date),
    datasets: [
      {
        label: 'Input',
        pointStyle: 'circle' as const,
        data: props.trendData.map((d) => d.input_tokens),
        borderColor: chartColors.value.input,
        pointBackgroundColor: chartColors.value.input,
        backgroundColor: `${chartColors.value.input}0d`,
        fill: false,
        tension: 0.3
      },
      {
        label: 'Output',
        pointStyle: 'rect' as const,
        borderDash: [8, 3],
        data: props.trendData.map((d) => d.output_tokens),
        borderColor: chartColors.value.output,
        pointBackgroundColor: chartColors.value.output,
        backgroundColor: `${chartColors.value.output}0d`,
        fill: false,
        tension: 0.3
      },
      {
        label: 'Cache Creation',
        pointStyle: 'triangle' as const,
        borderDash: [2, 3],
        data: props.trendData.map((d) => d.cache_creation_tokens),
        borderColor: chartColors.value.cacheCreation,
        pointBackgroundColor: chartColors.value.cacheCreation,
        backgroundColor: `${chartColors.value.cacheCreation}0d`,
        fill: false,
        tension: 0.3
      },
      {
        label: 'Cache Read',
        pointStyle: 'rectRot' as const,
        borderDash: [10, 3, 2, 3],
        data: props.trendData.map((d) => d.cache_read_tokens),
        borderColor: chartColors.value.cacheRead,
        pointBackgroundColor: chartColors.value.cacheRead,
        backgroundColor: `${chartColors.value.cacheRead}0a`,
        fill: true,
        tension: 0.3
      },
      {
        label: 'Cache Hit Rate',
        data: props.trendData.map((d) => {
          const totalPromptTokens = d.input_tokens + d.cache_read_tokens + d.cache_creation_tokens
          return totalPromptTokens > 0 ? (d.cache_read_tokens / totalPromptTokens) * 100 : 0
        }),
        borderColor: chartColors.value.cacheHitRate,
        pointBackgroundColor: chartColors.value.cacheHitRate,
        backgroundColor: `${chartColors.value.cacheHitRate}20`,
        borderDash: [5, 5],
        fill: false,
        tension: 0.3,
        yAxisID: 'yPercent'
      }
    ]
  }
})

const lineOptions = computed(() => ({
  animation: { duration: props.animationDuration },
  responsive: true,
  maintainAspectRatio: false,
  elements: {
    line: { borderWidth: 2 },
    point: { radius: 1.5, hoverRadius: 4, hitRadius: 8 }
  },
  interaction: {
    intersect: false,
    mode: 'index' as const
  },
  plugins: {
    legend: {
      position: 'top' as const,
      labels: {
        color: chartColors.value.text,
        usePointStyle: true,
        boxWidth: 7,
        boxHeight: 7,
        padding: 15,
        font: {
          size: 11
        }
      }
    },
    tooltip: {
      callbacks: {
        label: (context: any) => {
          if (context.dataset.yAxisID === 'yPercent') {
            return `${context.dataset.label}: ${context.raw.toFixed(1)}%`
          }
          return `${context.dataset.label}: ${formatTokens(context.raw)}`
        },
        footer: (tooltipItems: any) => {
          const dataIndex = tooltipItems[0]?.dataIndex
          if (dataIndex !== undefined && props.trendData[dataIndex]) {
            const data = props.trendData[dataIndex]
            const cost = `Actual: ${props.costPrefix}${formatCost(data.actual_cost)} | Standard: ${props.costPrefix}${formatCost(data.cost)}`
            if (!props.showRate) return cost
            const { rpm, tpm } = usageTrendRates(data, props.rateContext)
            return [cost, `RPM: ${formatUsageRate(rpm)} | TPM: ${formatUsageRate(tpm)}`]
          }
          return ''
        }
      }
    }
  },
  scales: {
    x: {
      grid: {
        color: chartColors.value.grid
      },
      ticks: {
        color: chartColors.value.text,
        font: {
          size: 10
        }
      }
    },
    y: {
      grid: {
        color: chartColors.value.grid
      },
      ticks: {
        color: chartColors.value.text,
        font: {
          size: 10
        },
        callback: (value: string | number) => formatTokens(Number(value))
      }
    },
    yPercent: {
      position: 'right' as const,
      min: 0,
      max: 100,
      grid: {
        drawOnChartArea: false
      },
      ticks: {
        color: chartColors.value.cacheHitRate,
        font: {
          size: 10
        },
        callback: (value: string | number) => `${value}%`
      }
    }
  }
}))

const formatTokens = (value: number): string => {
  if (value >= 1_000_000_000) {
    return `${(value / 1_000_000_000).toFixed(2)}B`
  } else if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(2)}M`
  } else if (value >= 1_000) {
    return `${(value / 1_000).toFixed(2)}K`
  }
  return value.toLocaleString()
}

const formatCost = (value: number): string => {
  if (value >= 1000) {
    return (value / 1000).toFixed(2) + 'K'
  } else if (value >= 1) {
    return value.toFixed(2)
  } else if (value >= 0.01) {
    return value.toFixed(3)
  }
  return value.toFixed(4)
}
</script>
