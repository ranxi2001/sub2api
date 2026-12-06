<template>
  <div class="space-y-1 whitespace-nowrap text-xs tabular-nums" :title="t('admin.users.liveUsageHint')">
    <div class="flex items-center gap-2">
      <span class="text-gray-500 dark:text-gray-400">{{ t('admin.users.liveConcurrency') }}</span>
      <UserConcurrencyCell v-if="concurrency != null" :current="concurrency" :max="user.concurrency" :show-unlimited="true" />
      <span v-else :title="t('admin.users.liveUsageUnavailable')">—</span>
    </div>
    <div class="flex items-center gap-2">
      <span class="text-gray-500 dark:text-gray-400">RPM</span>
      <span v-if="rpm == null" :title="t('admin.users.liveUsageUnavailable')">— / {{ user.rpm_limit || '∞' }}</span>
      <span v-else :class="user.rpm_limit && rpm >= user.rpm_limit ? 'text-red-600 dark:text-red-400' : 'text-gray-700 dark:text-gray-200'">
        {{ rpm }} / {{ user.rpm_limit || '∞' }}
      </span>
    </div>
    <span v-if="user.live_usage" class="block text-[10px] text-gray-500 dark:text-gray-400" :title="sampleTimes">
      {{ sampleState }}
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminUser, UserDisplayMetric } from '@/types'
import UserConcurrencyCell from './UserConcurrencyCell.vue'
const props = defineProps<{ user: AdminUser; now?: number }>()
const { t } = useI18n()
const sampleAge = (metric: UserDisplayMetric) => metric.sampled_at ? (props.now ?? Date.now()) - Date.parse(metric.sampled_at) : Infinity
const valid = (metric: UserDisplayMetric) => metric.value != null && Number.isFinite(sampleAge(metric)) && sampleAge(metric) < 60_000
const concurrency = computed(() => props.user.live_usage
  ? (valid(props.user.live_usage.concurrency) ? props.user.live_usage.concurrency.value : null)
  : (props.user.concurrency_available === false ? null : props.user.current_concurrency))
const rpm = computed(() => props.user.live_usage
  ? (valid(props.user.live_usage.rpm) ? props.user.live_usage.rpm.value : null)
  : props.user.current_rpm)
const sampleState = computed(() => {
  const sample = props.user.live_usage
  if (!sample) return ''
  if (concurrency.value == null && rpm.value == null) return t(sample.refreshing ? 'admin.users.liveUsagePending' : 'admin.users.liveUsageUnavailable')
  const metrics = [sample.concurrency, sample.rpm]
  if (sample.rpm.sampled_at && Math.floor(Date.parse(sample.rpm.sampled_at) / 60_000) !== Math.floor((props.now ?? Date.now()) / 60_000)) return t('admin.users.liveUsageStale')
  if (metrics.some(metric => !valid(metric) || metric.stale || sampleAge(metric) >= 15_000)) return t('admin.users.liveUsageStale')
  return t('admin.users.liveUsageCached')
})
const sampleTimes = computed(() => {
  const sample = props.user.live_usage
  if (!sample) return ''
  const at = (metric: UserDisplayMetric) => metric.sampled_at ? new Date(metric.sampled_at).toLocaleString() : '—'
  return `${t('admin.users.liveConcurrency')}: ${at(sample.concurrency)}; RPM: ${at(sample.rpm)}`
})
</script>
