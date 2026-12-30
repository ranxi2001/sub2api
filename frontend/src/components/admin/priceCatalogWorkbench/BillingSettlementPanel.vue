<template>
  <div class="flex items-center justify-between gap-3" :aria-label="w('settlementTitle')">
    <div class="flex min-w-0 items-center gap-3">
      <div class="hidden size-9 shrink-0 place-items-center rounded-lg bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200 sm:grid">
        <Icon name="calculator" size="md" />
      </div>
      <div class="min-w-0">
        <h2 class="flex flex-wrap items-center gap-1.5 text-sm font-semibold text-gray-950 dark:text-white">
          {{ w('settlementTitle') }}
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.billingSettlement" :user-id="userId" />
        </h2>
        <p v-if="loading" class="settings-subtitle" role="status">{{ w('settlementLoading') }}</p>
        <p v-else-if="!settings" class="settings-subtitle" role="status">{{ w(needsUpgrade ? 'settlementUpgrade' : 'settlementUnavailable') }}</p>
        <p v-else class="settings-subtitle">
          <strong class="font-medium text-gray-800 dark:text-dark-100">{{ settings.currency }}</strong>
          <span v-if="settings.usdToCnyRate > 0"> · 1 USD = {{ formattedRate(settings.usdToCnyRate) }} CNY</span>
        </p>
      </div>
    </div>
    <button v-if="settings" type="button" class="btn btn-secondary shrink-0" aria-haspopup="dialog" @click="open">
      {{ w('settlementConfigure') }}
    </button>
    <button v-else-if="!loading" type="button" class="btn btn-secondary shrink-0" @click="load">
      {{ p('reload') }}
    </button>
  </div>

  <BaseDialog :show="show" :title="w('settlementTitle')" :description="w('settlementDescription')" @close="close">
    <form id="billing-settlement-form" class="space-y-5" novalidate @submit.prevent="save">
      <fieldset>
        <legend class="mb-2 text-sm font-semibold text-gray-900 dark:text-white">{{ w('settlementCurrency') }}</legend>
        <div class="grid grid-cols-2 gap-2">
          <label v-for="currency in currencies" :key="currency" class="currency-choice">
            <input v-model="draftCurrency" type="radio" name="billing-settlement-currency" :value="currency" :disabled="saving" />
            <span>{{ w(currency === 'CNY' ? 'settlementCny' : 'settlementUsd') }}</span>
          </label>
        </div>
      </fieldset>
      <label class="block text-sm font-medium text-gray-900 dark:text-white">
        {{ w('settlementRate') }}
        <span class="mt-1.5 flex items-center gap-2">
          <span class="shrink-0 text-gray-600 dark:text-dark-300">1 USD =</span>
          <input v-model="draftRate" type="number" class="input min-w-0 flex-1 tabular-nums" :min="draftCurrency === 'CNY' ? minRate : 0" :max="maxRate" step="any"
            inputmode="decimal" placeholder="7.2" :disabled="saving" data-testid="settlement-rate" @input="error = ''" />
          <span class="text-gray-600 dark:text-dark-300">CNY</span>
        </span>
      </label>
      <div v-if="validRate && Number(draftRate) > 0" class="rounded-lg bg-primary-50 px-3 py-2 text-sm text-primary-900 dark:bg-primary-500/10 dark:text-primary-200">
        {{ w('settlementExample', { amount: formattedRate(Number(draftRate) * 10) }) }}
      </div>
      <p class="text-sm text-gray-600 dark:text-dark-300">{{ w('settlementBalance') }}</p>
      <p v-if="error" role="alert" class="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-800 dark:bg-red-950 dark:text-red-200">{{ error }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ p('cancel') }}</button>
      <button type="submit" form="billing-settlement-form" class="btn btn-primary" :disabled="saving">
        {{ saving ? w('saving') : p('save') }}
      </button>
    </template>
  </BaseDialog>
  <TotpStepUpDialog v-if="stepUp.visible.value" :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { settlementSettingsAPI, type BillingCurrency, type SettlementSettings } from '@/api/admin/settlementSettings'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpBlocked, isStepUpCancelled, stepUpBlockReason, useStepUp } from '@/composables/useStepUp'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { priceErrorText } from '@/components/admin/priceRules/priceErrors'

const props = defineProps<{ settings?: SettlementSettings; userId?: number | null }>()
const emit = defineEmits<{ loaded: [value: SettlementSettings]; saved: [] }>()
const { t, locale } = useI18n()
const stepUp = useStepUp()
const p = (key: string) => t('priceCatalog.' + key)
const w = (key: string, values: Record<string, string> = {}) => t('priceCatalog.workbench.' + key, values)
const currencies: BillingCurrency[] = ['USD', 'CNY']
const minRate = 0.000001
const maxRate = 1_000_000
const show = ref(false)
const loading = ref(true)
const needsUpgrade = ref(false)
const saving = ref(false)
const error = ref('')
const draftCurrency = ref<BillingCurrency>('USD')
const draftRate = ref<number | string>('')
const validRate = computed(() => {
  const rate = Number(draftRate.value)
  return Number.isFinite(rate) && (rate >= minRate && rate <= maxRate || rate === 0 && draftCurrency.value === 'USD')
})
const formattedRate = (value: number) => value.toLocaleString(locale.value, { maximumSignificantDigits: 12 })

async function load() {
  loading.value = true
  needsUpgrade.value = false
  try {
    emit('loaded', await settlementSettingsAPI.get())
  } catch (cause) {
    needsUpgrade.value = (cause as { status?: number } | undefined)?.status === 404
  } finally {
    loading.value = false
  }
}

function open() {
  if (!props.settings) return
  draftCurrency.value = props.settings.currency
  draftRate.value = props.settings.usdToCnyRate || ''
  error.value = ''
  show.value = true
}

function close() {
  if (!saving.value) show.value = false
}

async function save() {
  if (saving.value) return
  if (!validRate.value) {
    error.value = w('settlementInvalidRate')
    return
  }
  error.value = ''
  saving.value = true
  try {
    const settings = { currency: draftCurrency.value, usdToCnyRate: Number(draftRate.value) }
    emit('loaded', await stepUp.run(() => settlementSettingsAPI.update(settings)))
    emit('saved')
    show.value = false
  } catch (cause) {
    if (isStepUpBlocked(cause)) {
      error.value = t(stepUpBlockReason(cause) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
        ? 'stepUp.adminApiKeyForbidden' : 'stepUp.notEnabled')
    } else if (!isStepUpCancelled(cause)) {
      error.value = priceErrorText(cause, t)
    }
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.settings-subtitle {
  @apply mt-0.5 text-xs text-gray-500 dark:text-dark-300;
}
.currency-choice {
  @apply flex cursor-pointer items-center gap-2 rounded-lg border border-gray-200 px-3 py-2.5 text-sm has-[:checked]:border-primary-500 has-[:checked]:bg-primary-50 dark:border-dark-600 dark:has-[:checked]:bg-primary-500/15;
}
</style>
