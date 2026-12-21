<template>
  <AppLayout>
    <main class="space-y-5">
      <header class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <div class="flex items-center gap-2">
            <h1 class="text-2xl font-semibold">{{ p('title') }}</h1>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.globalPriceCatalog" :user-id="auth.user?.id" />
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.catalogProfiles" :user-id="auth.user?.id" />
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ p('desc') }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button class="btn btn-secondary" :disabled="busy || !catalog" @click="openSource">
            {{ p('choose') }}</button
          ><button class="btn btn-primary" :disabled="busy || !catalog" @click="openEdit()">
            {{ p('add') }}
          </button>
        </div>
      </header>
      <p v-if="error && !dialog" role="alert" class="alert-error">{{ error }}</p>
      <p v-if="message" role="status" class="text-sm text-emerald-700 dark:text-emerald-300">{{ message }}</p>
      <section v-if="catalog" class="card p-4">
        <div class="flex flex-wrap items-center justify-between gap-4">
          <div class="min-w-0">
            <div class="text-xs text-gray-500">{{ p('source') }}</div>
            <strong class="font-medium">{{ activeSourceName }}</strong>
            <p class="break-all text-xs text-gray-500">{{ catalog.status.url }}</p>
          </div>
          <button class="btn btn-secondary" :disabled="busy || !catalog.status.url" @click="checkSource">
            {{ busy ? p('ongoing') : p('check') }}
          </button>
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
          ><span class="ml-auto text-xs text-gray-500">{{ p('unit') }}</span>
        </div>
        <div class="card overflow-x-auto">
          <table class="w-full text-sm">
            <thead>
              <tr>
                <th>{{ p('model') }}</th>
                <th>{{ p('source') }}</th>
                <th v-for="k in rates" :key="k" class="numeric">{{ p(k) }}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in visibleRows" :key="row.model">
                <td>
                  <strong class="font-mono font-medium">{{ row.model }}</strong
                  ><small class="block text-gray-500">{{ row.profile?.display_name || row.litellm_provider }}<template v-if="row.profile?.status"> · {{ p(row.profile.status === 'active' ? 'profileActive' : row.profile.status === 'preview' ? 'profilePreview' : 'profileHidden') }}</template><template v-if="row.tariff?.mode"> · {{ p(row.tariff.mode === 'token' ? 'tokenMode' : row.tariff.mode === 'per_request' ? 'requestMode' : 'expressionMode') }}</template></small>
                </td>
                <td>
                  <span class="chip" :class="tone(row.source)">{{ p(row.source) }}</span>
                </td>
                <td v-for="k in rates" :key="k" class="numeric">
                  {{ row.image_only ? '—' : amount(row, k) }}
                </td>
                <td>
                  <button class="link" :disabled="busy" @click="openEdit(row)">{{ p('edit') }}</button>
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
              <p class="mt-1 text-xs text-gray-500">{{ p('previewHint') }}</p>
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
                      {{ d.kind === 'removed' ? p('withdrawPrice') : p('primaryQuote') }}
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
                <td>
                  <label class="flex cursor-pointer items-center gap-2"
                    ><input v-model="sourceKey" type="radio" name="catalog-source" :value="entry.key" />{{
                      p(entry.key)
                    }}</label
                  >
                </td>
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
    <BaseDialog
      :show="dialog === 'edit'"
      :title="editing ? p('edit') : p('add')"
      :description="p('unitHelp')"
      width="wide"
      @close="close"
    >
      <form id="global-price-edit" class="grid grid-cols-2 gap-4" @submit.prevent="saveModel">
        <label class="col-span-2"
          >{{ p('model')
          }}<input
            v-model.trim="form.model"
            required
            maxlength="512"
            :readonly="!!editing"
            class="input mt-1" /></label
        ><label class="col-span-2"
          >{{ p('provider') }}<input v-model.trim="form.provider" maxlength="128" class="input mt-1" /></label
        ><label v-for="k in rates" :key="k"
          >{{ p(k)
          }}<input
            v-model.number="form[k]"
            required
            type="number"
            min="0"
            max="1000000000"
            step="any"
            class="input mt-1"
        /></label>
        <section class="col-span-2 space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700" data-testid="catalog-profile-editor">
          <h3 class="font-semibold">{{ p('profileTitle') }}</h3>
          <label class="flex items-center gap-2 text-sm"><input v-model="profileEnabled" type="checkbox" />{{ p('profileEnable') }}</label>
          <p class="text-xs text-gray-500">{{ p('profileHint') }}</p>
          <div v-if="profileEnabled" class="grid gap-3 sm:grid-cols-2">
            <label>{{ p('displayName') }}<input v-model.trim="profileDraft.display_name" class="input mt-1 w-full" maxlength="128" /></label>
            <label>{{ p('icon') }}<input v-model.trim="profileDraft.icon" data-testid="profile-icon" list="catalog-icons" class="input mt-1 w-full" maxlength="32" /><datalist id="catalog-icons"><option v-for="icon in platformOptions" :key="icon.id" :value="icon.id">{{ icon.display_name }}</option></datalist></label>
            <label>{{ p('tags') }}<input v-model="profileTags" class="input mt-1 w-full" /></label>
            <label>{{ p('endpoints') }}<input v-model="profileEndpoints" class="input mt-1 w-full" /></label>
            <label>{{ p('profileStatus') }}<select v-model="profileDraft.status" class="input mt-1 w-full"><option value="">—</option><option value="active">{{ p('profileActive') }}</option><option value="preview">{{ p('profilePreview') }}</option><option value="hidden">{{ p('profileHidden') }}</option></select></label>
            <label class="sm:col-span-2">{{ p('description') }}<textarea v-model="profileDraft.description" class="input mt-1 w-full" rows="3" /></label>
          </div>
        </section>
        <section class="col-span-2 space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700" data-testid="catalog-tariff-editor">
          <h3 class="font-semibold">{{ p('tariffTitle') }}</h3>
          <label class="flex items-center gap-2 text-sm"><input v-model="tariffEnabled" type="checkbox" />{{ p('tariffEnable') }}</label>
          <p class="text-xs leading-5 text-gray-500">{{ p('tariffHint') }} <template v-if="editing">{{ p('ledgerCurrency') }}: {{ editing.domestic ? 'CNY' : 'USD' }}</template></p>
          <div v-if="tariffEnabled" class="space-y-3">
            <label class="block">{{ p('tariffMode') }}<select v-model="tariffMode" data-testid="tariff-mode" class="input mt-1 w-full"><option value="token">{{ p('tokenMode') }}</option><option value="per_request">{{ p('requestMode') }}</option><option value="expression">{{ p('expressionMode') }}</option></select></label>
            <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3"><label v-for="field in tariffFields" :key="field.key">{{ p(field.label) }}<input v-model="tariffAmounts[field.key]" :data-testid="`tariff-${field.key}`" class="input mt-1 w-full" type="number" min="0" step="any" /></label></div>
            <template v-if="tariffMode === 'expression'"><label class="block">{{ p('timeZone') }}<input v-model.trim="tariffTimezone" data-testid="tariff-timezone" class="input mt-1 w-full" placeholder="Asia/Shanghai" /></label><label class="block">{{ p('expression') }}<textarea v-model="tariffExpression" data-testid="tariff-expression" class="input mt-1 w-full font-mono" rows="3" /></label><p class="text-xs leading-5 text-gray-500">{{ p('expressionHelp') }} {{ p('otherCacheWrite') }}</p><button type="button" class="btn btn-secondary" @click="tariffExpression = 'choose(hour&lt;8,base*0.5,base)'">{{ p('peakTemplate') }}</button></template>
          </div>
        </section>
        <section class="col-span-2 space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-800" data-testid="catalog-quote">
          <h3 class="font-semibold">{{ p('quoteTitle') }}</h3><p class="text-xs text-gray-500">{{ p('quoteHint') }}</p>
          <div class="grid grid-cols-2 gap-2 sm:grid-cols-4"><label v-for="key in usageKeys" :key="key" class="text-xs font-mono">{{ key }}<input v-model="quoteUsage[key]" :data-testid="`usage-${key}`" type="number" min="0" step="1" class="input mt-1 w-full" /></label></div>
          <label class="block text-sm">{{ p('quoteAt') }}<input v-model="quoteAt" data-testid="quote-at" type="datetime-local" class="input mt-1 w-full" /></label>
          <button type="button" class="btn btn-secondary" :disabled="busy || quoteBusy" @click="runQuote">{{ p('quoteButton') }}</button>
          <p v-if="quoteError" role="alert" class="alert-error">{{ quoteError }}</p>
          <p v-if="quoteResult" role="status" class="font-medium">{{ p('quoteAmount') }}: {{ quoteResult.currency }} {{ quoteResult.amount }} · {{ p('quoteBase') }}: {{ quoteResult.currency }} {{ quoteResult.base }}</p>
        </section>
      </form>
      <p v-if="error" role="alert" class="alert-error mt-3">{{ error }}</p>
      <template #footer
        ><button
          v-if="editing?.source === 'manual'"
          class="link mr-auto"
          :disabled="busy"
          @click="dialog = 'reset'"
        >
          {{ p('reset') }}</button
        ><button class="btn btn-secondary" :disabled="busy" @click="close">{{ p('cancel') }}</button
        ><button type="submit" form="global-price-edit" class="btn btn-primary" :disabled="busy">
          {{ p('save') }}
        </button></template
      >
    </BaseDialog>
    <BaseDialog :show="dialog === 'reset'" :title="p('reset')" @close="close"
      ><strong>{{ editing?.model }}</strong>
      <p class="mt-2 text-sm">{{ p('confirmReset') }}</p>
      <p v-if="error" role="alert" class="alert-error">{{ error }}</p>
      <template #footer
        ><button class="btn btn-secondary" :disabled="busy" @click="dialog = 'edit'">{{ p('cancel') }}</button
        ><button class="btn btn-primary" :disabled="busy" @click="resetModel">
          {{ p('reset') }}
        </button></template
      ></BaseDialog
    >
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
import { listPlatforms } from '@/constants/platformCatalog'
import {
  priceCatalogAPI as api,
  type PriceCatalog,
  type PriceCard,
  type PriceRow,
  type CatalogChange,
  type PriceEdit,
  type PriceTariff,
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
const filteredRows = computed(() =>
  (catalog.value?.rows ?? []).filter(
    (r) =>
      (!sourceFilter.value || r.source === sourceFilter.value) &&
      (r.model + ' ' + r.litellm_provider).toLowerCase().includes(search.value.trim().toLowerCase()),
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
watch([tab, search, sourceFilter, diffFilter], () => {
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
const dialog = ref<'' | 'source' | 'edit' | 'reset'>(''),
  editing = ref<PriceRow | null>(null)
const form = ref<PriceEdit>({ model: '', provider: '', input: 0, output: 0, read: 0, write: 0 })
const platformOptions = listPlatforms()
const profileEnabled = ref(false), tariffEnabled = ref(false)
const profileDraft = ref<{display_name:string;icon:string;status:''|'active'|'preview'|'hidden';description:string}>({display_name:'',icon:'',status:'',description:''})
const profileTags = ref(''), profileEndpoints = ref('')
const tariffMode = ref<PriceTariff['mode']>('token'), tariffTimezone = ref(''), tariffExpression = ref('')
const tariffFields = [
  {key:'per_request',label:'perRequest'}, {key:'write_5m',label:'write5m'}, {key:'write_30m',label:'write30m'}, {key:'write_1h',label:'write1h'}, {key:'write_12h',label:'write12h'},
  {key:'image_input',label:'imageInput'}, {key:'image_cached',label:'imageCached'}, {key:'image_output',label:'imageOutput'},
  {key:'audio_input',label:'audioInput'}, {key:'audio_cached',label:'audioCached'}, {key:'audio_output',label:'audioOutput'}, {key:'storage_per_hour',label:'storagePerHour'}
] as const
type TariffKey = typeof tariffFields[number]['key']
const tariffAmounts = ref<Record<TariffKey,string>>(Object.fromEntries(tariffFields.map(field => [field.key,''])) as Record<TariffKey,string>)
const usageKeys = ['p','c','cr','cc','cc5m','cc30m','cc1h','cc12h','img','ic','io','ai','ac','ao','requests'] as const
type UsageKey = typeof usageKeys[number]
const quoteUsage = ref<Record<UsageKey,string>>(Object.fromEntries(usageKeys.map(key => [key,''])) as Record<UsageKey,string>)
const quoteAt = ref(''), quoteBusy = ref(false), quoteError = ref(''), quoteResult = ref<{amount:number;base:number;currency:'USD'|'CNY'}|null>(null)
function initExtended(row?: PriceRow) {
  profileEnabled.value = !!row?.profile
  const profile = row?.profile
  profileDraft.value = {display_name:profile?.display_name || '',icon:profile?.icon || '',status:profile?.status || '',description:profile?.description || ''}
  profileTags.value = (profile?.tags || []).join(', '); profileEndpoints.value = (profile?.endpoints || []).join(', ')
  const tariff = row?.tariff
  tariffEnabled.value = !!tariff; tariffMode.value = tariff?.mode || 'token'; tariffTimezone.value = tariff?.timezone || ''; tariffExpression.value = tariff?.expression || ''
  tariffAmounts.value = Object.fromEntries(tariffFields.map(field => [field.key, tariff?.[field.key] == null ? '' : String(tariff[field.key])])) as Record<TariffKey,string>
  quoteUsage.value = Object.fromEntries(usageKeys.map(key => [key,''])) as Record<UsageKey,string>
  quoteAt.value = ''; quoteError.value = ''; quoteResult.value = null
}
function buildEdit(): PriceEdit {
  const payload: PriceEdit = { ...form.value }
  delete payload.profile; delete payload.tariff; delete payload.clear_profile; delete payload.clear_tariff
  if (editing.value?.profile && !profileEnabled.value) payload.clear_profile = true
  if (editing.value?.tariff && !tariffEnabled.value) payload.clear_tariff = true
  if (profileEnabled.value) {
    const profile = profileDraft.value, icon = profile.icon.trim()
    if (icon && !platformOptions.some(platform => platform.id === icon) && !/^[A-Za-z]{1,16}$/.test(icon)) throw new Error(p('invalidIcon'))
    payload.profile = { ...(profile.display_name.trim() ? {display_name:profile.display_name.trim()} : {}), ...(icon ? {icon} : {}), ...(profile.status ? {status:profile.status} : {}), ...(profile.description.trim() ? {description:profile.description.trim()} : {}), ...(profileTags.value.trim() ? {tags:profileTags.value.split(/[,，]/).map(v=>v.trim()).filter(Boolean)} : {}), ...(profileEndpoints.value.trim() ? {endpoints:profileEndpoints.value.split(/[,，]/).map(v=>v.trim()).filter(Boolean)} : {}) }
  }
  if (tariffEnabled.value) {
    const tariff: PriceTariff = {mode:tariffMode.value}
    for (const field of tariffFields) {
      const raw = String(tariffAmounts.value[field.key] ?? '').trim()
      if (!raw) continue
      const value = Number(raw)
      if (!Number.isFinite(value) || value < 0) throw new Error(p('invalidNumber'))
      tariff[field.key] = value
    }
    if (tariffMode.value === 'expression') {
      if (!tariffExpression.value.trim() || !tariffTimezone.value.trim()) throw new Error(p('invalidExpression'))
      try { new Intl.DateTimeFormat('en', { timeZone: tariffTimezone.value.trim() }) } catch { throw new Error(p('invalidExpression')) }
      tariff.expression = tariffExpression.value.trim(); tariff.timezone = tariffTimezone.value.trim()
    }
    payload.tariff = tariff
  }
  return payload
}
async function runQuote() {
  if (quoteBusy.value || busy.value) return
  quoteError.value = ''; quoteResult.value = null
  try {
    const payload = buildEdit(), usage: Record<string,number> = {}
    for (const key of usageKeys) {
      const raw = String(quoteUsage.value[key] ?? '').trim(), value = raw === '' ? (key === 'requests' ? 1 : 0) : Number(raw)
      if (!Number.isSafeInteger(value) || value < 0) throw new Error(p('invalidUsage'))
      usage[key] = value
    }
    let at: string | undefined
    if (quoteAt.value) { const date = new Date(quoteAt.value); if (!Number.isFinite(date.getTime())) throw new Error(p('invalidDate')); at = date.toISOString() }
    const snapshot = JSON.stringify({payload,usage,at})
    quoteBusy.value = true
    const result = await api.quote({ ...payload, usage, ...(at ? {at} : {}) })
    let current = ''
    try { current = JSON.stringify({payload:buildEdit(),usage:Object.fromEntries(usageKeys.map(key => [key, String(quoteUsage.value[key] ?? '').trim() === '' ? (key === 'requests' ? 1 : 0) : Number(quoteUsage.value[key])])),at:quoteAt.value ? new Date(quoteAt.value).toISOString() : undefined}) } catch { /* draft changed */ }
    if (snapshot !== current) { quoteError.value = p('quoteStale'); return }
    quoteResult.value = result
  } catch (e) { quoteError.value = failure(e) } finally { quoteBusy.value = false }
}
watch([form,profileEnabled,profileDraft,profileTags,profileEndpoints,tariffEnabled,tariffMode,tariffTimezone,tariffExpression,tariffAmounts,quoteUsage,quoteAt], () => { quoteResult.value = null }, { deep: true })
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
const sources = computed(() => {
  const presets = [
    {
      key: 'newSource',
      url: 'https://raw.githubusercontent.com/ranxi2001/sub2api/production/docs/pricing/new-models.json',
    },
    { key: 'base', url: 'https://basellm.github.io/llm-metadata/api/newapi/ratio_config-v1-base.json' },
    { key: 'modelsDev', url: 'https://models.dev/api.json' },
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
  initExtended(row)
  form.value = {
    model: row?.model ?? '',
    provider: row?.litellm_provider ?? '',
    input: 0,
    output: 0,
    read: 0,
    write: 0,
  }
  if (row) for (const k of rates) form.value[k] = Number((row[fields[k]] * 1e6).toPrecision(15))
  dialog.value = 'edit'
}
function failure(e: unknown) {
  return typeof e === 'object' && e && 'message' in e ? String(e.message) : p('failed')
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
const saveModel = () => {
  try { const payload = buildEdit(); return mutate(() => api.edit(revision.value, payload), p('saved')) }
  catch (e) { error.value = failure(e) }
}
const resetModel = () => mutate(() => api.reset(revision.value, form.value.model), p('saved'))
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
