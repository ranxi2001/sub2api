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

      <div v-if="(initialProfile && !profileEnabled) || (initialTariff && !tariffEnabled)" role="status" data-clear-warning class="rounded-lg bg-amber-50 px-3 py-2 text-amber-900 dark:bg-amber-500/10 dark:text-amber-200">
        <p v-if="initialProfile && !profileEnabled">{{ p('removingProfile') }}</p>
        <p v-if="initialTariff && !tariffEnabled">{{ p('removingTariff') }}</p>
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
          <div v-if="initialProfile" class="flex flex-wrap items-center justify-between gap-2">
            <strong class="font-medium">{{ p('savedProfile') }}</strong>
            <button type="button" class="link" data-testid="clear-profile" @click="profileEnabled = !profileEnabled">{{ p(profileEnabled ? 'removeProfile' : 'undoRemoval') }}</button>
          </div>
          <label v-else class="flex items-center gap-2 font-medium">
            <input v-model="profileEnabled" type="checkbox" />{{ p('profileEnable') }}
          </label>
          <p class="hint">{{ p('profileHint') }}</p>
          <div v-if="profileEnabled" class="grid gap-3 sm:grid-cols-2">
            <CatalogOverrideField v-model="profile.display_name" :label="p('displayName')" data-testid="profile-name" maxlength="128"
              :saved="initialProfile?.display_name" :fallback="form.model" :source="p('model')" />
            <CatalogOverrideField v-model="profile.provider" :label="p('displayProvider')" data-testid="profile-provider" maxlength="128"
              :saved="initialProfile?.provider" :fallback="automatic.vendor || form.provider" :source="automatic.vendor ? p('factsAuto') : p('provider')" />
            <label>
              {{ p('icon') }}
              <div class="mt-1 flex items-center gap-2">
                <PlazaModelIcon :platform="form.provider" :vendor="profile.provider || automatic.vendor" :icon="profile.icon" class="shrink-0" />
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
                <CatalogOverrideField
                  v-for="key in limitKeys" :key="key" v-model="limits[key]" :label="p(limitLabels[key])" :data-testid="'profile-' + key"
                  type="number" min="1" max="1000000000" step="1" :saved="initialProfile?.[key]" :fallback="automatic[key]" :placeholder="p('factsUnknown')"
                />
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
          <div class="flex items-center gap-2">
            <template v-if="initialTariff">
              <strong class="font-medium">{{ p('savedTariff') }}</strong>
              <button type="button" class="link" data-testid="clear-tariff" @click="tariffEnabled = !tariffEnabled">{{ p(tariffEnabled ? 'removeTariff' : 'undoRemoval') }}</button>
            </template>
            <label v-else class="flex items-center gap-2 font-medium">
              <input v-model="tariffEnabled" type="checkbox" />{{ p('tariffEnable') }}
            </label>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priceRules" :user-id="auth.user?.id" />
          </div>
          <span class="hint">{{ p('ledgerCurrency') }} · {{ row?.domestic ? 'CNY' : 'USD' }}</span>
        </div>
        <div v-if="tariffEnabled" class="grid items-end gap-3 sm:grid-cols-2">
          <label>
            {{ p('tariffMode') }}
            <select v-model="mode" data-testid="tariff-mode" class="input mt-1 w-full">
              <option value="token">{{ p('tokenMode') }}</option>
              <option value="rules">{{ p('rulesMode') }}</option>
              <option value="per_request">{{ p('requestMode') }}</option>
              <option value="expression">{{ p('expressionMode') }}</option>
            </select>
          </label>
          <label v-if="fixed">
            {{ p('perRequest') }}
            <span class="mt-1 flex gap-1.5">
              <input v-model="amounts.per_request" data-testid="tariff-per_request" class="input min-w-0 flex-1" type="number" required min="0" step="any" />
              <select v-model="priceUnit" class="input !w-28 shrink-0" :aria-label="p('priceUnit')" data-testid="tariff-unit">
                <option value="">/ {{ p('requestUnit') }}</option>
                <option v-for="unit in units" :key="unit" :value="unit">/ {{ t('customUpstream.units.' + unit) }}</option>
              </select>
            </span>
          </label>
          <label v-if="usesClock">
            {{ p('timeZone') }}
            <input v-model.trim="timezone" data-testid="tariff-timezone" class="input mt-1 w-full" list="price-time-zones" placeholder="Asia/Shanghai" />
            <datalist id="price-time-zones"><option v-for="zone in commonZones" :key="zone" :value="zone" /></datalist>
          </label>
        </div>
        <p v-if="tariffEnabled && !fixed" class="hint" data-testid="tariff-mode-hint">{{ p('modeHints.' + mode) }}</p>
        <p v-if="fixed" class="hint" data-testid="fixed-hint">{{ p(priceUnit ? 'unitPriceHint' : 'fixedHint') }}</p>
        <template v-else>
          <fieldset class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50">
            <h3 class="mb-2 font-medium">{{ p('unit') }}</h3>
            <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <label v-for="key in baseKeys" :key="key" class="min-w-0">
                {{ p(key) }}
                <input v-model.number="form[key]" :data-testid="'base-' + key" required type="number" min="0" max="1000000000" step="any" class="input mt-1 w-full" />
              </label>
            </div>
            <label v-if="tariffEnabled && mode === 'rules'" class="mt-3 block sm:w-1/2">
              {{ p('flatPrice') }}
              <span class="mt-1 flex gap-1.5">
                <input v-model="amounts.per_request" data-testid="tariff-per_request" class="input min-w-0 flex-1" type="number" min="0" step="any" :placeholder="p('flatNone')" />
                <select v-model="priceUnit" class="input !w-28 shrink-0" :aria-label="p('priceUnit')" data-testid="tariff-unit">
                  <option value="">/ {{ p('requestUnit') }}</option>
                  <option v-for="unit in units" :key="unit" :value="unit">/ {{ t('customUpstream.units.' + unit) }}</option>
                </select>
              </span>
              <span class="hint mt-1 block">{{ p('flatHint') }}</span>
            </label>
          </fieldset>
          <p v-if="!tariffEnabled" class="hint">{{ p('unitHelp') }}</p>
          <template v-else>
            <p v-if="!usesClock" class="hint">{{ p('tariffHint') }}</p>
            <component :is="usesClock ? 'details' : 'fieldset'" v-for="group in rateGroups" :key="group.label" :open="usesClock ? group.fields.some(key => amounts[key] !== '') : undefined">
              <component :is="usesClock ? 'summary' : 'legend'" class="mb-2 font-medium" :class="{ 'cursor-pointer': usesClock }">{{ p(group.label) }}</component>
              <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
                <CatalogOverrideField
                  v-for="key in group.fields" :key="key" v-model="amounts[key]" :label="p(rateLabels[key])" :data-testid="'tariff-' + key"
                  type="number" min="0" step="any" :saved="initialTariff?.[key]" :placeholder="p('flatNone')"
                  :fallback="key === 'storage_per_hour' ? undefined : form[rateBase[key]]"
                  :source="key === 'storage_per_hour' ? undefined : t('priceCatalog.inheritedFrom', { field: p(rateBase[key]) })"
                />
              </div>
            </component>
            <PriceExpressionField v-if="mode === 'expression'" v-model="expression" :problem="expressionIssue" :timezone="timezone" :currency="currency" />
            <PriceRulesEditor
              v-else-if="mode === 'rules'" v-model="rules" :base="inheritedPrices" :currency="currency" :problem="ruleIssue" :sources="ruleSources"
            />
            <section v-if="usesClock" class="space-y-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50" data-testid="price-preview" aria-live="polite">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <h3 class="font-medium">{{ p('rules.compareTitle') }}</h3>
                <button v-if="mode === 'rules'" type="button" class="link !text-xs" :disabled="converting" data-testid="rules-to-expression" @click="convertToExpression">{{ p('rules.convert') }}</button>
              </div>
              <p class="hint">{{ quoteAt ? t('priceCatalog.rules.compareAt', { time: quoteAt.replace('T', ' ') }) : p('rules.compareNow') }}</p>
              <PriceQuoteTable v-if="preview?.compare" :rows="preview.compare" :currency="preview.currency" />
              <p v-else class="hint" data-testid="preview-note">{{ previewNote || p('rules.compareWaiting') }}</p>
            </section>
          </template>
        </template>
        <button type="button" class="link" @click="section = 'quoteTitle'">{{ p('quoteTitle') }} →</button>
      </div>

      <div v-show="section === 'quoteTitle'" class="space-y-4" data-testid="catalog-quote">
        <p class="hint">{{ p('quoteHint') }}</p>
        <div v-if="!fixed" class="flex flex-wrap items-center gap-1.5 text-xs">
          <span class="text-gray-500 dark:text-dark-300">{{ p('rules.usageSamples') }}</span>
          <button v-for="(sample, name) in usageSamples" :key="name" type="button" class="link !text-xs" :data-testid="'usage-sample-' + name" @click="fillUsage(sample)">{{ p('rules.usageSample.' + name) }}</button>
        </div>
        <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <label v-for="key in visibleUsage" :key="key" class="min-w-0 text-xs">
            {{ p(usageLabels[key]) }} <code class="text-gray-500 dark:text-dark-300">{{ key }}</code>
            <input
              v-model="quantities[key]" :data-testid="'usage-' + key" type="number"
              :min="least(key)" step="1" :placeholder="String(least(key))" class="input mt-1 w-full"
            />
          </label>
          <label v-if="storageEnabled" class="min-w-0 text-xs">
            {{ p('storageHours') }}
            <input v-model="storageHours" data-testid="usage-storage" type="number" min="0" step="any" placeholder="0" class="input mt-1 w-full" />
          </label>
        </div>
        <div v-if="usesClock" class="grid gap-3 sm:grid-cols-3">
          <label class="min-w-0 text-xs">
            {{ p('quoteAt') }}
            <input v-model="quoteAt" data-testid="quote-at" type="datetime-local" class="input mt-1 w-full" />
          </label>
          <label class="min-w-0 text-xs">
            {{ p('rules.fields.service_tier') }}
            <select v-model="simulation.service_tier" data-testid="quote-tier" class="input mt-1 w-full">
              <option v-for="tier in serviceTiers" :key="tier" :value="tier === 'standard' ? '' : tier">{{ t('modelPlaza.rules.serviceTiers.' + tier) }}</option>
            </select>
          </label>
          <label class="min-w-0 text-xs">
            {{ p('rules.fields.effort') }}
            <select v-model="simulation.effort" data-testid="quote-effort" class="input mt-1 w-full">
              <option value="">{{ p('rules.notSet') }}</option>
              <option v-for="effort in efforts" :key="effort" :value="effort">{{ effort }}</option>
            </select>
          </label>
          <label class="text-xs sm:col-span-3">
            {{ p('rules.requestBody') }}
            <textarea v-model="simulation.request" data-testid="quote-request" class="input mt-1 w-full font-mono text-xs" rows="3" spellcheck="false" placeholder="{&quot;thinking&quot;: {&quot;type&quot;: &quot;enabled&quot;}}" />
          </label>
          <label v-if="readsHeaders" class="text-xs sm:col-span-3">
            {{ p('rules.requestHeaders') }}
            <textarea v-model="simulation.headers" data-testid="quote-headers" class="input mt-1 w-full font-mono text-xs" rows="2" spellcheck="false" placeholder="x-plan: gold" />
          </label>
        </div>
        <button type="button" class="btn btn-secondary" :disabled="busy || quoteBusy" @click="runQuote">{{ p('quoteButton') }}</button>
        <div v-if="result" role="status" class="space-y-1 rounded-xl bg-primary-50 p-4 dark:bg-primary-500/10">
          <p class="font-semibold text-primary-800 dark:text-primary-200">{{ p('quoteAmount') }} · {{ result.currency }} {{ number(result.amount) }}</p>
          <p v-if="!fixed" class="hint">{{ p('quoteBase') }} · {{ result.currency }} {{ number(result.base) }}</p>
          <p v-if="storageEnabled" class="hint">{{ p('storageSubtotal') }} · {{ result.currency }} {{ number(result.storage ?? 0) }}</p>
          <ol v-if="result.steps?.length" class="space-y-1 border-t border-primary-200/60 pt-2 text-xs dark:border-primary-500/20" data-testid="quote-steps">
            <li v-for="(step, index) in result.steps" :key="index" class="flex flex-wrap justify-between gap-x-4">
              <span>{{ stepText(step) }}</span>
              <span class="tabular-nums">{{ result.currency }} {{ number(step.amount) }}</span>
            </li>
          </ol>
          <p v-else-if="result.matched?.length" class="hint" data-testid="quote-matched">{{ p('rules.matched') }} · {{ result.matched.join(' + ') }}</p>
        </div>
        <PriceQuoteTable v-if="result?.compare" :rows="result.compare" :currency="result.currency" />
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
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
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
  type PriceProfileEdit, type PriceTariff, type PriceQuote, type PriceQuoteRequest, type PriceQuoteStep,
} from '@/api/admin/priceCatalog'
import { units } from './customUpstream/customApiDraft'
import CatalogOverrideField from './CatalogOverrideField.vue'
import PriceExpressionField from './priceRules/PriceExpressionField.vue'
import PriceQuoteTable from './priceRules/PriceQuoteTable.vue'
import PriceRulesEditor from './priceRules/PriceRulesEditor.vue'
import { expressionProblem, priceErrorText, type ExpressionProblem } from './priceRules/priceErrors'
import { efforts, fromDraft, rateBase, rateGroups, rateLabels, RuleProblem, serviceTiers, toDraft, type RuleKind } from './priceRules/rulesDraft'

const props = defineProps<{ row: PriceRow | null; rows?: PriceRow[]; error: string; busy: boolean }>()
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
const rules = ref(toDraft(initialTariff?.rules))
const usesClock = computed(() => tariffEnabled.value && (mode.value === 'expression' || mode.value === 'rules'))
const currency = computed(() => props.row?.domestic ? 'CNY' : 'USD')
const commonZones = ['Asia/Shanghai', 'Asia/Tokyo', 'Asia/Singapore', 'Europe/London', 'Europe/Berlin', 'America/New_York', 'America/Los_Angeles', 'UTC']
const ruleSources = computed(() => (props.rows ?? []).flatMap(({ model, tariff }) =>
  tariff?.mode === 'rules' && tariff.rules && model !== props.row?.model ? [{ model, rules: tariff.rules }] : []))
const ruleIssue = ref<RuleProblem | null>(null)
const expressionIssue = ref<ExpressionProblem | null>(null)
watch(usesClock, uses => {
  if (uses && !timezone.value) timezone.value = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
})
type OptionalRate = keyof typeof rateLabels
const amounts = reactive<Partial<Record<OptionalRate, number | string>>>({})
const allRates = [...rateGroups.flatMap(group => [...group.fields]), 'per_request'] as const
for (const key of allRates) amounts[key] = initialTariff?.[key] ?? ''
const priceUnit = ref<PriceTariff['unit'] | ''>(initialTariff?.unit ?? '')
const inheritedPrices = computed(() => {
  const { input, output, read, write } = form
  return { ...amounts, input, output, read, write }
})
const storageEnabled = computed(() => tariffEnabled.value && !fixed.value && amounts.storage_per_hour !== '')
const pricingState = computed(() => JSON.stringify([form, tariffEnabled.value,
  tariffEnabled.value && [mode.value, amounts, priceUnit.value, timezone.value, expression.value, mode.value === 'rules' && rules.value]]))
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
  if (tariffEnabled.value) edit.tariff = buildTariff()
  else if (initialTariff) edit.clear_tariff = true
  return edit
}

function buildTariff(): PriceTariff {
  const tariff: PriceTariff = { mode: mode.value }
  for (const key of allRates) {
    if (key === 'per_request' ? !fixed.value && mode.value !== 'rules' : fixed.value) continue
    const raw = String(amounts[key] ?? '').trim()
    if (!raw) continue
    const value = Number(raw)
    if (!Number.isFinite(value) || value < 0 || value > 1e9) throw new Error(p('invalidNumber'))
    tariff[key] = value
  }
  if (fixed.value && !tariff.per_request) throw new Error(p('invalidFixed'))
  if (priceUnit.value && tariff.per_request) tariff.unit = priceUnit.value
  if (usesClock.value) {
    const problem = p(mode.value === 'expression' ? 'invalidExpression' : 'rules.invalidZone')
    if ((mode.value === 'expression' && !expression.value.trim()) || !timezone.value.trim()) throw new Error(problem)
    try {
      new Intl.DateTimeFormat('en', { timeZone: timezone.value.trim() })
    } catch {
      throw new Error(problem)
    }
    if (mode.value === 'expression') tariff.expression = expression.value.trim()
    else tariff.rules = fromDraft(rules.value)
    tariff.timezone = timezone.value.trim()
  }
  return tariff
}

function ruleText({ kind, index, code }: RuleProblem) {
  const text = p('rules.problems.' + code)
  return kind === 'rules' ? text : t('priceCatalog.rules.problemIn.' + kind, { number: index + 1, text })
}

// Marks the rule or the place in the expression, and returns the message.
function failure(error: unknown) {
  if (error instanceof RuleProblem) {
    ruleIssue.value = error
    return ruleText(error)
  }
  const { reason, metadata } = (error ?? {}) as { reason?: string; metadata?: Record<string, string> }
  if (reason === 'INVALID_PRICE_RULE' && metadata) {
    const kinds: Record<string, RuleKind> = { tier: 'tiers', adjustment: 'adjustments' }
    ruleIssue.value = new RuleProblem(kinds[metadata.kind] ?? 'rules', Number(metadata.index) || 0, 'server')
  }
  expressionIssue.value = expressionProblem(error, expression.value, t)
  return priceErrorText(error, t)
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
    if (error instanceof RuleProblem) section.value = 'tariffTitle'
  }
}

const usageLabels = {
  p: 'textInput', c: 'textOutput', cr: 'textRead', cc: 'otherWrite',
  cc5m: 'write5m', cc30m: 'write30m', cc1h: 'write1h', cc12h: 'write12h',
  img: 'imageInput', ic: 'imageCached', io: 'imageOutput',
  ai: 'audioInput', ac: 'audioCached', ao: 'audioOutput', requests: 'requests', units: 'meteredUnits',
} as const
type UsageKey = keyof typeof usageLabels
const visibleUsage = computed<UsageKey[]>(() => fixed.value ? [priceUnit.value ? 'units' : 'requests']
  : (Object.keys(usageLabels) as UsageKey[]).filter(key => key !== 'units' || mode.value === 'rules' && String(amounts.per_request ?? '') !== '' || /\bunits\b/.test(expression.value)))
const least = (key: UsageKey) => key === 'requests' || fixed.value ? 1 : 0
const quantities = reactive<Partial<Record<UsageKey, string | number>>>({})
const quoteAt = ref('')
const usageSamples: Record<string, Partial<Record<UsageKey, number>>> = {
  chat: { p: 1000, c: 500 }, cached: { p: 2000, cr: 50000, c: 800 }, long: { p: 300000, c: 2000 },
}
function fillUsage(sample: Partial<Record<UsageKey, number>>) {
  for (const key of visibleUsage.value) quantities[key] = sample[key] ?? ''
}
const simulation = reactive({ service_tier: '', effort: '', request: '', headers: '' })
const readsHeaders = computed(() => mode.value === 'expression' ? /\bheader\s*\(/.test(expression.value)
  : [...rules.value.tiers, ...rules.value.adjustments].some(rule => rule.when.some(item => item.field === 'header')))
const storageHours = ref<string | number>('')
const quoteBusy = ref(false)
const result = ref<PriceQuote | null>(null)
let version = 0
watch([pricingState, profileEnabled, profile, profileTags, profileEndpoints, limits, choices, quantities, storageHours, quoteAt, simulation], () => {
  version++
  result.value = null
  validation.value = ''
  ruleIssue.value = null
  expressionIssue.value = null
}, { deep: true, flush: 'sync' })

// The time and request that a quote is about.
function simulated(): Partial<PriceQuoteRequest> {
  if (!usesClock.value) return {}
  const out: Partial<PriceQuoteRequest> = {}
  if (quoteAt.value) {
    const date = new Date(quoteAt.value)
    if (!Number.isFinite(date.getTime())) throw new Error(p('invalidDate'))
    out.at = date.toISOString()
  }
  if (simulation.service_tier) out.service_tier = simulation.service_tier
  if (simulation.effort) out.effort = simulation.effort
  if (simulation.request.trim()) {
    try {
      out.request = JSON.parse(simulation.request)
    } catch {
      throw new Error(p('rules.invalidRequest'))
    }
  }
  if (readsHeaders.value && simulation.headers.trim()) {
    out.headers = Object.fromEntries(simulation.headers.split('\n').filter(line => line.includes(':')).map(line => {
      const at = line.indexOf(':')
      return [line.slice(0, at).trim(), line.slice(at + 1).trim()]
    }))
  }
  return out
}

function stepText({ kind, name, value = 0 }: PriceQuoteStep) {
  if (kind === 'tier') return t('priceCatalog.rules.steps.tier', { name: name || p('rules.basePrice') })
  return t('priceCatalog.rules.steps.' + kind, { name, value: number(value) })
}

// While editing, show what the draft would charge at several context sizes.
const preview = ref<PriceQuote | null>(null)
const previewNote = ref('')
const converting = ref(false)
let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewVersion = 0
const draftQuote = (): PriceQuoteRequest => ({
  ...form, model: form.model.trim() || 'preview', tariff: buildTariff(), usage: { p: 1000, c: 1000 }, ...simulated(),
})
async function runPreview() {
  const current = ++previewVersion
  try {
    const quote = await api.quote({ ...draftQuote(), compare: true })
    if (current !== previewVersion) return
    preview.value = quote
    previewNote.value = ''
  } catch (error) {
    if (current !== previewVersion) return
    preview.value = null
    if (error instanceof RuleProblem) previewNote.value = ruleText(error)
    else if (mode.value === 'expression' && !expression.value.trim()) previewNote.value = ''
    else previewNote.value = failure(error)
  }
}
watch([pricingState, quoteAt, simulation, section], () => {
  clearTimeout(previewTimer)
  previewVersion++
  if (usesClock.value && section.value === 'tariffTitle') previewTimer = setTimeout(runPreview, 500)
}, { deep: true })
onBeforeUnmount(() => {
  clearTimeout(previewTimer)
  previewVersion++
})

// The rules stay in the form, so choosing the rules mode again goes back.
async function convertToExpression() {
  validation.value = ''
  converting.value = true
  const snapshot = version
  try {
    const quote = await api.quote(draftQuote())
    if (snapshot !== version || !quote.expression) return
    expression.value = quote.expression
    mode.value = 'expression'
  } catch (error) {
    validation.value = failure(error)
  } finally {
    converting.value = false
  }
}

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
      const value = raw ? Number(raw) : least(key)
      if (!Number.isSafeInteger(value) || value < least(key) || value > 1e12) {
        throw new Error(p('invalidUsage'))
      }
      usage[key] = value
    }
    const hours = storageEnabled.value ? Number(storageHours.value) : 0
    if (!Number.isFinite(hours) || hours < 0 || hours > 1e12) throw new Error(p('invalidStorage'))
    const request: PriceQuoteRequest = {
      ...payload, usage, ...simulated(), ...(usesClock.value ? { compare: true } : {}), ...(hours ? { storage_token_hours: hours } : {}),
    }
    quoteBusy.value = true
    const quote = await api.quote(request)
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
