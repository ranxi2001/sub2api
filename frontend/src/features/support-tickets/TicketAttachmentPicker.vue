<template>
  <div
    data-testid="ticket-attachment-picker"
    @dragover.prevent="dragging = true"
    @dragleave="dragging = false"
    @drop.prevent.stop="onDrop"
  >
    <div
      class="rounded-xl transition-colors"
      :class="dragging ? 'bg-primary-50 outline-dashed outline-2 outline-primary-400 dark:bg-primary-900/20' : ''"
    >
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="disabled || items.length >= maxPerMessage"
          data-testid="ticket-attachment-add"
          @click="fileInput?.click()"
        >
          <Icon name="upload" size="xs" class="mr-1 inline h-4 w-4" />
          {{ t('supportTickets.attachments.add') }}
        </button>
        <NewFeatureBadge v-if="admin" :notice-id="NEW_FEATURE_NOTICES.supportTicketPDF" :user-id="adminId" />
        <span class="text-xs text-gray-400">
          {{ t('supportTickets.attachments.hint', { max: maxPerMessage, size: maxSizeLabel }) }}
        </span>
        <input
          ref="fileInput"
          type="file"
          class="hidden"
          :accept="SUPPORT_TICKET_ATTACHMENT_ACCEPT"
          multiple
          data-testid="ticket-attachment-input"
          @change="onPick"
        />
      </div>
      <ul v-if="items.length" class="mt-2 flex flex-wrap gap-2" data-testid="ticket-attachment-list">
        <li
          v-for="item in items"
          :key="item.key"
          class="relative h-16 max-w-full overflow-hidden rounded-lg ring-1 ring-gray-200 dark:ring-dark-600"
          data-testid="ticket-attachment-item"
          :data-status="item.status"
        >
          <img v-if="item.previewUrl" :src="item.previewUrl" :alt="item.file.name" class="h-full w-16 object-cover" />
          <TicketAttachmentFile
            v-else
            class="pr-7"
            :name="item.attachment?.file_name ?? item.file.name"
            :size="item.attachment?.size_bytes ?? item.file.size"
            :attachment="item.attachment"
            :admin="admin"
          />
          <span
            v-if="item.status === 'uploading'"
            class="absolute inset-0 flex items-center justify-center bg-black/40 text-[10px] text-white"
          >{{ t('supportTickets.attachments.uploading') }}</span>
          <span
            v-else-if="item.status === 'error'"
            class="absolute inset-0 flex items-center justify-center bg-red-600/60 px-1 text-center text-[10px] text-white"
          >{{ t('supportTickets.attachments.failed') }}</span>
          <button
            type="button"
            class="absolute right-0.5 top-0.5 flex h-5 w-5 items-center justify-center rounded-full bg-black/60 text-white hover:bg-black/80"
            :aria-label="t('supportTickets.attachments.remove')"
            data-testid="ticket-attachment-remove"
            @click="removeItem(item)"
          >
            <Icon name="x" size="xs" class="h-3 w-3" />
          </button>
        </li>
      </ul>
      <p v-if="errorText" class="mt-1 text-xs text-red-600 dark:text-red-400" data-testid="ticket-attachment-error">{{ errorText }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import TicketAttachmentFile from './TicketAttachmentFile.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import Icon from '@/components/icons/Icon.vue'
import {
  SUPPORT_TICKET_ATTACHMENT_ACCEPT,
  SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES,
  SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE,
  deleteTicketAttachment,
  uploadTicketAttachment,
  type SupportTicketAttachment,
} from '@/api/supportTickets'
import { supportTicketErrorMessage } from './supportTickets'

export interface TicketAttachmentPickerState {
  /** Ids of uploads ready to bind to the message being composed. */
  ids: number[]
  /** An upload is still in flight; sending must wait. */
  pending: boolean
  /** An upload failed; sending must wait until it is removed or retried. */
  failed: boolean
}

interface PickerItem {
  key: number
  file: File
  previewUrl: string
  status: 'uploading' | 'ready' | 'error'
  attachment?: SupportTicketAttachment
}

const props = withDefaults(defineProps<{
  /** Upload through the admin endpoints (admin reply box). */
  admin?: boolean
  maxBytes?: number
  maxPerMessage?: number
  disabled?: boolean
}>(), { admin: false, disabled: false })

const emit = defineEmits<{ (e: 'change', state: TicketAttachmentPickerState): void }>()

const { t } = useI18n()
const auth = props.admin ? useAuthStore() : undefined
const adminId = computed(() => auth?.user?.id)
const fileInput = ref<HTMLInputElement | null>(null)
const items = ref<PickerItem[]>([])
const errorText = ref('')
const dragging = ref(false)
let nextKey = 1

const maxBytes = computed(() => props.maxBytes ?? SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES)
const maxPerMessage = computed(() => props.maxPerMessage ?? SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE)
const maxSizeLabel = computed(() => {
  const mb = maxBytes.value / (1024 * 1024)
  return `${Number.isInteger(mb) ? mb : mb.toFixed(1)}MB`
})

function publish() {
  emit('change', {
    ids: items.value.filter((item) => item.status === 'ready' && item.attachment).map((item) => item.attachment!.id),
    pending: items.value.some((item) => item.status === 'uploading'),
    failed: items.value.some((item) => item.status === 'error'),
  })
}

function isAcceptedImage(file: File): boolean {
  return ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(file.type)
}

/** Adds files from any source: file dialog, clipboard paste or drag & drop. */
function addFiles(files: Iterable<File>) {
  errorText.value = ''
  for (const file of files) {
    const pdf = file.type === 'application/pdf' || /\.pdf$/i.test(file.name)
    if (!pdf && !isAcceptedImage(file)) {
      errorText.value = t('supportTickets.attachments.typeOnly')
      continue
    }
    if (file.size > maxBytes.value) {
      errorText.value = t('supportTickets.attachments.tooLarge', { size: maxSizeLabel.value })
      continue
    }
    if (items.value.length >= maxPerMessage.value) {
      errorText.value = t('supportTickets.attachments.tooMany', { max: maxPerMessage.value })
      break
    }
    const item: PickerItem = { key: nextKey++, file, previewUrl: pdf ? '' : URL.createObjectURL(file), status: 'uploading' }
    items.value.push(item)
    publish()
    void upload(item)
  }
}

async function upload(item: PickerItem) {
  // Mutate through the reactive array element: writing to the raw object
  // captured in this closure would not trigger a re-render.
  const target = items.value.find((candidate) => candidate.key === item.key) ?? item
  try {
    target.attachment = await uploadTicketAttachment(item.file, props.admin)
    const image = target.attachment.content_type.startsWith('image/')
    if (!image && target.previewUrl) {
      URL.revokeObjectURL(target.previewUrl)
      target.previewUrl = ''
    } else if (image && !target.previewUrl && items.value.includes(target)) {
      target.previewUrl = URL.createObjectURL(item.file)
    }
    target.status = 'ready'
  } catch (err) {
    target.status = 'error'
    errorText.value = supportTicketErrorMessage(err, t)
  }
  publish()
}

async function removeItem(item: PickerItem) {
  items.value = items.value.filter((candidate) => candidate.key !== item.key)
  if (item.previewUrl) URL.revokeObjectURL(item.previewUrl)
  publish()
  if (item.attachment) {
    // Best effort: an unbound upload the user dropped should not linger.
    try {
      await deleteTicketAttachment(item.attachment.id, props.admin)
    } catch {
      // Already bound or already gone; the server quotas bound leftovers anyway.
    }
  }
}

function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  if (input.files) addFiles(input.files)
  input.value = ''
}

/** Paste entry point; parents forward the composer's paste events here. */
function handlePaste(event: ClipboardEvent) {
  const files = [...(event.clipboardData?.files ?? [])]
  if (!files.length) return
  event.preventDefault()
  addFiles(files)
}

function onDrop(event: DragEvent) {
  dragging.value = false
  const files = [...(event.dataTransfer?.files ?? [])]
  if (files.length) addFiles(files)
}

/** Clears the strip locally (after a successful send the uploads are bound). */
function clear() {
  for (const item of items.value) if (item.previewUrl) URL.revokeObjectURL(item.previewUrl)
  items.value = []
  errorText.value = ''
  publish()
}

/** Clears the strip and deletes still-unbound uploads (composer abandoned). */
async function discard() {
  const uploaded = items.value.filter((item) => item.attachment)
  clear()
  await Promise.allSettled(uploaded.map((item) => deleteTicketAttachment(item.attachment!.id, props.admin)))
}

onBeforeUnmount(() => {
  for (const item of items.value) if (item.previewUrl) URL.revokeObjectURL(item.previewUrl)
})

defineExpose({ addFiles, handlePaste, handleDrop: onDrop, clear, discard })
</script>
