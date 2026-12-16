<template>
  <section class="surface-card overflow-hidden" data-testid="team-panel-activity">
    <header class="border-b border-default p-5">
      <h2 class="font-semibold text-highlighted">{{ t('teams.activity.title') }}</h2>
      <p class="mt-1 text-sm text-muted">{{ t('teams.activity.hint') }}</p>
    </header>
    <div v-if="error" role="alert" class="flex flex-wrap items-center gap-3 p-5 text-sm text-red-600">
      {{ error }}
      <button class="btn btn-secondary" @click="refresh">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="loading" role="status" class="p-8 text-center text-muted">{{ t('common.loading') }}</p>
    <p v-else-if="!items.length" class="p-8 text-center text-muted">{{ t('teams.activity.empty') }}</p>
    <ol v-else class="divide-y divide-gray-100 dark:divide-dark-700">
      <li v-for="item in items" :key="item.id" class="flex min-w-0 flex-wrap justify-between gap-2 px-5 py-4">
        <div class="min-w-0 space-y-1">
          <h3 class="text-sm font-semibold text-highlighted">
            {{ label(item.action) }}
            <span v-if="item.object_id" class="ml-1 text-xs font-normal text-muted">{{ t('teams.activity.object') }} #{{ item.object_id }}</span>
          </h3>
          <p class="break-words text-sm">
            {{ t('teams.activity.by') }} {{ item.actor_name }} #{{ item.actor_id }}
            <span v-if="item.target_id && item.target_id !== item.actor_id">
              · {{ t('teams.activity.target') }} {{ item.target_name }} #{{ item.target_id }}
            </span>
          </p>
          <p v-if="detail(item)" class="break-words text-xs text-muted">{{ detail(item) }}</p>
        </div>
        <time class="text-xs tabular-nums text-muted" :datetime="item.created_at">
          {{ new Date(item.created_at).toISOString().slice(0, 19).replace('T', ' ') }} UTC
        </time>
      </li>
    </ol>
    <Pagination v-if="total > 0 && !error" :page="page" :total="total" :page-size="size"
      @update:page="p => { page = p; refresh() }"
      @update:page-size="s => { size = s; page = 1; refresh() }" />
  </section>
</template>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Pagination from '@/components/common/Pagination.vue'
import { teamsAPI } from '@/api/teams'
import type { TeamActivity } from '@/types/teams'
import { extractTeamErrorMessage, formatTeamUsd } from '@/utils/teamFormat'

const props = defineProps<{ teamId: number }>()
const { t, te } = useI18n()
const items = ref<TeamActivity[]>([])
const page = ref(1)
const size = ref(20)
const total = ref(0)
const loading = ref(false)
const error = ref('')
let sequence = 0

function label(name: string) {
  return te(`teams.activity.${name}`) ? t(`teams.activity.${name}`) : t('teams.activity.unrecognized')
}
function quota(value: number) {
  return value > 0 ? formatTeamUsd(value) : t('teams.overview.unlimited')
}
function detail(item: TeamActivity) {
  const d = item.details || {}
  const parts: string[] = (d.changes || []).map(label)
  if (d.kind) parts.push(t(`teams.access.${d.kind}`))
  if (d.role) parts.push(t(`teams.roles.${d.role}`))
  if (d.status) parts.push(t(`teams.${item.action === 'team_updated' ? 'status' : 'memberStatus'}.${d.status}`))
  if (d.amount != null) parts.push(formatTeamUsd(d.amount, 6))
  if (d.period) parts.push(t(`teams.members.${d.period}`))
  if (d.quota != null) parts.push(d.previous_quota != null && d.previous_quota !== d.quota
    ? `${quota(d.previous_quota)} → ${quota(d.quota)}` : quota(d.quota))
  if (d.group_ids) parts.push(d.group_ids.length
    ? `${t('teams.members.groupScope')} ${d.group_ids.map(id => '#' + id).join(', ')}` : t('teams.activity.inherited'))
  return parts.join(' · ')
}
async function refresh() {
  const current = ++sequence
  loading.value = true
  error.value = ''
  try {
    const res = await teamsAPI.listActivity(props.teamId, { page: page.value, page_size: size.value })
    if (current !== sequence) return
    items.value = res.items
    total.value = res.total
  } catch (e) {
    if (current === sequence) error.value = extractTeamErrorMessage(e, t('teams.activity.failed'))
  } finally {
    if (current === sequence) loading.value = false
  }
}
watch(() => props.teamId, () => { page.value = 1; total.value = 0; void refresh() }, { immediate: true })
onUnmounted(() => { sequence++ })
defineExpose({ refresh })
</script>
