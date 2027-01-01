<template>
  <button
    type="button"
    class="flex h-16 max-w-full items-center gap-2 rounded-lg bg-gray-50 px-3 text-left text-sm enabled:hover:underline dark:bg-dark-700"
    :disabled="!attachment || downloading"
    :title="name"
    data-testid="ticket-attachment-file"
    @click="download"
  >
    <Icon name="document" class="h-6 w-6 shrink-0 text-red-500" />
    <span class="min-w-0">
      <span class="block max-w-44 truncate">{{ name }}</span>
      <span class="text-xs text-gray-500 dark:text-gray-400">{{ formatBytes(size) }}</span>
    </span>
  </button>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { fetchTicketAttachmentBlob, type SupportTicketAttachment } from '@/api/supportTickets'
import { useAppStore } from '@/stores/app'
import { formatBytes } from '@/utils/format'

const props = defineProps<{
  name: string
  size: number
  attachment?: SupportTicketAttachment
  admin?: boolean
}>()
const { t } = useI18n()
const app = useAppStore()
const downloading = ref(false)

async function download() {
  const attachment = props.attachment
  if (!attachment || downloading.value) return
  downloading.value = true
  try {
    const blob = await fetchTicketAttachmentBlob(attachment.id, props.admin)
    const url = URL.createObjectURL(blob)
    try {
      const link = document.createElement('a')
      link.href = url
      link.download = attachment.file_name || 'attachment.pdf'
      link.click()
    } finally {
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    }
  } catch {
    app.showError(t('supportTickets.attachments.downloadFailed'))
  } finally {
    downloading.value = false
  }
}
</script>
