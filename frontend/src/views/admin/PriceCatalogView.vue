<template>
  <AppLayout>
    <main class="space-y-4">
      <header class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <div class="flex items-center gap-2">
            <h1 class="text-2xl font-semibold">{{ p('title') }}</h1>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.pricingWorkbench" :user-id="auth.user?.id" />
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ p('desc') }}</p>
        </div>
        <button class="btn btn-primary" :disabled="busy || !catalog" aria-haspopup="dialog" @click="openEdit()">
          <Icon name="plus" size="sm" class="mr-1.5" />{{ p('add') }}
        </button>
      </header>
      <p v-if="error && !dialog" role="alert" class="alert-error">{{ error }}</p>
      <p v-if="message" role="status" class="text-sm text-emerald-700 dark:text-emerald-300">{{ message }}</p>
      <div class="grid gap-3 xl:grid-cols-[minmax(0,0.85fr)_minmax(0,1.15fr)]">
        <div class="card p-4">
          <BillingSettlementPanel :settings="settlement" :user-id="auth.user?.id"
            @loaded="settlement = $event" @saved="settlementSaved" />
        </div>
        <section v-if="catalog" class="card p-4" :aria-label="p('source')">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div class="flex min-w-0 flex-1 items-center gap-3">
              <div class="hidden size-9 shrink-0 place-items-center rounded-lg bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-200 sm:grid">
                <Icon name="refresh" size="md" />
              </div>
              <div class="min-w-0">
                <h2 class="text-sm font-semibold text-gray-950 dark:text-white">{{ p('source') }}</h2>
                <p class="truncate text-xs text-gray-500 dark:text-dark-300" :title="catalog.status.url">
                  {{ activeSourceName }}<span v-if="catalog.status.url"> · {{ catalog.status.url }}</span>
                </p>
              </div>
            </div>
            <div class="flex flex-wrap gap-2">
              <button class="btn btn-secondary max-sm:grow" :disabled="busy" aria-haspopup="dialog" @click="openSource">{{ p('choose') }}</button>
              <button class="btn btn-secondary max-sm:grow" :disabled="busy || !catalog.status.url" @click="checkSource">{{ busy ? p('ongoing') : p('check') }}</button>
            </div>
          </div>
          <details class="mt-2 text-xs text-gray-500 dark:text-dark-300">
            <summary class="cursor-pointer hover:text-primary-700 dark:hover:text-primary-300">{{ p('workbench.syncDetails') }}</summary>
            <dl class="mt-4 grid grid-cols-2 gap-3 border-t pt-3 text-sm dark:border-dark-700 lg:grid-cols-4">
              <div>
                <dt>{{ p('version') }}</dt>
                <dd class="font-mono" :title="catalog.status.hash">
                  {{ catalog.status.hash.slice(0, 12) || '—' }}
                </dd>
              </div>
              <div>
                <dt>{{ p('checked') }}</dt>
                <dd>{{ date(catalog.status.checked_at) }}</dd>
              </div>
              <div>
                <dt>{{ p('applied') }}</dt>
                <dd>{{ date(catalog.status.applied_at) }}</dd>
              </div>
              <div>
                <dt>{{ p('interval') }}</dt>
                <dd>
                  {{
                    !catalog.managed
                      ? p('legacy')
                      : catalog.status.minutes
                        ? t('priceCatalog.minutes', { n: catalog.status.minutes })
                        : p('off')
                  }}
                </dd>
              </div>
            </dl>
            <p
              v-if="catalog.status.result"
              class="mt-3 text-sm"
              :class="!catalog.status.result.startsWith('OK') && 'text-red-600'"
            >
              {{ checkResult }}
            </p>
          </details>
        </section>
      </div>
      <div class="flex flex-wrap items-center gap-2 border-b dark:border-dark-700">
        <button
          v-for="key in tabs"
          :key="key"
          class="border-b-2 px-3 py-2.5 text-sm font-medium"
          :class="
            tab === key ? 'border-primary-500 text-primary-600 dark:text-primary-400' : 'border-transparent'
          "
          :data-testid="key + '-tab'" :aria-pressed="tab === key"
          @click="tab = key"
        >
          {{ p(key === 'benchmarks' ? 'workbench.benchmarks' : key) }}
          <span v-if="key !== 'benchmarks'" class="ml-1 tabular-nums text-gray-500">{{
            key === 'catalog' ? catalog?.rows.length : catalog?.changes.length
          }}</span>
        </button>
        <button class="btn btn-ghost ml-auto text-sm" :disabled="busy" @click="refresh">
          {{ p('reload') }}
        </button>
      </div>
      <div v-if="catalog" v-show="tab === 'catalog'">
        <PriceCatalogModels :rows="catalog.rows" :revision="catalog.status.revision" :busy="busy"
          :settlement="settlement" :user-id="auth.user?.id" :apply-batch="applyBatch" @edit="openEdit" />
      </div>
      <div v-if="!catalog && busy" class="card space-y-4 p-5" role="status" :aria-label="p('workbench.loadingCatalog')">
        <div v-for="row in 4" :key="row" class="h-8 animate-pulse rounded-lg bg-gray-100 dark:bg-dark-800" />
      </div>
      <section v-if="catalog && tab === 'diff'" class="space-y-3">
        <div v-if="!catalog.status.pending_hash" class="card p-8 text-center">
          <h2 class="font-medium">{{ p('noPreview') }}</h2>
          <p class="mt-1 text-sm text-gray-500">{{ p('checkFirst') }}</p>
        </div>
        <template v-else
          ><div class="flex flex-wrap items-center gap-3">
            <div class="flex-1">
              <p class="text-sm">{{ p('reviewHint') }}</p>
              <p class="mt-1 text-xs text-gray-500">{{ p(catalog.status.url === openRouterURL ? 'openRouterHint' : 'previewHint') }}</p>
              <p v-for="r in catalog.reference_sources" :key="r.url" class="text-xs text-gray-500">
                {{ referenceName(r.url) }} · {{ r.error || r.hash?.slice(0, 12) }}
              </p>
              <code class="text-xs text-gray-500">{{ catalog.status.pending_hash.slice(0, 12) }}</code>
            </div>
            <button
              class="btn btn-primary"
              :disabled="busy || selections.size === 0"
              data-testid="apply-prices"
              @click="applyPreview"
            >
              {{ p('apply') }} · {{ selections.size }}
            </button>
          </div>
          <div class="flex flex-wrap gap-2">
            <button
              v-for="kind in kinds"
              :key="kind"
              class="btn btn-secondary text-xs"
              :aria-pressed="kind === diffFilter"
              :class="kind === diffFilter && 'ring-2 ring-primary-500'"
              @click="diffFilter = kind"
            >
              {{ p(kind || 'allChanges') }} · {{ count(kind) }}
            </button>
          </div>
          <div class="flex flex-wrap gap-2">
            <button
              class="btn btn-secondary text-xs"
              :disabled="!visibleDiff.length || busy"
              @click="selectPagePrimary"
            >
              {{ p('selectPage') }}</button
            ><button v-if="selections.size" class="link" :disabled="busy" @click="selections.clear()">
              {{ p('clearQuotes') }}
            </button>
          </div>
          <div class="card divide-y dark:divide-dark-700">
            <article v-for="d in visibleDiff" :key="d.model" :data-model="d.model" class="p-3">
              <div class="flex flex-wrap items-center gap-2">
                <span class="chip" :class="tone(d.kind)">{{ p(d.kind) }}</span
                ><strong class="break-all font-mono text-sm">{{ d.model }}</strong
                ><span
                  class="chip"
                  :class="
                    d.verification === 'matched'
                      ? 'bg-emerald-100 text-emerald-800'
                      : 'bg-amber-100 text-amber-800'
                  "
                  >{{ p(d.verification) }}</span
                ><span v-if="d.conflict" class="chip bg-amber-100 text-amber-800">{{ p('conflict') }}</span>
                <label class="ml-auto flex items-center gap-2 text-xs"
                  >{{ p('selectPrice') }}
                  <select
                    class="input w-auto"
                    :value="selections.get(d.model) ?? ''"
                    @change="chooseQuote(d.model, ($event.target as HTMLSelectElement).value)"
                  >
                    <option value="">{{ p('skipRow') }}</option>
                    <option value="primary">
                      {{ d.kind === 'removed' ? p('withdrawPrice') : p(catalog.status.url === openRouterURL ? 'openRouter' : 'primaryQuote') }}
                    </option>
                    <option
                      v-for="e in (d.evidence ?? []).filter((item) => item.price)"
                      :key="e.url"
                      :value="e.url"
                    >
                      {{ referenceName(e.url) }}
                    </option>
                  </select>
                </label>
              </div>
              <div class="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs">
                <span v-for="k in changedRates(d)" :key="k"
                  >{{ p(k) }} <span class="text-gray-500">{{ amount(d.before, k) }}</span> →
                  <b>{{ amount(chosenCard(d), k) }}</b></span
                >
              </div>
              <details class="mt-2 text-xs">
                <summary class="cursor-pointer text-gray-500">{{ p('detail') }}</summary>
                <table class="mt-2 w-full">
                  <thead>
                    <tr>
                      <th></th>
                      <th>{{ p('before') }}</th>
                      <th>{{ p('after') }}</th>
                      <th v-for="e in d.evidence" :key="e.url">
                        {{ referenceName(e.url) }} · {{ p(e.status) }}
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="field in sourceFields(d)" :key="field">
                      <td class="break-all font-mono">{{ field }}</td>
                      <td>{{ d.before?.[field] ?? '—' }}</td>
                      <td>{{ d.after?.[field] ?? '—' }}</td>
                      <td v-for="e in d.evidence" :key="e.url">{{ e.price?.[field] ?? '—' }}</td>
                    </tr>
                  </tbody>
                </table>
              </details>
            </article>
            <p v-if="!filteredDiff.length" class="p-5 text-center text-sm text-gray-500">
              {{ p('noChanges') }}
            </p>
          </div>
        </template>
      </section>
      <footer v-if="tab === 'diff' && pageCount > 1" class="flex items-center justify-end gap-3 text-sm">
        <button class="btn btn-secondary" :disabled="page <= 1" @click="page--">{{ p('prev') }}</button
        ><span>{{ t('priceCatalog.page', { page, total: pageCount }) }}</span
        ><button class="btn btn-secondary" :disabled="page >= pageCount" @click="page++">
          {{ p('next') }}
        </button>
      </footer>
      <BenchmarkSyncCard v-if="catalog && tab === 'benchmarks'" @updated="refresh" />
    </main>
    <BaseDialog :show="dialog === 'source'" :title="p('choose')" width="extra-wide" @close="close">
      <div class="space-y-4">
        <input
          v-model="sourceSearch"
          type="search"
          class="input"
          :aria-label="p('searchSource')"
          :placeholder="p('searchSource')"
        />
        <div class="overflow-x-auto rounded-lg border dark:border-dark-700">
          <table class="w-full text-sm">
            <thead>
              <tr>
                <th>{{ p('preset') }}</th>
                <th>{{ p('endpoint') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="entry in shownSources"
                :key="entry.key"
                :class="sourceKey === entry.key && 'bg-primary-50 dark:bg-primary-950/40'"
              >
                <td><div class="flex items-center gap-2">
                  <label class="flex cursor-pointer items-center gap-2"
                    ><input v-model="sourceKey" type="radio" name="catalog-source" :value="entry.key" />{{
                      p(entry.key)
                    }}</label
                  >
                  <NewFeatureBadge v-if="entry.key === 'openRouter'" :notice-id="NEW_FEATURE_NOTICES.openRouterPriceSource" :user-id="auth.user?.id" />
                </div></td>
                <td class="break-all text-xs text-gray-500">{{ entry.url || p('customHint') }}</td>
              </tr>
              <tr v-if="!shownSources.length">
                <td colspan="2">{{ p('emptySource') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <label v-if="sourceKey === 'custom'" class="block text-sm"
          >{{ p('endpoint')
          }}<input v-model.trim="customURL" class="input mt-1" type="url" placeholder="https://…/prices.json"
        /></label>
        <label class="flex flex-wrap items-center gap-3 text-sm"
          >{{ p('interval')
          }}<select v-model.number="minutes" class="input w-auto">
            <option :value="0">{{ p('off') }}</option>
            <option v-for="n in intervals" :key="n" :value="n">{{ t('priceCatalog.minutes', { n }) }}</option>
          </select></label
        >
        <p class="text-sm text-gray-500">{{ p('selectHint') }}</p>
        <p v-if="sourceKey === 'openRouter'" class="text-sm text-gray-500">{{ p('openRouterHint') }}</p>
        <p class="text-sm text-gray-500">{{ p('referenceHint') }}</p>
        <p v-if="error" role="alert" class="alert-error">{{ error }}</p>
      </div>
      <template #footer
        ><button class="btn btn-secondary" :disabled="busy" @click="close">{{ p('cancel') }}</button
        ><button class="btn btn-primary" :disabled="busy || !selectedURL" @click="saveSource">
          {{ p('save') }}
        </button></template
      >
    </BaseDialog>
    <PriceCatalogEditor
      v-if="dialog === 'edit'" :key="revision + ':' + (editing?.model ?? '')" :row="editing" :rows="catalog?.rows" :error="error" :busy="busy"
      :settlement="settlement" :initial-section="editingSection" :carry="carry" :stale="stale" @recover="openEdit"
      @save="saveModel" @reset="resetModel" @close="close"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import type { Carry, EditorSection } from '@/components/admin/priceCatalogEditor/catalogDraftRecovery'
import PriceCatalogEditor from '@/components/admin/PriceCatalogEditor.vue'
import BenchmarkSyncCard from '@/components/admin/BenchmarkSyncCard.vue'
import BillingSettlementPanel from '@/components/admin/priceCatalogWorkbench/BillingSettlementPanel.vue'
import PriceCatalogModels from '@/components/admin/priceCatalogWorkbench/PriceCatalogModels.vue'
import { modelCurrency, rateFields as fields, rates, runPriceBatch, type BatchPriceAction } from '@/components/admin/priceCatalogWorkbench/catalogWorkspace'
import type { SettlementSettings } from '@/api/admin/settlementSettings'
import { priceErrorText } from '@/components/admin/priceRules/priceErrors'
import {
  priceCatalogAPI as api,
  type PriceCatalog,
  type PriceCard,
  type PriceRow,
  type CatalogChange,
  type PriceEdit,
  type PriceProfileEdit,
} from '@/api/admin/priceCatalog'

const { t, locale } = useI18n()
const p = (k: string) => t('priceCatalog.' + k)
const auth = useAuthStore()
const catalog = ref<PriceCatalog | null>(null)
const error = ref(''),
  message = ref(''),
  busy = ref(false)
const settlement = ref<SettlementSettings>()
const tabs = ['catalog', 'diff', 'benchmarks'] as const
const tab = ref<(typeof tabs)[number]>('catalog')
const diffFilter = ref('')
const page = ref(1)
const kinds = ['', 'added', 'changed', 'removed', 'conflict', 'different', 'unverified']
const matches = (d: CatalogChange, k: string) =>
  !k || (k === 'conflict' ? d.conflict : d.kind === k || d.verification === k)
const count = (k: string) => catalog.value?.changes.filter((d) => matches(d, k)).length ?? 0
const filteredDiff = computed(() =>
  (catalog.value?.changes ?? []).filter((d) => matches(d, diffFilter.value)),
)
const pageCount = computed(() => Math.max(1, Math.ceil(filteredDiff.value.length / 40)))
const visibleDiff = computed(() => filteredDiff.value.slice((page.value - 1) * 40, page.value * 40))
watch([tab, diffFilter], () => { page.value = 1 })
watch(pageCount, (n) => {
  page.value = Math.min(page.value, n)
})
const amount = (card: PriceCard | null, k: keyof typeof fields) =>
  card ? modelCurrency(card) + ' ' + (card[fields[k]] * 1e6).toLocaleString(locale.value, { maximumSignificantDigits: 12 }) : '—'
const changedRates = (d: CatalogChange) =>
  rates.filter((k) => d.before?.[fields[k]] !== chosenCard(d)?.[fields[k]])
const sameField = (left: unknown, right: unknown) =>
  typeof left === 'object' || typeof right === 'object' ? JSON.stringify(left) === JSON.stringify(right) : left === right
const diffFields = (d: CatalogChange) =>
  Array.from(new Set([...Object.keys(d.before ?? {}), ...Object.keys(d.after ?? {})]))
    .filter((k) => !sameField(d.before?.[k], d.after?.[k]))
    .sort()
const date = (v: string | null) => (v ? new Date(v).toLocaleString(locale.value) : p('never'))
const tones: Record<string, string> = {
  manual: 'bg-amber-100 text-amber-800',
  synced: 'bg-blue-100 text-blue-800',
  added: 'bg-emerald-100 text-emerald-800',
  removed: 'bg-red-100 text-red-800',
}
const tone = (k: string) => tones[k] ?? 'bg-gray-100 text-gray-700'
const checkResult = computed(() => {
  const result = catalog.value?.status.result ?? ''
  const m = result.match(/^OK · ([0-9]+) models · ([0-9]+) unsupported$/)
  return m ? t('priceCatalog.resultOK', { count: m[1], skipped: m[2] }) : p('syncError') + ' ' + result
})
const dialog = ref<'' | 'source' | 'edit'>(''),
  editing = ref<PriceRow | null>(null)
const editingSection = ref<EditorSection>(), carry = shallowRef<Carry>()
watch(dialog, value => { if (!value) carry.value = undefined })
const revision = ref(0)
const stale = computed(() => revision.value !== catalog.value?.status.revision)
const selections = ref(new Map<string, string>())
function chooseQuote(model: string, source: string) {
  if (source) selections.value.set(model, source)
  else selections.value.delete(model)
}
function selectPagePrimary() {
  for (const d of visibleDiff.value) selections.value.set(d.model, 'primary')
}
function chosenCard(d: CatalogChange) {
  const source = selections.value.get(d.model)
  if (!source || source === 'primary') return d.after
  return d.evidence.find((e) => e.url === source)?.price ?? null
}
const referenceName = (url: string) => (url === 'https://models.dev/api.json' ? 'models.dev' : 'LiteLLM')
const sourceFields = (d: CatalogChange) =>
  [
    ...new Set([
      ...diffFields(d),
      ...(d.evidence ?? []).flatMap((e) =>
        Object.keys(e.price ?? {}).filter((k) => !sameField(e.price?.[k], d.after?.[k])),
      ),
    ]),
  ].sort()
const sourceKey = ref('newSource'),
  sourceSearch = ref(''),
  customURL = ref(''),
  minutes = ref(60)
const openRouterURL = 'https://openrouter.ai/api/v1/models'
const sources = computed(() => {
  const presets = [
    {
      key: 'newSource',
      url: 'https://raw.githubusercontent.com/ranxi2001/sub2api/production/docs/pricing/new-models.json',
    },
    { key: 'base', url: 'https://basellm.github.io/llm-metadata/api/newapi/ratio_config-v1-base.json' },
    { key: 'modelsDev', url: 'https://models.dev/api.json' },
    { key: 'openRouter', url: openRouterURL },
  ]
  const legacy = catalog.value?.status.url
  if (legacy && !catalog.value?.managed && !presets.some((s) => s.url === legacy))
    presets.push({ key: 'sourceConfig', url: legacy })
  return [...presets, { key: 'custom', url: '' }]
})
const shownSources = computed(() =>
  sources.value.filter((s) =>
    (p(s.key) + ' ' + s.url).toLowerCase().includes(sourceSearch.value.trim().toLowerCase()),
  ),
)
const selectedURL = computed(() =>
  sourceKey.value === 'custom'
    ? customURL.value
    : (sources.value.find((s) => s.key === sourceKey.value)?.url ?? ''),
)
const activeSourceName = computed(() => {
  const url = catalog.value?.status.url
  return url ? p(sources.value.find((s) => s.url === url)?.key ?? 'custom') : p('disabled')
})
const intervals = computed(() =>
  [...new Set([15, 60, 360, 1440, minutes.value])].filter((n) => n > 0).sort((a, b) => a - b),
)
function close() {
  if (!busy.value) {
    dialog.value = ''
    error.value = ''
  }
}
function openSource() {
  if (!catalog.value) return
  error.value = message.value = ''
  sourceSearch.value = ''
  const st = catalog.value.status
  revision.value = st.revision
  customURL.value = st.url
  sourceKey.value = catalog.value.managed
    ? (sources.value.find((s) => s.url === st.url)?.key ?? 'custom')
    : 'newSource'
  minutes.value = catalog.value.managed ? st.minutes : 60
  dialog.value = 'source'
}
function openEdit(row?: PriceRow, section?: EditorSection, draft?: Carry) {
  if (!catalog.value) return
  error.value = message.value = ''
  revision.value = catalog.value.status.revision
  editing.value = row ?? null
  editingSection.value = section
  carry.value = draft
  dialog.value = 'edit'
}
function failure(e: unknown) {
  return priceErrorText(e, t)
}
function settlementSaved() {
  message.value = p('workbench.settlementSaved')
  void useAppStore().fetchPublicSettings(true)
}
async function load() {
  const next = await api.get()
  if (next.status.revision !== catalog.value?.status.revision) {
    selections.value.clear()
  }
  catalog.value = next
}
async function refresh() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await load()
  } catch (e) {
    error.value = failure(e)
  } finally {
    busy.value = false
  }
}
async function mutate(action: () => Promise<unknown>, success: string) {
  if (busy.value || (dialog.value === 'edit' && stale.value)) return
  busy.value = true
  error.value = message.value = ''
  try {
    await action()
    dialog.value = ''
    await load()
    message.value = success
  } catch (e) {
    error.value = failure(e)
    try {
      await load()
      if (dialog.value === 'source' && stale.value) dialog.value = ''
    } catch {
      /* Keep the original action error. */
    }
  } finally {
    busy.value = false
  }
}
async function applyBatch(batch: BatchPriceAction) {
  busy.value = true
  error.value = message.value = ''
  try {
    const outcome = await runPriceBatch(api, batch)
    try {
      await load()
    } catch (cause) {
      error.value = failure(cause)
    }
    return outcome
  } finally {
    busy.value = false
  }
}
const saveSource = () =>
  mutate(() => api.configure(revision.value, selectedURL.value, minutes.value), p('saved'))
const saveModel = (payload: PriceEdit | PriceProfileEdit) =>
  mutate(() => api.edit(revision.value, payload), p('saved'))
const resetModel = () => {
  const model = editing.value?.model
  if (model) return mutate(() => api.reset(revision.value, model), p('saved'))
}
const checkSource = async () => {
  if (!catalog.value) return
  const rev = catalog.value.status.revision
  await mutate(() => api.check(rev), '')
  if (!error.value) tab.value = 'diff'
}
const applyPreview = () => {
  const st = catalog.value?.status
  if (st)
    return mutate(
      () => api.apply(st.revision, st.pending_hash, Object.fromEntries(selections.value)),
      p('done'),
    )
}
onMounted(refresh)
</script>

<style scoped>
th,
td {
  @apply px-3 py-2.5 text-left;
}
th {
  @apply bg-gray-50 text-xs font-medium text-gray-500 dark:bg-dark-800 dark:text-dark-300;
}
tbody tr + tr {
  @apply border-t border-gray-100 dark:border-dark-700;
}
dt {
  @apply mb-1 text-xs text-gray-500;
}
.numeric {
  @apply text-right tabular-nums;
}
.chip {
  @apply inline-block whitespace-nowrap rounded-md px-2 py-0.5 text-xs font-medium;
}
.link {
  @apply whitespace-nowrap text-sm font-medium text-primary-600 hover:underline dark:text-primary-400;
}
.alert-error {
  @apply rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950 dark:text-red-200;
}
</style>
