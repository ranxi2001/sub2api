<template>
  <div v-if="attachments.length" class="mt-2 flex flex-wrap gap-2" data-testid="ticket-attachment-gallery">
    <template v-for="attachment in attachments" :key="attachment.id">
      <TicketAttachmentFile
        v-if="!attachment.content_type.startsWith('image/')"
        :name="attachment.file_name"
        :size="attachment.size_bytes"
        :attachment="attachment"
        :admin="admin"
      />
      <button
        v-else
        type="button"
        class="h-20 w-20 overflow-hidden rounded-lg ring-1 ring-gray-200 transition hover:opacity-90 dark:ring-dark-600"
        :aria-label="attachment.file_name"
        data-testid="ticket-attachment-thumb"
        @click="selected = attachment"
      >
        <img
          v-if="urls[attachment.id]"
          :src="urls[attachment.id]"
          :alt="attachment.file_name"
          class="h-full w-full object-cover"
          loading="lazy"
        />
        <span v-else class="flex h-full w-full items-center justify-center bg-gray-100 text-[10px] text-gray-400 dark:bg-dark-700">
          {{ t('supportTickets.attachments.loading') }}
        </span>
      </button>
    </template>
    <BaseDialog
      :show="!!selected"
      :title="selected?.file_name ?? ''"
      width="wide"
      @close="selected = null"
    >
      <img
        v-if="selected && urls[selected.id]"
        :src="urls[selected.id]"
        :alt="selected.file_name"
        class="mx-auto max-h-[70vh] w-auto max-w-full rounded-lg object-contain"
        data-testid="ticket-attachment-full"
      />
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import TicketAttachmentFile from './TicketAttachmentFile.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { fetchTicketAttachmentBlob, type SupportTicketAttachment } from '@/api/supportTickets'

// Attachments are not public files: the bytes come through the authenticated
// API as blobs and are shown via object URLs, revoked when the view goes away.
const props = defineProps<{ attachments: SupportTicketAttachment[]; admin?: boolean }>()

const { t } = useI18n()
const urls = ref<Record<number, string>>({})
const selected = ref<SupportTicketAttachment | null>(null)
let generation = 0

async function load() {
  const current = ++generation
  for (const attachment of props.attachments) {
    if (!attachment.content_type.startsWith('image/') || urls.value[attachment.id]) continue
    try {
      const blob = await fetchTicketAttachmentBlob(attachment.id, props.admin ?? false)
      if (current !== generation) return
      urls.value = { ...urls.value, [attachment.id]: URL.createObjectURL(blob) }
    } catch {
      // A broken thumbnail must not break the conversation; the name button stays.
    }
  }
}

watch(() => props.attachments, load, { immediate: true })

onBeforeUnmount(() => {
  generation++
  for (const url of Object.values(urls.value)) URL.revokeObjectURL(url)
})
</script>
