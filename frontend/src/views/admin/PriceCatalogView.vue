<template>
  <AppLayout>
    <main class="space-y-5">
      <header class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <div class="flex items-center gap-2">
            <h1 class="text-2xl font-semibold">{{ p('title') }}</h1>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.globalPriceCatalog" :user-id="auth.user?.id" />
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ p('desc') }}</p>
        </div>
        <button class="btn btn-primary" :disabled="busy || !catalog" aria-haspopup="dialog" @click="openEdit()">
          {{ p('add') }}
        </button>
      </header>
      <p v-if="error && !dialog" role="alert" class="alert-error">{{ error }}</p>
      <p v-if="message" role="status" class="text-sm text-emerald-700 dark:text-emerald-300">{{ message }}</p>
      <section v-if="catalog" class="card p-4" :aria-label="p('source')">
        <div class="grid items-center gap-4 lg:grid-cols-[minmax(0,1fr)_auto]">
          <div class="min-w-0">
            <h2 class="text-xs text-gray-500 dark:text-dark-300">{{ p('source') }}</h2>
            <strong class="font-semibold">{{ activeSourceName }}</strong>
            <p v-if="catalog.status.url" class="break-all text-xs text-gray-500 dark:text-dark-300">{{ catalog.status.url }}</p>
          </div>
          <div class="flex flex-wrap gap-2">
            <button class="btn btn-secondary max-sm:grow" :disabled="busy" aria-haspopup="dialog" @click="openSource">{{ p('choose') }}</button>
            <button class="btn btn-secondary max-sm:grow" :disabled="busy || !catalog.status.url" @click="checkSource">
              {{ busy ? p('ongoing') : p('check') }}
            </button>
          </div>
        </div>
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
      </section>
      <BenchmarkSyncCard v-if="catalog" @updated="refresh" />
      <div class="flex flex-wrap items-center gap-2 border-b dark:border-dark-700">
        <button
          v-for="key in tabs"
          :key="key"
          class="border-b-2 px-3 py-2.5 text-sm font-medium"
          :class="
            tab === key ? 'border-primary-500 text-primary-600 dark:text-primary-400' : 'border-transparent'
          "
          :data-testid="key + '-tab'"
          @click="tab = key"
        >
          {{ p(key) }}
          <span class="ml-1 tabular-nums text-gray-500">{{
            key === 'catalog' ? catalog?.rows.length : catalog?.changes.length
          }}</span>
        </button>
        <button class="btn btn-ghost ml-auto text-sm" :disabled="busy" @click="refresh">
          {{ p('reload') }}
        </button>
      </div>
      <section v-if="catalog && tab === 'catalog'" class="space-y-3">
        <div class="flex flex-wrap items-center gap-2">
          <input
            v-model="search"
            type="search"
            class="input max-w-sm"
            :placeholder="p('search')"
            :aria-label="p('search')"
          /><select v-model="sourceFilter" class="input w-auto" :aria-label="p('source')">
            <option value="">{{ p('all') }}</option>
            <option v-for="key in sourceTypes" :key="key" :value="key">{{ p(key) }}</option></select
          >
          <div v-if="missingCount || missingOnly" class="flex items-center gap-2 text-sm">
            <label class="flex items-center gap-2">
              <input v-model="missingOnly" type="checkbox" data-testid="missing-facts" />{{ p('missingFacts') }}
              <span class="tabular-nums text-gray-500 dark:text-dark-300">{{ missingCount }}</span>
            </label>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.modelPlazaDetails" :user-id="auth.user?.id" />
          </div>
          <div class="ml-auto flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-300">
            <span>{{ p('profileAndPricing') }}</span>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.catalogProfiles" :user-id="auth.user?.id" />
            <span class="ml-2">{{ p('rules.feature') }}</span>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priceRules" :user-id="auth.user?.id" />
          </div>
        </div>
        <div class="card overflow-x-auto">
          <table class="w-full text-sm">
            <thead>
              <tr>
                <th>{{ p('model') }}</th>
                <th>{{ p('source') }}</th>
                <th v-for="k in rates" :key="k" class="numeric">
                  {{ p(k) }} <span class="block text-[11px] font-normal">{{ p('tokenUnit') }}</span>
                </th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in visibleRows" :key="row.model" :data-model="row.model" class="hover:bg-gray-50 dark:hover:bg-dark-700/30">
                <td>
                  <div class="min-w-44 max-w-sm [overflow-wrap:anywhere]">
                    <strong class="font-mono font-medium">{{ row.model }}</strong>
                    <div class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300">
                      <span v-if="row.profile?.display_name">{{ row.profile.display_name }}</span>
                      <span>{{ row.profile?.provider || row.litellm_provider }}</span>
                      <span v-if="row.profile?.status" class="rounded bg-gray-100 px-1.5 dark:bg-dark-700">{{ p(profileLabels[row.profile.status]) }}</span>
                      <span v-if="row.tariff?.mode === 'token'">{{ p('tokenMode') }}</span>
                      <span v-else-if="row.tariff?.mode === 'rules'" class="max-w-xs truncate rounded bg-primary-50 px-1.5 text-primary-800 dark:bg-primary-500/10 dark:text-primary-200" :title="ruleNames(row)" data-testid="rules-summary">{{ p('rulesMode') }} · {{ ruleNames(row) }}</span>
                      <span>{{ row.domestic ? 'CNY' : 'USD' }}</span>
                    </div>
                  </div>
                </td>
                <td>
                  <span class="chip" :class="tone(row.source)">{{ p(row.source) }}</span>
                </td>
                <td v-if="row.tariff?.mode === 'per_request'" :colspan="rates.length" class="numeric">
                  <strong class="font-medium">{{ row.domestic ? 'CNY' : 'USD' }} {{ row.tariff.per_request?.toLocaleString(locale, { maximumSignificantDigits: 12 }) }}</strong>
                  <span class="ml-1 text-xs text-gray-500 dark:text-dark-300">/ {{ row.tariff.unit ? t('customUpstream.units.' + row.tariff.unit) : p('requestUnit') }}</span>
                </td>
                <td v-else-if="row.tariff?.mode === 'expression'" :colspan="rates.length" class="numeric">
                  <span class="chip bg-primary-50 text-primary-800 dark:bg-primary-500/10 dark:text-primary-200">{{ p('expressionMode') }}</span>
                  <span class="ml-2 text-xs text-gray-500 dark:text-dark-300">{{ row.tariff.timezone }}</span>
                </td>
                <template v-else>
                  <td v-for="k in rates" :key="k" class="numeric">
                    {{ row.image_only ? '—' : amount(row, k) }}
                  </td>
                </template>
                <td>
                  <button class="link" :disabled="busy" aria-haspopup="dialog" @click="openEdit(row)">{{ p('edit') }}</button>
                </td>
              </tr>
              <tr v-if="!filteredRows.length">
                <td colspan="7" class="text-center text-gray-500">{{ p('noRows') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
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
      <footer v-if="pageCount > 1" class="flex items-center justify-end gap-3 text-sm">
        <button class="btn btn-secondary" :disabled="page <= 1" @click="page--">{{ p('prev') }}</button
        ><span>{{ t('priceCatalog.page', { page, total: pageCount }) }}</span
        ><button class="btn btn-secondary" :disabled="page >= pageCount" @click="page++">
          {{ p('next') }}
        </button>
      </footer>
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
      v-if="dialog === 'edit'" :row="editing" :rows="catalog?.rows" :error="error" :busy="busy"
      @save="saveModel" @reset="resetModel" @close="close"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import PriceCatalogEditor from '@/components/admin/PriceCatalogEditor.vue'
import BenchmarkSyncCard from '@/components/admin/BenchmarkSyncCard.vue'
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
const tabs = ['catalog', 'diff'] as const
const tab = ref<(typeof tabs)[number]>('catalog')
const rates = ['input', 'output', 'read', 'write'] as const
const fields = {
  input: 'input_cost_per_token',
  output: 'output_cost_per_token',
  read: 'cache_read_input_token_cost',
  write: 'cache_creation_input_token_cost',
} as const
const sourceTypes = ['builtin', 'synced', 'manual', 'file']
const search = ref(''),
  sourceFilter = ref(''),
  diffFilter = ref(''),
  page = ref(1)
const kinds = ['', 'added', 'changed', 'removed', 'conflict', 'different', 'unverified']
const matches = (d: CatalogChange, k: string) =>
  !k || (k === 'conflict' ? d.conflict : d.kind === k || d.verification === k)
const count = (k: string) => catalog.value?.changes.filter((d) => matches(d, k)).length ?? 0
const missingOnly = ref(false)
// Rows without facts come from an older backend and are not reported.
const missingFacts = (r: PriceRow) =>
  !!r.facts && ![r.profile, r.facts].some((facts) => facts?.context_tokens || facts?.output?.length)
const missingCount = computed(() => catalog.value?.rows.filter(missingFacts).length ?? 0)
const filteredRows = computed(() =>
  (catalog.value?.rows ?? []).filter(
    (r) =>
      (!missingOnly.value || missingFacts(r)) &&
      (!sourceFilter.value || r.source === sourceFilter.value) &&
      [r.model, r.litellm_provider, r.profile?.provider, r.profile?.display_name,
        ...(r.profile?.tags ?? []), ...(r.profile?.endpoints ?? [])]
        .join(' ').toLowerCase().includes(search.value.trim().toLowerCase()),
  ),
)
const filteredDiff = computed(() =>
  (catalog.value?.changes ?? []).filter((d) => matches(d, diffFilter.value)),
)
const pageCount = computed(() =>
  Math.max(1, Math.ceil((tab.value === 'catalog' ? filteredRows.value : filteredDiff.value).length / 40)),
)
const visibleRows = computed(() => filteredRows.value.slice((page.value - 1) * 40, page.value * 40))
const visibleDiff = computed(() => filteredDiff.value.slice((page.value - 1) * 40, page.value * 40))
watch([tab, search, sourceFilter, diffFilter, missingOnly], () => {
  page.value = 1
})
watch(pageCount, (n) => {
  page.value = Math.min(page.value, n)
})
const amount = (card: PriceCard | null, k: keyof typeof fields) =>
  card ? (card[fields[k]] * 1e6).toLocaleString(locale.value, { maximumSignificantDigits: 12 }) : '—'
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
const profileLabels = { active: 'profileActive', preview: 'profilePreview', hidden: 'profileHidden' }
const revision = ref(0)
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
  error.value = ''
  message.value = ''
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
function openEdit(row?: PriceRow) {
  if (!catalog.value) return
  error.value = ''
  message.value = ''
  revision.value = catalog.value.status.revision
  editing.value = row ?? null
  dialog.value = 'edit'
}
function failure(e: unknown) {
  return priceErrorText(e, t)
}
function ruleNames(row: PriceRow) {
  const { tiers = [], adjustments = [], min_charge } = row.tariff?.rules ?? {}
  return [...tiers, ...adjustments].map(rule => rule.name).concat(min_charge == null ? [] : p('rules.minCharge')).join(' · ')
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
  if (busy.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    await action()
    dialog.value = ''
    await load()
    message.value = success
  } catch (e) {
    error.value = failure(e)
    try {
      await load()
      if (dialog.value && revision.value !== catalog.value?.status.revision) dialog.value = ''
    } catch {
      /* Keep the original action error. */
    }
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
