<template>
  <Teleport to="body">
    <Transition name="modal">
      <div
        v-if="show"
        class="modal-overlay"
        :class="{ 'drawer-overlay': placement === 'right' }"
        :style="zIndexStyle"
        :aria-labelledby="dialogId"
        :aria-describedby="description ? dialogId + '-description' : undefined"
        role="dialog"
        aria-modal="true"
        @mousedown="handleOverlayMousedown"
        @mouseup="handleOverlayMouseup"
        @click.self="handleClose"
      >
        <!-- Modal panel -->
        <div ref="dialogRef" tabindex="-1" :class="['modal-content', widthClasses, contentClass, { 'drawer-content': placement === 'right', 'modal-fullscreen': fullscreen }]" @click.stop>
          <!-- Header -->
          <div class="modal-header">
            <slot name="header" :title-id="dialogId">
              <h3 :id="dialogId" class="modal-title">{{ title }}</h3>
            </slot>
            <button
              v-if="showCloseButton"
              @click="emit('close')"
              type="button"
              class="modal-close -mr-2 rounded-xl p-2 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/30 focus-visible:ring-offset-2 dark:text-dark-500 dark:hover:bg-dark-700 dark:hover:text-dark-300 dark:focus-visible:ring-offset-dark-900"
              aria-label="Close modal"
            >
              <Icon name="x" size="md" />
            </button>
          </div>

          <!-- Body -->
          <div ref="modalBodyRef" class="modal-body" :class="bodyClass">
            <p v-if="description" :id="dialogId + '-description'" class="mb-4 text-sm leading-6 text-gray-600 dark:text-gray-300">{{ description }}</p>
            <slot></slot>
          </div>

          <!-- Footer -->
          <div v-if="$slots.footer" class="modal-footer">
            <slot name="footer"></slot>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script lang="ts">
let dialogIdCounter = 0
const openDialogs = new Map<string, number>()
const topDialogId = () => {
  let top: string | undefined
  let highest = -Infinity
  for (const [id, zIndex] of openDialogs) {
    if (zIndex >= highest) { top = id; highest = zIndex }
  }
  return top
}
</script>

<script setup lang="ts">
import { computed, watch, onMounted, onUnmounted, ref, nextTick } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import '@/styles/customer-mobile.css'

// 生成唯一ID以避免多个对话框时ID冲突
const dialogId = `modal-title-${++dialogIdCounter}`

// 焦点管理
const dialogRef = ref<HTMLElement | null>(null)
const modalBodyRef = ref<HTMLElement | null>(null)
let previousActiveElement: HTMLElement | null = null

type DialogWidth = 'narrow' | 'normal' | 'wide' | 'extra-wide' | 'full'

interface Props {
  show: boolean
  title: string
  description?: string
  width?: DialogWidth
  placement?: 'center' | 'right'
  closeOnEscape?: boolean
  closeOnClickOutside?: boolean
  showCloseButton?: boolean
  zIndex?: number
  fullscreen?: boolean
  /** Optional per-dialog layout overrides; native defaults stay unchanged. */
  contentClass?: string
  bodyClass?: string
}

interface Emits {
  (e: 'close'): void
}

const props = withDefaults(defineProps<Props>(), {
  width: 'normal',
  placement: 'center',
  closeOnEscape: true,
  closeOnClickOutside: false,
  showCloseButton: true,
  zIndex: 50,
  fullscreen: false
})

const emit = defineEmits<Emits>()

// Custom z-index style (overrides the default z-50 from CSS)
const zIndexStyle = computed(() => {
  return props.zIndex !== 50 ? { zIndex: props.zIndex } : undefined
})

const widthClasses = computed(() => {
  // Width guidance: narrow=confirm/short prompts, normal=standard forms,
  // wide=multi-section forms or rich content, extra-wide=analytics/tables,
  // full=full-screen or very dense layouts.
  const widths: Record<DialogWidth, string> = {
    narrow: 'max-w-md',
    normal: 'max-w-lg',
    wide: 'w-full sm:max-w-2xl md:max-w-3xl lg:max-w-4xl',
    'extra-wide': 'w-full sm:max-w-3xl md:max-w-4xl lg:max-w-5xl xl:max-w-6xl',
    full: 'w-full sm:max-w-4xl md:max-w-5xl lg:max-w-6xl xl:max-w-7xl'
  }
  return widths[props.width]
})

// 只有在遮罩上按下、也在遮罩上松开，才算点击空白处。在面板里拖选文字、松手落在遮罩上时，
// 浏览器同样会把 click 派发给遮罩（按下和松开目标的共同祖先），不能因此关掉对话框。
let pressStartedOnOverlay = false
let pressEndedOnOverlay = false

const handleOverlayMousedown = (event: MouseEvent) => {
  pressStartedOnOverlay = event.target === event.currentTarget
}

const handleOverlayMouseup = (event: MouseEvent) => {
  pressEndedOnOverlay = event.target === event.currentTarget
}

const handleClose = () => {
  const clickedOverlay = pressStartedOnOverlay && pressEndedOnOverlay
  pressStartedOnOverlay = false
  pressEndedOnOverlay = false
  if (props.closeOnClickOutside && clickedOverlay) {
    emit('close')
  }
}

const focusableElements = () => Array.from(dialogRef.value?.querySelectorAll<HTMLElement>(
  'button, [href], input, select, textarea, [tabindex]'
) ?? []).filter(element => {
  if (element.tabIndex < 0 || element.matches(':disabled, input[type="hidden"]') || element.closest('[hidden], [inert]')) return false
  // A v-show container may hide an otherwise focusable child.
  for (let ancestor: HTMLElement | null = element; ancestor; ancestor = ancestor.parentElement) {
    const style = getComputedStyle(ancestor)
    if (style.display === 'none' || style.visibility === 'hidden') return false
    if (ancestor === dialogRef.value) break
  }
  return true
})

const handleKeydown = (event: KeyboardEvent) => {
  if (!props.show || topDialogId() !== dialogId || event.defaultPrevented || event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape' && props.closeOnEscape) {
    event.preventDefault()
    emit('close')
  }
  if (event.key !== 'Tab') return
  const elements = focusableElements()
  const first = elements[0]
  const last = elements[elements.length - 1]
  if (!first) {
    event.preventDefault()
    dialogRef.value?.focus()
  } else if (event.shiftKey && (document.activeElement === first || !elements.includes(document.activeElement as HTMLElement))) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && (document.activeElement === last || !elements.includes(document.activeElement as HTMLElement))) {
    event.preventDefault()
    first.focus()
  }
}

const updateScrollLock = (isOpen: boolean) => {
  if (isOpen) openDialogs.set(dialogId, props.zIndex)
  else openDialogs.delete(dialogId)
  document.body.classList.toggle('modal-open', openDialogs.size > 0)
}

const releaseDialog = () => {
  const wasTopmost = topDialogId() === dialogId
  updateScrollLock(false)
  if (wasTopmost) {
    const remainingId = topDialogId()
    const remainingPanel = remainingId
      ? document.getElementById(remainingId)?.closest<HTMLElement>('.modal-content')
      : null
    if (previousActiveElement?.isConnected && (!remainingId || remainingPanel?.contains(previousActiveElement))) {
      previousActiveElement.focus()
    } else {
      remainingPanel?.focus()
    }
  }
  previousActiveElement = null
}

watch(() => props.zIndex, () => {
  if (props.show) openDialogs.set(dialogId, props.zIndex)
})

// Prevent body scroll when modal is open and manage focus
watch(
  () => props.show,
  async (isOpen) => {
    if (isOpen) {
      // 保存当前焦点元素
      previousActiveElement = document.activeElement as HTMLElement
      // 使用CSS类而不是直接操作style,更易于管理多个对话框
      updateScrollLock(true)

      // 等待DOM更新后设置焦点到对话框
      await nextTick()
      if (modalBodyRef.value) {
        modalBodyRef.value.scrollTop = 0
      }
      if (props.show && topDialogId() === dialogId) {
        (focusableElements()[0] ?? dialogRef.value)?.focus()
      }
    } else {
      releaseDialog()
    }
  },
  { immediate: true }
)

onMounted(() => {
  document.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  document.removeEventListener('keydown', handleKeydown)
  // Release focus and body lock even when the parent removes an open dialog.
  releaseDialog()
})
</script>

<style scoped>
.modal-overlay.drawer-overlay { padding: 0; justify-content: flex-end; align-items: stretch; }
.modal-content.drawer-content { border-radius: 0; height: 100dvh; max-height: 100dvh; margin: 0; }
.modal-enter-from .drawer-content, .modal-leave-to .drawer-content { transform: translateX(100%); }
</style>
