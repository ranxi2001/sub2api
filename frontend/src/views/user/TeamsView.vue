<template>
  <AppLayout>
    <div class="teams-page flex min-w-0 flex-col gap-5 pb-6">
      <UserPageHeader
        flush
        :title="t('teams.title')"
        :description="destination ? t('teams.workspace.selectTeam') : t('teams.description')"
      >
        <template #badge>
          <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.teamWorkspace" :user-id="authStore.user?.id" />
          <UBadge v-if="myTeams.length > 0" color="neutral" variant="subtle" size="sm" class="tabular-nums" data-testid="teams-count-badge">
            {{ myTeams.length }}
          </UBadge>
        </template>
        <template #actions>
          <UButton
            color="neutral"
            variant="outline"
            icon="i-lucide-refresh-cw"
            square
            class="min-h-11 min-w-11 sm:min-h-0 sm:min-w-0"
            :disabled="loading"
            :ui="{ leadingIcon: loading ? 'animate-spin motion-reduce:animate-none' : '' }"
            :title="t('common.refresh')"
            :aria-label="t('common.refresh')"
            data-testid="teams-refresh-btn"
            @click="loadAll(true)"
          />
          <UButton
            color="primary"
            icon="i-lucide-plus"
            class="min-h-11 sm:min-h-0"
            :label="t('teams.actions.createTeam')"
            data-testid="create-team-btn"
            @click="openCreateDialog"
          />
        </template>
      </UserPageHeader>

      <!-- Structural Skeleton -->
      <div
        v-if="showSkeleton"
        class="space-y-4"
        role="status"
        aria-busy="true"
        :aria-label="t('common.loading')"
        data-testid="teams-skeleton"
      >
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          <div
            v-for="n in 3"
            :key="n"
            class="surface-card space-y-3 p-5"
          >
            <div class="h-5 w-40 animate-pulse rounded bg-elevated/60 motion-reduce:animate-none"></div>
            <div class="h-4 w-56 animate-pulse rounded bg-elevated/60 motion-reduce:animate-none"></div>
            <div class="grid grid-cols-2 gap-3 pt-2">
              <div class="h-12 animate-pulse rounded-lg bg-elevated/60 motion-reduce:animate-none"></div>
              <div class="h-12 animate-pulse rounded-lg bg-elevated/60 motion-reduce:animate-none"></div>
            </div>
            <div class="h-9 w-full animate-pulse rounded-lg bg-elevated/60 motion-reduce:animate-none"></div>
          </div>
        </div>
      </div>

      <div v-else-if="loading && !loaded" class="min-h-48" aria-busy="true" />

      <!-- Load Failure Retry Banner -->
      <UAlert
        v-else-if="teamsLoadError && myTeams.length === 0 && pendingInvitations.length === 0"
        color="error"
        variant="subtle"
        icon="i-lucide-circle-alert"
        :title="t('teams.states.loadFailed')"
        :description="teamsLoadError"
        data-testid="teams-error-alert"
      >
        <template #actions>
          <UButton
            color="error"
            variant="soft"
            size="sm"
            :label="t('common.tryAgain')"
            data-testid="teams-retry-btn"
            @click="loadAll(true)"
          />
        </template>
      </UAlert>

      <template v-else>
        <UAlert
          v-if="teamsLoadError"
          color="error"
          variant="subtle"
          icon="i-lucide-circle-alert"
          :title="t('teams.states.loadFailed')"
          :description="teamsLoadError"
          data-testid="teams-error-alert"
        >
          <template #actions>
            <UButton
              color="error"
              variant="soft"
              size="sm"
              :label="t('common.tryAgain')"
              data-testid="teams-retry-btn"
              @click="loadAll(true)"
            />
          </template>
        </UAlert>

        <UAlert
          v-if="invitesLoadError"
          color="error"
          variant="subtle"
          icon="i-lucide-circle-alert"
          :title="t('teams.invitations.loadFailed')"
          :description="invitesLoadError"
          data-testid="teams-invitations-error-alert"
        >
          <template #actions>
            <UButton
              color="error"
              variant="soft"
              size="sm"
              :label="t('common.tryAgain')"
              data-testid="teams-invitations-retry-btn"
              @click="retryInvitations"
            />
          </template>
        </UAlert>

        <!-- Pending Direct Invitations Inbox -->
        <section
          v-if="pendingInvitations.length > 0"
          class="surface-card space-y-3 p-4 sm:p-5"
          data-testid="pending-invitations-section"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <UIcon name="i-lucide-mail-plus" class="size-4 text-primary" aria-hidden="true" />
              <h2 class="text-sm font-semibold text-highlighted">
                {{ t('teams.invitationsInbox.title') }}
              </h2>
              <UBadge color="primary" variant="subtle" size="xs" class="tabular-nums">
                {{ pendingInvitations.length }}
              </UBadge>
            </div>
          </div>

          <ul class="divide-y divide-default rounded-xl border border-default bg-muted/20">
            <li
              v-for="inv in pendingInvitations"
              :key="inv.id"
              class="flex flex-col gap-3 p-3.5 sm:flex-row sm:items-center sm:justify-between"
              :data-testid="`pending-invite-${inv.id}`"
            >
              <div class="min-w-0 space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="font-medium text-highlighted wrap-anywhere">
                    {{ inv.team_name || t('teams.fallbackName', { id: inv.team_id }) }}
                  </span>
                  <UBadge :color="teamRoleColor(inv.role)" variant="subtle" size="xs">
                    {{ t(`teams.roles.${inv.role}`) }}
                  </UBadge>
                </div>
                <p class="text-xs text-muted wrap-anywhere">
                  {{ t('teams.invitationsInbox.invitedBy', { name: inv.inviter_name || `#${inv.inviter_user_id}` }) }}
                  ·
                  {{ t('teams.invitationsInbox.expiresAt', { time: formatTeamDateTime(inv.expires_at) }) }}
                </p>
              </div>
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <UButton
                  color="neutral"
                  variant="outline"
                  size="sm"
                  class="min-h-11 flex-1 justify-center sm:min-h-0 sm:flex-none"
                  :loading="inviteBusyId === inv.id && inviteBusyAction === 'decline'"
                  :disabled="inviteBusyId === inv.id"
                  :label="t('teams.invitationsInbox.decline')"
                  :data-testid="`decline-invite-${inv.id}`"
                  @click="handleDeclineInvitation(inv)"
                />
                <UButton
                  color="primary"
                  size="sm"
                  class="min-h-11 flex-1 justify-center sm:min-h-0 sm:flex-none"
                  :loading="inviteBusyId === inv.id && inviteBusyAction === 'accept'"
                  :disabled="inviteBusyId === inv.id"
                  :label="t('teams.invitationsInbox.accept')"
                  :data-testid="`accept-invite-${inv.id}`"
                  @click="handleAcceptInvitation(inv)"
                />
              </div>
            </li>
          </ul>
        </section>

        <!-- Empty State -->
        <div v-if="myTeams.length === 0" class="surface-card" data-testid="teams-empty-state">
          <EmptyState
            icon="i-lucide-users-round"
            :title="t('teams.empty.title')"
            :description="t('teams.empty.description')"
            :action-text="t('teams.actions.createTeam')"
            @action="openCreateDialog"
          />
        </div>

        <!-- Active Teams Cards -->
        <div v-else class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          <article
            v-for="team in myTeams"
            :key="team.id"
            class="surface-card flex min-w-0 flex-col justify-between gap-4 p-5"
            :data-testid="`team-card-${team.id}`"
          >
            <div class="space-y-3">
              <div class="flex items-start justify-between gap-2">
                <div class="min-w-0 space-y-1">
                  <h2 class="truncate text-base font-semibold text-highlighted" :title="team.name">
                    {{ team.name }}
                  </h2>
                  <p v-if="team.description" class="line-clamp-2 text-xs text-muted wrap-anywhere">
                    {{ team.description }}
                  </p>
                </div>
                <div class="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
                  <UBadge :color="teamRoleColor(team.my_role)" variant="subtle" size="xs">
                    {{ t(`teams.roles.${team.my_role}`) }}
                  </UBadge>
                  <UBadge :color="teamStatusColor(team.status)" variant="outline" size="xs">
                    {{ t(`teams.status.${team.status}`) }}
                  </UBadge>
                </div>
              </div>

              <div class="grid grid-cols-2 gap-2.5">
                <div class="rounded-xl border border-default bg-muted/30 p-3">
                  <p class="text-[11px] font-medium uppercase tracking-wide text-muted">
                    {{ team.balance !== undefined && team.balance !== null ? t('teams.cards.balance') : t('teams.cards.myQuota') }}
                  </p>
                  <p class="mt-1 text-base font-semibold tabular-nums text-highlighted">
                    <template v-if="team.balance !== undefined && team.balance !== null">
                      {{ formatTeamUsd(team.balance, 2) }}
                    </template>
                    <template v-else>
                      {{ formatTeamUsd(team.my_quota_used, 2) }}
                      <span class="text-xs font-normal text-muted">
                        / {{ team.my_quota_limit > 0 ? formatTeamUsd(team.my_quota_limit, 2) : t('teams.common.unlimited') }}
                      </span>
                    </template>
                  </p>
                </div>

                <div class="rounded-xl border border-default bg-muted/30 p-3">
                  <p class="text-[11px] font-medium uppercase tracking-wide text-muted">
                    {{ t('teams.cards.members') }}
                  </p>
                  <p class="mt-1 text-base font-semibold tabular-nums text-highlighted">
                    {{ team.member_count }}
                  </p>
                </div>
              </div>

              <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                <span>
                  {{ t('teams.cards.mySpend') }}:
                  <strong class="tabular-nums text-default">{{ formatTeamUsd(team.my_quota_used, 4) }}</strong>
                </span>
                <span>
                  {{
                    team.allow_member_key_creation
                      ? t('teams.cards.memberKeysAllowed')
                      : t('teams.cards.adminKeysOnly')
                  }}
                </span>
              </div>
            </div>

            <div class="border-t border-default pt-3">
              <UButton
                color="primary"
                variant="soft"
                block
                trailing-icon="i-lucide-arrow-right"
                class="min-h-11 justify-center sm:min-h-0"
                :to="destination && (destination !== 'keys' || team.status === 'active')
                  ? { path: `/teams/${team.id}`, query: { tab: destination } }
                  : `/teams/${team.id}`"
                :label="destination === 'usage' ? t('teams.workspace.teamUsage')
                  : destination === 'keys' && team.status === 'active' ? t('teams.workspace.teamKeys') : t('teams.actions.openWorkspace')"
                :data-testid="`open-team-${team.id}`"
                @click="teamsStore.setActiveTeamId(team.id)"
              />
            </div>
          </article>
        </div>
      </template>
    </div>

    <!-- Create Team Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="createDialogOpen"
      :title="t('teams.createDialog.title')"
      :description="t('teams.createDialog.description')"
      width="normal"
      @close="closeCreateDialog"
    >
      <form id="create-team-form" class="space-y-4" data-testid="create-team-form" @submit.prevent="handleCreateTeam">
        <UFormField :label="t('teams.fields.name')" required :error="createNameError">
          <UInput
            v-model.trim="createForm.name"
            class="w-full"
            maxlength="100"
            required
            :placeholder="t('teams.createDialog.namePlaceholder')"
            data-testid="create-team-name-input"
          />
        </UFormField>

        <UFormField :label="t('teams.fields.description')">
          <UTextarea
            v-model.trim="createForm.description"
            class="w-full"
            :rows="3"
            maxlength="1000"
            :placeholder="t('teams.createDialog.descriptionPlaceholder')"
            data-testid="create-team-desc-input"
          />
        </UFormField>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <UFormField :label="t('teams.fields.maxMembers')">
            <UInput
              v-model.number="createForm.max_members"
              type="number"
              min="1"
              max="10000"
              step="1"
              class="w-full"
              data-testid="create-team-max-members-input"
            />
          </UFormField>
          <UFormField :label="t('teams.fields.maxApiKeys')">
            <UInput
              v-model.number="createForm.max_api_keys"
              type="number"
              min="1"
              max="10000"
              step="1"
              class="w-full"
              data-testid="create-team-max-keys-input"
            />
          </UFormField>
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <UFormField :label="t('teams.fields.dailyLimitUsd')" :hint="t('common.optional')">
            <UInput
              v-model.number="createForm.daily_limit_usd"
              type="number"
              min="0"
              step="any"
              class="w-full"
              :placeholder="t('teams.common.unlimited')"
              data-testid="create-team-daily-limit-input"
            >
              <template #leading>
                <span class="text-xs text-muted">$</span>
              </template>
            </UInput>
          </UFormField>
          <UFormField :label="t('teams.fields.monthlyLimitUsd')" :hint="t('common.optional')">
            <UInput
              v-model.number="createForm.monthly_limit_usd"
              type="number"
              min="0"
              step="any"
              class="w-full"
              :placeholder="t('teams.common.unlimited')"
              data-testid="create-team-monthly-limit-input"
            >
              <template #leading>
                <span class="text-xs text-muted">$</span>
              </template>
            </UInput>
          </UFormField>
        </div>

        <div class="flex items-center justify-between gap-3 rounded-xl border border-default bg-muted/30 px-3.5 py-2.5">
          <div class="min-w-0">
            <p class="text-sm font-medium text-highlighted">{{ t('teams.fields.allowMemberKeyCreation') }}</p>
            <p class="text-xs text-muted">{{ t('teams.createDialog.allowMemberKeyHint') }}</p>
          </div>
          <USwitch
            v-model="createForm.allow_member_key_creation"
            data-testid="create-team-allow-member-keys-switch"
          />
        </div>
      </form>

      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="closeCreateDialog" />
          <UButton
            type="submit"
            form="create-team-form"
            color="primary"
            :loading="creating"
            :label="t('teams.createDialog.submit')"
            data-testid="create-team-submit-btn"
          />
        </div>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import '@/styles/teams.css'
import UAlert from '@/components/teams/Alert.vue'
import UBadge from '@/components/teams/Badge.vue'
import UButton from '@/components/teams/Button.vue'
import UFormField from '@/components/teams/FormField.vue'
import UIcon from '@/components/teams/Icon.vue'
import UInput from '@/components/teams/Input.vue'
import USwitch from '@/components/teams/Switch.vue'
import UTextarea from '@/components/teams/Textarea.vue'
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserPageHeader from '@/components/user/UserPageHeader.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import BaseDialog from '@/components/common/BaseDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import { useAppStore } from '@/stores/app'
import { useTeamsStore } from '@/stores/teams'
import { useDelayedLoading } from '@/composables/useDelayedLoading'
import {
  getViewCache,
  getViewCacheGeneration,
  invalidateViewCache,
  isViewCacheGenerationCurrent,
  setViewCache,
} from '@/utils/viewCache'
import { teamsAPI } from '@/api/teams'
import type { CreateTeamRequest, TeamInvitation, TeamSummary } from '@/types/teams'
import {
  extractTeamErrorMessage,
  formatTeamDateTime,
  formatTeamUsd,
  teamRoleColor,
  teamStatusColor,
} from '@/utils/teamFormat'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const destination = computed(() => route.query.tab === 'keys' || route.query.tab === 'usage' ? route.query.tab : null)
const appStore = useAppStore()
const authStore = useAuthStore()
const teamsStore = useTeamsStore()

interface CachedTeamsList {
  teams: TeamSummary[]
  invitations: TeamInvitation[]
}

const TEAMS_LIST_CACHE_KEY = 'user:teams:list'
const cachedTeamsList = getViewCache<CachedTeamsList>(TEAMS_LIST_CACHE_KEY)
const warmTeamsSnapshot = ref<CachedTeamsList | null>(cachedTeamsList ?? null)
const storeTeamsSynced = ref(false)
const storeInvitesSynced = ref(false)
const hasWarmTeams = cachedTeamsList !== undefined || teamsStore.myTeams.length > 0

const loading = ref(!hasWarmTeams)
const loaded = ref(hasWarmTeams)
const showSkeleton = useDelayedLoading(loading, {
  delayMs: 180,
  hasData: () => loaded.value,
})
const teamsLoadError = ref('')
const invitesLoadError = ref('')

const inviteBusyId = ref<number | null>(null)
const inviteBusyAction = ref<'accept' | 'decline' | null>(null)

const createDialogOpen = ref(false)
const creating = ref(false)
const createAttempted = ref(false)
const createForm = reactive<{
  name: string
  description: string
  max_members: string | number
  max_api_keys: string | number
  daily_limit_usd: string | number
  monthly_limit_usd: string | number
  allow_member_key_creation: boolean
}>({
  name: '',
  description: '',
  max_members: '20',
  max_api_keys: '50',
  daily_limit_usd: '',
  monthly_limit_usd: '',
  allow_member_key_creation: true,
})

const myTeams = computed(() =>
  storeTeamsSynced.value || teamsStore.myTeams.length > 0
    ? teamsStore.myTeams
    : (warmTeamsSnapshot.value?.teams ?? []),
)
const pendingInvitations = computed(() =>
  (storeInvitesSynced.value || teamsStore.pendingInvites.length > 0
    ? teamsStore.pendingInvites
    : (warmTeamsSnapshot.value?.invitations ?? [])
  ).filter((inv) => inv.status === 'pending'),
)

const createNameError = computed(() => {
  if (!createAttempted.value) return undefined
  if (!createForm.name.trim()) return t('teams.validation.nameRequired')
  return undefined
})

async function loadAll(force = false, silent = false): Promise<void> {
  const isSilent = silent === true
  const cacheGen = getViewCacheGeneration()
  if (!isSilent) {
    loading.value = true
  }
  teamsLoadError.value = ''
  invitesLoadError.value = ''
  try {
    const [teamsRes, invitesRes] = await Promise.allSettled([
      teamsStore.fetchMyTeams(force),
      teamsStore.fetchMyInvitations(),
    ])
    if (!isViewCacheGenerationCurrent(cacheGen)) return
    if (teamsRes.status === 'rejected') {
      teamsLoadError.value = extractTeamErrorMessage(teamsRes.reason, t('teams.states.loadFailed'))
    } else {
      storeTeamsSynced.value = true
      loaded.value = true
    }
    if (invitesRes.status === 'rejected') {
      invitesLoadError.value = extractTeamErrorMessage(invitesRes.reason, t('teams.invitations.loadFailed'))
    } else {
      storeInvitesSynced.value = true
    }
    if (teamsRes.status === 'fulfilled') {
      const nextTeams = Array.isArray(teamsRes.value) ? teamsRes.value : teamsStore.myTeams
      const nextInvites = invitesRes.status === 'fulfilled'
        ? (Array.isArray(invitesRes.value) ? invitesRes.value : teamsStore.pendingInvites)
        : (warmTeamsSnapshot.value?.invitations ?? teamsStore.pendingInvites)
      setViewCache(
        TEAMS_LIST_CACHE_KEY,
        { teams: [...nextTeams], invitations: [...nextInvites] },
        { generation: cacheGen },
      )
      if (invitesRes.status === 'fulfilled') {
        warmTeamsSnapshot.value = null
      }
    }
  } finally {
    loading.value = false
  }
}

async function retryInvitations(): Promise<void> {
  invitesLoadError.value = ''
  try {
    await teamsStore.fetchMyInvitations()
  } catch (err) {
    invitesLoadError.value = extractTeamErrorMessage(err, t('teams.invitations.loadFailed'))
  }
}

function openCreateDialog(): void {
  createAttempted.value = false
  createForm.name = ''
  createForm.description = ''
  createForm.max_members = '20'
  createForm.max_api_keys = '50'
  createForm.daily_limit_usd = ''
  createForm.monthly_limit_usd = ''
  createForm.allow_member_key_creation = true
  createDialogOpen.value = true
}

function closeCreateDialog(): void {
  if (creating.value) return
  createDialogOpen.value = false
}

function parsePositiveInt(raw: string | number): number | undefined {
  const trimmed = String(raw ?? '').trim()
  if (!trimmed) return undefined
  const num = Number.parseInt(trimmed, 10)
  return Number.isFinite(num) && num > 0 ? num : undefined
}

function parseOptionalNonNegativeFloat(raw: string | number): number | undefined {
  const trimmed = String(raw ?? '').trim()
  if (!trimmed) return undefined
  const num = Number.parseFloat(trimmed)
  return Number.isFinite(num) && num >= 0 ? num : undefined
}

async function handleCreateTeam(): Promise<void> {
  createAttempted.value = true
  const name = createForm.name.trim()
  if (!name) return

  creating.value = true
  try {
    const payload: CreateTeamRequest = {
      name,
      description: createForm.description.trim() || undefined,
      max_members: parsePositiveInt(createForm.max_members),
      max_api_keys: parsePositiveInt(createForm.max_api_keys),
      daily_limit_usd: parseOptionalNonNegativeFloat(createForm.daily_limit_usd),
      monthly_limit_usd: parseOptionalNonNegativeFloat(createForm.monthly_limit_usd),
      allow_member_key_creation: createForm.allow_member_key_creation,
    }
    const created = await teamsAPI.createTeam(payload)
    warmTeamsSnapshot.value = null
    invalidateViewCache('user:teams')
    createDialogOpen.value = false
    appStore.showSuccess(t('teams.messages.created'))
    teamsStore.setActiveTeamId(created.id)
    try {
      await teamsStore.fetchMyTeams(true)
    } catch (refreshErr) {
      appStore.showError(extractTeamErrorMessage(refreshErr, t('teams.states.loadFailed')))
    }
    await router.push(`/teams/${created.id}`)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.messages.createFailed')))
  } finally {
    creating.value = false
  }
}

async function handleAcceptInvitation(inv: TeamInvitation): Promise<void> {
  if (inviteBusyId.value !== null) return
  inviteBusyId.value = inv.id
  inviteBusyAction.value = 'accept'
  try {
    const member = await teamsAPI.acceptInvitationById(inv.id)
    warmTeamsSnapshot.value = null
    invalidateViewCache('user:teams')
    appStore.showSuccess(t('teams.invitationsInbox.accepted'))
    teamsStore.setActiveTeamId(member.team_id)
    await Promise.allSettled([
      teamsStore.fetchMyTeams(true).catch((refreshErr) => {
        appStore.showError(extractTeamErrorMessage(refreshErr, t('teams.states.loadFailed')))
      }),
      teamsStore.fetchMyInvitations().catch(() => {}),
    ])
    await router.push(`/teams/${member.team_id}`)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.invitationsInbox.acceptFailed')))
  } finally {
    inviteBusyId.value = null
    inviteBusyAction.value = null
  }
}

async function handleDeclineInvitation(inv: TeamInvitation): Promise<void> {
  if (inviteBusyId.value !== null) return
  inviteBusyId.value = inv.id
  inviteBusyAction.value = 'decline'
  try {
    await teamsAPI.declineInvitation(inv.id)
    warmTeamsSnapshot.value = null
    invalidateViewCache('user:teams')
    if (typeof teamsStore.removeInvitation === 'function') {
      teamsStore.removeInvitation(inv.id)
    } else {
      const idx = teamsStore.pendingInvites.findIndex((item) => item.id === inv.id)
      if (idx >= 0) teamsStore.pendingInvites.splice(idx, 1)
    }
    appStore.showSuccess(t('teams.invitationsInbox.declined'))
    try {
      await teamsStore.fetchMyInvitations()
      invitesLoadError.value = ''
    } catch (refreshErr) {
      const msg = extractTeamErrorMessage(refreshErr, t('teams.invitations.loadFailed'))
      invitesLoadError.value = msg
      appStore.showError(msg)
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.invitationsInbox.declineFailed')))
  } finally {
    inviteBusyId.value = null
    inviteBusyAction.value = null
  }
}

onMounted(() => {
  void loadAll(true, hasWarmTeams)
})
</script>
