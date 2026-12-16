<template>
  <component :is="authStore.isAuthenticated ? AppLayout : AuthLayout">
    <div class="team-invite" :class="authStore.isAuthenticated ? 'mx-auto w-full max-w-xl py-4 sm:py-8' : 'space-y-4'">
      <div :class="authStore.isAuthenticated ? 'surface-card space-y-5 p-5 sm:p-6' : 'space-y-5'">
        <!-- Header -->
        <div class="flex items-start gap-3">
          <div class="icon-orb-primary flex size-11 shrink-0 items-center justify-center" aria-hidden="true">
            <UIcon name="i-lucide-users-round" class="size-5" />
          </div>
          <div class="min-w-0 space-y-1">
            <h1 class="text-lg font-semibold text-highlighted">
              {{ t('teams.invitePage.title') }}
            </h1>
            <p class="text-sm text-muted">
              {{ t('teams.invitePage.description') }}
            </p>
          </div>
        </div>

        <!-- Loading Skeleton -->
        <div
          v-if="loading"
          class="space-y-3"
          role="status"
          aria-busy="true"
          :aria-label="t('common.loading')"
          data-testid="invite-preview-skeleton"
        >
          <div class="h-6 w-44 animate-pulse rounded bg-elevated/60 motion-reduce:animate-none"></div>
          <div class="h-16 w-full animate-pulse rounded-xl bg-elevated/60 motion-reduce:animate-none"></div>
          <div class="h-10 w-full animate-pulse rounded-xl bg-elevated/60 motion-reduce:animate-none"></div>
        </div>

        <!-- Preview Load Error -->
        <UAlert
          v-else-if="loadError"
          color="error"
          variant="subtle"
          icon="i-lucide-circle-alert"
          :title="t('teams.invitePage.loadFailed')"
          :description="loadError"
          data-testid="invite-preview-error"
        >
          <template #actions>
            <UButton
              color="error"
              variant="soft"
              size="sm"
              :label="t('common.tryAgain')"
              @click="loadPreview"
            />
          </template>
        </UAlert>

        <!-- Invitation Preview -->
        <template v-else-if="preview">
          <div class="space-y-3 rounded-xl border border-default bg-muted/30 p-4" data-testid="invite-preview-card">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="text-base font-semibold text-highlighted wrap-anywhere">
                {{ preview.team_name }}
              </h2>
              <div class="flex flex-wrap items-center gap-1.5">
                <UBadge :color="teamRoleColor(preview.role)" variant="subtle" size="xs">
                  {{ t(`teams.roles.${preview.role}`) }}
                </UBadge>
                <UBadge :color="teamStatusColor(preview.team_status)" variant="outline" size="xs">
                  {{ t(`teams.status.${preview.team_status}`) }}
                </UBadge>
              </div>
            </div>

            <p v-if="preview.team_description" class="text-sm text-default wrap-anywhere">
              {{ preview.team_description }}
            </p>

            <dl class="grid grid-cols-1 gap-2 border-t border-default pt-3 text-xs sm:grid-cols-2">
              <div v-if="preview.inviter_name">
                <dt class="text-muted">{{ t('teams.invitePage.inviterLabel') }}</dt>
                <dd class="mt-0.5 font-medium text-highlighted wrap-anywhere">{{ preview.inviter_name || '—' }}</dd>
              </div>
              <div>
                <dt class="text-muted">{{ t('teams.invitePage.expiresLabel') }}</dt>
                <dd class="mt-0.5 font-medium tabular-nums text-highlighted">{{ formatTeamDateTime(preview.expires_at) }}</dd>
              </div>
            </dl>
            <div v-if="preview.quota_period && preview.valid" class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-gray-800">
              <h2 class="mb-1 font-medium">{{ t('teams.invitations.policy') }}</h2>
              <span>{{ (preview.quota_limit ?? 0) > 0 ? formatTeamUsd(preview.quota_limit) : t('teams.common.unlimited') }} · {{ t(`teams.members.${preview.quota_period}`) }}</span>
              <span v-if="preview.allowed_group_ids?.length"> · {{ t('teams.invitations.groupCount', { count: preview.allowed_group_ids.length }) }}</span>
            </div>
          </div>

          <UAlert
            v-if="!preview.valid"
            color="warning"
            variant="subtle"
            icon="i-lucide-triangle-alert"
            :title="t('teams.invitePage.invalidTitle')"
            :description="invalidReason(preview.invalid_reason)"
            data-testid="invite-invalid-alert"
          />

          <UAlert
            v-else-if="preview.already_member"
            color="info"
            variant="subtle"
            icon="i-lucide-check-circle-2"
            :title="t('teams.invitePage.alreadyMemberTitle')"
            :description="t('teams.invitePage.alreadyMemberDescription')"
            data-testid="invite-already-member-alert"
          />

          <UAlert
            v-if="acceptError"
            color="error"
            variant="subtle"
            icon="i-lucide-circle-alert"
            :title="acceptError"
            data-testid="invite-accept-error"
          />

          <!-- Unauthenticated CTAs -->
          <div v-if="!authStore.isAuthenticated" class="flex flex-col gap-2.5 sm:flex-row">
            <UButton
              color="primary"
              block
              class="min-h-11 justify-center"
              :to="loginRedirectTo"
              :label="t('teams.invitePage.signInToJoin')"
              data-testid="invite-signin-btn"
            />
            <UButton
              color="neutral"
              variant="outline"
              block
              class="min-h-11 justify-center"
              :to="registerRedirectTo"
              :label="t('teams.invitePage.registerToJoin')"
              data-testid="invite-register-btn"
            />
          </div>

          <!-- Authenticated CTAs -->
          <div v-else class="flex flex-col-reverse gap-2.5 sm:flex-row sm:justify-end">
            <UButton
              color="neutral"
              variant="outline"
              class="min-h-11 justify-center sm:min-h-0"
              to="/teams"
              :label="t('teams.invitePage.backToTeams')"
            />
            <UButton
              v-if="preview.already_member"
              color="primary"
              class="min-h-11 justify-center sm:min-h-0"
              :to="`/teams/${preview.team_id}`"
              :label="t('teams.actions.openWorkspace')"
              data-testid="invite-open-team-btn"
            />
            <UButton
              v-else-if="preview.valid && previewToken === token"
              color="primary"
              class="min-h-11 justify-center sm:min-h-0"
              :loading="accepting"
              :label="t('teams.invitePage.acceptAndJoin')"
              data-testid="accept-invite-btn"
              @click="handleAccept"
            />
          </div>
        </template>
      </div>
    </div>
  </component>
</template>

<script setup lang="ts">
import '@/styles/teams.css'
import UAlert from '@/components/teams/Alert.vue'
import UBadge from '@/components/teams/Badge.vue'
import UButton from '@/components/teams/Button.vue'
import UIcon from '@/components/teams/Icon.vue'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import AuthLayout from '@/components/layout/AuthLayout.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useTeamsStore } from '@/stores/teams'
import { teamsAPI } from '@/api/teams'
import type { TeamInvitationPreview } from '@/types/teams'
import {
  extractTeamErrorMessage,
  formatTeamDateTime,
  formatTeamUsd,
  teamRoleColor,
  teamStatusColor,
} from '@/utils/teamFormat'

const { t } = useI18n()

function invalidReason(reason?: string) {
  switch (reason) {
    case 'TEAM_DISABLED': return t('teams.invitePage.disabled')
    case 'TEAM_SITE_MISMATCH':
    case 'TEAM_SUBSITE_MISMATCH': return t('teams.invitePage.otherSite')
    case 'TEAM_INVITATION_WRONG_TARGET': return t('teams.invitePage.wrongAccount')
    case 'INVITATION_EXPIRED': return t('teams.invitePage.expired')
    case 'INVITATION_ACCEPTED':
    case 'INVITATION_MAX_USES_REACHED': return t('teams.invitePage.used')
    case 'INVITATION_REVOKED':
    case 'INVITATION_DECLINED': return t('teams.invitePage.cancelled')
    default: return t('teams.invitePage.invalidDescription')
  }
}
const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()
const teamsStore = useTeamsStore()

const loading = ref(true)
const accepting = ref(false)
const loadError = ref('')
const acceptError = ref('')
const preview = ref<TeamInvitationPreview | null>(null)
const previewToken = ref('')
let previewRequestSeq = 0
let visitSeq = 0
let acceptRequestSeq = 0
let isUnmounted = false

onUnmounted(() => {
  isUnmounted = true
  visitSeq += 1
  acceptRequestSeq += 1
})

const token = computed(() => {
  const paramToken = typeof route.params.token === 'string' ? route.params.token.trim() : ''
  if (paramToken) return paramToken
  return typeof route.query.token === 'string' ? route.query.token.trim() : ''
})

const redirectTarget = computed(() => {
  const full = route.fullPath || `/teams/invite/${encodeURIComponent(token.value)}`
  return encodeURIComponent(full)
})

const loginRedirectTo = computed(() => `/login?redirect=${redirectTarget.value}`)
const registerRedirectTo = computed(() => `/register?redirect=${redirectTarget.value}`)

async function loadPreview(): Promise<void> {
  const targetToken = token.value
  const reqSeq = ++previewRequestSeq
  preview.value = null
  previewToken.value = ''
  acceptError.value = ''
  if (!targetToken) {
    loading.value = false
    loadError.value = t('teams.invitePage.missingToken')
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    const result = await teamsAPI.getInvitationPreview(targetToken)
    if (reqSeq !== previewRequestSeq || token.value !== targetToken) return
    preview.value = result
    previewToken.value = targetToken
  } catch (err) {
    if (reqSeq !== previewRequestSeq || token.value !== targetToken) return
    loadError.value = extractTeamErrorMessage(err, t('teams.invitePage.loadFailed'))
  } finally {
    if (reqSeq === previewRequestSeq) {
      loading.value = false
    }
  }
}

async function handleAccept(): Promise<void> {
  const targetToken = token.value
  if (!targetToken || accepting.value || !preview.value || previewToken.value !== targetToken) return
  const visit = visitSeq
  const acceptSeq = ++acceptRequestSeq
  const isVisitCurrent = () => !isUnmounted && visit === visitSeq && token.value === targetToken
  accepting.value = true
  acceptError.value = ''
  try {
    const member = await teamsAPI.acceptInvitationByToken(targetToken)
    await teamsStore.fetchMyTeams(true).catch(() => {})
    if (!isVisitCurrent()) return
    appStore.showSuccess(t('teams.invitePage.joinedSuccess'))
    teamsStore.setActiveTeamId(member.team_id)
    await router.push(`/teams/${member.team_id}`)
  } catch (err) {
    if (!isVisitCurrent()) return
    const msg = extractTeamErrorMessage(err, t('teams.invitePage.acceptFailed'))
    acceptError.value = msg
    appStore.showError(msg)
  } finally {
    if (acceptSeq === acceptRequestSeq) {
      accepting.value = false
    }
  }
}

watch(
  token,
  () => {
    visitSeq += 1
    acceptRequestSeq += 1
    accepting.value = false
    void loadPreview()
  },
  { immediate: true },
)
</script>
