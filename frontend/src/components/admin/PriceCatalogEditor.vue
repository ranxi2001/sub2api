<template>
  <BaseDialog
    :show="!resetting" :title="row ? p('edit') : p('add')" :description="row?.model"
    width="wide" @close="emit('close')"
  >
    <form id="global-price-edit" class="space-y-4 text-sm" novalidate @submit.prevent="save">
      <div class="grid grid-cols-3 gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-900">
        <button
          v-for="item in sections" :key="item" type="button" :aria-pressed="section === item"
          :data-testid="'catalog-tab-' + item" class="rounded-md px-1 py-2 text-sm font-medium transition"
          :class="section === item
            ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-200'
            : 'text-gray-600 hover:text-primary-700 dark:text-dark-200'"
          @click="section = item"
        >{{ p(item) }}</button>
      </div>

      <div v-show="section === 'profileTitle'" class="space-y-4">
        <div class="grid gap-3 sm:grid-cols-2">
          <label>
            {{ p('model') }}
            <input v-model.trim="form.model" required maxlength="512" :readonly="!!row" class="input mt-1 w-full font-mono" />
          </label>
          <label>
            {{ p('provider') }}
            <input v-model.trim="form.provider" maxlength="128" class="input mt-1 w-full" />
          </label>
        </div>
        <section class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700" data-testid="catalog-profile-editor">
          <label class="flex items-center gap-2 font-medium">
            <input v-model="profileEnabled" type="checkbox" />{{ p('profileEnable') }}
          </label>
          <p class="hint">{{ p('profileHint') }}</p>
          <div v-if="profileEnabled" class="grid gap-3 sm:grid-cols-2">
            <label>
              {{ p('displayName') }}
              <input v-model.trim="profile.display_name" data-testid="profile-name" class="input mt-1 w-full" maxlength="128" />
            </label>
            <label>
              {{ p('displayProvider') }}
              <input v-model.trim="profile.provider" data-testid="profile-provider" :placeholder="form.provider" class="input mt-1 w-full" maxlength="128" />
            </label>
            <label>
              {{ p('icon') }}
              <div class="mt-1 flex items-center gap-2">
                <PlazaModelIcon :platform="form.provider || 'openai'" :icon="profile.icon" class="shrink-0" />
                <input v-model.trim="profile.icon" data-testid="profile-icon" list="catalog-icons" class="input min-w-0 flex-1" maxlength="40" />
              </div>
              <datalist id="catalog-icons"><option v-for="icon in platformOptions" :key="icon.id" :value="icon.id">{{ icon.display_name }}</option></datalist>
            </label>
            <label>
              {{ p('profileStatus') }}
              <select v-model="profile.status" class="input mt-1 w-full">
                <option value="active">{{ p('profileActive') }}</option>
                <option value="preview">{{ p('profilePreview') }}</option>
                <option value="hidden">{{ p('profileHidden') }}</option>
              </select>
            </label>
            <label>
              {{ p('tags') }}
              <input v-model="profileTags" class="input mt-1 w-full" />
            </label>
            <label>
              {{ p('endpoints') }}
              <input v-model="profileEndpoints" class="input mt-1 w-full" placeholder="/v1/responses, /v1/messages" />
            </label>
            <label class="sm:col-span-2">
              {{ p('description') }}
              <textarea v-model="profile.description" class="input mt-1 w-full" rows="3" maxlength="4096" />
            </label>
            <fieldset class="space-y-3 border-t border-gray-100 pt-4 sm:col-span-2 dark:border-dark-700" data-testid="catalog-facts">
              <legend class="float-left mb-1 w-full font-medium">
                {{ p('factsTitle') }}
                <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.modelPlazaDetails" :user-id="auth.user?.id" class="ml-1 align-middle" />
              </legend>
              <p class="hint clear-both">{{ p('factsHint') }}</p>
              <div class="grid gap-3 sm:grid-cols-2">
                <label v-for="key in limitKeys" :key="key">
                  {{ p(limitLabels[key]) }}
                  <input
                    v-model="limits[key]" :data-testid="'profile-' + key" type="number" min="1" max="1000000000" step="1" class="input mt-1 w-full"
                    :placeholder="automatic[key] ? t('priceCatalog.factsAutomatic', { value: number(automatic[key]!) }) : p('factsUnknown')"
                  />
                </label>
              </div>
              <div v-for="list in factLists" :key="list.key" role="group" :aria-label="p(list.label)">
                <div class="flex items-center gap-2">
                  <span>{{ p(list.label) }}</span>
                  <button v-if="choices[list.key].length" type="button" class="link !text-xs" :data-testid="'profile-reset-' + list.key" @click="choices[list.key] = []">{{ p('factsReset') }}</button>
                  <span v-else class="hint">{{ p(automatic[list.key]?.length ? 'factsAuto' : 'factsUnknown') }}</span>
                </div>
                <div class="mt-1.5 flex flex-wrap gap-1.5">
                  <button
                    v-for="value in list.values" :key="value" type="button" :data-testid="'profile-' + list.key + '-' + value"
                    class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs transition hover:border-primary-400 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:border-dark-600 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-200"
                    :aria-pressed="chosen(list.key).includes(value)" @click="toggleFact(list.key, value)"
                  >{{ t('modelPlaza.facts.' + list.texts + '.' + value) }}</button>
                </div>
              </div>
            </fieldset>
          </div>
        </section>
        <p v-if="profileOnly" class="hint" data-testid="catalog-profile-only">{{ p('profileOnly') }}</p>
        <button type="button" class="link" @click="section = 'tariffTitle'">{{ p('reviewTariff') }} →</button>
      </div>

      <div v-show="section === 'tariffTitle'" class="space-y-4" data-testid="catalog-tariff-editor">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="flex items-center gap-2 font-medium">
            <input v-model="tariffEnabled" type="checkbox" />{{ p('tariffEnable') }}
          </label>
          <span class="hint">{{ p('ledgerCurrency') }} · {{ row?.domestic ? 'CNY' : 'USD' }}</span>
        </div>
        <div v-if="tariffEnabled" class="grid items-end gap-3 sm:grid-cols-2">
          <label>
            {{ p('tariffMode') }}
            <select v-model="mode" data-testid="tariff-mode" class="input mt-1 w-full">
              <option value="token">{{ p('tokenMode') }}</option>
              <option value="per_request">{{ p('requestMode') }}</option>
              <option value="expression">{{ p('expressionMode') }}</option>
            </select>
          </label>
          <label v-if="fixed">
            {{ p('perRequest') }}
            <input v-model="amounts.per_request" data-testid="tariff-per_request" class="input mt-1 w-full" type="number" required min="0" step="any" />
          </label>
          <label v-if="mode === 'expression'">
            {{ p('timeZone') }}
            <input v-model.trim="timezone" data-testid="tariff-timezone" class="input mt-1 w-full" placeholder="Asia/Shanghai" />
          </label>
        </div>
        <p v-if="fixed" class="hint">{{ p('fixedHint') }}</p>
        <template v-else>
          <fieldset class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50">
            <h3 class="mb-2 font-medium">{{ p('unit') }}</h3>
            <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <label v-for="key in baseKeys" :key="key" class="min-w-0">
                {{ p(key) }}
                <input v-model.number="form[key]" required type="number" min="0" max="1000000000" step="any" class="input mt-1 w-full" />
              </label>
            </div>
          </fieldset>
          <p v-if="!tariffEnabled" class="hint">{{ p('unitHelp') }}</p>
          <template v-else>
            <p class="hint">{{ p('tariffHint') }}</p>
            <fieldset v-for="group in rateGroups" :key="group.label">
              <legend class="mb-2 font-medium">{{ p(group.label) }}</legend>
              <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
                <label v-for="key in group.fields" :key="key" class="min-w-0 text-xs">
                  {{ p(rateLabels[key]) }}
                  <input v-model="amounts[key]" :data-testid="'tariff-' + key" class="input mt-1 w-full" type="number" min="0" step="any" :placeholder="p('inherit')" />
                </label>
              </div>
            </fieldset>
            <div v-if="mode === 'expression'" class="space-y-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50">
              <div class="flex flex-wrap items-center justify-between gap-1">
                <label class="font-medium" for="price-expression">{{ p('expression') }}</label>
                <button type="button" class="link" @click="expression = 'choose(hour&lt;8,base*0.5,base)'">{{ p('peakTemplate') }}</button>
              </div>
              <textarea id="price-expression" v-model="expression" data-testid="tariff-expression" class="input w-full font-mono" rows="3" />
              <p class="hint">{{ p('expressionHelp') }} {{ p('otherCacheWrite') }}</p>
            </div>
          </template>
        </template>
        <button type="button" class="link" @click="section = 'quoteTitle'">{{ p('quoteTitle') }} →</button>
      </div>

      <div v-show="section === 'quoteTitle'" class="space-y-4" data-testid="catalog-quote">
        <p class="hint">{{ p('quoteHint') }}</p>
        <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <label v-for="key in visibleUsage" :key="key" class="min-w-0 text-xs">
            {{ p(usageLabels[key]) }} <code class="text-gray-500 dark:text-dark-300">{{ key }}</code>
            <input
              v-model="quantities[key]" :data-testid="'usage-' + key" type="number"
              :min="key === 'requests' ? 1 : 0" step="1" :placeholder="key === 'requests' ? '1' : '0'" class="input mt-1 w-full"
            />
          </label>
          <label v-if="storageEnabled" class="min-w-0 text-xs">
            {{ p('storageHours') }}
            <input v-model="storageHours" data-testid="usage-storage" type="number" min="0" step="any" placeholder="0" class="input mt-1 w-full" />
          </label>
        </div>
        <label v-if="tariffEnabled && mode === 'expression'" class="block">
          {{ p('quoteAt') }}
          <input v-model="quoteAt" data-testid="quote-at" type="datetime-local" class="input mt-1 w-full" />
        </label>
        <button type="button" class="btn btn-secondary" :disabled="busy || quoteBusy" @click="runQuote">{{ p('quoteButton') }}</button>
        <div v-if="result" role="status" class="space-y-1 rounded-xl bg-primary-50 p-4 dark:bg-primary-500/10">
          <p class="font-semibold text-primary-800 dark:text-primary-200">{{ p('quoteAmount') }} · {{ result.currency }} {{ number(result.amount) }}</p>
          <p v-if="!fixed" class="hint">{{ p('quoteBase') }} · {{ result.currency }} {{ number(result.base) }}</p>
          <p v-if="storageEnabled" class="hint">{{ p('storageSubtotal') }} · {{ result.currency }} {{ number(result.storage ?? 0) }}</p>
        </div>
      </div>
      <p v-if="validation || error" role="alert" class="rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-950 dark:text-red-200">{{ validation || error }}</p>
    </form>
    <template #footer>
      <button v-if="row?.source === 'manual'" class="link mr-auto" :disabled="busy" @click="resetting = true">{{ p('reset') }}</button>
      <button class="btn btn-secondary" :disabled="busy" @click="emit('close')">{{ p('cancel') }}</button>
      <button type="submit" form="global-price-edit" class="btn btn-primary" :disabled="busy">{{ p(profileOnly ? 'saveProfile' : 'save') }}</button>
    </template>
  </BaseDialog>
  <BaseDialog :show="resetting" :title="p('reset')" @close="resetting = false">
    <strong>{{ row?.model }}</strong>
    <p class="mt-2 text-sm">{{ p('confirmReset') }}</p>
    <p v-if="error" role="alert" class="mt-2 text-red-600">{{ error }}</p>
    <template #footer>
      <button class="btn btn-secondary" :disabled="busy" @click="resetting = false">{{ p('cancel') }}</button>
      <button class="btn btn-primary" :disabled="busy" @click="emit('reset')">{{ p('reset') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import PlazaModelIcon from '@/components/modelPlaza/PlazaModelIcon.vue'
import { abilities, modalities } from '@/components/modelPlaza/plazaFacts'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { listPlatforms } from '@/constants/platformCatalog'
import { useAuthStore } from '@/stores/auth'
import {
  priceCatalogAPI as api, type PriceRow, type PriceEdit, type PriceProfile,
  type PriceProfileEdit, type PriceTariff, type PriceQuote,
} from '@/api/admin/priceCatalog'

const props = defineProps<{ row: PriceRow | null; error: string; busy: boolean }>()
const emit = defineEmits<{ close: []; reset: []; save: [edit: PriceEdit | PriceProfileEdit] }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
const p = (key: string) => t('priceCatalog.' + key)
const number = (value: number) => value.toLocaleString(locale.value, { maximumSignificantDigits: 12 })
const resetting = ref(false)
const sections = ['profileTitle', 'tariffTitle', 'quoteTitle'] as const
const section = ref<typeof sections[number]>('profileTitle')
const validation = ref('')
const platformOptions = listPlatforms()
const baseKeys = ['input', 'output', 'read', 'write'] as const
const perMillion = (value?: number) => Number(((value ?? 0) * 1e6).toPrecision(15))
const form = reactive({
  model: props.row?.model ?? '',
  provider: props.row?.litellm_provider ?? '',
  input: perMillion(props.row?.input_cost_per_token),
  output: perMillion(props.row?.output_cost_per_token),
  read: perMillion(props.row?.cache_read_input_token_cost),
  write: perMillion(props.row?.cache_creation_input_token_cost),
})
const initialProfile = props.row?.profile
const profileEnabled = ref(!!initialProfile)
const profile = reactive({
  display_name: initialProfile?.display_name ?? '',
  provider: initialProfile?.provider ?? '',
  icon: initialProfile?.icon ?? '',
  description: initialProfile?.description ?? '',
  status: initialProfile?.status ?? 'active',
})
const profileTags = ref(initialProfile?.tags?.join(', ') ?? '')
const profileEndpoints = ref(initialProfile?.endpoints?.join(', ') ?? '')
// Specifications start from the automatic values. Only a changed one is stored.
const automatic = computed(() => props.row?.facts ?? {})
const limitKeys = ['context_tokens', 'max_output_tokens'] as const
const limitLabels = { context_tokens: 'contextTokens', max_output_tokens: 'maxOutputTokens' } as const
const limits = reactive<Record<typeof limitKeys[number], number | string>>({
  context_tokens: initialProfile?.context_tokens ?? '', max_output_tokens: initialProfile?.max_output_tokens ?? '',
})
const factLists = [
  { key: 'input', label: 'inputTypes', texts: 'modalities', values: modalities },
  { key: 'output', label: 'outputTypes', texts: 'modalities', values: modalities },
  { key: 'capabilities', label: 'capabilities', texts: 'abilities', values: abilities },
] as const
type FactList = typeof factLists[number]['key']
const choices = reactive<Record<FactList, string[]>>({
  input: [...initialProfile?.input ?? []], output: [...initialProfile?.output ?? []], capabilities: [...initialProfile?.capabilities ?? []],
})
const chosen = (key: FactList) => choices[key].length ? choices[key] : automatic.value[key] ?? []
function toggleFact(key: FactList, value: string) {
  const current = chosen(key)
  choices[key] = current.includes(value) ? current.filter(item => item !== value) : [...current, value]
}
const split = (s: string) => s.split(/[,，]/).map(item => item.trim()).filter(Boolean)

const initialTariff = props.row?.tariff
const tariffEnabled = ref(!!initialTariff)
const mode = ref<PriceTariff['mode']>(initialTariff?.mode ?? 'token')
const fixed = computed(() => tariffEnabled.value && mode.value === 'per_request')
const timezone = ref(initialTariff?.timezone ?? '')
const expression = ref(initialTariff?.expression ?? '')
const rateLabels = {
  write_5m: 'write5m', write_30m: 'write30m', write_1h: 'write1h', write_12h: 'write12h',
  storage_per_hour: 'storagePerHour', image_input: 'imageInput', image_cached: 'imageCached',
  image_output: 'imageOutput', audio_input: 'audioInput', audio_cached: 'audioCached', audio_output: 'audioOutput',
} as const
const rateGroups = [
  { label: 'cacheRates', fields: ['write_5m', 'write_30m', 'write_1h', 'write_12h', 'storage_per_hour'] },
  { label: 'mediaRates', fields: ['image_input', 'image_cached', 'image_output', 'audio_input', 'audio_cached', 'audio_output'] },
] as const
type OptionalRate = keyof typeof rateLabels | 'per_request'
const amounts = reactive<Partial<Record<OptionalRate, number | string>>>({})
const allRates = [...rateGroups.flatMap(group => [...group.fields]), 'per_request'] as const
for (const key of allRates) amounts[key] = initialTariff?.[key] ?? ''
const storageEnabled = computed(() => tariffEnabled.value && !fixed.value && amounts.storage_per_hour !== '')
const pricingState = computed(() => JSON.stringify([form, tariffEnabled.value,
  tariffEnabled.value && [mode.value, amounts, timezone.value, expression.value]]))
const initialState = pricingState.value
const profileOnly = computed(() => !!props.row && (!!initialProfile || profileEnabled.value) && pricingState.value === initialState)

function profileFields(): Pick<PriceEdit, 'profile' | 'clear_profile'> {
  if (!profileEnabled.value) return initialProfile ? { clear_profile: true } : {}
  const icon = profile.icon.trim()
  if (icon && !/^[A-Za-z][A-Za-z0-9_-]{0,39}$/.test(icon)) throw new Error(p('invalidIcon'))
  const display: PriceProfile = { status: profile.status }
  if (profile.display_name.trim()) display.display_name = profile.display_name.trim()
  if (profile.provider.trim()) display.provider = profile.provider.trim()
  if (profile.description.trim()) display.description = profile.description.trim()
  if (icon) display.icon = icon
  if (profileTags.value.trim()) display.tags = split(profileTags.value)
  if (profileEndpoints.value.trim()) display.endpoints = split(profileEndpoints.value)
  for (const key of limitKeys) {
    const raw = String(limits[key] ?? '').trim()
    if (!raw) continue
    const value = Number(raw)
    if (!Number.isSafeInteger(value) || value < 1 || value > 1e9) throw new Error(p('invalidLimit'))
    display[key] = value
  }
  for (const { key } of factLists) if (choices[key].length) display[key] = [...choices[key]]
  return { profile: display }
}

function buildEdit(): PriceEdit {
  if (!form.model.trim() || /\s/.test(form.model.trim())) throw new Error(p('invalidModel'))
  const edit: PriceEdit = { ...form, ...profileFields() }
  if (baseKeys.some(key => !Number.isFinite(form[key]) || form[key] < 0 || form[key] > 1e9)) {
    throw new Error(p('invalidNumber'))
  }
  if (!tariffEnabled.value) {
    if (initialTariff) edit.clear_tariff = true
    return edit
  }
  const tariff: PriceTariff = { mode: mode.value }
  for (const key of allRates) {
    if ((key === 'per_request') !== fixed.value) continue
    const raw = String(amounts[key] ?? '').trim()
    if (!raw) continue
    const value = Number(raw)
    if (!Number.isFinite(value) || value < 0 || value > 1e9) throw new Error(p('invalidNumber'))
    tariff[key] = value
  }
  if (fixed.value && !tariff.per_request) throw new Error(p('invalidFixed'))
  if (mode.value === 'expression') {
    if (!expression.value.trim() || !timezone.value.trim()) throw new Error(p('invalidExpression'))
    try {
      new Intl.DateTimeFormat('en', { timeZone: timezone.value.trim() })
    } catch {
      throw new Error(p('invalidExpression'))
    }
    tariff.expression = expression.value.trim()
    tariff.timezone = timezone.value.trim()
  }
  edit.tariff = tariff
  return edit
}

function failure(error: unknown) {
  return typeof error === 'object' && error && 'message' in error ? String(error.message) : p('failed')
}

function save() {
  if (props.busy) return
  validation.value = ''
  try {
    if (profileOnly.value) {
      emit('save', { model: form.model, profile_only: true, ...profileFields() })
    } else {
      emit('save', buildEdit())
    }
  } catch (error) {
    validation.value = failure(error)
  }
}

const usageLabels = {
  p: 'textInput', c: 'textOutput', cr: 'textRead', cc: 'otherWrite',
  cc5m: 'write5m', cc30m: 'write30m', cc1h: 'write1h', cc12h: 'write12h',
  img: 'imageInput', ic: 'imageCached', io: 'imageOutput',
  ai: 'audioInput', ac: 'audioCached', ao: 'audioOutput', requests: 'requests',
} as const
type UsageKey = keyof typeof usageLabels
const visibleUsage = computed<UsageKey[]>(() => fixed.value ? ['requests'] : Object.keys(usageLabels) as UsageKey[])
const quantities = reactive<Partial<Record<UsageKey, string | number>>>({})
const quoteAt = ref('')
const storageHours = ref<string | number>('')
const quoteBusy = ref(false)
const result = ref<PriceQuote | null>(null)
let version = 0
watch([pricingState, profileEnabled, profile, profileTags, profileEndpoints, limits, choices, quantities, storageHours, quoteAt], () => {
  version++
  result.value = null
  validation.value = ''
}, { deep: true, flush: 'sync' })

async function runQuote() {
  if (quoteBusy.value || props.busy) return
  validation.value = ''
  result.value = null
  const snapshot = version
  try {
    const payload = buildEdit()
    const usage: Record<string, number> = {}
    for (const key of visibleUsage.value) {
      const raw = String(quantities[key] ?? '').trim()
      const value = raw ? Number(raw) : key === 'requests' ? 1 : 0
      if (!Number.isSafeInteger(value) || value < (key === 'requests' ? 1 : 0) || value > 1e12) {
        throw new Error(p('invalidUsage'))
      }
      usage[key] = value
    }
    const hours = storageEnabled.value ? Number(storageHours.value) : 0
    if (!Number.isFinite(hours) || hours < 0 || hours > 1e12) throw new Error(p('invalidStorage'))
    let at: string | undefined
    if (payload.tariff?.mode === 'expression' && quoteAt.value) {
      const date = new Date(quoteAt.value)
      if (!Number.isFinite(date.getTime())) throw new Error(p('invalidDate'))
      at = date.toISOString()
    }
    quoteBusy.value = true
    const quote = await api.quote({
      ...payload, usage, ...(at ? { at } : {}), ...(hours ? { storage_token_hours: hours } : {}),
    })
    if (snapshot === version) result.value = quote
    else validation.value = p('quoteStale')
  } catch (error) {
    validation.value = snapshot === version ? failure(error) : p('quoteStale')
  } finally {
    quoteBusy.value = false
  }
}
</script>

<style scoped>
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
.link { @apply text-sm font-medium text-primary-700 hover:underline dark:text-primary-300; }
</style>
