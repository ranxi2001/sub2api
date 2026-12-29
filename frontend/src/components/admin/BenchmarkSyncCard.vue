<template>
  <section v-if="status" class="card p-4" data-testid="benchmark-sync-card">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-xs text-gray-500">{{ b('title') }}</span>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.benchmarkSync" :user-id="auth.user?.id" />
          <span
            class="inline-block rounded-md px-2 py-0.5 text-xs font-medium"
            :class="status.using_bundled ? 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200' : 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-200'"
            data-testid="benchmark-mode-badge"
          >
            {{ status.using_bundled ? b('bundledBadge') : b('syncedBadge') }}
          </span>
        </div>
        <strong class="font-medium">{{ activeSummary }}</strong>
        <p v-if="status.url" class="break-all text-xs text-gray-500">{{ status.url }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button class="btn btn-secondary" type="button" data-testid="benchmark-configure-btn" :disabled="busy" @click="openDialog">
          {{ b('configure') }}
        </button>
        <button class="btn btn-secondary" type="button" data-testid="benchmark-sync-btn" :disabled="busy || !canSync" @click="syncNow">
          {{ busy ? t('priceCatalog.ongoing') : b('syncNow') }}
        </button>
      </div>
    </div>

    <dl class="mt-4 grid grid-cols-2 gap-3 border-t pt-3 text-sm dark:border-dark-700 lg:grid-cols-4">
      <div><dt class="mb-1 text-xs text-gray-500">{{ b('models') }}</dt><dd class="tabular-nums">{{ status.model_count }}</dd></div>
      <div><dt class="mb-1 text-xs text-gray-500">{{ b('checked') }}</dt><dd>{{ formatDate(status.last_checked_at) }}</dd></div>
      <div><dt class="mb-1 text-xs text-gray-500">{{ b('synced') }}</dt><dd>{{ formatDate(status.last_synced_at) }}</dd></div>
      <div><dt class="mb-1 text-xs text-gray-500">{{ b('interval') }}</dt><dd>{{ intervalLabel(status.check_minutes) }}</dd></div>
    </dl>

    <p v-if="message" role="status" class="mt-3 text-sm text-emerald-700 dark:text-emerald-300">{{ message }}</p>
    <p v-if="error && !dialogOpen" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <p v-else-if="status.last_result" class="mt-3 text-sm" :class="!status.last_result.startsWith('OK') && 'text-red-600 dark:text-red-400'">
      {{ resultText }}
    </p>

    <BaseDialog :show="dialogOpen" :title="b('dialogTitle')" width="wide" @close="closeDialog">
      <div class="space-y-4">
        <div class="flex items-center gap-2 text-sm text-gray-500 dark:text-dark-300">
          <span>{{ b('dialogHint') }}</span>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.benchmarkSync" :user-id="auth.user?.id" />
        </div>
        <label class="block text-sm">
          {{ b('preset') }}
          <select v-model="preset" class="input mt-1 w-full" data-testid="benchmark-preset">
            <option value="bundled">{{ b('presetBundled') }}</option>
            <option value="aa_free">{{ b('presetAAFree') }}</option>
            <option value="aa_pro">{{ b('presetAAPro') }}</option>
            <option value="newapi_kb">{{ b('presetNewAPIKB') }}</option>
            <option value="custom">{{ b('presetCustom') }}</option>
          </select>
        </label>
        <label v-if="preset !== 'bundled'" class="block text-sm">
          {{ b('endpoint') }}
          <input
            v-model.trim="endpointURL"
            class="input mt-1 w-full"
            type="url"
            data-testid="benchmark-url"
            :readonly="preset !== 'custom'"
            placeholder="https://…/benchmarks.json"
          />
          <span class="mt-1 block text-xs text-gray-500">{{ b('urlHint') }}</span>
        </label>
        <div v-if="preset !== 'bundled'" class="space-y-2">
          <label class="block text-sm">
            {{ b('apiKey') }}
            <input
              v-model.trim="apiKey"
              class="input mt-1 w-full"
              type="password"
              autocomplete="off"
              data-testid="benchmark-api-key"
              :placeholder="status.has_api_key && !clearAPIKey ? b('apiKeySavedPlaceholder') : b('apiKeyPlaceholder')"
            />
          </label>
          <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500">
            <span>{{ preset.startsWith('aa_') ? b('aaKeyHint') : b('optionalKeyHint') }}</span>
            <label v-if="status.has_api_key" class="flex items-center gap-1.5 text-gray-700 dark:text-dark-200">
              <input v-model="clearAPIKey" type="checkbox" data-testid="benchmark-clear-key" />{{ b('clearAPIKey') }}
            </label>
          </div>
        </div>
        <label v-if="preset !== 'bundled'" class="block text-sm">
          {{ b('interval') }}
          <select v-model.number="checkMinutes" class="input mt-1 w-auto" data-testid="benchmark-interval">
            <option :value="0">{{ t('priceCatalog.off') }}</option>
            <option v-for="n in intervalOptions" :key="n" :value="n">{{ intervalLabel(n) }}</option>
          </select>
        </label>
        <p v-if="error" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950 dark:text-red-200">{{ error }}</p>
      </div>
      <template #footer>
        <div class="flex w-full flex-wrap items-center justify-between gap-2">
          <button v-if="!status.using_bundled" type="button" class="btn btn-ghost text-sm text-red-600 dark:text-red-400" data-testid="benchmark-reset-btn" :disabled="busy" @click="resetToBundled">
            {{ b('resetBundled') }}
          </button>
          <div class="ml-auto flex gap-2">
            <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDialog">{{ t('priceCatalog.cancel') }}</button>
            <button type="button" class="btn btn-primary" data-testid="benchmark-save-btn" :disabled="busy || !canSave" @click="saveConfig">{{ t('priceCatalog.save') }}</button>
          </div>
        </div>
      </template>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { priceErrorText } from '@/components/admin/priceRules/priceErrors'
import { priceCatalogAPI as api, type BenchmarkSourceKind, type BenchmarkSyncStatus } from '@/api/admin/priceCatalog'

const emit = defineEmits<{ updated: [] }>()
const { t, locale } = useI18n()
const b = (k: string) => t('priceCatalog.benchmarks.' + k)
const auth = useAuthStore()

type PresetKey = 'bundled' | 'aa_free' | 'aa_pro' | 'newapi_kb' | 'custom'
const status = ref<BenchmarkSyncStatus | null>(null)
const busy = ref(false)
const dialogOpen = ref(false)
const error = ref('')
const message = ref('')
const preset = ref<PresetKey>('bundled')
const endpointURL = ref('')
const apiKey = ref('')
const clearAPIKey = ref(false)
const checkMinutes = ref(1440)

const activeSummary = computed(() => {
  const src = status.value?.active_source
  return src ? [src.name || 'Artificial Analysis', src.version, src.updated].filter(Boolean).join(' · ') : ''
})
const canSync = computed(() =>
  Boolean(status.value?.source_kind && status.value?.url && (status.value.source_kind !== 'artificial_analysis' || status.value.has_api_key)),
)
const canSave = computed(() => preset.value === 'bundled' || endpointURL.value.trim().length > 0)
const intervalOptions = computed(() =>
  [...new Set([360, 1440, 10080, checkMinutes.value])].filter(n => n >= 60).sort((x, y) => x - y),
)
const resultText = computed(() => {
  const raw = status.value?.last_result ?? ''
  const match = raw.match(/^OK · ([0-9]+) models$/)
  return match ? t('priceCatalog.benchmarks.resultOK', { count: match[1] }) : raw
})

const formatDate = (value: string | null) => (value ? new Date(value).toLocaleString(locale.value) : t('priceCatalog.never'))
const intervalLabel = (minutes: number) =>
  !minutes ? t('priceCatalog.off')
    : minutes % 1440 === 0 ? t('priceCatalog.benchmarks.days', { n: minutes / 1440 })
      : minutes % 60 === 0 ? t('priceCatalog.benchmarks.hours', { n: minutes / 60 })
        : t('priceCatalog.minutes', { n: minutes })

watch(preset, next => {
  const presets = status.value?.presets ?? {}
  if (next === 'bundled') {
    endpointURL.value = ''
    checkMinutes.value = 0
  } else if (next === 'aa_free') {
    endpointURL.value = presets.artificial_analysis_free ?? 'https://artificialanalysis.ai/api/v2/language/models/free'
  } else if (next === 'aa_pro') {
    endpointURL.value = presets.artificial_analysis_pro ?? 'https://artificialanalysis.ai/api/v2/language/models'
  } else if (next === 'newapi_kb') {
    endpointURL.value = presets.newapi_model_kb ?? 'https://raw.githubusercontent.com/shirosoralumie648/newapi-model-kb/main/models.json'
  }
})

function detectPreset(st: BenchmarkSyncStatus): PresetKey {
  if (!st.source_kind) return 'bundled'
  if (st.source_kind === 'artificial_analysis') return st.url === st.presets?.artificial_analysis_pro ? 'aa_pro' : 'aa_free'
  return st.url === st.presets?.newapi_model_kb ? 'newapi_kb' : 'custom'
}

const sourceKindFor = (key: PresetKey): BenchmarkSourceKind =>
  key === 'bundled' ? '' : key === 'aa_free' || key === 'aa_pro' ? 'artificial_analysis' : 'custom_json'

function openDialog() {
  if (!status.value) return
  error.value = ''
  message.value = ''
  preset.value = detectPreset(status.value)
  endpointURL.value = status.value.url
  apiKey.value = ''
  clearAPIKey.value = false
  checkMinutes.value = status.value.check_minutes
  dialogOpen.value = true
}

function closeDialog() {
  if (!busy.value) {
    dialogOpen.value = false
    error.value = ''
  }
}

async function load() {
  if (typeof api.getBenchmarks !== 'function') return
  try {
    status.value = await api.getBenchmarks()
  } catch (e) {
    error.value = priceErrorText(e, t)
  }
}

async function run(action: () => Promise<BenchmarkSyncStatus>, okText: string, closeOnSuccess: boolean) {
  if (!status.value || busy.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    status.value = await action()
    if (closeOnSuccess) dialogOpen.value = false
    message.value = okText
    emit('updated')
  } catch (e) {
    error.value = priceErrorText(e, t)
    await load()
  } finally {
    busy.value = false
  }
}

const saveConfig = () =>
  run(
    () =>
      api.configureBenchmarks({
        revision: status.value!.revision,
        source_kind: sourceKindFor(preset.value),
        url: preset.value === 'bundled' ? '' : endpointURL.value.trim(),
        api_key: apiKey.value.trim() || undefined,
        clear_api_key: clearAPIKey.value || undefined,
        check_minutes: preset.value === 'bundled' ? 0 : checkMinutes.value,
      }),
    t('priceCatalog.saved'),
    true,
  )

const resetToBundled = () =>
  run(
    () =>
      api.configureBenchmarks({
        revision: status.value!.revision,
        source_kind: '',
        url: '',
        check_minutes: 0,
        reset_to_bundled: true,
      }),
    b('resetDone'),
    true,
  )

const syncNow = () => run(() => api.syncBenchmarks(status.value!.revision), b('syncDone'), false)

onMounted(load)
</script>
