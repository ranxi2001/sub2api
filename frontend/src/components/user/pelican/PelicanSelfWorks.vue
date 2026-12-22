<template>
  <div class="space-y-6">
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <PelicanShowcaseGallery v-if="scope !== 'admin'" :groups="gallery" :loading="loading" @refresh="load" @more="loadMore">
      <template #default="{ group }">
        <PelicanShowcaseCard
          v-for="work in group.items" :id="'self-work-' + work.id" :key="work.id + '-' + work.private?.status"
          :class="CARD_WIDTH" :data-testid="'self-work-' + work.id"
          :item="work" :group-name="group.name" :body="bodies[work.id]"
          :repeatable="!work.private || (work.private.status === 'success' && !work.private.removed)"
          @visible="fetchBody(work)" @open="open(work)" @repeat="repeat(work)"
        >
          <template v-if="work.private && work.private.status !== 'success'" #placeholder>
            <div class="flex h-full flex-col items-center justify-center gap-2 p-3 text-center text-sm">
              <template v-if="work.private.status === 'running'">
                <span class="h-7 w-7 animate-spin rounded-full border-[3px] border-primary-200 border-t-primary-600" />
                <strong>{{ t('pelicanTests.self.running') }}</strong>
                <span class="text-xs text-gray-500">{{ t('pelicanTests.self.background') }}</span>
              </template>
              <template v-else>
                <strong class="text-red-600">{{ t('pelicanTests.self.failed') }}</strong>
                <span class="text-xs leading-5 text-gray-600 dark:text-gray-300">{{ t('pelicanTests.self.failures.' + work.private.error) }}</span>
              </template>
            </div>
          </template>
          <p class="truncate text-sm font-medium text-gray-800 dark:text-gray-100" :title="work.question">{{ work.question === '—' ? t('pelicanTests.self.custom') : work.question }}</p>
          <div v-if="work.private" class="mt-1.5 flex flex-wrap items-center justify-between gap-1 text-xs tabular-nums text-gray-500 dark:text-gray-400">
            <span v-if="work.private.status === 'success'" :class="work.private.removed ? 'text-amber-600' : work.private.personal ? '' : 'text-primary-700 dark:text-primary-300'">
              {{ t(work.private.removed ? 'pelicanTests.self.removed' : work.private.personal ? 'pelicanTests.self.onlyMe' : 'pelicanTests.self.published') }}
            </span>
            <span>#{{ work.id }}</span>
            <span v-if="work.private.cost != null">{{ t('pelicanTests.self.cost') }} ${{ work.private.cost.toFixed(6) }}</span>
            <span v-else>{{ t(work.private.status === 'running' ? 'pelicanTests.self.pending' : 'pelicanTests.self.unsettled') }}</span>
          </div>
          <template v-if="work.private?.source_id" #actions>
            <button type="button" class="flex-1 rounded-lg py-1 hover:bg-primary-50 dark:hover:bg-primary-900/40" @click="open(work, true)">{{ t('pelicanTests.self.compare') }}</button>
          </template>
        </PelicanShowcaseCard>
      </template>
    </PelicanShowcaseGallery>
    <template v-else>
      <div class="flex flex-wrap items-center gap-2">
        <label v-for="field in filterFields" :key="field" class="min-w-0 flex-1 sm:max-w-56">
          <span class="sr-only">{{ t('pelicanTests.self.' + field) }}</span>
          <input v-model.trim="filters[field]" type="search" :placeholder="t('pelicanTests.self.' + field)" class="input w-full text-sm" :data-testid="'self-filter-' + field">
        </label>
        <button type="button" class="btn btn-secondary" :aria-label="t('common.refresh')" :disabled="loading" @click="load()">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
        </button>
      </div>
      <div class="grid gap-5 sm:grid-cols-2">
        <div v-for="work in items" :key="work.id" class="min-w-0" :data-testid="'self-work-' + work.id">
          <PelicanShowcaseCard
            v-if="!work.private || (work.private.status === 'success' && !work.private.personal)"
            :item="work" :group-name="work.group_name" :body="bodies[work.id]"
            @visible="fetchBody(work)" @open="open(work)"
          >
            <p class="truncate text-sm font-medium text-gray-800 dark:text-gray-100" :title="work.question">{{ work.question === '—' ? t('pelicanTests.self.custom') : work.question }}</p>
            <div class="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-xs">
              <span class="min-w-0 flex-1 truncate text-gray-500 dark:text-gray-400">{{ work.group_name }}</span>
              <button v-if="!work.private?.removed" class="text-red-600" type="button" @click="removing = work">{{ t('pelicanShowcase.remove') }}</button>
              <span v-else class="text-amber-600">{{ t('pelicanTests.self.removed') }}</span>
            </div>
            <button v-if="work.private?.source_id" class="mt-3 w-full rounded-lg bg-primary-50 py-2 text-xs font-semibold text-primary-700 hover:bg-primary-100 dark:bg-primary-950 dark:text-primary-300" type="button" @click="open(work, true)">
              {{ t('pelicanTests.self.compare') }}
            </button>
          </PelicanShowcaseCard>
          <div v-else class="rounded-2xl border border-gray-200/80 bg-white/80 p-4 dark:border-dark-700 dark:bg-dark-800">
            <div class="flex aspect-[4/3] flex-col items-center justify-center gap-3 rounded-xl bg-gray-50 p-4 text-center text-sm dark:bg-dark-900">
              <template v-if="work.private.status === 'running'">
                <span class="h-7 w-7 animate-spin rounded-full border-[3px] border-primary-200 border-t-primary-600" />
                <strong>{{ t('pelicanTests.self.running') }}</strong>
                <span class="text-xs text-gray-500">{{ t('pelicanTests.self.background') }}</span>
              </template>
              <strong v-else-if="work.private.status === 'success'">{{ t('pelicanTests.self.privateWork') }}</strong>
              <template v-else>
                <strong class="text-red-600">{{ t('pelicanTests.self.failed') }}</strong>
                <span class="text-xs leading-5 text-gray-600 dark:text-gray-300">{{ t('pelicanTests.self.failures.' + work.private.error) }}</span>
              </template>
            </div>
            <p class="mt-3 truncate font-mono text-sm">{{ work.model_id }} · {{ work.reasoning_effort }}</p>
            <p class="mt-1 truncate text-xs text-gray-500">{{ work.group_name }} · {{ work.question || t('pelicanTests.self.privateWork') }}</p>
            <p class="mt-1 text-xs text-gray-500">{{ formatDateTimeToMinute(work.generated_at) }} · {{ pelicanDurationLabel(t, work.latency_ms) }}</p>
          </div>
          <div v-if="work.private" class="mt-2 flex flex-wrap justify-between gap-x-2 gap-y-1 px-1 text-xs text-gray-500 dark:text-gray-400">
            <span>#{{ work.id }} {{ work.private.user_id ? ' · UID ' + work.private.user_id : '' }}</span>
            <span v-if="work.private.cost != null" class="tabular-nums">{{ t('pelicanTests.self.cost') }} ${{ work.private.cost.toFixed(6) }}</span>
            <span v-else>{{ t(work.private.status === 'running' ? 'pelicanTests.self.pending' : 'pelicanTests.self.unsettled') }}</span>
            <span v-if="work.private.request_id" class="w-full select-all break-all font-mono">{{ work.private.request_id }}</span>
          </div>
        </div>
      </div>
      <div v-if="page > 1 || more" class="flex items-center justify-center gap-3 text-sm">
        <button class="btn btn-secondary" :disabled="page === 1 || loading" @click="page--; load()">{{ t('pelicanTests.self.prev') }}</button>
        <span>{{ page }}</span>
        <button class="btn btn-secondary" :disabled="!more || loading" @click="page++; load()">{{ t('pelicanTests.self.next') }}</button>
      </div>
    </template>
    <p v-if="!items.length && !error" class="rounded-xl border border-dashed border-gray-300 py-14 text-center text-sm text-gray-500 dark:border-dark-600">
      {{ t(loading ? 'common.loading' : 'pelicanTests.self.empty') }}
    </p>

    <BaseDialog :show="!!preview" :title="previewTitle" width="full" :content-class="comparing ? '' : 'h-[90dvh]'"
      :body-class="comparing ? '' : 'flex min-h-0 flex-col !overflow-hidden'" close-on-click-outside @close="preview = undefined">
      <PelicanShowcasePreview v-if="preview && !comparing" :item="preview" :group-name="preview.group_name"
        :platform="preview.platform" :body="bodies[preview.id]" :title="previewTitle" />
      <div v-else-if="preview" class="grid gap-4 md:grid-cols-2">
        <div class="min-w-0">
          <p v-if="original" class="mb-3 truncate text-sm font-medium">{{ t('pelicanTests.self.original') }} · {{ original.group }} · {{ original.item.model_id }} · {{ original.item.reasoning_effort }} · {{ pelicanDurationLabel(t, original.item.latency_ms) }}</p>
          <div class="relative aspect-[4/3] max-h-[65dvh] w-full overflow-hidden rounded-xl bg-gray-50 dark:bg-dark-900">
            <PelicanArtworkPreview v-if="original" :html="original.html" :title="original.group" />
            <p v-else class="absolute inset-0 grid place-items-center text-sm">{{ t(originalError ? 'pelicanTests.self.errors.PELICAN_SOURCE_UNAVAILABLE' : 'common.loading') }}</p>
          </div>
        </div>
        <div class="min-w-0">
          <p class="mb-3 truncate text-sm font-medium">{{ preview.group_name }} · {{ preview.model_id }} · {{ preview.reasoning_effort }} · {{ pelicanDurationLabel(t, preview.latency_ms) }}</p>
          <div class="relative aspect-[4/3] max-h-[65dvh] w-full overflow-hidden rounded-xl bg-gray-50 dark:bg-dark-900">
            <PelicanArtworkPreview v-if="bodies[preview.id]?.html" :html="bodies[preview.id].html" :title="preview.group_name" />
            <p v-else class="absolute inset-0 grid place-items-center text-sm">{{ t(bodies[preview.id]?.status === 'loading' ? 'common.loading' : 'pelicanShowcase.itemLoadError') }}</p>
          </div>
        </div>
      </div>
      <template #footer>
        <label v-if="scope === 'mine' && preview?.private && !preview.private.removed" class="mr-auto flex min-h-11 min-w-0 cursor-pointer items-center gap-3">
          <Toggle class="!min-h-0" :model-value="!preview.private.personal" :disabled="savingVisibility" :aria-label="t('pelicanTests.self.publish')" data-testid="self-visibility" @update:model-value="setPublic" />
          <span class="min-w-0">
            <span class="block text-sm font-medium">{{ t('pelicanTests.self.publish') }}</span>
            <span v-if="visibilityError" class="block text-xs text-red-600" role="alert">{{ t('pelicanTests.self.visibilityError') }}</span>
            <span v-else class="block text-xs text-gray-500 dark:text-gray-400">{{ t('pelicanTests.self.shareHint') }}</span>
          </span>
        </label>
        <button v-if="preview && scope !== 'admin' && !preview.private?.removed" type="button" class="btn btn-primary" @click="repeat(preview)">{{ t('pelicanTests.self.repeat') }}</button>
        <button type="button" class="btn btn-secondary" @click="preview = undefined">{{ t('common.close') }}</button>
      </template>
    </BaseDialog>
    <ConfirmDialog :show="!!removing" :title="t('pelicanShowcase.remove')" :message="t('pelicanTests.self.removeHint')" :confirm-text="t('pelicanShowcase.remove')" danger @cancel="removing = undefined" @confirm="remove" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getShowcaseItem, type PelicanShowcaseItem } from '@/api/pelicanShowcase'
import { pelicanSelf, SELF_PAGE_SIZE, type GroupedSelfWork, type SelfScope, type SelfSource, type SelfWork } from '@/api/pelicanSelf'
import Toggle from '@/components/common/Toggle.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { extractPelicanHtml } from '@/utils/pelicanHtml'
import { formatDateTimeToMinute } from '@/utils/format'
import { CARD_WIDTH, pelicanDurationLabel, type PelicanBody } from './pelicanShowcaseFormat'
import PelicanShowcaseCard from './PelicanShowcaseCard.vue'
import PelicanShowcaseGallery from './PelicanShowcaseGallery.vue'
import PelicanShowcasePreview from './PelicanShowcasePreview.vue'
import PelicanArtworkPreview from './PelicanArtworkPreview.vue'

const props = defineProps<{ scope: SelfScope; groups?: { id: number; name: string }[] }>()
const emit = defineEmits<{ repeat: [source: SelfSource] }>()
const { t } = useI18n()
const bodies = reactive<Record<number, PelicanBody>>({})
const filters = reactive({ group: '', model: '', question: '' })
const filterFields = ['group', 'model', 'question'] as const
type GalleryGroup = { id: number; name: string; platform: string; count: number; items: GroupedSelfWork[]; page: number; loading: boolean }
const gallery = ref<GalleryGroup[]>([])
const adminItems = ref<SelfWork[]>([])
const items = computed(() => props.scope === 'admin' ? adminItems.value : gallery.value.flatMap(g => g.items))
const page = ref(1)
const more = ref(false)
const loading = ref(false)
const error = ref('')
const preview = ref<SelfWork>()
const savingVisibility = ref(false)
const visibilityError = ref(false)
const removing = ref<SelfWork>()
const comparing = ref(false)
const previewTitle = computed(() => comparing.value ? t('pelicanTests.self.compare') : t('pelicanShowcase.previewTitle', {
  group: preview.value?.group_name, model: preview.value?.model_id || '—',
}))
const original = ref<{ item: PelicanShowcaseItem; group: string; html: string }>()
const originalError = ref(false)
let sequence = 0
let timer: ReturnType<typeof setTimeout>
let alive = true

function pending(w: SelfWork) {
  return w.private && (w.private.status === 'running' || (w.private.cost === null && Date.now() - Date.parse(w.generated_at) < 60000))
}

function scheduleRefresh() {
  clearTimeout(timer)
  if (items.value.some(pending)) timer = setTimeout(() => load(true), 3000)
}

async function load(poll = false): Promise<void> {
  clearTimeout(timer)
  const seq = ++sequence
  loading.value = true
  try {
    if (props.scope === 'admin') {
      const result = await pelicanSelf.list('admin', { ...filters, page: page.value })
      if (sequence !== seq) return
      adminItems.value = result.items
      more.value = result.has_more
    } else if (props.scope === 'mine' && poll && gallery.value.some(g => g.page > 1)) {
      // Keep expanded rows and their scroll positions while a batch finishes.
      const pages = new Set<number>()
      for (const group of gallery.value) {
        group.items.forEach((w, i) => { if (pending(w)) pages.add(1 + Math.floor(i / SELF_PAGE_SIZE)) })
      }
      const rows = await Promise.all([...pages].map(p => pelicanSelf.grouped('mine', undefined, p)))
      if (sequence !== seq) return
      const updated = new Map(rows.flat().map(w => [w.id, w]))
      for (const w of items.value.filter(pending)) {
        if (!updated.has(w.id)) return load()
        Object.assign(w, updated.get(w.id))
      }
    } else {
      const rows = await pelicanSelf.grouped(props.scope)
      if (sequence !== seq) return
      const groups = new Map<number, GalleryGroup>()
      for (const row of rows) {
        const group: GalleryGroup = groups.get(row.group_id) ?? {
          id: row.group_id, name: row.group_name, platform: row.platform, count: row.group_count, items: [], page: 1, loading: false,
        }
        group.items.push(row)
        groups.set(group.id, group)
      }
      gallery.value = Array.from(groups.values())
    }
    error.value = ''
    const kept = new Set(items.value.map(w => w.id))
    for (const id of Object.keys(bodies).map(Number)) {
      if (id !== preview.value?.id && !kept.has(id)) delete bodies[id]
    }
  } catch {
    if (sequence === seq) error.value = t('pelicanShowcase.loadError')
  } finally {
    if (sequence === seq) {
      loading.value = false
      scheduleRefresh()
    }
  }
}

async function loadMore(group: GalleryGroup) {
  if (props.scope === 'admin' || group.loading) return
  const seq = sequence
  group.loading = true
  try {
    const rows = await pelicanSelf.grouped(props.scope, group.id, group.page + 1)
    if (sequence !== seq) return
    const previous = new Set(group.items.map(w => w.id))
    const added = rows.filter(w => !previous.has(w.id))
    group.items.push(...added)
    group.count = rows[0]?.group_count ?? group.items.length
    group.page++
    scheduleRefresh()
    error.value = ''
    await nextTick()
    if (added.length) document.getElementById('self-work-' + added[0].id)?.scrollIntoView({ block: 'nearest', inline: 'start' })
  } catch {
    if (sequence === seq) error.value = t('pelicanShowcase.loadError')
  } finally { group.loading = false }
}

async function setPublic(value: boolean) {
  const work = preview.value
  if (props.scope !== 'mine' || !work?.private || work.private.removed || savingVisibility.value) return
  savingVisibility.value = true
  visibilityError.value = false
  try {
    await pelicanSelf.setPublic(work.id, value)
    work.private.personal = !value
    const current = items.value.find(item => item.id === work.id)
    if (current?.private) current.private.personal = !value
    if (loading.value) void load()
  } catch {
    if (preview.value === work) visibilityError.value = true
  } finally { savingVisibility.value = false }
}

async function fetchBody(work: SelfWork) {
  const id = work.id
  if (bodies[id] && bodies[id].status !== 'error') return
  bodies[id] = { status: 'loading', html: '' }
  try {
    const item = await pelicanSelf.item(props.scope, id)
    if (!alive || !bodies[id]) return
    const html = extractPelicanHtml(item.response_text ?? '')
    bodies[id] = { status: html ? 'ready' : 'invalid', html }
  } catch {
    if (bodies[id]) bodies[id] = { status: 'error', html: '' }
  }
}

function repeat(work: SelfWork) {
  preview.value = undefined
  emit('repeat', { item: work, kind: props.scope === 'mine' ? 'mine' : 'user', group: work.group_name })
}

async function open(work: SelfWork, compare = false) {
  preview.value = work
  visibilityError.value = false
  comparing.value = compare
  original.value = undefined
  originalError.value = false
  void fetchBody(work)
  const id = work.private?.source_id
  if (!compare || !id) return
  try {
    const station = work.private?.source_kind === 'station'
    const item = station ? await getShowcaseItem(id) : await pelicanSelf.item(work.private?.source_kind === 'mine' ? 'mine' : 'user', id)
    if (preview.value?.id !== work.id) return
    const group = 'group_name' in item ? String(item.group_name) : props.groups?.find(g => g.id === item.group_id)?.name || t('pelicanTests.self.station')
    original.value = { group, item, html: extractPelicanHtml(item.response_text ?? '') }
  } catch {
    if (preview.value?.id === work.id) originalError.value = true
  }
}

async function remove() {
  const work = removing.value
  removing.value = undefined
  if (!work) return
  try {
    await pelicanSelf.remove(work.id)
    await load()
  } catch { error.value = t('pelicanShowcase.removeFailed') }
}

watch(filters, () => {
  clearTimeout(timer)
  sequence++
  page.value = 1
  timer = setTimeout(load, 300)
})
onMounted(load)
onBeforeUnmount(() => { alive = false; sequence++; clearTimeout(timer) })
</script>
