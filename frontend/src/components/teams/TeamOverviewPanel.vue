<template>
  <section class="space-y-4" data-testid="team-panel-overview">
    <div class="grid min-w-0 gap-4 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1.6fr)]">
      <article class="wallet-panel flex min-w-0 flex-col justify-between gap-5 rounded-2xl p-5 text-white sm:p-6">
        <div>
          <p class="flex items-center gap-2 text-sm text-emerald-100">
            <Icon name="i-lucide-wallet" />
            {{ t(manager ? 'teams.overview.balanceLabel' : 'teams.overview.remaining') }}
          </p>
          <p class="mt-3 break-words text-3xl font-semibold tracking-tight tabular-nums sm:text-4xl" data-testid="kpi-team-balance">
            {{ manager ? money(team.balance) : personal.remaining == null ? t('teams.common.unlimited') : money(personal.remaining) }}
          </p>
          <p class="mt-2 text-sm text-emerald-100/90">
            {{ manager ? t('teams.overview.frozenHint', { amount: money(team.frozen_balance) }) : t('teams.overview.periodUsed', { amount: money(personal.used) }) }}
          </p>
        </div>
        <div class="space-y-3">
          <p class="text-xs text-emerald-100">{{ t(manager ? 'teams.overview.walletSource' : 'teams.overview.personalSource') }}</p>
          <div class="flex flex-wrap gap-2">
            <button v-if="canDeposit" type="button" class="wallet-action" data-testid="overview-deposit-btn" @click="emit('deposit')">
              <Icon name="i-lucide-arrow-down-to-line" />{{ t('teams.billing.depositAction') }}
            </button>
            <button v-if="manager && active && mayShowTeamAction(team, 'invite')" type="button" class="wallet-action wallet-quiet" @click="emit('invite')">
              <Icon name="i-lucide-user-plus" />{{ t('teams.invitations.createAction') }}
            </button>
            <button v-if="!manager && active" type="button" class="wallet-action" data-testid="overview-key" @click="keyAction">
              <Icon name="i-lucide-key-round" />{{ keyLabel }}
            </button>
            <button v-if="!manager && active && personal.limit" type="button" class="wallet-action wallet-quiet" @click="emit('request', 'quota')">
              {{ t('teams.access.quota') }}
            </button>
          </div>
        </div>
      </article>

      <article class="surface-card min-w-0 space-y-4 p-5 sm:p-6">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="font-semibold">{{ t(manager ? 'teams.overview.budget' : 'teams.overview.yourLimit') }}</h2>
          <button v-if="team.my_role === 'owner'" class="team-text-link" type="button" @click="emit('navigate', 'settings')">{{ t('teams.overview.manageBudget') }} →</button>
          <span v-else class="text-xs text-gray-500 dark:text-gray-400">{{ manager ? 'UTC' : resetHint }}</span>
        </div>
        <div v-for="bar in bars" :key="bar.label" class="space-y-2">
          <div class="flex flex-wrap items-baseline justify-between gap-2 text-sm">
            <span class="text-gray-600 dark:text-gray-300">{{ bar.label }}</span>
            <span class="tabular-nums"><strong>{{ money(bar.used) }}</strong> / {{ bar.limit ? money(bar.limit) : t('teams.overview.unlimited') }}
              <span v-if="bar.percent != null" class="ml-1 text-xs font-medium">{{ bar.percent }}%</span>
            </span>
          </div>
          <div v-if="bar.percent != null" role="progressbar" :aria-label="bar.label" :aria-valuenow="Math.min(100, bar.percent)" aria-valuemin="0" aria-valuemax="100" class="h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-gray-700">
            <div class="h-full rounded-full transition-all motion-reduce:transition-none" :class="bar.threshold >= 95 ? 'bg-red-500' : bar.threshold ? 'bg-amber-500' : 'bg-emerald-600'" :style="{ width: Math.min(100, bar.percent) + '%' }"></div>
          </div>
          <p v-if="bar.threshold" class="text-xs font-medium" role="status" :class="bar.threshold >= 95 ? 'text-red-600 dark:text-red-300' : 'text-amber-700 dark:text-amber-300'">{{ t(`teams.overview.threshold${bar.threshold}`) }}</p>
        </div>
        <div v-if="!manager" class="border-t border-gray-100 pt-3 dark:border-gray-700">
          <div class="mb-2 text-sm text-gray-500 dark:text-gray-400">{{ t('teams.overview.myGroups') }}</div>
          <div class="flex max-h-24 flex-wrap gap-1.5 overflow-y-auto">
            <span v-for="group in groups" :key="group.id" class="rounded-md bg-gray-100 px-2 py-1 text-xs dark:bg-gray-700">{{ group.name }}</span>
            <span v-if="!groups.length" class="text-xs">{{ t('teams.overview.noAvailable') }}</span>
          </div>
        </div>
        <p v-else class="text-xs text-gray-500 dark:text-gray-400">{{ resetHint }}</p>
      </article>
    </div>

    <div class="surface-card grid min-w-0 divide-y divide-gray-100 sm:grid-cols-3 sm:divide-x sm:divide-y-0 dark:divide-gray-700">
      <button v-for="tile in tiles" :key="tile.tab" type="button" class="flex min-w-0 flex-wrap items-center justify-between gap-2 p-4 text-left hover:bg-gray-50 sm:block sm:space-y-2 sm:p-5 dark:hover:bg-gray-800" @click="emit('navigate', tile.tab)">
        <span class="flex items-center gap-2 text-sm text-gray-500 dark:text-gray-400"><Icon :name="tile.icon" />{{ tile.title }} <span aria-hidden="true">↗</span></span>
        <strong class="block break-words text-xl tabular-nums" :data-testid="'kpi-team-' + tile.id">{{ tile.value }}
          <small v-if="tile.hint" class="text-xs font-normal text-gray-500 dark:text-gray-400">{{ tile.hint }}</small>
        </strong>
      </button>
    </div>

    <div class="grid min-w-0 items-start gap-4 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
      <article class="surface-card min-w-0 space-y-3 p-5">
        <header class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="font-semibold">{{ t(manager ? 'teams.overview.topMembersTitle' : 'teams.overview.personalUse') }}</h2>
          <button type="button" class="team-text-link" @click="emit('usage', null)">{{ t('teams.overview.seeAllUsage') }} →</button>
        </header>
        <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
        <p v-else-if="loading && !summary" class="py-4 text-sm" role="status">{{ t('common.loading') }}</p>
        <p v-else-if="!top.length" class="py-5 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('teams.overview.noUsage') }}</p>
        <div v-else class="divide-y divide-gray-100 dark:divide-gray-700">
          <button v-for="item in top" :key="item.user_id" type="button" class="flex w-full items-center gap-3 rounded-lg py-3 text-left hover:bg-gray-50 dark:hover:bg-gray-800" :data-testid="'spend-' + item.user_id" @click="emit('usage', manager ? item.user_id : null)">
            <Avatar :alt="item.username || item.email || String(item.user_id)" class="shrink-0" />
            <span class="min-w-0 flex-1">
              <span class="block truncate text-sm font-medium">{{ item.username || item.email || '#' + item.user_id }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('teams.usage.requestsCount', { count: item.requests }) }}</span>
            </span>
            <span class="text-sm font-semibold tabular-nums">{{ formatTeamUsd(item.actual_cost, 4) }} →</span>
          </button>
        </div>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('teams.overview.costBasis') }}</p>
      </article>

      <article class="surface-card min-w-0 space-y-3 p-5">
        <h2 class="flex items-center gap-2 font-semibold">
          {{ t(manager ? 'teams.overview.actionTitle' : 'teams.overview.myActions') }}
          <NewFeatureBadge v-if="active && authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.teamRequests" :user-id="authStore.user?.id" />
        </h2>
        <template v-if="active">
          <button v-if="!metrics" class="team-text-link" type="button" @click="emit('navigate', 'requests')">{{ t('teams.overview.requestError') }} →</button>
          <button v-else class="flex w-full flex-col gap-1 rounded-lg bg-primary-50 p-3 text-left text-sm font-medium text-primary-800 hover:underline dark:bg-primary-900/30 dark:text-primary-200" type="button" data-testid="overview-requests" @click="emit('navigate', 'requests')">
            <span v-if="metrics.pending_review">{{ t('teams.access.reviewCount', { count: metrics.pending_review }) }} →</span>
            <span v-if="metrics.ready_to_claim">{{ t('teams.access.claimCount', { count: metrics.ready_to_claim }) }} →</span>
            <span v-if="metrics.my_pending">{{ t('teams.access.pendingCount', { count: metrics.my_pending }) }} →</span>
            <span v-if="!metrics.pending_review && !metrics.ready_to_claim && !metrics.my_pending">{{ t('teams.overview.tasksClear') }}</span>
          </button>
          <button v-if="manager && attention?.pending_invitations" type="button" class="team-text-link" @click="emit('navigate','members')">{{ t('teams.overview.pendingInvites', { count: attention.pending_invitations }) }} →</button>
          <button v-for="user in manager ? attention?.near_limit : []" :key="user.user_id" type="button" class="block max-w-full break-words text-left text-sm text-amber-700 hover:underline dark:text-amber-300" @click="emit('usage',user.user_id)">
            {{ t('teams.overview.highUsage', { name: user.username || '#' + user.user_id, percent: teamBudget(user.used, user.limit).percent }) }} →
          </button>
          <div v-if="keyCount === 0" class="text-sm">
            <strong>{{ t('teams.overview.initialKey') }}</strong>
            <p class="mt-1 text-gray-500 dark:text-gray-400">{{ t('teams.overview.initialHint') }}</p>
          </div>
          <button v-if="manager || keyCount === 0" type="button" class="team-text-link" @click="keyAction">{{ keyLabel }} →</button>
          <button v-if="team.my_role === 'admin' && personal.limit" class="team-text-link block" type="button" @click="emit('request','quota')">{{ t('teams.access.quota') }} →</button>
        </template>
        <p v-else class="text-sm">{{ t('teams.overview.pauseTitle') }}</p>
      </article>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Avatar from './Avatar.vue'
import Icon from './Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { formatTeamUsd } from '@/utils/teamFormat'
import { teamBudget, nextQuotaMonth } from '@/utils/teamBudget'
import { canManageTeamKeys, mayShowTeamAction } from '@/utils/teamPolicy'
import type { TeamDetail, TeamUsageSummary, TeamRequestMetrics, TeamRequestKind, TeamAttention } from '@/types/teams'

const props = defineProps<{
  team: TeamDetail
  groups: { id: number; name: string }[]
  summary: TeamUsageSummary | null
  metrics: TeamRequestMetrics | null
  attention: TeamAttention | null
  keyCount: number | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{
  deposit: []; invite: []; create: []
  navigate: [tab: string]
  usage: [userId: number | null]
  request: [kind: TeamRequestKind]
}>()
const { t } = useI18n()
const authStore = useAuthStore()
const manager = computed(() => props.team.my_role !== 'member')
const active = computed(() => props.team.status === 'active')
const canCreate = computed(() => canManageTeamKeys(props.team))
const canDeposit = computed(() => mayShowTeamAction(props.team, 'deposit') && manager.value && (active.value || (props.team.my_role === 'owner' && (props.team.balance || 0) < 0)))
const personal = computed(() => teamBudget(props.team.my_quota_used, props.team.my_quota_limit))
const resetHint = computed(() => manager.value || props.team.my_quota_period === 'monthly'
  ? t('teams.overview.nextReset', { date: nextQuotaMonth(new Date()) }) : t('teams.overview.noReset'))
const top = computed(() => (props.summary?.members ?? []).slice(0, 5))
const bars = computed(() => manager.value ? [
  { label: t('teams.overview.monthBudget'), ...teamBudget(props.team.monthly_usage_usd, props.team.monthly_limit_usd) },
  { label: t('teams.overview.todayBudget'), ...teamBudget(props.team.daily_usage_usd, props.team.daily_limit_usd) },
] : [{ label: t(`teams.members.${props.team.my_quota_period || 'lifetime'}`), ...personal.value }])
function money(n: number | null | undefined) {
  return n == null ? '—' : formatTeamUsd(n, n !== 0 && Math.abs(n) < 0.0001 ? 8 : 2)
}
const tiles = computed(() => [
  { tab: 'usage', id: 'spend', icon: 'i-lucide-activity', title: t('teams.overview.spend'), value: money(props.summary?.actual_cost), hint: props.summary ? t('teams.overview.requestsHint', { count: props.summary.requests }) : '' },
  { tab: 'keys', id: 'keys', icon: 'i-lucide-key-round', title: t(manager.value ? 'teams.overview.keyCount' : 'teams.overview.myKeys'), value: props.keyCount ?? '—', hint: manager.value ? '/ ' + props.team.max_api_keys : '' },
  { tab: 'members', id: 'members', icon: 'i-lucide-users', title: t('teams.overview.memberCount'), value: props.team.member_count, hint: '/ ' + props.team.max_members },
])
const keyLabel = computed(() => {
  if (props.metrics?.ready_to_claim) return t('teams.access.claim')
  return t(canCreate.value ? 'teams.keys.createAction' : 'teams.access.key')
})
function keyAction() {
  if (props.metrics?.ready_to_claim) emit('navigate', 'requests')
  else if (canCreate.value) emit('create')
  else emit('request','key')
}
</script>

<style scoped>
.wallet-panel { background: #123e37; }
.wallet-action { display: inline-flex; align-items: center; gap: .45rem; border-radius: .65rem; padding: .6rem .85rem; background: #fff; color: #123e37; font-size: .875rem; font-weight: 600; }
.wallet-quiet { color: white; background: #ffffff17; box-shadow: inset 0 0 0 1px #ffffff45; }
.wallet-action:hover { background: #def9ea; color: #123e37; }
.wallet-action:focus-visible { outline: 2px solid #fff; outline-offset: 3px; }
</style>
