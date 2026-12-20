<template>
  <div class="relative min-h-0" :class="{ 'h-full': !slim }">
    <div
      :id="id" ref="viewport" :tabindex="!slim || ratio < 1 ? 0 : undefined" :aria-label="label" role="region"
      class="scrollbar-hide overflow-y-auto focus-visible:outline focus-visible:-outline-offset-2 focus-visible:outline-primary-500"
      :class="slim ? 'max-h-[inherit]' : 'h-full overscroll-contain'"
      data-plaza-scroll @scroll.passive="measure"
    >
      <div ref="content" :class="[contentClass, slim ? 'pr-4' : 'pl-4 pr-5 sm:px-6']">
        <slot />
      </div>
    </div>
    <!-- Keep the track visible even on systems with auto-hiding overlay scrollbars. -->
    <div
      v-show="ratio < 1" ref="track" tabindex="0" role="scrollbar" :aria-controls="id"
      aria-orientation="vertical" :aria-label="label" aria-valuemin="0" aria-valuemax="100"
      :aria-valuenow="Math.round(progress * 100)"
      class="group/track absolute flex cursor-pointer touch-none select-none justify-center rounded-lg focus-visible:outline focus-visible:-outline-offset-2 focus-visible:outline-primary-500"
      :class="slim ? 'inset-y-0 -right-1 w-5' : 'inset-y-3 right-0 w-5 sm:w-6'"
      @pointerdown="startDrag" @pointermove="moveDrag"
      @pointerup="endDrag" @pointercancel="endDrag" @lostpointercapture="endDrag"
      @keydown="onKey" @wheel="onTrackWheel"
    >
      <div class="relative rounded-full bg-gray-100 dark:bg-dark-700" :class="slim ? 'w-1.5' : 'w-2'">
        <div
          ref="thumb" data-plaza-thumb class="absolute inset-x-0 min-h-[min(2.5rem,50%)] rounded-full transition-colors"
          :class="dragging ? 'bg-primary-500' : 'bg-gray-400 group-hover/track:bg-primary-500 dark:bg-dark-400 dark:group-hover/track:bg-primary-400'"
          :style="{ height: ratio * 100 + '%', top: progress * 100 + '%', transform: 'translateY(-' + progress * 100 + '%)' }"
        ></div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'

// Slim lists use the parent's max-height and allow wheel/touch scrolling
// to continue into the surrounding filter panel at the list boundaries.
defineProps<{ label: string; slim?: boolean; contentClass?: string }>()
const id = `plaza-scroll-${useId()}`
const viewport = ref<HTMLElement>()
const content = ref<HTMLElement>()
const track = ref<HTMLElement>()
const thumb = ref<HTMLElement>()
const ratio = ref(1)
const progress = ref(0)
const dragging = ref(false)
let drag: { pointer: number; offset: number } | undefined
let observer: ResizeObserver | undefined

function measure() {
  const el = viewport.value
  if (!el?.clientHeight) return
  const range = el.scrollHeight - el.clientHeight
  ratio.value = range > 1 ? el.clientHeight / el.scrollHeight : 1
  progress.value = range > 1 ? Math.max(0, Math.min(1, el.scrollTop / range)) : 0
}

function startDrag(event: PointerEvent) {
  if (event.button !== 0 || drag || !track.value || !thumb.value) return
  const rect = thumb.value.getBoundingClientRect()
  // Grab at the pointer position, or center the thumb on a track click.
  const offset = event.clientY >= rect.top && event.clientY <= rect.bottom ? event.clientY - rect.top : rect.height / 2
  track.value.setPointerCapture(event.pointerId)
  drag = { pointer: event.pointerId, offset }
  dragging.value = true
  moveDrag(event)
}

function moveDrag(event: PointerEvent) {
  const el = viewport.value
  if (!drag || event.pointerId !== drag.pointer || !el || !track.value || !thumb.value) return
  const rail = track.value.getBoundingClientRect()
  const travel = rail.height - thumb.value.offsetHeight
  if (travel <= 0) return
  el.scrollTop = (event.clientY - rail.top - drag.offset) / travel * (el.scrollHeight - el.clientHeight)
}

function endDrag(event: PointerEvent) {
  if (drag?.pointer !== event.pointerId) return
  drag = undefined
  dragging.value = false
}

// The rail sits beside the viewport. Route wheel events over it to
// the same list, falling through to the parent when the list is at its end.
function onTrackWheel(event: WheelEvent) {
  const el = viewport.value
  if (!el || event.ctrlKey || !event.deltaY) return
  const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? el.clientHeight : 1
  const before = el.scrollTop
  el.scrollTop += event.deltaY * unit
  if (el.scrollTop !== before) event.preventDefault()
}

function onKey(event: KeyboardEvent) {
  const el = viewport.value
  if (!el) return
  const positions: Record<string, number> = {
    ArrowUp: el.scrollTop - 48, ArrowDown: el.scrollTop + 48,
    PageUp: el.scrollTop - el.clientHeight, PageDown: el.scrollTop + el.clientHeight,
    Home: 0, End: el.scrollHeight
  }
  if (!Object.prototype.hasOwnProperty.call(positions, event.key)) return
  event.preventDefault()
  el.scrollTop = positions[event.key]
}

onMounted(() => {
  measure()
  if (typeof ResizeObserver === 'undefined' || !viewport.value || !content.value) return
  observer = new ResizeObserver(measure)
  observer.observe(viewport.value)
  observer.observe(content.value)
})
onBeforeUnmount(() => observer?.disconnect())
</script>
