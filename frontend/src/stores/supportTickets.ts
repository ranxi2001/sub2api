/**
 * Sidebar badge counts for support tickets: tickets with unread admin replies
 * (users) and tickets waiting for an admin (admins). Refreshed on login, on
 * navigation at most once a minute, and right after ticket actions — no timer.
 */
import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
  SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES,
  SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE,
  getAdminSummary,
  getMySummary,
} from '@/api/supportTickets'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { useAppStore } from './app'
import { useAuthStore } from './auth'

const THROTTLE_MS = 60_000

export const useSupportTicketStore = defineStore('supportTickets', () => {
  const userUnread = ref(0)
  const adminPending = ref(0)
  // Attachment limits from the latest summary, for composer pre-validation.
  const attachmentMaxBytes = ref(SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES)
  const attachmentMaxPerMessage = ref(SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE)
  let lastFetch = 0
  let generation = 0

  async function refresh(force = false) {
    const authStore = useAuthStore()
    const appStore = useAppStore()
    // Observers only manage accounts and have no ticket menu.
    if (!authStore.isAuthenticated || authStore.isObserver || !resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.supportTickets)) {
      userUnread.value = 0
      adminPending.value = 0
      return
    }
    const now = Date.now()
    if (!force && lastFetch > 0 && now - lastFetch < THROTTLE_MS) return
    lastFetch = now
    const current = ++generation
    try {
      if (authStore.isAdmin) {
        const summary = await getAdminSummary()
        if (current === generation) {
          adminPending.value = summary.pending_count
          if (summary.attachment_max_bytes) attachmentMaxBytes.value = summary.attachment_max_bytes
          if (summary.attachment_max_per_message) attachmentMaxPerMessage.value = summary.attachment_max_per_message
        }
      } else {
        const summary = await getMySummary()
        if (current === generation) {
          userUnread.value = summary.unread_count
          if (summary.attachment_max_bytes) attachmentMaxBytes.value = summary.attachment_max_bytes
          if (summary.attachment_max_per_message) attachmentMaxPerMessage.value = summary.attachment_max_per_message
        }
      }
    } catch {
      // Let the next navigation retry.
      if (current === generation) lastFetch = 0
    }
  }

  function setUserUnread(count: number) {
    userUnread.value = Math.max(0, count)
  }

  function setAdminPending(count: number) {
    adminPending.value = Math.max(0, count)
  }

  function reset() {
    generation++
    lastFetch = 0
    userUnread.value = 0
    adminPending.value = 0
    attachmentMaxBytes.value = SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES
    attachmentMaxPerMessage.value = SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE
  }

  return { userUnread, adminPending, attachmentMaxBytes, attachmentMaxPerMessage, refresh, setUserUnread, setAdminPending, reset }
})
