<template>
  <BaseDialog :show="show" :title="t('supportTickets.form.title')" width="normal" @close="emit('close')">
    <form id="support-ticket-create-form" class="space-y-4" data-testid="ticket-create-form" @submit.prevent="submit" @drop.prevent="picker?.handleDrop($event)">
      <p
        v-if="summary?.notice"
        class="whitespace-pre-wrap rounded-xl bg-primary-50 px-3 py-2 text-sm text-primary-800 dark:bg-primary-900/30 dark:text-primary-200"
        data-testid="ticket-notice"
      >{{ summary.notice }}</p>
      <p
        v-if="limitReached"
        class="rounded-xl bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:bg-amber-900/30 dark:text-amber-200"
        data-testid="ticket-open-limit"
      >{{ t('supportTickets.form.openLimitReached', { max: summary?.max_open }) }}</p>

      <div v-if="categories.length">
        <label class="input-label" for="support-ticket-category">{{ t('supportTickets.form.category') }}</label>
        <Select
          id="support-ticket-category"
          v-model="category"
          :options="categoryOptions"
          :placeholder="t('supportTickets.form.categoryPlaceholder')"
          data-testid="ticket-category"
        />
      </div>
      <div>
        <label class="input-label" for="support-ticket-title">{{ t('supportTickets.form.subject') }}</label>
        <input
          id="support-ticket-title"
          v-model="title"
          class="input"
          :maxlength="maxChars"
          :placeholder="t('supportTickets.form.subjectPlaceholder')"
          data-testid="ticket-title"
        />
      </div>
      <div>
        <label class="input-label" for="support-ticket-body">{{ t('supportTickets.form.body') }}</label>
        <textarea
          id="support-ticket-body"
          v-model="body"
          rows="7"
          class="input resize-y"
          :placeholder="t('supportTickets.form.bodyPlaceholder')"
          data-testid="ticket-body"
          @paste="picker?.handlePaste($event)"
        ></textarea>
        <div class="mt-1 flex items-start justify-between gap-3 text-xs">
          <span class="text-amber-700 dark:text-amber-300">{{ t('supportTickets.form.secretWarning') }}</span>
          <span class="shrink-0" :class="bodyTooLong ? 'font-medium text-red-600 dark:text-red-400' : 'text-gray-400'" data-testid="ticket-body-counter">
            {{ t('supportTickets.form.counter', { count: bodyLength, max: maxChars }) }}
          </span>
        </div>
        <div class="mt-3">
          <TicketAttachmentPicker
            ref="picker"
            :max-bytes="summary?.attachment_max_bytes"
            :max-per-message="summary?.attachment_max_per_message"
            :disabled="submitting"
            @change="pickerState = $event"
          />
        </div>
      </div>
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button type="submit" form="support-ticket-create-form" class="btn btn-primary" :disabled="!canSubmit" data-testid="ticket-submit">
          {{ submitting ? t('supportTickets.form.submitting') : t('supportTickets.form.submit') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import {
  createTicket,
  SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS,
  supportTicketLength,
  type SupportTicketDetail,
  type SupportTicketUserSummary,
} from '@/api/supportTickets'
import { useAppStore } from '@/stores/app'
import { supportTicketErrorMessage } from './supportTickets'
import TicketAttachmentPicker, { type TicketAttachmentPickerState } from './TicketAttachmentPicker.vue'

const props = defineProps<{ show: boolean; summary: SupportTicketUserSummary | null; initialDraft?: { title: string; body: string } }>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'created', detail: SupportTicketDetail): void
}>()
const { t } = useI18n()
const appStore = useAppStore()

const category = ref('')
const title = ref('')
const body = ref('')
const submitting = ref(false)
const picker = ref<InstanceType<typeof TicketAttachmentPicker> | null>(null)
const pickerState = ref<TicketAttachmentPickerState>({ ids: [], pending: false, failed: false })

const categories = computed(() => props.summary?.categories ?? [])
const categoryOptions = computed(() => categories.value.map((name) => ({ value: name, label: name })))
const limitReached = computed(() => !!props.summary && props.summary.open_count >= props.summary.max_open)
const maxChars = computed(() => props.summary?.max_message_chars || SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS)
const bodyLength = computed(() => supportTicketLength(body.value))
const bodyTooLong = computed(() => bodyLength.value > maxChars.value)
const canSubmit = computed(() =>
  !submitting.value &&
  !pickerState.value.pending &&
  !pickerState.value.failed &&
  !limitReached.value &&
  (categories.value.length === 0 || category.value !== '') &&
  title.value.trim() !== '' &&
  body.value.trim() !== '' &&
  !bodyTooLong.value
)

// A fresh form each time the dialog opens; closing it drops unsent uploads.
watch(() => props.show, (open) => {
  if (open) {
    category.value = ''
    title.value = props.initialDraft?.title ?? ''
    body.value = props.initialDraft?.body ?? ''
  } else {
    void picker.value?.discard()
  }
})

async function submit() {
  if (!canSubmit.value) return
  submitting.value = true
  try {
    const detail = await createTicket({
      category: category.value,
      title: title.value.trim(),
      body: body.value.trim(),
      attachment_ids: pickerState.value.ids,
    })
    picker.value?.clear()
    appStore.showSuccess(t('supportTickets.form.created'))
    emit('created', detail)
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t))
  } finally {
    submitting.value = false
  }
}
</script>
