<template>
  <BaseDialog :show="!resetting" :title="row ? p('edit') : p('add')" :description="row?.model" width="extra-wide" @close="emit('close')">
    <template #header="{ titleId }">
      <div class="flex flex-wrap items-center gap-3">
        <h3 :id="titleId" class="modal-title">{{ row ? p('edit') : p('add') }}</h3>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.pricingModelEditor" :user-id="auth.user?.id" />
      </div>
    </template>
    <form id="global-price-edit" class="space-y-4 text-sm" novalidate @submit.prevent="save">
      <div v-if="!row" class="grid gap-3 sm:grid-cols-2">
        <label class="font-medium">
          {{ p('model') }}
          <input v-model.trim="form.model" required maxlength="512" data-testid="catalog-model-id" class="input mt-1 w-full font-mono" />
        </label>
        <label class="font-medium">
          {{ p('provider') }}
          <input v-model.trim="form.provider" maxlength="128" class="input mt-1 w-full" />
        </label>
      </div>
      <nav class="grid grid-cols-3 gap-1 rounded-xl border border-gray-200 bg-gray-50 p-1 dark:border-dark-700 dark:bg-dark-900" :aria-label="e('sections')">
        <button
          v-for="item in sections" :key="item" type="button" :aria-pressed="section === item"
          :data-testid="'catalog-tab-' + item" class="rounded-lg px-2 py-2.5 text-sm font-medium transition"
          :class="section === item
            ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-200'
            : 'text-gray-600 hover:text-primary-700 dark:text-dark-200'"
          @click="section = item"
        >{{ e(item) }}</button>
      </nav>
      <div v-if="(profile.initialProfile && !profileEnabled) || (prices.initialTariff && !tariffEnabled)" role="status" data-clear-warning class="rounded-lg bg-amber-50 px-3 py-2 text-amber-900 dark:bg-amber-500/10 dark:text-amber-200">
        <p v-if="profile.initialProfile && !profileEnabled">{{ p('removingProfile') }}</p>
        <p v-if="prices.initialTariff && !tariffEnabled">{{ p('removingTariff') }}</p>
      </div>
      <p v-if="validation || error" role="alert" class="rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-950 dark:text-red-200">{{ validation || error }}</p>

      <CatalogPricesSection v-show="section === 'tariffTitle'" :draft="prices" :quote="quote" />
      <div v-show="section === 'profileTitle'" class="space-y-3">
        <label v-if="row" class="block max-w-sm font-medium">
          {{ p('provider') }}
          <input v-model.trim="form.provider" maxlength="128" class="input mt-1 w-full" />
        </label>
        <CatalogProfileSection :draft="profile" :form="form" />
        <p v-if="profileOnly" class="text-xs text-gray-500 dark:text-dark-300" data-testid="catalog-profile-only">{{ p('profileOnly') }}</p>
      </div>
      <CatalogQuoteSection v-show="section === 'quoteTitle'" :prices="prices" :quote="quote" :busy="busy" />
    </form>
    <template #footer>
      <button v-if="row?.source === 'manual'" class="mr-auto text-sm font-medium text-primary-700 hover:underline dark:text-primary-300" :disabled="busy" @click="resetting = true">{{ p('reset') }}</button>
      <button class="btn btn-secondary" :disabled="busy" @click="emit('close')">{{ p('cancel') }}</button>
      <button type="submit" form="global-price-edit" class="btn btn-primary" :disabled="busy">{{ p(profileOnly && section === 'profileTitle' ? 'saveProfile' : 'save') }}</button>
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
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PriceEdit, PriceProfileEdit, PriceRow } from '@/api/admin/priceCatalog'
import type { SettlementSettings } from '@/api/admin/settlementSettings'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import CatalogPricesSection from './priceCatalogEditor/CatalogPricesSection.vue'
import CatalogProfileSection from './priceCatalogEditor/CatalogProfileSection.vue'
import CatalogQuoteSection from './priceCatalogEditor/CatalogQuoteSection.vue'
import { useCatalogPriceDraft, type EditorSection } from './priceCatalogEditor/useCatalogPriceDraft'
import { useCatalogProfileDraft } from './priceCatalogEditor/useCatalogProfileDraft'
import { useCatalogQuoteDraft } from './priceCatalogEditor/useCatalogQuoteDraft'
import { expressionProblem, priceErrorText } from './priceRules/priceErrors'
import { RuleProblem, type RuleKind } from './priceRules/rulesDraft'

const props = defineProps<{
  row: PriceRow | null; rows?: PriceRow[]; error: string; busy: boolean;
  settlement?: SettlementSettings; initialSection?: EditorSection;
}>()
const emit = defineEmits<{ close: []; reset: []; save: [edit: PriceEdit | PriceProfileEdit] }>()
const { t } = useI18n()
const auth = useAuthStore()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => t('priceCatalog.editorWorkspace.' + key)
const resetting = ref(false)
const sections: EditorSection[] = ['tariffTitle', 'profileTitle', 'quoteTitle']
const section = ref<EditorSection>(props.initialSection ?? 'tariffTitle')
const validation = ref('')

const prices = useCatalogPriceDraft(props.row, () => props.rows, () => props.settlement, p)
const { form, tariffEnabled, pricingChanged, ruleIssue, expressionIssue, expression } = prices
const profile = useCatalogProfileDraft(props.row, p)
const { initialProfile, profileEnabled, profileFields } = profile
const profileState = computed(() => JSON.stringify([
  profileEnabled.value, profile.profile, profile.profileTags.value, profile.profileEndpoints.value, profile.limits, profile.choices,
]))
const profileOnly = computed(() => !!props.row && (!!initialProfile || profileEnabled.value) && !pricingChanged.value)
const buildEdit = (): PriceEdit => ({ ...prices.buildPriceEdit(), ...profileFields() })

function report(error: unknown) {
  if (error instanceof RuleProblem) {
    ruleIssue.value = error
    const text = p('rules.problems.' + error.code)
    return error.kind === 'rules' ? text : t('priceCatalog.rules.problemIn.' + error.kind, { number: error.index + 1, text })
  }
  const { reason, metadata } = (error ?? {}) as { reason?: string; metadata?: Record<string, string> }
  if (reason === 'INVALID_PRICE_RULE' && metadata) {
    const kinds: Record<string, RuleKind> = { tier: 'tiers', adjustment: 'adjustments' }
    ruleIssue.value = new RuleProblem(kinds[metadata.kind] ?? 'rules', Number(metadata.index) || 0, 'server')
  }
  expressionIssue.value = expressionProblem(error, expression.value, t)
  return priceErrorText(error, t)
}

const quote = useCatalogQuoteDraft({
  prices, section, settlement: () => props.settlement, busy: () => props.busy, profileState, buildEdit, report, validation, p,
})

function save() {
  if (props.busy) return
  validation.value = ''
  try {
    if (profileOnly.value) emit('save', { model: form.model, profile_only: true, ...profileFields() })
    else emit('save', buildEdit())
  } catch (error) {
    validation.value = report(error)
    if (error instanceof RuleProblem || [p('invalidNumber'), p('invalidFixed'), p('invalidExpression'), p('rules.invalidZone')].includes(validation.value)) section.value = 'tariffTitle'
    else if ([p('invalidIcon'), p('invalidLimit')].includes(validation.value)) section.value = 'profileTitle'
  }
}
</script>
