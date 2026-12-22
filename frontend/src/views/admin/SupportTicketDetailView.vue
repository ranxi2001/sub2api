<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-4">
      <router-link
        to="/admin/support-tickets"
        class="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white"
      >
        <Icon name="arrowLeft" size="sm" />
        {{ t('supportTickets.detail.back') }}
      </router-link>

      <div v-if="loading && !detail" class="card h-64 animate-pulse" aria-busy="true"></div>
      <p v-else-if="loadError" class="card p-6 text-sm text-red-600 dark:text-red-400" data-testid="ticket-load-error">{{ loadError }}</p>
      <div v-else-if="detail" class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_18rem]">
        <div class="min-w-0 space-y-4">
          <div class="card p-5">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="min-w-0">
                <h2 class="break-words text-lg font-semibold text-gray-900 dark:text-white" data-testid="ticket-title">{{ detail.ticket.title }}</h2>
                <p class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
                  <span>{{ t('supportTickets.detail.number', { id: detail.ticket.id }) }}</span>
                  <span class="rounded-md bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ detail.ticket.category || t('supportTickets.noCategory') }}</span>
                  <span>{{ t('supportTickets.detail.createdAt', { time: formatDateTimeToMinute(detail.ticket.created_at) }) }}</span>
                </p>
              </div>
              <TicketStatusBadge :status="detail.ticket.status" />
            </div>
          </div>

          <div class="card p-5">
            <TicketConversation :messages="detail.messages" viewer="admin" />
          </div>

          <div v-if="closed" class="card flex flex-wrap items-center justify-between gap-3 p-5 text-sm text-gray-600 dark:text-gray-300" data-testid="ticket-closed">
            <span>{{ detail.ticket.closed_by_role === 'user' ? t('supportTickets.admin.closedByUser') : t('supportTickets.admin.closedByAdmin') }}</span>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" data-testid="ticket-reopen" @click="setStatus('pending')">
              {{ t('supportTickets.admin.reopen') }}
            </button>
          </div>
          <div v-else class="card p-5">
            <TicketReplyBox
              v-model="reply"
              :placeholder="t('supportTickets.detail.adminReplyPlaceholder')"
              :sending="busy"
              admin
              :attachment-max-bytes="ticketStore.attachmentMaxBytes"
              :attachment-max-per-message="ticketStore.attachmentMaxPerMessage"
              @submit="send"
            >
              <template #extra>
                <label class="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <span class="whitespace-nowrap">{{ t('supportTickets.admin.replyStatus') }}</span>
                  <Select v-model="replyStatus" :options="replyStatusOptions" class="w-52" data-testid="ticket-reply-status" />
                </label>
              </template>
            </TicketReplyBox>
          </div>
          <p class="text-center text-xs text-gray-400">{{ t('supportTickets.detail.autoRefresh') }}</p>
        </div>

        <aside class="space-y-4">
          <TicketAIReviewCard :review="detail.ticket.ai_review" :busy="reviewBusy" @re-review="reReview" />

          <div class="card p-5" data-testid="ticket-user">
            <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('supportTickets.admin.userInfo') }}</h3>
            <p v-if="user?.deleted" class="mt-2 rounded-lg bg-gray-100 px-2 py-1 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300">
              {{ t('supportTickets.admin.deletedUser') }}
            </p>
            <dl class="mt-3 space-y-2 text-sm">
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.userId') }}</dt>
                <dd class="text-gray-900 dark:text-gray-100">{{ detail.ticket.user_id }}</dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="shrink-0 text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.email') }}</dt>
                <dd class="flex min-w-0 items-center gap-1">
                  <span class="truncate text-gray-900 dark:text-gray-100" :title="user?.email">{{ user?.email || '—' }}</span>
                  <button
                    v-if="user?.email"
                    type="button"
                    class="shrink-0 text-gray-400 hover:text-gray-700 dark:hover:text-gray-200"
                    :title="t('supportTickets.admin.copyEmail')"
                    :aria-label="t('supportTickets.admin.copyEmail')"
                    @click="copyEmail"
                  >
                    <Icon name="copy" size="sm" />
                  </button>
                </dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.username') }}</dt>
                <dd class="truncate text-gray-900 dark:text-gray-100">{{ user?.username || '—' }}</dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.balance') }}</dt>
                <dd class="text-gray-900 dark:text-gray-100">${{ (user?.balance ?? 0).toFixed(2) }}</dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.accountStatus') }}</dt>
                <dd class="text-gray-900 dark:text-gray-100">{{ accountStatus }}</dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.registeredAt') }}</dt>
                <dd class="text-gray-900 dark:text-gray-100">{{ user?.created_at ? formatDateTimeToMinute(user.created_at) : '—' }}</dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.ticketAccess') }}</dt>
                <dd :class="user?.support_ticket_banned ? 'font-medium text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-gray-100'">
                  {{ user?.support_ticket_banned ? t('supportTickets.admin.ticketAccessBanned') : t('supportTickets.admin.ticketAccessNormal') }}
                </dd>
              </div>
              <div v-if="tempBanActive" class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.tempBan') }}</dt>
                <dd class="font-medium text-amber-600 dark:text-amber-400">
                  {{ t('supportTickets.admin.tempBanUntil', { time: formatDateTimeToMinute(user?.temp_banned_until ?? '') }) }}
                </dd>
              </div>
              <div class="flex justify-between gap-3">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('supportTickets.admin.penaltyStage') }}</dt>
                <dd class="text-gray-900 dark:text-gray-100">
                  {{ (user?.penalty_stage ?? 0) > 0 ? t('supportTickets.admin.penaltyStageValue', { stage: user?.penalty_stage }) : t('supportTickets.admin.penaltyNone') }}
                </dd>
              </div>
            </dl>
          </div>

          <div v-if="banState?.events?.length" class="card space-y-2 p-5" data-testid="ticket-penalty-events">
            <h3 class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('supportTickets.admin.penaltyEvents') }}</h3>
            <ul class="space-y-2 text-xs text-gray-600 dark:text-gray-300">
              <li v-for="event in banState.events" :key="event.id" class="border-b border-gray-100 pb-2 last:border-0 last:pb-0 dark:border-gray-800">
                <div>{{ t(`supportTickets.admin.penaltyEventKinds.${event.kind}`) }}</div>
                <div class="text-gray-400 dark:text-gray-500">
                  {{ formatDateTimeToMinute(event.created_at) }}
                  <template v-if="event.reason"> · {{ t('supportTickets.admin.penaltyReason', { reason: t(`supportTickets.admin.penaltyReasons.${event.reason}`) }) }}</template>
                  <template v-if="event.expires_at"> · {{ t('supportTickets.admin.tempBanUntil', { time: formatDateTimeToMinute(event.expires_at) }) }}</template>
                </div>
              </li>
            </ul>
          </div>

          <div class="card space-y-2 p-5">
            <button
              v-if="!closed && detail.ticket.status !== 'processing'"
              type="button"
              class="btn btn-secondary w-full"
              :disabled="busy"
              data-testid="ticket-mark-processing"
              @click="setStatus('processing')"
            >
              {{ t('supportTickets.admin.markProcessing') }}
            </button>
            <button
              v-if="!closed"
              type="button"
              class="btn btn-secondary w-full"
              :disabled="busy"
              data-testid="ticket-close"
              @click="setStatus('closed')"
            >
              {{ t('supportTickets.admin.close') }}
            </button>
            <button
              v-if="user && !user.deleted"
              type="button"
              class="btn btn-secondary w-full"
              :disabled="busy"
              data-testid="ticket-ban-toggle"
              @click="confirmBan = true"
            >
              <span class="inline-flex items-center gap-1.5">
                {{ user.support_ticket_banned ? t('supportTickets.admin.unbanUser') : t('supportTickets.admin.banUser') }}
                <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.supportTicketUserBan" :user-id="authStore.user?.id" compact />
              </span>
            </button>
            <button
              v-if="user && !user.deleted && tempBanActive"
              type="button"
              class="btn btn-secondary w-full"
              :disabled="busy"
              data-testid="ticket-temp-ban-clear"
              @click="clearTempBan"
            >
              {{ t('supportTickets.admin.clearTempBan') }}
            </button>
            <button type="button" class="btn btn-danger w-full" :disabled="busy" data-testid="ticket-delete" @click="confirmDelete = true">
              {{ t('supportTickets.admin.delete') }}
            </button>
          </div>
        </aside>
      </div>
    </div>

    <ConfirmDialog
      :show="confirmDelete"
      :title="t('supportTickets.admin.deleteTitle')"
      :message="t('supportTickets.admin.deleteConfirm', { id: detail?.ticket.id ?? '', title: detail?.ticket.title ?? '' })"
      :confirm-text="t('supportTickets.admin.delete')"
      danger
      @confirm="remove"
      @cancel="confirmDelete = false"
    />
    <ConfirmDialog
      :show="confirmBan"
      :title="user?.support_ticket_banned ? t('supportTickets.admin.unbanTitle') : t('supportTickets.admin.banTitle')"
      :message="user?.support_ticket_banned ? t('supportTickets.admin.unbanConfirm') : t('supportTickets.admin.banConfirm')"
      :confirm-text="user?.support_ticket_banned ? t('supportTickets.admin.unbanUser') : t('supportTickets.admin.banUser')"
      :danger="!user?.support_ticket_banned"
      @confirm="toggleBan"
      @cancel="confirmBan = false"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import TicketConversation from '@/features/support-tickets/TicketConversation.vue'
import TicketReplyBox from '@/features/support-tickets/TicketReplyBox.vue'
import TicketStatusBadge from '@/features/support-tickets/TicketStatusBadge.vue'
import TicketAIReviewCard from '@/features/support-tickets/TicketAIReviewCard.vue'
import { supportTicketErrorMessage } from '@/features/support-tickets/supportTickets'
import {
  clearUserTempBan,
  deleteTicket,
  getTicket,
  getUserTicketBan,
  reReviewTicket,
  replyTicket,
  setTicketStatus,
  setUserTicketBan,
  type SupportTicketDetail,
  type SupportTicketReplyStatus,
  type SupportTicketUserBanState,
} from '@/api/supportTickets'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useSupportTicketStore } from '@/stores/supportTickets'
import { formatDateTimeToMinute } from '@/utils/format'

const POLL_MS = 30_000

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()
const ticketStore = useSupportTicketStore()

const detail = ref<SupportTicketDetail | null>(null)
const loading = ref(false)
const loadError = ref('')
const busy = ref(false)
const reply = ref('')
const replyStatus = ref<SupportTicketReplyStatus>('replied')
const confirmDelete = ref(false)
const confirmBan = ref(false)
const banState = ref<SupportTicketUserBanState | null>(null)
const reviewBusy = ref(false)
let timer: ReturnType<typeof setInterval> | undefined

const ticketId = computed(() => Number(route.params.id))
const closed = computed(() => detail.value?.ticket.status === 'closed')
const user = computed(() => detail.value?.ticket.user)
const tempBanActive = computed(() => {
  const until = user.value?.temp_banned_until
  return !!until && new Date(until).getTime() > Date.now()
})
const accountStatus = computed(() => {
  const status = user.value?.status
  if (!status) return '—'
  return status === 'active' || status === 'disabled' ? t(`supportTickets.admin.accountStatuses.${status}`) : status
})
const replyStatusOptions = computed(() => [
  { value: 'replied', label: t('supportTickets.admin.replyStatusOptions.replied') },
  { value: 'processing', label: t('supportTickets.admin.replyStatusOptions.processing') },
  { value: 'closed', label: t('supportTickets.admin.replyStatusOptions.closed') },
])

async function load(quiet = false) {
  if (!quiet) {
    loading.value = true
    loadError.value = ''
  }
  try {
    detail.value = await getTicket(ticketId.value)
    const userId = detail.value.ticket.user?.id
    if (userId) {
      getUserTicketBan(userId)
        .then((state) => { banState.value = state })
        .catch(() => { banState.value = null })
    }
    if (!quiet) ticketStore.refresh(true)
  } catch (err) {
    if (!quiet) loadError.value = supportTicketErrorMessage(err, t, 'supportTickets.loadFailed')
  } finally {
    loading.value = false
  }
}

async function run(action: () => Promise<SupportTicketDetail>, successKey: string) {
  busy.value = true
  try {
    detail.value = await action()
    appStore.showSuccess(t(successKey))
    ticketStore.refresh(true)
    return true
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
    return false
  } finally {
    busy.value = false
  }
}

async function send(body: string, attachmentIds: number[]) {
  if (await run(() => replyTicket(ticketId.value, body, replyStatus.value, attachmentIds), 'supportTickets.detail.sent')) {
    reply.value = ''
    replyStatus.value = 'replied'
  }
}

function setStatus(status: 'processing' | 'closed' | 'pending') {
  return run(() => setTicketStatus(ticketId.value, status), 'supportTickets.admin.statusUpdated')
}

async function toggleBan() {
  const target = user.value
  confirmBan.value = false
  if (!target) return
  busy.value = true
  try {
    const state = await setUserTicketBan(target.id, !target.support_ticket_banned)
    banState.value = state
    if (detail.value?.ticket.user) {
      detail.value.ticket.user.support_ticket_banned = state.support_ticket_banned
      detail.value.ticket.user.temp_banned_until = state.temp_banned_until
      detail.value.ticket.user.penalty_stage = state.penalty_stage
    }
    appStore.showSuccess(t('supportTickets.admin.banUpdated'))
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
  } finally {
    busy.value = false
  }
}

async function clearTempBan() {
  const target = user.value
  if (!target) return
  busy.value = true
  try {
    const state = await clearUserTempBan(target.id)
    banState.value = state
    if (detail.value?.ticket.user) {
      detail.value.ticket.user.temp_banned_until = state.temp_banned_until
      detail.value.ticket.user.penalty_stage = state.penalty_stage
    }
    appStore.showSuccess(t('supportTickets.admin.tempBanCleared'))
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
  } finally {
    busy.value = false
  }
}

async function reReview() {
  if (!detail.value) return
  reviewBusy.value = true
  try {
    const review = await reReviewTicket(ticketId.value)
    detail.value = { ...detail.value, ticket: { ...detail.value.ticket, ai_review: review } }
    appStore.showSuccess(t('supportTickets.aiReview.queued'))
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
  } finally {
    reviewBusy.value = false
  }
}

async function remove() {
  confirmDelete.value = false
  busy.value = true
  try {
    await deleteTicket(ticketId.value)
    appStore.showSuccess(t('supportTickets.admin.deleted'))
    ticketStore.refresh(true)
    router.push('/admin/support-tickets')
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
  } finally {
    busy.value = false
  }
}

async function copyEmail() {
  const email = user.value?.email
  if (!email) return
  try {
    await navigator.clipboard.writeText(email)
    appStore.showSuccess(t('supportTickets.admin.emailCopied'))
  } catch {
    appStore.showError(t('supportTickets.actionFailed'))
  }
}

function poll() {
  if (document.visibilityState === 'visible' && !busy.value && detail.value) load(true)
}

watch(ticketId, () => {
  detail.value = null
  load()
})

onMounted(() => {
  load()
  timer = setInterval(poll, POLL_MS)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>
