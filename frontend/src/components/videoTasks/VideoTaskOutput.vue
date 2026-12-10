<template>
  <section class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700" :data-output="output.id">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h4 class="font-medium">{{ t('videoTasks.output', { number: index + 1 }) }}</h4>
      <a v-if="url" :href="url" :download="filename" class="btn btn-secondary" data-testid="video-download">{{ t('videoTasks.download') }}</a>
    </div>
    <video v-if="url" :src="url" controls playsinline preload="metadata" class="max-h-[60vh] w-full rounded-lg bg-black" :aria-label="t('videoTasks.output', { number: index + 1 })" @error="playbackError = true" />
    <p v-if="error || playbackError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('videoTasks.mediaError') }}</p>
    <p v-if="!url" class="text-sm text-gray-500 dark:text-dark-300">{{ t('videoTasks.mediaHint') }}</p>
    <button v-if="!url || playbackError" type="button" class="btn btn-primary" :disabled="loading || !visible" data-testid="video-load" @click="load">
      {{ loading ? t('videoTasks.loading') : (error || playbackError ? t('videoTasks.retryMedia') : t('videoTasks.preview')) }}
    </button>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoTasksAPI, type VideoOutput } from '@/api/videoTasks'

const props = defineProps<{ taskId: string; output: VideoOutput; index: number; visible: boolean }>()
const { t } = useI18n()
const url = ref(''), loading = ref(false), error = ref(false), playbackError = ref(false)
const extension = ref('mp4')
const filename = computed(() => `video-${props.taskId}-${props.output.id}.${extension.value}`)
let controller: AbortController | undefined, generation = 0
function release() {
  generation++; controller?.abort(); loading.value = false
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = ''
}
async function load() {
  release()
  if (!props.visible) return
  const current = generation
  const request = controller = new AbortController()
  loading.value = true; error.value = false; playbackError.value = false
  try {
    const blob = await videoTasksAPI.media(props.taskId, props.output.id, request.signal)
    if (request.signal.aborted || current !== generation) return
    extension.value = blob.type.includes('webm') ? 'webm' : 'mp4'
    url.value = URL.createObjectURL(blob)
  } catch { if (!request.signal.aborted && current === generation) error.value = true }
  finally { if (current === generation) loading.value = false }
}
watch(() => [props.taskId, props.output.id, props.visible], () => {
  release()
  if (props.visible && props.index === 0) void load()
})
onMounted(() => { if (props.visible && props.index === 0) void load() })
onUnmounted(release)
</script>
