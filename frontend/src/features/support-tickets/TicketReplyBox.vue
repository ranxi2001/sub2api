<template>
  <form class="space-y-3" data-testid="ticket-reply" @submit.prevent="submit" @drop.prevent="picker?.handleDrop($event)">
    <textarea
      v-model="body"
      rows="4"
      class="input resize-y"
      :placeholder="placeholder"
      :disabled="sending"
      :aria-label="placeholder"
      data-testid="ticket-reply-body"
      @keydown.enter.ctrl.prevent="submit"
      @keydown.enter.meta.prevent="submit"
      @paste="picker?.handlePaste($event)"
    ></textarea>
    <TicketAttachmentPicker
      ref="picker"
      :admin="admin"
      :max-bytes="attachmentMaxBytes"
      :max-per-message="attachmentMaxPerMessage"
      :disabled="sending"
      @change="pickerState = $event"
    />
    <div class="flex flex-wrap items-center justify-between gap-3">
      <span class="text-xs" :class="tooLong ? 'font-medium text-red-600 dark:text-red-400' : 'text-gray-400'" data-testid="ticket-reply-counter">
        {{ t('supportTickets.form.counter', { count: length, max: maxChars }) }}
      </span>
      <div class="flex flex-wrap items-center gap-2">
        <slot name="extra" />
        <button type="submit" class="btn btn-primary" :disabled="!canSend" data-testid="ticket-reply-send">
          {{ sending ? t('supportTickets.detail.sending') : t('supportTickets.detail.send') }}
        </button>
      </div>
    </div>
  </form>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS, supportTicketLength } from '@/api/supportTickets'
import TicketAttachmentPicker, { type TicketAttachmentPickerState } from './TicketAttachmentPicker.vue'

const props = defineProps<{
  placeholder: string
  sending?: boolean
  /** Per-message length cap; defaults to the built-in default when unset. */
  maxChars?: number
  /** Upload through the admin endpoints (admin reply box). */
  admin?: boolean
  attachmentMaxBytes?: number
  attachmentMaxPerMessage?: number
}>()
const emit = defineEmits<{ (e: 'submit', body: string, attachmentIds: number[]): void }>()
// The parent owns the draft so it can clear it after a successful send.
const body = defineModel<string>({ required: true })
const { t } = useI18n()

const picker = ref<InstanceType<typeof TicketAttachmentPicker> | null>(null)
const pickerState = ref<TicketAttachmentPickerState>({ ids: [], pending: false, failed: false })

const maxChars = computed(() => props.maxChars || SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS)
const length = computed(() => supportTicketLength(body.value))
const tooLong = computed(() => length.value > maxChars.value)
const canSend = computed(() =>
  !props.sending &&
  !pickerState.value.pending &&
  !pickerState.value.failed &&
  body.value.trim() !== '' &&
  !tooLong.value,
)

function submit() {
  if (canSend.value) emit('submit', body.value.trim(), pickerState.value.ids)
}

// The parent clears the draft after a successful send; the picker follows so
// the sent images do not linger in the next draft.
watch(body, (value) => {
  if (value === '') picker.value?.clear()
})
</script>
