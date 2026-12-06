<template>
  <section v-if="ownerMatches" class="space-y-3 rounded-xl border border-primary-200 bg-primary-50 p-4 dark:border-primary-800 dark:bg-primary-900/20" data-testid="usage-troubleshooting">
    <h3 class="font-semibold text-gray-900 dark:text-white">{{ t('usage.troubleshooting.nextSteps') }}</h3>
    <p class="text-gray-700 dark:text-gray-200">{{ t(usageErrorGuidance(detail)) }}</p>
    <p class="text-xs text-gray-600 dark:text-gray-300">{{ t('usage.troubleshooting.errorBilling') }}</p>
    <div class="flex flex-wrap items-center gap-2">
      <span class="font-medium">{{ t('usage.troubleshooting.gatewayRequestId') }}</span>
      <code class="min-w-0 break-all" data-testid="error-request-id">{{ detail.request_id || t('usage.troubleshooting.noRequestId') }}</code>
      <button v-if="detail.request_id" type="button" class="btn btn-secondary" data-testid="copy-error-request-id" @click="copyToClipboard(detail.request_id)">{{ t('keys.copyToClipboard') }}</button>
    </div>
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-secondary" data-testid="copy-error-summary" @click="copyToClipboard(usageSupportSummary(detail))">{{ t('usage.troubleshooting.copySummary') }}</button>
      <button v-if="supportEnabled" type="button" class="btn btn-primary" :disabled="opening" data-testid="error-create-ticket" @click="openTicket">{{ t('usage.troubleshooting.createTicket') }}</button>
    </div>
    <p class="text-xs text-gray-600 dark:text-gray-300">{{ t('usage.troubleshooting.summaryHint') }}</p>
    <CreateTicketDialog v-if="supportEnabled" :show="showTicket" :summary="ticketSummary" :initial-draft="draft" @close="showTicket = false" @created="showTicket = false" />
  </section>
</template>

<script setup lang="ts">
import { computed, onActivated, onBeforeUnmount, onDeactivated, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { useClipboard } from '@/composables/useClipboard'
import { getMySummary, type SupportTicketUserSummary } from '@/api/supportTickets'
import { supportTicketErrorMessage } from '@/features/support-tickets/supportTickets'
import CreateTicketDialog from '@/features/support-tickets/CreateTicketDialog.vue'
import { usageErrorGuidance, usageSupportSummary } from '@/utils/usageTroubleshooting'
import type { UserErrorRequestDetail } from '@/types'

const props = defineProps<{ detail: UserErrorRequestDetail }>()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
// A detail belongs to the user who mounted it, even if a KeepAlive view is reused.
const ownerId = authStore.user?.id
const ownerMatches = computed(() => ownerId != null && authStore.user?.id === ownerId)
const active = ref(true)
const { copyToClipboard } = useClipboard()
const supportEnabled = computed(() => appStore.cachedPublicSettings?.support_ticket_enabled === true)
const opening = ref(false)
const showTicket = ref(false)
const ticketSummary = ref<SupportTicketUserSummary | null>(null)
const draft = computed(() => ({ title: t('usage.troubleshooting.ticketTitle'), body: usageSupportSummary(props.detail) }))
let version = 0
function invalidateDraft() {
  version++
  showTicket.value = false
  opening.value = false
  ticketSummary.value = null
}
watch(() => [props.detail.id, supportEnabled.value, authStore.user?.id], invalidateDraft, { flush: 'sync' })
onBeforeUnmount(() => { active.value = false; invalidateDraft() })
onDeactivated(() => { active.value = false; invalidateDraft() })
onActivated(() => { active.value = true })
async function openTicket() {
  if (!supportEnabled.value || !ownerMatches.value || !active.value || opening.value) return
  const current = ++version
  opening.value = true
  try {
    const summary = await getMySummary()
    if (current !== version || !supportEnabled.value || !ownerMatches.value || !active.value) return
    ticketSummary.value = summary
    showTicket.value = true
  } catch (error) {
    if (current === version) appStore.showError(supportTicketErrorMessage(error, t))
  } finally {
    if (current === version) opening.value = false
  }
}
</script>
