<template>
  <div class="mt-3 tabular-nums">
    <div class="grid gap-1.5 sm:gap-3" :class="keys.length === 4 ? 'grid-cols-2 sm:grid-cols-4' : 'grid-cols-3'">
      <button
        v-for="key in keys" :key="key" type="button" :aria-pressed="metric === key"
        :disabled="data.summary[key] == null" :data-metric="key"
        class="rounded-lg border border-gray-200 px-2 py-2 text-left hover:border-primary-400 disabled:opacity-60 aria-pressed:border-primary-500/60 aria-pressed:bg-primary-50 dark:border-dark-700 dark:hover:border-primary-400 dark:aria-pressed:border-primary-400/60 dark:aria-pressed:bg-primary-500/10 sm:px-3"
        @click="metric = key"
      >
        <span class="block">{{ t('modelPlaza.performance.' + key) }}</span>
        <span class="mt-0.5 block text-sm font-semibold sm:text-base"
          :class="metric === key ? 'text-primary-700 dark:text-primary-300' : 'text-gray-900 dark:text-white'"
        >{{ format(key, data.summary[key]) }}</span>
      </button>
    </div>

    <div class="mt-3 flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
      <span class="inline-flex items-center gap-1.5">
        <span class="h-0.5 w-4 rounded bg-primary-500"></span>{{ t('modelPlaza.performance.' + metric) }}
      </span>
      <span class="font-medium text-gray-800 dark:text-dark-100">
        {{ times[active].label }} · {{ format(metric, data.buckets[active][metric]) }}
      </span>
    </div>
    <div class="relative mb-1 mt-4 h-24 ml-12">
      <div v-for="y in [0, 50, 100]" :key="y" class="absolute inset-x-0 border-t border-dashed border-gray-200 dark:border-dark-600" :style="{ top: y + '%' }">
        <span class="absolute right-full mr-2 -translate-y-1/2 whitespace-nowrap text-[10px]">
          {{ metric === 'output_tokens_per_second' ? ceiling * (100 - y) / 100 : format(metric, ceiling * (100 - y) / 100) }}
        </span>
      </div>
      <svg aria-hidden="true" class="absolute h-full w-full text-primary-500 dark:text-primary-400" viewBox="0 0 240 100" preserveAspectRatio="none">
        <path :d="line" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke" />
      </svg>
      <!-- Each target spans the plot and heat strip. Keep all 24 hours aligned even
           inside a mobile dialog, whose regular buttons have a 44px minimum. -->
      <div class="absolute inset-x-0 top-0 flex h-[calc(100%+1.75rem)] touch-pan-y" @touchmove.passive="scrub">
        <button
          v-for="(bucket, i) in data.buckets" :key="i" type="button"
          class="relative !min-w-0 flex-1 rounded-sm focus-visible:outline-primary-500"
          :aria-label="hourLabel(i)" :tabindex="active === i ? 0 : -1" :data-hour="i"
          @mouseenter="active = i" @focus="active = i" @click="active = i"
          @keydown.left.prevent="move($event, -1)" @keydown.right.prevent="move($event, 1)"
        >
          <span class="absolute inset-x-0 top-0 h-24">
            <span v-if="i === active" class="absolute inset-y-0 left-1/2 border-l border-dashed border-primary-500/60"></span>
            <span
              v-if="points[i] != null" class="absolute left-1/2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-primary-500 dark:bg-primary-400"
              :class="i === active ? 'h-2.5 w-2.5 ring-2 ring-white dark:ring-dark-800' : 'h-1 w-1'"
              :style="{ top: points[i] + '%' }"
            ></span>
          </span>
          <span
            class="absolute inset-x-px bottom-0 h-3 rounded-sm" :class="[heat(bucket.success_rate), { 'ring-1 ring-gray-600 dark:ring-white': i === active }]"
          ></span>
        </button>
      </div>
      <span class="absolute right-full top-full mr-2 mt-3.5 whitespace-nowrap text-[10px]">{{ t('modelPlaza.performance.success_rate') }}</span>
    </div>
    <div class="ml-12 mt-8 flex justify-between text-[10px]">
      <span v-for="i in [0, 6, 12, 18, 23]" :key="i">{{ times[i].clock }}</span>
    </div>
    <div class="mt-1 flex flex-wrap justify-between gap-x-3 gap-y-1 text-[11px]">
      <span>{{ t('modelPlaza.performance.hourly') }}</span>
      <span class="inline-flex items-center gap-1.5">
        <span class="h-2 w-2 rounded-sm" :class="heat(data.buckets[active].success_rate)"></span>
        {{ t('modelPlaza.performance.success_rate') }} {{ format('success_rate', data.buckets[active].success_rate) }}
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaPerformance, PlazaPerformanceMetrics } from '@/api/modelPlaza'

const props = defineProps<{ data: PlazaPerformance }>()
const { t, locale } = useI18n()
type Metric = keyof PlazaPerformanceMetrics
const keys = computed<Metric[]>(() => {
  const metrics: Metric[] = ['success_rate', 'avg_ttft_ms', 'avg_latency_ms']
  if (props.data.summary.output_tokens_per_second != null) metrics.push('output_tokens_per_second')
  return metrics
})
const metric = ref<Metric>(props.data.summary.avg_ttft_ms == null ? 'success_rate' : 'avg_ttft_ms')
const active = ref(props.data.buckets.length - 1)
const times = computed(() => {
  const clock = new Intl.DateTimeFormat(locale.value, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
  const day = new Intl.DateTimeFormat(locale.value, { month: 'numeric', day: 'numeric' })
  const start = Date.parse(props.data.start)
  return props.data.buckets.map((_, i) => {
    const date = new Date(start + i * props.data.bucket_seconds * 1000)
    return { clock: clock.format(date), label: `${day.format(date)} ${clock.format(date)}` }
  })
})

function format(key: Metric, value?: number | null) {
  if (value == null) return t('modelPlaza.performance.missing')
  if (key === 'output_tokens_per_second') return `${value.toFixed(1)} tok/s`
  if (key === 'success_rate') return `${Number(value.toFixed(2))}%`
  return value >= 1000 ? `${Number((value / 1000).toFixed(2))} s` : `${Math.round(value)} ms`
}

function heat(rate: number | null) {
  if (rate == null) return 'bg-gray-200 dark:bg-dark-600'
  if (rate >= 99) return 'bg-emerald-500'
  if (rate >= 95) return 'bg-emerald-300'
  if (rate >= 80) return 'bg-amber-400'
  return 'bg-rose-500'
}

function hourLabel(i: number) {
  return [times.value[i].label, ...keys.value.map(key =>
    t('modelPlaza.performance.' + key) + ' ' + format(key, props.data.buckets[i][key])
  )].join(', ')
}

function scrub(event: TouchEvent) {
  const touch = event.touches[0]
  if (!touch || event.touches.length !== 1) return
  const { left, width } = (event.currentTarget as HTMLElement).getBoundingClientRect()
  if (!width) return
  const count = props.data.buckets.length
  active.value = Math.max(0, Math.min(count - 1, Math.floor((touch.clientX - left) * count / width)))
}

function move(event: KeyboardEvent, step: number) {
  const button = event.currentTarget as HTMLButtonElement
  const next = step > 0 ? button.nextElementSibling : button.previousElementSibling
  if (next instanceof HTMLButtonElement) next.focus()
}

const ceiling = computed(() => {
  if (metric.value === 'success_rate') return 100
  const max = Math.max(1, ...props.data.buckets.map(row => row[metric.value] ?? 0))
  const unit = Math.max(2, 10 ** Math.floor(Math.log10(max)))
  return Math.ceil(max / unit) * unit
})
const points = computed(() => props.data.buckets.map(row => {
  const value = row[metric.value]
  return value == null ? null : 100 - 100 * value / ceiling.value
}))
// Move to the next measured hour after a gap. Never connect missing samples.
const line = computed(() => points.value.map((y, i, all) => {
  if (y == null) return ''
  return `${all[i - 1] == null ? 'M' : 'L'}${10 * i + 5},${y}`
}).join(' '))
</script>
