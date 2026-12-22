<template>
  <AppLayout>
    <div class="space-y-6 pb-6">
      <div v-if="view?.self_test_enabled" class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200/80 pb-3 pt-3 dark:border-dark-700">
        <ConsoleTabs id="pelican" v-model="section" :label="t('pelicanShowcase.title')" :items="sections" />
        <button class="btn btn-primary inline-flex items-center gap-2" type="button" data-testid="self-start" @click="startTest()">
          <Icon name="plus" size="sm" />{{ t('pelicanTests.self.start') }}
        </button>
      </div>
      <PelicanSelfWorks
        v-if="view?.self_test_enabled && (section === 'user' || section === 'mine')"
        :id="'pelican-panel-' + section" :aria-labelledby="'pelican-tab-' + section" :key="section + refreshKey" role="tabpanel"
        :scope="section" :groups="groups" @repeat="startTest"
      />
      <div
        v-else
        class="space-y-6"
        :id="view?.self_test_enabled ? 'pelican-panel-station' : undefined"
        :role="view?.self_test_enabled ? 'tabpanel' : undefined"
        :aria-labelledby="view?.self_test_enabled ? 'pelican-tab-station' : undefined"
      >
      <!-- Notice on how to read imperfect drawings; only while there are results to look at. -->
      <p
        v-if="groups.length"
        role="note"
        class="mt-3 flex items-start gap-2 rounded-xl border border-sky-200 bg-sky-50 px-4 py-3 text-sm leading-relaxed text-sky-900 dark:border-sky-800/60 dark:bg-sky-950/30 dark:text-sky-100 md:mt-4"
        data-testid="showcase-notice"
      >
        <Icon name="infoCircle" size="sm" class="mt-0.5 flex-shrink-0 text-sky-500 dark:text-sky-400" />
        <span>{{ t('pelicanShowcase.notice') }}</span>
      </p>

      <PelicanShowcaseGallery :groups="groups" :loading="loading" @refresh="load">
        <template #tools>
          <template v-if="view?.enabled && groups.length">
            <span class="inline-flex items-center rounded-full bg-gray-100 px-2.5 py-1 text-xs text-gray-600 dark:bg-dark-800 dark:text-gray-300" data-testid="showcase-keep-rule">
              {{ t('pelicanShowcase.keepRule', { count: view.max_items }) }}
            </span>
            <span
              v-if="view.retention_days > 0"
              class="inline-flex items-center rounded-full bg-gray-100 px-2.5 py-1 text-xs text-gray-600 dark:bg-dark-800 dark:text-gray-300"
              data-testid="showcase-retention-rule"
            >
              {{ t('pelicanShowcase.retentionRule', { days: view.retention_days }) }}
            </span>
          </template>
          <button
            v-if="view?.enabled"
            type="button"
            class="inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-700 dark:hover:text-white"
            data-testid="showcase-api-open"
            @click="showApiDialog = true"
          >
            <Icon name="terminal" size="sm" />{{ t('pelicanShowcase.api.title') }}
          </button>
        </template>
        <template #state>
          <!-- First load -->
          <div v-if="loading && !view" class="space-y-6">
            <div v-for="row in 2" :key="row" class="flex gap-5 overflow-hidden">
              <div
                v-for="i in 5"
                :key="i"
                class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white/70 dark:border-dark-700/70 dark:bg-dark-800/60"
                :class="CARD_WIDTH"
              >
                <div class="aspect-[4/3] animate-pulse bg-gray-100 dark:bg-dark-900/40" />
                <div class="space-y-2 p-4">
                  <div class="h-4 w-2/3 animate-pulse rounded bg-gray-200 dark:bg-dark-700" />
                  <div class="h-3 w-1/3 animate-pulse rounded bg-gray-100 dark:bg-dark-700/60" />
                </div>
              </div>
            </div>
          </div>

          <EmptyState
            v-else-if="view && !view.enabled"
            :title="t('pelicanShowcase.disabled.title')"
            :description="t('pelicanShowcase.disabled.description')"
            data-testid="showcase-disabled"
          />
          <EmptyState
            v-else-if="view && !groups.length"
            :title="t('pelicanShowcase.empty.title')"
            :description="t('pelicanShowcase.empty.description')"
            data-testid="showcase-empty"
          />
        </template>
        <template #default="{ group }">
          <PelicanShowcaseCard
            v-for="item in group.items"
            :key="item.id"
            :class="CARD_WIDTH"
            :item="item"
            :group-name="group.name"
            :body="bodies[item.id]"
            :repeatable="view?.self_test_enabled"
            @visible="requestBody(item.id)"
            @open="openPreview(group, item)"
            @repeat="stationTest(group, item)"
          />
        </template>
      </PelicanShowcaseGallery>
      </div>
    </div>

    <PelicanSelfDialog v-if="dialog" :source="source" :retention-days="view?.retention_days" @close="dialog = false" @submitted="submitted" />
    <PelicanShowcaseApiDialog
      :show="showApiDialog"
      :enabled="view?.enabled === true && view.api_enabled === true"
      :item-id="apiItemId"
      @close="showApiDialog = false"
    />

    <BaseDialog
      :show="preview !== null"
      :title="previewTitle"
      width="full"
      content-class="h-[90dvh]"
      body-class="flex min-h-0 flex-col !overflow-hidden"
      close-on-click-outside
      @close="closePreview"
    >
      <PelicanShowcasePreview v-if="preview" :item="preview.item" :group-name="preview.group.name"
        :platform="preview.group.platform" :body="bodies[preview.item.id]" :title="previewTitle" />
      <template #footer>
        <div class="flex w-full items-center justify-between gap-3">
          <button
            v-if="isAdmin"
            type="button"
            class="btn btn-danger"
            :disabled="removing"
            data-testid="showcase-remove"
            @click="confirmingRemove = true"
          >
            {{ t('pelicanShowcase.remove') }}
          </button>
          <span v-else />
          <button v-if="view?.self_test_enabled && preview" type="button" class="btn btn-primary ml-auto" @click="stationTest(preview.group, preview.item)">{{ t('pelicanTests.self.repeat') }}</button>
          <button type="button" class="btn btn-secondary" @click="closePreview">{{ t('common.close') }}</button>
        </div>
      </template>
    </BaseDialog>

    <ConfirmDialog
      :show="confirmingRemove"
      :title="t('pelicanShowcase.remove')"
      :message="t('pelicanShowcase.removeConfirm')"
      :confirm-text="t('pelicanShowcase.remove')"
      danger
      @confirm="removeItem"
      @cancel="confirmingRemove = false"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SelfSource } from '@/api/pelicanSelf'
import ConsoleTabs from '@/components/common/ConsoleTabs.vue'
import PelicanSelfDialog from '@/components/user/pelican/PelicanSelfDialog.vue'
import PelicanSelfWorks from '@/components/user/pelican/PelicanSelfWorks.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Icon from '@/components/icons/Icon.vue'
import PelicanShowcaseApiDialog from '@/components/user/pelican/PelicanShowcaseApiDialog.vue'
import PelicanShowcaseCard from '@/components/user/pelican/PelicanShowcaseCard.vue'
import PelicanShowcaseGallery from '@/components/user/pelican/PelicanShowcaseGallery.vue'
import PelicanShowcasePreview from '@/components/user/pelican/PelicanShowcasePreview.vue'
import { CARD_WIDTH, type PelicanBody } from '@/components/user/pelican/pelicanShowcaseFormat'
import {
  getShowcase,
  getShowcaseItem,
  removeShowcaseItem,
  type PelicanShowcaseGroup,
  type PelicanShowcaseItem,
  type PelicanShowcaseView,
} from '@/api/pelicanShowcase'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { extractApiErrorMessage } from '@/utils/apiError'
import { extractPelicanHtml } from '@/utils/pelicanHtml'

const MAX_CONCURRENT_BODIES = 4

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const isAdmin = computed(() => authStore.isAdmin)

const view = ref<PelicanShowcaseView | null>(null)
const section = ref('station')
const sections = computed(() => ['station', 'user', 'mine'].map(key => ({ key, label: t('pelicanTests.self.' + key) })))
const source = ref<SelfSource>()
const dialog = ref(false)
const refreshKey = ref(0)

function startTest(origin?: SelfSource) {
  source.value = origin
  dialog.value = true
}
function stationTest(group: PelicanShowcaseGroup, item: PelicanShowcaseItem) {
  closePreview()
  startTest({ kind: 'station', group: group.name, item })
}
function submitted() {
  dialog.value = false
  section.value = 'mine'
  refreshKey.value++
  appStore.showSuccess(t('pelicanTests.self.submitted'))
}

const loading = ref(false)
const bodies = reactive<Record<number, PelicanBody>>({})
const preview = ref<{ group: PelicanShowcaseGroup; item: PelicanShowcaseItem } | null>(null)
const confirmingRemove = ref(false)
const removing = ref(false)
const showApiDialog = ref(false)

let alive = true
let loadController: AbortController | null = null
const bodyQueue: number[] = []
let bodiesInFlight = 0

const groups = computed(() => (view.value?.enabled ? view.value.groups : []))
const apiItemId = computed(() => groups.value.find((group) => group.items.length)?.items[0]?.id)
const previewTitle = computed(() =>
  preview.value
    ? t('pelicanShowcase.previewTitle', { group: preview.value.group.name, model: preview.value.item.model_id || '—' })
    : ''
)

function requestBody(id: number) {
  if (bodies[id]) return
  bodies[id] = { status: 'loading', html: '' }
  bodyQueue.push(id)
  pumpBodies()
}

function pumpBodies() {
  while (alive && bodiesInFlight < MAX_CONCURRENT_BODIES && bodyQueue.length) {
    const id = bodyQueue.shift()!
    bodiesInFlight++
    getShowcaseItem(id)
      .then((item) => {
        const html = extractPelicanHtml(item.response_text || '')
        if (alive) bodies[id] = html ? { status: 'ready', html } : { status: 'invalid', html: '' }
      })
      .catch(() => {
        if (alive) bodies[id] = { status: 'error', html: '' }
      })
      .finally(() => {
        bodiesInFlight--
        pumpBodies()
      })
  }
}

async function load() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  try {
    const next = await getShowcase({ signal: controller.signal })
    if (!alive || controller.signal.aborted) return
    // Keep loaded HTML of items still shown. Failed ones are fetched again right away:
    // their cards were on screen already and will not report visibility a second time.
    const kept = new Set(next.groups.flatMap((group) => group.items.map((item) => item.id)))
    const retry: number[] = []
    for (const key of Object.keys(bodies)) {
      const id = Number(key)
      if (kept.has(id) && bodies[id].status === 'error') retry.push(id)
      if (!kept.has(id) || bodies[id].status === 'error') delete bodies[id]
    }
    view.value = next
    retry.forEach(requestBody)
  } catch (err: unknown) {
    const e = err as { name?: string; code?: string }
    if (e?.name === 'AbortError' || e?.code === 'ERR_CANCELED') return
    appStore.showError(extractApiErrorMessage(err, t('pelicanShowcase.loadError')))
  } finally {
    if (loadController === controller) {
      loading.value = false
      loadController = null
    }
  }
}

function openPreview(group: PelicanShowcaseGroup, item: PelicanShowcaseItem) {
  preview.value = { group, item }
  requestBody(item.id)
}

function closePreview() {
  preview.value = null
  confirmingRemove.value = false
}

async function removeItem() {
  const target = preview.value
  confirmingRemove.value = false
  if (!target || removing.value) return
  removing.value = true
  try {
    await removeShowcaseItem(target.item.id)
    target.group.items = target.group.items.filter((item) => item.id !== target.item.id)
    delete bodies[target.item.id]
    closePreview()
    appStore.showSuccess(t('pelicanShowcase.removed'))
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('pelicanShowcase.removeFailed')))
  } finally {
    removing.value = false
  }
}

onMounted(load)
onBeforeUnmount(() => {
  alive = false
  loadController?.abort()
})
</script>
