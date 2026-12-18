<template>
  <div v-if="current" class="ticker hidden min-w-0 flex-1 sm:block">
    <button
      type="button"
      class="rail group mx-auto flex w-full max-w-[45rem] items-center gap-2 overflow-hidden rounded-xl border border-primary-200/70 bg-gradient-to-r from-primary-50 to-white/80 px-2 py-1.5 text-left text-sm shadow-sm focus-visible:ring-inset dark:border-primary-800/70 dark:from-primary-950/60 dark:to-dark-800"
      :title="current.title"
      @click="emit('open', current)"
    >
      <span class="tag inline-flex h-7 shrink-0 items-center gap-1.5 rounded-lg bg-primary-700 px-2.5 text-xs font-semibold text-white">
        <Icon name="megaphone" size="xs" :stroke-width="2" aria-hidden="true" />
        <span>{{ t('announcements.title') }}</span>
      </span>
      <span ref="viewport" class="relative min-w-0 flex-1 overflow-hidden">
        <Transition name="slide" type="transition">
          <span
            :key="current.id"
            ref="line"
            class="block w-max whitespace-nowrap motion-reduce:max-w-full motion-reduce:truncate"
            :class="{ moving: items.length > 1 || overflow > 0, single: items.length === 1, paused: visibility !== 'visible' }"
            :style="{ '--distance': -overflow + 'px', '--duration': Math.max(6, overflow / 32) + 's' }"
            @animationend="next"
          >
            <span class="subject font-semibold text-gray-900 group-hover:text-primary-700 dark:text-dark-100 dark:group-hover:text-primary-300">{{ current.title }}</span>
            <span v-if="summary" class="summary ml-2 border-l border-primary-200 pl-2 text-gray-600 dark:border-primary-700 dark:text-dark-300">{{ summary }}</span>
          </span>
        </Transition>
      </span>
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useDocumentVisibility, useElementSize } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'
import { useAnnouncementStore } from '@/stores/announcements'
import type { UserAnnouncement } from '@/types'

const emit = defineEmits<{ open: [announcement: UserAnnouncement] }>()
const { t } = useI18n()
const store = useAnnouncementStore()
const visibility = useDocumentVisibility()
const viewport = ref<HTMLElement>()
const line = ref<HTMLElement>()
const { width: available } = useElementSize(viewport)
const { width: required } = useElementSize(line)
const overflow = computed(() => Math.max(0, required.value - available.value))

const index = ref(0)
const items = ref<UserAnnouncement[]>([])
const current = computed(() => items.value[index.value])
const summary = computed(() => {
  const firstLine = current.value?.content.trim().split('\n', 1)[0]
  if (!firstLine) return ''
  const html = marked.parse(firstLine, { async: false })
  const text = DOMPurify.sanitize(html, { ALLOWED_TAGS: [], RETURN_DOM_FRAGMENT: true })?.textContent?.trim()
  if (!text || text === current.value.title) return ''
  const chars = Array.from(text)
  return chars.length > 36 ? chars.slice(0, 36).join('') + '…' : text
})

// The API already applies targeting and start times. Expire even a single static title locally.
watch([() => store.headerAnnouncements, visibility], ([announcements], _, onCleanup) => {
  let timer: ReturnType<typeof setTimeout>
  function refresh() {
    const now = Date.now()
    items.value = announcements.filter(a => !a.ends_at || Date.parse(a.ends_at) > now)
    if (index.value >= items.value.length) index.value = 0
    const end = Math.min(...items.value.map(a => a.ends_at ? Date.parse(a.ends_at) : Infinity))
    if (Number.isFinite(end)) timer = setTimeout(refresh, Math.min(end - now, 2_147_483_647))
  }
  refresh()
  onCleanup(() => clearTimeout(timer))
}, { immediate: true })

function next() {
  if (items.value.length > 1) index.value = (index.value + 1) % items.value.length
}
</script>

<style scoped>
.ticker { container-type: inline-size; }
@container (min-width: 24rem) {
  .ticker .rail { width: calc(100% - 1.5rem); }
}
@container (max-width: 16rem) {
  .summary { display: none; }
}
@container (max-width: 14rem) {
  .tag { padding: .4rem; }
  .tag span { display: none; }
}
@container (max-width: 9rem) {
  .rail { display: none; }
}
@media (prefers-reduced-motion: no-preference) {
  .moving { animation: pan var(--duration) linear forwards; }
  .moving.single { animation-iteration-count: infinite; }
  .rail:hover .moving, .rail:focus-visible .moving, .paused { animation-play-state: paused; }
  @keyframes pan {
    0%, 16% { transform: translateX(0); }
    84%, 100% { transform: translateX(var(--distance)); }
  }

  .slide-enter-active, .slide-leave-active { transition: translate .22s ease, opacity .22s ease; }
  .slide-leave-active { position: absolute; top: 0; }
  .slide-enter-from { translate: 0 100%; opacity: 0; }
  .slide-leave-to { translate: 0 -100%; opacity: 0; }
}
</style>
