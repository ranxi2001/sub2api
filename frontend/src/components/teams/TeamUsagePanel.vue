<template>
  <section class="space-y-4">
    <form class="card grid gap-3 p-4 sm:grid-cols-2 xl:grid-cols-4" @submit.prevent="applyFilters">
      <label class="text-sm">{{ t('teams.usage.startDate') }} · UTC
        <input v-model="form.start_date" type="date" class="input mt-1 w-full" />
      </label>
      <label class="text-sm">{{ t('teams.usage.endDate') }} · UTC
        <input v-model="form.end_date" type="date" class="input mt-1 w-full" />
      </label>
      <label v-if="canViewTeam" class="text-sm">{{ t('teams.usage.memberFilter') }}
        <select v-model="form.user_id" class="input mt-1 w-full" data-testid="team-usage-member">
          <option :value="null">{{ t('teams.usage.allMembers') }}</option>
          <option v-if="form.user_id && !members.some(m => m.user_id === form.user_id)" :value="form.user_id">#{{ form.user_id }}</option>
          <option v-for="m in members" :key="m.user_id" :value="m.user_id">{{ m.username || m.email || '#' + m.user_id }}</option>
        </select>
      </label>
      <label class="text-sm">{{ t('teams.usage.modelFilter') }}
        <input v-model.trim="form.model" class="input mt-1 w-full" maxlength="128" :placeholder="t('teams.usage.modelPlaceholder')" />
      </label>
      <label class="text-sm">{{ t('teams.usage.keyId') }}
        <input v-model.number="form.api_key_id" type="number" min="1" step="1" class="input mt-1 w-full" placeholder="#" />
      </label>
      <label class="text-sm">{{ t('teams.usage.groupId') }}
        <input v-model.number="form.group_id" type="number" min="1" step="1" class="input mt-1 w-full" placeholder="#" data-testid="team-usage-group" />
      </label>
      <div class="flex flex-wrap items-end gap-2 sm:col-span-2">
        <button class="btn btn-primary" :disabled="loading" data-testid="apply-usage">{{ t('common.search') }}</button>
        <button type="button" class="btn btn-secondary" @click="clear">{{ t('teams.usage.clear') }}</button>
        <button type="button" class="btn btn-secondary sm:ml-auto" :disabled="loading || exporting || !result?.total" data-testid="team-usage-export" @click="download">
          {{ exporting ? t('teams.usage.exporting') : t('teams.usage.exportAll') }}
        </button>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400 sm:col-span-full">{{ t('teams.usage.sourceHint') }}</p>
      <p v-if="exportError" class="text-sm text-red-600 sm:col-span-full" role="alert">{{ exportError }}</p>
    </form>
    <div v-if="error" class="card flex flex-wrap items-center gap-3 p-4" role="alert">
      <p class="text-sm text-red-600">{{ error }}</p>
      <button class="btn btn-secondary" type="button" @click="refresh">{{ t('common.retry') }}</button>
    </div>
    <div v-else-if="loading" class="card p-8 text-center text-gray-500" role="status">{{ t('common.loading') }}</div>
    <template v-else-if="result">
      <p class="text-xs text-gray-500">{{ result.summary.start_date }} – {{ result.summary.end_date }} UTC
        <span v-if="applied.user_id"> · {{ t('teams.usage.memberFilter') }} #{{ applied.user_id }}</span>
        <span v-if="applied.api_key_id"> · Key #{{ applied.api_key_id }}</span>
        <span v-if="applied.group_id"> · {{ t('teams.usage.groupId') }} #{{ applied.group_id }}</span>
        <span v-if="applied.model"> · {{ applied.model }}</span>
      </p>
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div v-for="metric in metrics" :key="metric.name" class="card min-w-0 p-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ metric.name }}</p>
          <p class="mt-1 break-all text-xl font-semibold tabular-nums">{{ metric.value }}</p>
        </div>
      </div>
      <div v-if="canViewTeam && result.summary.members.length" class="card overflow-hidden">
        <h2 class="p-4 font-semibold">{{ t('teams.usage.breakdownTitle') }}</h2>
        <DataTable :columns="memberColumns" :data="result.summary.members" row-key="user_id" :sticky-actions-column="false">
          <template #cell-member="{ row }">
            <button type="button" class="text-primary-700 hover:underline dark:text-primary-300" @click="filterMember(row.user_id)">
              {{ row.username || '#' + row.user_id }}
            </button>
          </template>
          <template #cell-tokens="{ row }">{{ tokenCount(row) }}</template>
          <template #cell-actual_cost="{ row }">{{ formatTeamUsd(row.actual_cost, 6) }}</template>
        </DataTable>
      </div>
      <div class="card overflow-hidden">
        <h2 class="p-4 font-semibold">{{ t('teams.usage.logsTitle') }}</h2>
        <DataTable :columns="columns" :data="result.items" row-key="id" :sticky-actions-column="false">
          <template #cell-created_at="{ row }">{{ new Date(row.created_at).toISOString().slice(0, 19).replace('T', ' ') }}</template>
          <template #cell-user="{ row }">{{ row.username || '#' + row.user_id }}</template>
          <template #cell-key="{ row }">
            <button type="button" class="break-all text-primary-700 hover:underline dark:text-primary-300" @click="filterKey(row.api_key_id)">
              {{ row.key_name }} #{{ row.api_key_id }}
            </button>
          </template>
          <template #cell-group="{ row }">
            <button v-if="row.group_id" type="button" class="text-primary-700 hover:underline dark:text-primary-300" @click="filterGroup(row.group_id)">#{{ row.group_id }}</button>
            <span v-else>—</span>
          </template>
          <template #cell-model="{ row }"><span class="break-all font-mono text-xs">{{ row.model }}</span></template>
          <template #cell-tokens="{ row }">{{ tokenCount(row) }}</template>
          <template #cell-actual_cost="{ row }">{{ formatTeamUsd(row.actual_cost, 6) }}</template>
          <template #empty><p class="p-6 text-center text-gray-500">{{ t('teams.usage.noLogs') }}</p></template>
        </DataTable>
        <Pagination v-if="result.total > 0" :page="page" :total="result.total" :page-size="size"
          @update:page="p => { page = p; refresh() }"
          @update:page-size="s => { size = s; page = 1; refresh() }" />
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { saveAs } from 'file-saver'
import { teamsAPI } from '@/api/teams'
import type { TeamMember, TeamUsageQueryParams } from '@/types/teams'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import { extractTeamErrorMessage, formatTeamUsd } from '@/utils/teamFormat'

const props = defineProps<{
  teamId: number
  canViewTeam: boolean
  members: TeamMember[]
  initialMember: number | null
  initialKey: number | null
}>()
const { t } = useI18n()
function defaults() {
  const now = new Date()
  const end_date = now.toISOString().slice(0, 10)
  now.setUTCDate(now.getUTCDate() - 29)
  return { start_date: now.toISOString().slice(0, 10), end_date, user_id: null as number | null,
    api_key_id: null as number | null | '', group_id: null as number | null | '', model: '' }
}
const form = reactive(defaults())
const applied = ref<TeamUsageQueryParams>({})
const page = ref(1)
const size = ref(20)
const result = ref<Awaited<ReturnType<typeof teamsAPI.getTeamUsage>> | null>(null)
const error = ref('')
const loading = ref(false)
const exporting = ref(false)
const exportError = ref('')
let sequence = 0
const tokenCount = (r: { input_tokens: number; output_tokens: number; cache_tokens: number }) =>
  (r.input_tokens + r.output_tokens + r.cache_tokens).toLocaleString()
const metrics = computed(() => {
  const r = result.value?.summary
  return r ? [
    { name: t('teams.usage.totalRequests'), value: r.requests.toLocaleString() },
    { name: t('teams.usage.totalTokens'), value: tokenCount(r) },
    { name: t('teams.usage.standardCost'), value: formatTeamUsd(r.total_cost, 6) },
    { name: t('teams.usage.actualCost'), value: formatTeamUsd(r.actual_cost, 6) },
  ] : []
})
const memberColumns = computed(() => [
  { key: 'member', label: t('teams.usage.columns.member') },
  { key: 'requests', label: t('teams.usage.columns.requests') },
  { key: 'tokens', label: t('teams.usage.columns.tokens') },
  { key: 'actual_cost', label: t('teams.usage.columns.actualCost') },
])
const columns = computed(() => [
  { key: 'created_at', label: t('teams.usage.columns.time') + ' (UTC)' },
  ...(props.canViewTeam ? [{ key: 'user', label: t('teams.usage.columns.member') }] : []),
  { key: 'key', label: t('teams.usage.columns.apiKey') },
  { key: 'group', label: t('teams.usage.groupId') },
  { key: 'model', label: t('teams.usage.columns.model') },
  { key: 'tokens', label: t('teams.usage.columns.tokens') },
  { key: 'actual_cost', label: t('teams.usage.columns.actualCost') },
])
async function refresh() {
  const current = ++sequence
  error.value = ''
  exportError.value = ''
  result.value = null
  loading.value = true
  try {
    const response = await teamsAPI.getTeamUsage(props.teamId, { ...applied.value, page: page.value, page_size: size.value })
    if (!response?.summary || !Array.isArray(response.items)) throw new Error(t('teams.usage.loadFailed'))
    if (current === sequence) result.value = response
  } catch (e) {
    if (current === sequence) error.value = extractTeamErrorMessage(e, t('teams.usage.loadFailed'))
  } finally {
    if (current === sequence) loading.value = false
  }
}
function applyFilters() {
  page.value = 1
  applied.value = {
    user_id: props.canViewTeam ? form.user_id || undefined : undefined,
    api_key_id: form.api_key_id || undefined, group_id: form.group_id || undefined, model: form.model || undefined,
    start_date: form.start_date || undefined, end_date: form.end_date || undefined,
  }
  void refresh()
}
function filterMember(id: number) { form.user_id = id; applyFilters() }
function filterGroup(id: number) { form.group_id = id; applyFilters() }
function filterKey(id: number) { form.api_key_id = id; applyFilters() }
function clear() { Object.assign(form, defaults()); applyFilters() }
async function download() {
  if (!result.value?.total || exporting.value) return
  const current = sequence
  const { start_date, end_date } = result.value.summary
  const team = props.teamId
  exporting.value = true
  exportError.value = ''
  try {
    const csv = await teamsAPI.exportTeamUsage(team, { ...applied.value, start_date, end_date })
    if (!(csv instanceof Blob) || !csv.type.startsWith('text/csv')) throw new Error()
    if (current === sequence) saveAs(csv, `team-${team}-${start_date}-${end_date}.csv`)
  } catch {
    if (current === sequence) exportError.value = t('teams.usage.exportFailed')
  } finally {
    exporting.value = false
  }
}
watch(() => [props.teamId, props.canViewTeam], () => {
  Object.assign(form, defaults(), { user_id: props.canViewTeam ? props.initialMember : null, api_key_id: props.initialKey })
  applyFilters()
}, { immediate: true })
onUnmounted(() => { sequence++ })
defineExpose({ refresh })
</script>
