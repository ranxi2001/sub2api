<template>
  <AppLayout>
    <div class="space-y-5" data-testid="video-tasks-page">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div><h1 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ t('videoTasks.title') }}</h1><p class="mt-1 text-sm text-gray-500 dark:text-dark-300">{{ t('videoTasks.description') }}</p></div>
        <button type="button" class="btn btn-secondary" :disabled="loading" @click="refresh">{{ t('videoTasks.refresh') }}</button>
      </header>
      <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('videoTasks.historyHint') }}</p>
      <form class="card grid gap-3 p-4 sm:grid-cols-2 xl:grid-cols-4" @submit.prevent="search">
        <label class="space-y-1 text-sm"><span>{{ t('videoTasks.taskID') }}</span><input v-model="filters.task_id" class="input w-full" data-testid="filter-task" :placeholder="t('videoTasks.taskIDHint')" /></label>
        <label class="space-y-1 text-sm"><span>{{ t('videoTasks.model') }}</span><input v-model="filters.model" class="input w-full" data-testid="filter-model" /></label>
        <label class="space-y-1 text-sm"><span>{{ t('videoTasks.status') }}</span><select v-model="filters.status" class="input w-full"><option value="">{{ t('videoTasks.all') }}</option><option v-for="status in statuses" :key="status" :value="status">{{ statusLabel(status) }}</option></select></label>
        <div class="space-y-1 text-sm"><label for="video-key-name">{{ t('videoTasks.apiKey') }}</label><div class="flex gap-2"><select id="video-key-name" v-model="filters.api_key_id" class="input min-w-0 flex-1"><option value="">{{ t('videoTasks.all') }}</option><option v-for="key in keyOptions" :key="key.id" :value="String(key.id)">{{ key.name || t('videoTasks.unnamedKey') }} (#{{ key.id }})</option></select><input v-model="filters.api_key_id" inputmode="numeric" class="input w-24" :aria-label="t('videoTasks.keyID')" :placeholder="t('videoTasks.keyID')" /></div></div>
        <label class="min-w-0 space-y-1 text-sm"><span>{{ t('videoTasks.createdAfter') }}</span><input v-model="filters.created_after" type="datetime-local" class="input w-full min-w-0" /></label>
        <label class="min-w-0 space-y-1 text-sm"><span>{{ t('videoTasks.createdBefore') }}</span><input v-model="filters.created_before" type="datetime-local" class="input w-full min-w-0" /></label>
        <div class="flex flex-wrap items-end gap-2"><button type="submit" class="btn btn-primary">{{ t('videoTasks.search') }}</button><button type="button" class="btn btn-secondary" @click="reset">{{ t('videoTasks.reset') }}</button></div>
        <p class="self-end text-xs text-gray-500 dark:text-dark-300">{{ t('videoTasks.timezone', { zone: timezone }) }}</p>
      </form>
      <p v-if="invalidDates" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('videoTasks.invalidDates') }}</p>
      <p v-if="error" role="alert" class="card p-4 text-red-600 dark:text-red-400">{{ t('videoTasks.readError') }} <button class="btn btn-secondary" @click="refresh">{{ t('videoTasks.retry') }}</button></p>
      <p v-if="pollingPaused" class="card p-3 text-sm">{{ t('videoTasks.pollingPaused') }}</p>
      <div class="card overflow-hidden">
        <DataTable :columns="columns" :data="items" :loading="loading && !items.length" row-key="id">
          <template #cell-task_id="{ row }"><button class="break-all text-left text-primary-600 dark:text-primary-400" data-testid="task-detail" @click="open(row)">{{ row.task_id }}</button><button type="button" class="ml-2 text-xs text-gray-500" :aria-label="t('videoTasks.copy')" @click="copyID(row.task_id)">{{ t('videoTasks.copy') }}</button></template>
          <template #cell-status="{ row }"><span class="rounded-md bg-gray-100 px-2 py-1 text-xs dark:bg-dark-700">{{ statusLabel(row.status) }}</span><p v-if="row.refresh_error" class="mt-1 max-w-52 whitespace-normal text-xs text-amber-700 dark:text-amber-300">{{ t('videoTasks.statusUnavailable') }}</p></template>
          <template #cell-prompt_summary="{ row }"><span class="block max-w-48 whitespace-normal break-words">{{ row.prompt_summary || unknown }}</span></template>
          <template #cell-api_key_name="{ row }">{{ row.api_key_name || t('videoTasks.unnamedKey') }} <span class="text-xs text-gray-500">#{{ row.api_key_id }}</span></template>
          <template #cell-output_count="{ row }">{{ row.output_count ?? unknown }}</template>
          <template #cell-created_at="{ row }">{{ formatDate(row.created_at) }}</template>
          <template #cell-generation_duration_ms="{ row }">{{ duration(row.generation_duration_ms) }}</template>
          <template #cell-actual_cost="{ row }">{{ cost(row.actual_cost) }}</template>
          <template #cell-actions="{ row }"><button class="btn btn-secondary" @click="open(row)">{{ t('videoTasks.details') }}</button></template>
          <template #empty><p class="p-6 text-gray-500 dark:text-dark-300">{{ t('videoTasks.empty') }}</p></template>
        </DataTable>
        <Pagination v-if="total > 0" :page="page" :page-size="pageSize" :total="total" :page-size-options="[10, 20, 50, 100]" @update:page="changePage" @update:page-size="changePageSize" />
      </div>
      <p role="status" class="text-xs text-gray-500 dark:text-dark-300">{{ copied ? t('videoTasks.copied') : t('videoTasks.pollingHint') }}</p>
    </div>
    <BaseDialog :show="Boolean(selected)" :title="t('videoTasks.details')" width="extra-wide" @close="close">
      <div v-if="selected" class="space-y-5" data-testid="video-task-detail">
        <div class="flex flex-wrap items-center justify-between gap-2"><code class="break-all text-sm">{{ selected.task_id }}</code><button class="btn btn-secondary" @click="copyID(selected.task_id)">{{ t('videoTasks.copy') }}</button></div>
        <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
          <div v-for="field in detailFields" :key="field.label" class="min-w-0"><dt class="text-gray-500 dark:text-dark-300">{{ field.label }}</dt><dd class="mt-1 break-words text-gray-900 dark:text-white">{{ field.value }}</dd></div>
        </dl>
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('videoTasks.durationHint') }}</p>
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('videoTasks.costHint') }}</p>
        <p v-if="detailError || selected.refresh_error" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ t('videoTasks.statusUnavailable') }}</p>
        <button class="btn btn-secondary" :disabled="detailLoading" @click="retryDetail">{{ detailLoading ? t('videoTasks.loading') : t('videoTasks.refreshStatus') }}</button>
        <div v-if="selected.outputs?.length" class="space-y-4">
          <VideoTaskOutput v-for="(output, index) in selected.outputs" :key="selected.id + output.id" :task-id="selected.id" :output="output" :index="index" :visible="visible" />
        </div>
        <p v-else class="rounded-lg bg-gray-50 p-4 text-sm text-gray-600 dark:bg-dark-800 dark:text-dark-300">{{ t('videoTasks.noMedia') }}</p>
      </div>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import VideoTaskOutput from '@/components/videoTasks/VideoTaskOutput.vue'
import { useVideoTasks } from '@/composables/useVideoTasks'

const { t, locale } = useI18n()
const { filters, items, selected, keyOptions, page, pageSize, total, loading, detailLoading, error, detailError,
  invalidDates, pollingPaused, visible, search, reset, refresh, changePage, changePageSize, open, close, retryDetail } = useVideoTasks()
const statuses = ['submitted', 'queued', 'in_progress', 'completed', 'failed', 'cancelled', 'unknown']
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const unknown = computed(() => t('videoTasks.unknown'))
const statusLabel = (value: string) => t(`videoTasks.statuses.${statuses.includes(value) ? value : 'unknown'}`)
const columns = computed(() => ['task_id', 'model', 'status', 'api_key_name', 'prompt_summary', 'output_count', 'created_at', 'generation_duration_ms', 'actual_cost', 'actions'].map(key => ({ key, label: t(`videoTasks.columns.${key}`) })))
const formatDate = (value: string) => new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'medium', timeZone: timezone }).format(new Date(value))
const duration = (value: number | null) => value == null ? unknown.value : `${(value / 1000).toFixed(1)} s`
const moneyState = (value: string) => ['precharged', 'review', 'settling', 'settled', 'released', 'pending', 'refunded'].includes(value) ? t(`videoTasks.${value}`) : unknown.value
const cost = (value: string | null | undefined) => value == null ? unknown.value : `$${value} USD`
const copied = ref(false)
async function copyID(value: string) { copied.value = false; try { await navigator.clipboard.writeText(value); copied.value = true } catch { /* The selectable task ID remains available. */ } }
const detailFields = computed(() => {
  const task = selected.value
  if (!task) return []
  return [
    ['model', task.model || unknown.value], ['status', statusLabel(task.status)], ['apiKey', `${task.api_key_name || t('videoTasks.unnamedKey')} (#${task.api_key_id})`],
    ['endpoint', task.endpoint || unknown.value], ['resolution', task.resolution || unknown.value], ['requestedResolution', task.requested_resolution || unknown.value],
    ['videoDuration', task.video_duration_seconds == null ? unknown.value : `${task.video_duration_seconds} s`],
    ['requestedDuration', task.requested_duration_seconds == null ? unknown.value : `${task.requested_duration_seconds} s`],
    ['generationDuration', duration(task.generation_duration_ms)], ['createdAt', formatDate(task.created_at)],
    ['actualCost', cost(task.actual_cost)], ['settlement', moneyState(task.settlement_status)],
    ['holdAmount', cost(task.precharged_amount)], ['refund', moneyState(task.refund_status)], ['refundAmount', cost(task.refund_amount)], ['prompt', task.prompt_summary || unknown.value]
  ].map(([label, value]) => ({ label: t(`videoTasks.${label}`), value }))
})
</script>
