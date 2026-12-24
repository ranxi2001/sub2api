<template>
  <BaseDialog
    :show="show"
    :title="editing ? t('admin.settings.payment.editProvider') : t('admin.settings.payment.createProvider')"
    width="wide"
    @close="emit('close')"
  >
    <form id="provider-form" @submit.prevent="handleSave" class="space-y-4">
      <!-- Name + Key -->
      <div class="grid grid-cols-2 gap-4">
        <div>
          <label class="input-label">
            {{ t('admin.settings.payment.providerName') }}
            <span class="text-red-500">*</span>
          </label>
          <input v-model="form.name" type="text" class="input" required />
        </div>
        <div>
          <label class="input-label">
            {{ t('admin.settings.payment.providerKey') }}
            <span class="text-red-500">*</span>
          </label>
          <Select
            v-model="form.provider_key"
            :options="(!!editing ? allKeyOptions : enabledKeyOptions) as SelectOption[]"
            :disabled="!!editing"
            @change="onKeyChange"
          />
        </div>
      </div>

      <!-- Toggles + Payment mode + Supported types (single row) -->
      <div class="flex flex-wrap items-center gap-x-5 gap-y-2">
        <ToggleSwitch :label="t('common.enabled')" :checked="form.enabled" @toggle="form.enabled = !form.enabled" />
        <ToggleSwitch v-if="supportsRefunds" :label="t('admin.settings.payment.refundEnabled')" :checked="form.refund_enabled" @toggle="form.refund_enabled = !form.refund_enabled; if (!form.refund_enabled) form.allow_user_refund = false" />
        <ToggleSwitch v-if="supportsRefunds && form.refund_enabled" :label="t('admin.settings.payment.allowUserRefund')" :checked="form.allow_user_refund" @toggle="form.allow_user_refund = !form.allow_user_refund" />
        <div v-if="supportsPaymentMode" class="flex items-center gap-2">
          <span class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.paymentMode') }}</span>
          <div class="flex gap-1.5">
            <button
              v-for="mode in paymentModeOptions"
              :key="mode.value"
              type="button"
              @click="form.payment_mode = mode.value"
              :class="[
                'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all',
                form.payment_mode === mode.value
                  ? 'border-primary-500 bg-primary-500 text-white shadow-sm'
                  : 'border-gray-300 bg-white text-gray-600 hover:border-gray-400 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300 dark:hover:border-dark-500',
              ]"
            >{{ mode.label }}</button>
          </div>
        </div>
        <div v-if="availableTypes.length > 1" class="flex items-center gap-2">
          <span class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.supportedTypes') }}</span>
          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="pt in availableTypes"
              :key="pt.value"
              type="button"
              @click="toggleType(pt.value)"
              :class="[
                'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all',
                isTypeSelected(pt.value)
                  ? 'border-primary-500 bg-primary-500 text-white shadow-sm'
                  : 'border-gray-300 bg-white text-gray-600 hover:border-gray-400 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300 dark:hover:border-dark-500',
              ]"
            >{{ pt.label }}</button>
          </div>
        </div>
      </div>

      <div v-if="form.provider_key === 'bepusdt'" class="space-y-2">
        <div class="flex items-center gap-2">
          <label class="input-label mb-0">{{ t('admin.settings.payment.field_mode') }}</label>
          <NewFeatureBadge
            v-if="userId != null"
            :notice-id="NEW_FEATURE_NOTICES.bepusdtPayment"
            :user-id="userId"
          />
        </div>
        <select v-model="config.mode" class="input" data-testid="bepusdt-mode">
          <option value="embedded">{{ t('admin.settings.payment.bepusdtEmbedded') }}</option>
          <option value="external">{{ t('admin.settings.payment.bepusdtExternal') }}</option>
        </select>
        <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
          {{ t(config.mode === 'embedded' ? 'admin.settings.payment.bepusdtEmbeddedHint' : 'admin.settings.payment.bepusdtHint') }}
        </p>
      </div>

      <div v-if="form.provider_key === 'easypay'" class="space-y-3 rounded-lg border border-gray-100 p-3 dark:border-dark-700">
        <div class="flex items-center justify-between gap-3">
          <div>
            <h5 class="text-sm font-medium text-gray-900 dark:text-white">
              {{ t('admin.settings.payment.easypayCustomMethods') }}
            </h5>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.settings.payment.easypayCustomMethodsHint') }}
            </p>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" @click="addEasyPayCustomMethod">
            {{ t('admin.settings.payment.addCustomMethod') }}
          </button>
        </div>
        <div v-if="easyPayCustomMethods.length" class="space-y-2">
          <div
            v-for="(method, index) in easyPayCustomMethods"
            :key="index"
            class="grid grid-cols-[1fr_1fr_1fr_auto] items-end gap-2"
          >
            <div>
              <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.customMethodType') }}</label>
              <input v-model="method.type" type="text" class="input mt-0.5" placeholder="credit_card" />
            </div>
            <div>
              <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.customMethodUpstreamType') }}</label>
              <input v-model="method.upstreamType" type="text" class="input mt-0.5" placeholder="credit_card" />
            </div>
            <div>
              <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.customMethodDisplayName') }}</label>
              <input v-model="method.displayName" type="text" class="input mt-0.5" :placeholder="t('admin.settings.payment.customMethodDisplayNamePlaceholder')" />
            </div>
            <button
              type="button"
              class="rounded-lg border border-red-200 px-2.5 py-2 text-xs font-medium text-red-600 transition-colors hover:bg-red-50 dark:border-red-800/60 dark:text-red-300 dark:hover:bg-red-900/20"
              @click="removeEasyPayCustomMethod(index)"
            >
              {{ t('common.delete') }}
            </button>
          </div>
        </div>
      </div>


      <div v-if="form.provider_key === 'binance_pay'" class="space-y-2 rounded-lg bg-amber-50 p-4 dark:bg-amber-950">
        <div class="flex items-center gap-2">
          <span class="text-sm font-medium">{{ t('admin.settings.payment.providerBinancePay') }}</span>
          <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.binanceUIDPayment" :user-id="userId" />
        </div>
        <p class="text-sm leading-relaxed">{{ t('admin.settings.payment.binancePayHint') }}</p>
      </div>
      <div v-if="form.provider_key === 'okx_pay'" class="space-y-2 rounded-lg bg-amber-50 p-4 dark:bg-amber-950">
        <div class="flex items-center gap-2">
          <span class="text-sm font-medium">{{ t('admin.settings.payment.providerOKXPay') }}</span>
          <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.okxUIDPayment" :user-id="userId" />
        </div>
        <p class="text-sm leading-relaxed">{{ t('admin.settings.payment.okxPayHint') }}</p>
      </div>

      <div v-if="form.provider_key === 'qufu'" class="rounded-lg border border-primary-200 bg-primary-50 p-3 dark:border-primary-800 dark:bg-primary-900/20" data-testid="qufu-split-hint">
        <div class="flex flex-wrap items-center gap-2 text-sm font-semibold text-primary-800 dark:text-primary-200">
          <span>{{ t('admin.settings.payment.providerQufu') }}</span>
          <a href="https://www.5fbao.com/" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 underline underline-offset-4" data-testid="wanfubao-website">
            www.5fbao.com <span aria-hidden="true">↗</span>
          </a>
          <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.wanfubaoPayment" :user-id="userId" />
        </div>
        <p class="mt-1 text-xs leading-relaxed text-gray-600 dark:text-gray-300">{{ t('admin.settings.payment.qufuHint') }}</p>
      </div>

      <!-- Config fields -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-700">
        <div class="mb-3 flex items-center gap-2">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.settings.payment.providerConfig') }}
          </h4>
          <HelpTooltip v-if="paymentGuide" trigger="click" width-class="w-80">
            <template #trigger>
              <button
                type="button"
                class="inline-flex h-5 w-5 items-center justify-center rounded-full border border-gray-300 text-[11px] font-semibold text-gray-400 transition-colors hover:border-primary-500 hover:text-primary-600 dark:border-dark-500 dark:text-gray-500 dark:hover:border-primary-400 dark:hover:text-primary-400"
                :aria-label="t('admin.settings.payment.paymentGuideTrigger')"
                :title="t('admin.settings.payment.paymentGuideTrigger')"
              >
                ?
              </button>
            </template>
            <div class="space-y-3">
              <p class="font-medium text-white">{{ paymentGuide.summary }}</p>
              <div
                v-for="item in paymentGuide.items"
                :key="item.title"
                class="space-y-1.5 border-t border-white/10 pt-2 first:border-t-0 first:pt-0"
              >
                <p class="font-medium text-white">{{ item.title }}</p>
                <p><span class="text-gray-300">{{ t('admin.settings.payment.guideOpenLabel') }}</span>{{ item.open }}</p>
                <p><span class="text-gray-300">{{ t('admin.settings.payment.guideCallLabel') }}</span>{{ item.call }}</p>
                <p><span class="text-gray-300">{{ t('admin.settings.payment.guideFallbackLabel') }}</span>{{ item.fallback }}</p>
              </div>
              <p v-if="paymentGuide.note" class="border-t border-white/10 pt-2 text-[11px] text-gray-300">
                {{ paymentGuide.note }}
              </p>
            </div>
          </HelpTooltip>
        </div>
        <p v-if="paymentGuide" class="mb-3 text-xs text-gray-500 dark:text-gray-400">
          {{ paymentGuide.summary }}
        </p>
        <div class="space-y-3">
          <div v-for="field in resolvedFields" :key="field.key">
            <label class="input-label">
              {{ field.label }}
              <NewFeatureBadge v-if="field.key === 'refundSuccessCode' && userId != null" :notice-id="NEW_FEATURE_NOTICES.easyPayRefundSuccessCode" :user-id="userId" />
              <NewFeatureBadge v-if="field.key === 'proxyUrl' && userId != null" :notice-id="NEW_FEATURE_NOTICES.binanceUIDPaymentProxy" :user-id="userId" />
              <span v-if="field.optional" class="text-xs text-gray-400">({{ t('common.optional') }})</span>
              <span v-else class="text-red-500"> *</span>
            </label>
            <textarea
              v-if="field.sensitive && field.key.toLowerCase().includes('key') && !['pkey', 'merchantKey'].includes(field.key)"
              v-model="config[field.key]"
              rows="3"
              class="input font-mono text-xs"
              autocomplete="new-password"
              :data-testid="`provider-config-${field.key}`"
              data-1p-ignore
              data-lpignore="true"
              data-bwignore="true"
              spellcheck="false"
              :placeholder="editing ? t('admin.accounts.leaveEmptyToKeep') : ''"
            />
            <div v-else-if="field.sensitive" class="relative">
              <input
                :type="visibleFields[field.key] ? 'text' : 'password'"
                :data-testid="`provider-config-${field.key}`"
                v-model="config[field.key]"
                class="input pr-10"
                autocomplete="new-password"
                :aria-label="field.label"
                data-1p-ignore
                data-lpignore="true"
                data-bwignore="true"
                spellcheck="false"
                :placeholder="editing ? t('admin.accounts.leaveEmptyToKeep') : (field.defaultValue || '')"
                @input="clearedConfigFields[field.key] = false"
              />
              <button
                type="button"
                @click="visibleFields[field.key] = !visibleFields[field.key]"
                class="absolute inset-y-0 right-0 flex items-center pr-3 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300"
              >
                <svg v-if="visibleFields[field.key]" class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13.875 18.825A10.05 10.05 0 0112 19c-4.478 0-8.268-2.943-9.543-7a9.97 9.97 0 011.563-3.029m5.858.908a3 3 0 114.243 4.243M9.878 9.878l4.242 4.242M9.878 9.878L3 3m6.878 6.878L21 21" /></svg>
                <svg v-else class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" /><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M2.458 12C3.732 7.943 7.523 5 12 5c4.478 0 8.268 2.943 9.542 7-1.274 4.057-5.064 7-9.542 7-4.477 0-8.268-2.943-9.542-7z" /></svg>
              </button>
            </div>
            <Select
              v-else-if="field.options?.length"
              v-model="config[field.key]"
              :options="field.options"
              :searchable="field.options.length > 5"
              :data-testid="`provider-config-${field.key}`"
            />
            <input
              v-else
              type="text"
              v-model="config[field.key]"
              :data-testid="`provider-config-${field.key}`"
              class="input"
              :placeholder="field.placeholder || field.defaultValue || ''"
            />
            <p v-if="field.hintKey" class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-gray-400">
              {{ t(field.hintKey) }}
            </p>
            <label v-if="field.clearable && field.sensitive && editing" class="mt-2 flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
              <input v-model="clearedConfigFields[field.key]" type="checkbox" :data-testid="`clear-${field.key}`" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
              {{ t('admin.settings.payment.clearSavedProxy') }}
            </label>
          </div>
        </div>

        <!-- Callback URLs (each = editable URL + fixed path) -->
        <div v-if="callbackPaths" class="mt-4 space-y-3">
          <div v-if="callbackPaths.notifyUrl">
            <label class="input-label">{{ t('admin.settings.payment.field_notifyUrl') }} <span class="text-red-500">*</span></label>
            <div class="flex">
              <input v-model="notifyBaseUrl" type="text" class="input min-w-0 flex-1 !rounded-r-none !border-r-0" :placeholder="defaultBaseUrl" />
              <span class="inline-flex items-center whitespace-nowrap rounded-r-lg border border-gray-300 bg-gray-50 px-3 text-xs text-gray-500 dark:border-dark-600 dark:bg-dark-700 dark:text-gray-400">{{ callbackPaths.notifyUrl }}</span>
            </div>
          </div>
          <div v-if="callbackPaths.returnUrl">
            <label class="input-label">{{ t('admin.settings.payment.field_returnUrl') }} <span v-if="form.provider_key === 'qufu'" class="text-xs text-gray-400">({{ t('common.optional') }})</span><span v-else class="text-red-500">*</span></label>
            <div class="flex">
              <input v-model="returnBaseUrl" type="text" class="input min-w-0 flex-1 !rounded-r-none !border-r-0" :placeholder="defaultBaseUrl" />
              <span class="inline-flex items-center whitespace-nowrap rounded-r-lg border border-gray-300 bg-gray-50 px-3 text-xs text-gray-500 dark:border-dark-600 dark:bg-dark-700 dark:text-gray-400">{{ callbackPaths.returnUrl }}</span>
            </div>
          </div>
        </div>

        <!-- 服务商 Webhook 提示 -->
        <div v-if="providerWebhookUrl" class="mt-3 rounded-lg border border-blue-200 bg-blue-50 p-3 dark:border-blue-800/50 dark:bg-blue-900/20">
          <p class="text-xs text-blue-700 dark:text-blue-300">
            {{ t(providerWebhookHint) }}
          </p>
          <code class="mt-1 block break-all rounded bg-blue-100 px-2 py-1 text-xs text-blue-800 dark:bg-blue-900/40 dark:text-blue-200">
            {{ providerWebhookUrl }}
          </code>
          <p v-if="form.provider_key === 'stripe'" class="mt-2 text-xs leading-relaxed text-blue-700 dark:text-blue-300">
            {{ t('admin.settings.payment.stripeWebhookApiVersionHint', { version: STRIPE_SDK_API_VERSION }) }}
          </p>
        </div>
      </div>

      <!-- Per-type limits (collapsible) -->
      <div v-if="limitableTypes.length" class="border-t border-gray-200 pt-4 dark:border-dark-700">
        <button type="button" @click="limitsExpanded = !limitsExpanded" class="flex w-full items-center justify-between">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.settings.payment.limitsTitle') }}
          </h4>
          <svg :class="['h-4 w-4 text-gray-400 transition-transform', limitsExpanded && 'rotate-180']" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" /></svg>
        </button>
        <div v-show="limitsExpanded" class="mt-3 space-y-3">
          <div
            v-for="lt in limitableTypes"
            :key="lt.value"
            class="rounded-lg border border-gray-100 p-3 dark:border-dark-700"
          >
            <p class="mb-2 text-xs font-medium text-gray-700 dark:text-gray-300">{{ lt.label }}</p>
            <div class="grid grid-cols-3 gap-3">
              <div>
                <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.limitSingleMin') }}</label>
                <input
                  type="number"
                  :value="getLimitVal(lt.value, 'singleMin')"
                  @input="setLimitVal(lt.value, 'singleMin', ($event.target as HTMLInputElement).value)"
                  class="input mt-0.5" min="1" step="0.01" :placeholder="limitPlaceholder(lt.value)"
                />
              </div>
              <div>
                <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.limitSingleMax') }}</label>
                <input
                  type="number"
                  :value="getLimitVal(lt.value, 'singleMax')"
                  @input="setLimitVal(lt.value, 'singleMax', ($event.target as HTMLInputElement).value)"
                  class="input mt-0.5" min="1" step="0.01" :placeholder="limitPlaceholder(lt.value)"
                />
              </div>
              <div>
                <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.limitDaily') }}</label>
                <input
                  type="number"
                  :value="getLimitVal(lt.value, 'dailyLimit')"
                  @input="setLimitVal(lt.value, 'dailyLimit', ($event.target as HTMLInputElement).value)"
                  class="input mt-0.5" min="1" step="0.01" :placeholder="limitPlaceholder(lt.value)"
                />
              </div>
            </div>
          </div>
          <p class="text-xs text-gray-400 dark:text-gray-500">{{ t('admin.settings.payment.limitsHint') }}</p>
        </div>
      </div>
      <section class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700" data-testid="provider-fee-settings">
        <div class="flex items-center gap-2">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.settings.payment.providerFeeTitle') }}</h4>
          <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.paymentProviderFees" :user-id="userId" />
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.payment.providerFeeHint') }}</p>
        <div class="space-y-2">
          <label class="input-label" for="provider-default-fee-mode">{{ t('admin.settings.payment.providerDefaultFee') }}</label>
          <div class="grid gap-2 sm:grid-cols-2">
            <select id="provider-default-fee-mode" v-model="feeMode" class="input" data-testid="provider-fee-mode">
              <option value="inherit">{{ t('admin.settings.payment.feeInheritGlobal') }}</option>
              <option value="custom">{{ t('admin.settings.payment.feeCustom') }}</option>
            </select>
            <input v-if="feeMode === 'custom'" v-model="feeRateInput" type="number" min="0" max="100" step="0.01" required class="input" data-testid="provider-fee-rate" :aria-label="t('admin.settings.payment.providerDefaultFee')" />
          </div>
          <p class="text-xs text-gray-500 dark:text-gray-400" data-testid="provider-effective-fee">{{ effectiveFeeLabel }}</p>
        </div>
        <div v-for="method in feeTypes" :key="method.value" class="space-y-2 rounded-lg border border-gray-100 p-3 dark:border-dark-700">
          <label :for="`provider-method-fee-${method.value}`" class="input-label">{{ method.label }}</label>
          <div class="grid gap-2 sm:grid-cols-2">
            <select :id="`provider-method-fee-${method.value}`" :value="methodFeeInputs[method.value] == null ? 'inherit' : 'custom'" class="input" :data-testid="`method-fee-mode-${method.value}`" @change="setMethodFeeMode(method.value, ($event.target as HTMLSelectElement).value)">
              <option value="inherit">{{ t('admin.settings.payment.feeInheritProvider') }}</option>
              <option value="custom">{{ t('admin.settings.payment.feeCustom') }}</option>
            </select>
            <input v-if="methodFeeInputs[method.value] != null" v-model="methodFeeInputs[method.value]" type="number" min="0" max="100" step="0.01" required class="input" :data-testid="`method-fee-rate-${method.value}`" :aria-label="t('admin.settings.payment.methodFeeLabel', { method: method.label })" />
          </div>
        </div>
        <p v-if="feeValidationError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ feeValidationError }}</p>
      </section>
    </form>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" @click="emit('close')" class="btn btn-secondary">{{ t('common.cancel') }}</button>
        <button type="submit" form="provider-form" :disabled="saving" class="btn btn-primary">
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { reactive, computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Select from '@/components/common/Select.vue'
import type { SelectOption } from '@/components/common/Select.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import type { ProviderInstance } from '@/types/payment'
import type { EasyPayCustomMethod, TypeOption } from './providerConfig'
import {
  PROVIDER_CONFIG_FIELDS,
  PROVIDER_SUPPORTED_TYPES,
  PROVIDER_CALLBACK_PATHS,
  LEGACY_QUFU_NOTIFY_PATH,
  WEBHOOK_PATHS,
  PAYMENT_MODE_QRCODE,
  PAYMENT_MODE_POPUP,
  PAYMENT_MODE_REDIRECT,
  STRIPE_SDK_API_VERSION,
  getAvailableTypes,
  getDefaultSupportedTypes,
  getProviderConfigFields,
  extractBaseUrl,
  parseEasyPayCustomMethods,
  serializeEasyPayCustomMethods,
  providerSupportsRefunds,
} from './providerConfig'

/** Default payment_mode per provider key — "" means "no preference, use
 * provider's built-in default behavior". */
function defaultPaymentMode(providerKey: string): string {
  if (providerKey === 'easypay') return PAYMENT_MODE_QRCODE
  return ''
}

/** Provider keys whose admin UI exposes a payment_mode selector.
 * Other providers always send payment_mode = ''. */
function providerSupportsPaymentMode(providerKey: string): boolean {
  return providerKey === 'easypay' || providerKey === 'alipay'
}

/** Allowed payment_mode values per provider. Used to coerce DB values
 * from a different provider (or stale data) back to the default. */
function isValidPaymentMode(providerKey: string, mode: string): boolean {
  if (providerKey === 'easypay') {
    return mode === PAYMENT_MODE_QRCODE || mode === PAYMENT_MODE_POPUP
  }
  if (providerKey === 'alipay') {
    return mode === '' || mode === PAYMENT_MODE_REDIRECT
  }
  return mode === ''
}

const props = defineProps<{
  show: boolean
  saving: boolean
  editing: ProviderInstance | null
  allKeyOptions: TypeOption[]
  enabledKeyOptions: TypeOption[]
  allPaymentTypes: TypeOption[]
  redirectLabel: string
  userId?: number | null
  globalFeeRate?: number
}>()

const emit = defineEmits<{
  close: []
  save: [payload: {
    provider_key: string
    name: string
    supported_types: string[]
    enabled: boolean
    payment_mode: string
    refund_enabled: boolean
    allow_user_refund: boolean
    fee_rate: number | null
    method_fee_rates: Record<string, number>
    config: Record<string, string>
    limits: string
  }]
}>()

const { t } = useI18n()

interface PaymentGuideItem {
  title: string
  open: string
  call: string
  fallback: string
}

interface PaymentGuide {
  summary: string
  items: PaymentGuideItem[]
  note?: string
}

// --- Form state ---
const form = reactive({
  name: '',
  provider_key: 'easypay',
  supported_types: [] as string[],
  enabled: true,
  payment_mode: PAYMENT_MODE_QRCODE,
  refund_enabled: false,
  allow_user_refund: false,
})
const config = reactive<Record<string, string>>({})
const clearedConfigFields = reactive<Record<string, boolean>>({})
const limits = reactive<Record<string, Record<string, number>>>({})
const notifyBaseUrl = ref('')
const savedNotifyUrl = ref('')
const returnBaseUrl = ref('')
const limitsExpanded = ref(false)
const visibleFields = reactive<Record<string, boolean>>({})
const easyPayCustomMethods = reactive<EasyPayCustomMethod[]>([])
const feeMode = ref<'inherit' | 'custom'>('inherit')
const feeRateInput = ref<string | number>('0')
const methodFeeInputs = reactive<Record<string, string | number>>(Object.create(null))
const feeValidationError = ref('')

const feeTypes = computed(() => {
  // Stripe sub-methods have separate fees even though their limits are shared.
  let configuredTypes = form.provider_key === 'airwallex' ? ['airwallex'] : form.supported_types
  if (configuredTypes.length === 0 && ['alipay', 'wxpay'].includes(form.provider_key)) configuredTypes = [form.provider_key]
  const types = new Set(configuredTypes.map(type => type === 'alipay_direct' ? 'alipay' : type === 'wxpay_direct' ? 'wxpay' : type))
  if (form.provider_key === 'easypay') {
    const customTypes = normalizedEasyPayCustomMethods().filter(method => method.type && method.upstreamType)
    for (const method of customTypes) types.add(method.type)
    for (const type of types) {
      if (!(PROVIDER_SUPPORTED_TYPES.easypay || []).includes(type) && !customTypes.some(method => method.type === type)) types.delete(type)
    }
  }
  types.delete('easypay')
  return [...types].map(value => availableTypes.value.find(method => method.value === value) || { value, label: value })
})

function parseFeeRate(value: string | number): number | null {
  if (!/^\d+(?:\.\d{0,2})?$/.test(String(value).trim())) return null
  const rate = Number(value)
  return Number.isFinite(rate) && rate >= 0 && rate <= 100 ? rate : null
}

const effectiveDefaultFee = computed(() => feeMode.value === 'inherit' ? props.globalFeeRate : parseFeeRate(feeRateInput.value))
const effectiveFeeLabel = computed(() => effectiveDefaultFee.value == null
  ? t('admin.settings.payment.feeEffectiveUnknown')
  : t('admin.settings.payment.feeEffectiveDefault', { rate: effectiveDefaultFee.value }))

function setMethodFeeMode(type: string, mode: string) {
  feeValidationError.value = ''
  if (mode === 'inherit') delete methodFeeInputs[type]
  else methodFeeInputs[type] = String(effectiveDefaultFee.value ?? 0)
}

// --- Computed ---
const defaultBaseUrl = typeof window !== 'undefined' ? window.location.origin : ''

const providerWebhookHintMap: Record<string, string> = {
  stripe: 'admin.settings.payment.stripeWebhookHint',
  airwallex: 'admin.settings.payment.airwallexWebhookHint',
}

const providerWebhookUrl = computed(() => {
  const path = WEBHOOK_PATHS[form.provider_key]
  return providerWebhookHintMap[form.provider_key] && path ? defaultBaseUrl + path : ''
})

const providerWebhookHint = computed(() =>
  providerWebhookHintMap[form.provider_key] || 'admin.settings.payment.stripeWebhookHint',
)

const callbackPaths = computed(() => {
  const paths = PROVIDER_CALLBACK_PATHS[form.provider_key]
  // Editing a merchant must not silently migrate the callback of pending orders.
  if (form.provider_key === 'qufu' && savedNotifyUrl.value.endsWith(LEGACY_QUFU_NOTIFY_PATH)) {
    return { ...paths, notifyUrl: LEGACY_QUFU_NOTIFY_PATH }
  }
  return paths || null
})

const supportsPaymentMode = computed(() => providerSupportsPaymentMode(form.provider_key))
const supportsRefunds = computed(() => providerSupportsRefunds(form.provider_key))

const paymentModeOptions = computed(() => {
  if (form.provider_key === 'alipay') {
    // For Alipay official: "" = default (precreate → page.pay fallback);
    // "redirect" = always open the Alipay checkout page in a new tab.
    return [
      { value: '', label: t('admin.settings.payment.modeQRCode') },
      { value: PAYMENT_MODE_REDIRECT, label: t('admin.settings.payment.modeRedirect') },
    ]
  }
  return [
    { value: PAYMENT_MODE_QRCODE, label: t('admin.settings.payment.modeQRCode') },
    { value: PAYMENT_MODE_POPUP, label: t('admin.settings.payment.modePopup') },
  ]
})

const availableTypes = computed(() => {
  const base = getAvailableTypes(form.provider_key, props.allPaymentTypes, props.redirectLabel)
  if (form.provider_key === 'easypay') {
    for (const method of normalizedEasyPayCustomMethods()) {
      if (!base.some(opt => opt.value === method.type)) {
        base.push({
          value: method.type,
          label: method.displayName || method.type,
        })
      }
    }
  }
  // Resolve i18n labels for types not in allPaymentTypes (e.g. card, link inside stripe)
  return base.map(opt =>
    opt.label === opt.value
      ? { ...opt, label: t(`payment.methods.${opt.value}`, opt.value) }
      : opt,
  )
})

const resolvedFields = computed(() => {
  const fields = getProviderConfigFields(form.provider_key, config).filter(field => field.key !== 'mode')
  return fields.map(f => ({
    ...f,
    label: f.label || t(`admin.settings.payment.field_${f.key}`),
  }))
})

const paymentGuide = computed<PaymentGuide | null>(() => {
  if (form.provider_key === 'alipay') {
    return {
      summary: t('admin.settings.payment.alipayGuideSummary'),
      items: [
        {
          title: t('admin.settings.payment.alipayGuideFaceToFaceTitle'),
          open: t('admin.settings.payment.alipayGuideFaceToFaceOpen'),
          call: t('admin.settings.payment.alipayGuideFaceToFaceCall'),
          fallback: t('admin.settings.payment.alipayGuideFaceToFaceFallback'),
        },
        {
          title: t('admin.settings.payment.alipayGuidePagePayTitle'),
          open: t('admin.settings.payment.alipayGuidePagePayOpen'),
          call: t('admin.settings.payment.alipayGuidePagePayCall'),
          fallback: t('admin.settings.payment.alipayGuidePagePayFallback'),
        },
        {
          title: t('admin.settings.payment.alipayGuideWapTitle'),
          open: t('admin.settings.payment.alipayGuideWapOpen'),
          call: t('admin.settings.payment.alipayGuideWapCall'),
          fallback: t('admin.settings.payment.alipayGuideWapFallback'),
        },
      ],
    }
  }

  if (form.provider_key === 'wxpay') {
    return {
      summary: t('admin.settings.payment.wxpayGuideSummary'),
      note: t('admin.settings.payment.wxpayGuideNote'),
      items: [
        {
          title: t('admin.settings.payment.wxpayGuideNativeTitle'),
          open: t('admin.settings.payment.wxpayGuideNativeOpen'),
          call: t('admin.settings.payment.wxpayGuideNativeCall'),
          fallback: t('admin.settings.payment.wxpayGuideNativeFallback'),
        },
        {
          title: t('admin.settings.payment.wxpayGuideJsapiTitle'),
          open: t('admin.settings.payment.wxpayGuideJsapiOpen'),
          call: t('admin.settings.payment.wxpayGuideJsapiCall'),
          fallback: t('admin.settings.payment.wxpayGuideJsapiFallback'),
        },
        {
          title: t('admin.settings.payment.wxpayGuideH5Title'),
          open: t('admin.settings.payment.wxpayGuideH5Open'),
          call: t('admin.settings.payment.wxpayGuideH5Call'),
          fallback: t('admin.settings.payment.wxpayGuideH5Fallback'),
        },
      ],
    }
  }

  if (form.provider_key === 'airwallex') {
    return {
      summary: t('admin.settings.payment.airwallexGuideSummary'),
      note: t('admin.settings.payment.airwallexGuideNote'),
      items: [],
    }
  }

  return null
})

const limitableTypes = computed(() => {
  // Stripe: single "stripe" entry (one set of shared limits)
  if (form.provider_key === 'stripe') {
    return [{ value: 'stripe', label: 'Stripe' }]
  }
  const selected = form.supported_types.filter(t => t !== 'easypay')
  return selected.map(v => {
    const found = props.allPaymentTypes.find(pt => pt.value === v) || availableTypes.value.find(pt => pt.value === v)
    return found || { value: v, label: v }
  })
})

// --- Methods ---
function isTypeSelected(type: string): boolean {
  return form.supported_types.includes(type)
}

function toggleType(type: string) {
  if (form.supported_types.includes(type)) {
    form.supported_types = form.supported_types.filter(t => t !== type)
  } else {
    form.supported_types = [...form.supported_types, type]
  }
}

function normalizedEasyPayCustomMethods(): EasyPayCustomMethod[] {
  return easyPayCustomMethods
    .map(method => ({
      type: normalizeEasyPayCustomMethodCode(method.type),
      upstreamType: normalizeEasyPayCustomMethodCode(method.upstreamType),
      displayName: method.displayName.trim(),
    }))
    .filter(method => method.type || method.upstreamType || method.displayName)
}

function normalizeEasyPayCustomMethodCode(value: string): string {
  return value.trim().toLowerCase()
}

function addEasyPayCustomMethod() {
  easyPayCustomMethods.push({ type: '', upstreamType: '', displayName: '' })
}

function removeEasyPayCustomMethod(index: number) {
  easyPayCustomMethods.splice(index, 1)
}

function onKeyChange() {
  if (!supportsRefunds.value) {
    form.refund_enabled = false
    form.allow_user_refund = false
  }
  form.supported_types = getDefaultSupportedTypes(form.provider_key)
  form.payment_mode = defaultPaymentMode(form.provider_key)
  clearConfig()
  applyDefaults()
}

function clearConfig() {
  Object.keys(config).forEach(k => delete config[k])
  Object.keys(clearedConfigFields).forEach(k => delete clearedConfigFields[k])
  Object.keys(limits).forEach(k => delete limits[k])
  Object.keys(visibleFields).forEach(k => delete visibleFields[k])
  notifyBaseUrl.value = ''
  savedNotifyUrl.value = ''
  returnBaseUrl.value = ''
  limitsExpanded.value = false
  easyPayCustomMethods.splice(0, easyPayCustomMethods.length)
  feeMode.value = 'inherit'
  feeRateInput.value = '0'
  Object.keys(methodFeeInputs).forEach(key => delete methodFeeInputs[key])
  feeValidationError.value = ''
}

function applyDefaults() {
  for (const f of PROVIDER_CONFIG_FIELDS[form.provider_key] || []) {
    if (f.defaultValue && !config[f.key]) config[f.key] = f.defaultValue
  }
}

function getLimitVal(paymentType: string, field: string): string {
  const val = limits[paymentType]?.[field]
  return val && val > 0 ? String(val) : ''
}

/** Returns true if any limit field for this payment type has a value */
function hasAnyLimit(paymentType: string): boolean {
  const l = limits[paymentType]
  if (!l) return false
  return (l.singleMin > 0) || (l.singleMax > 0) || (l.dailyLimit > 0)
}

/** Dynamic placeholder: "不限制" if sibling has value, "使用全局配置" if all empty */
function limitPlaceholder(paymentType: string): string {
  return hasAnyLimit(paymentType)
    ? t('admin.settings.payment.limitsNoLimit')
    : t('admin.settings.payment.limitsUseGlobal')
}

function setLimitVal(paymentType: string, field: string, val: string) {
  if (!limits[paymentType]) limits[paymentType] = {}
  const num = Number(val)
  // Empty → clear the field (use global); reject ≤0
  if (val === '' || isNaN(num)) {
    delete limits[paymentType][field]
    return
  }
  if (num <= 0) return
  limits[paymentType][field] = num
}

function serializeLimits(): string {
  const result: Record<string, Record<string, number>> = {}
  for (const [pt, fields] of Object.entries(limits)) {
    const clean: Record<string, number> = {}
    for (const [k, v] of Object.entries(fields)) {
      if (v > 0) clean[k] = v
    }
    if (Object.keys(clean).length > 0) result[pt] = clean
  }
  return Object.keys(result).length > 0 ? JSON.stringify(result) : ''
}

function handleSave() {
  feeValidationError.value = ''
  // Validate required fields
  if (!form.name.trim()) {
    emitValidationError(t('admin.settings.payment.validationNameRequired'))
    return
  }
  if (form.provider_key === 'easypay') {
    const validationError = validateEasyPayCustomMethods()
    if (validationError) {
      emitValidationError(validationError)
      return
    }
    syncEasyPayCustomMethods()
  }
  const feeRate = feeMode.value === 'inherit' ? null : parseFeeRate(feeRateInput.value)
  // Disabled methods retain their saved overrides so re-enabling restores them.
  const methodFeeRates: Record<string, number> = { ...props.editing?.method_fee_rates }
  if (form.provider_key === 'easypay') {
    const currentCustomTypes = new Set(normalizedEasyPayCustomMethods().map(method => method.type))
    for (const previous of parseEasyPayCustomMethods(props.editing?.config?.customMethods || '')) {
      if (!currentCustomTypes.has(previous.type)) delete methodFeeRates[previous.type]
    }
  }
  if (feeMode.value === 'custom' && feeRate == null) {
    feeValidationError.value = t('admin.settings.payment.feeValidation')
    return
  }
  for (const method of feeTypes.value) {
    const input = methodFeeInputs[method.value]
    if (input == null) {
      delete methodFeeRates[method.value]
      continue
    }
    const rate = parseFeeRate(input)
    if (rate == null) {
      feeValidationError.value = t('admin.settings.payment.feeValidation')
      return
    }
    methodFeeRates[method.value] = rate
  }
  // Validate required config fields — all non-optional fields must be filled.
  // In edit mode, sensitive fields may be left blank to preserve the stored
  // value (backend merges blanks by preserving the existing secret).
  for (const f of getProviderConfigFields(form.provider_key, config)) {
    if (f.optional) continue
    if (props.editing && f.sensitive) continue
    const val = (config[f.key] || '').trim()
    if (!val) {
      const label = f.label || t(`admin.settings.payment.field_${f.key}`)
      emitValidationError(t('admin.settings.payment.validationFieldRequired', { field: label }))
      return
    }
  }

  const clearableConfigKeys = new Set(
    (PROVIDER_CONFIG_FIELDS[form.provider_key] || [])
      .filter(field => field.clearable)
      .map(field => field.key),
  )
  const filteredConfig: Record<string, string> = {}
  for (const [k, v] of Object.entries(config)) {
    if (form.provider_key === 'bepusdt' && config.mode === 'embedded' && ['apiBase', 'apiToken'].includes(k)) continue
    if (!v || !v.trim()) {
      if (clearableConfigKeys.has(k) && !(PROVIDER_CONFIG_FIELDS[form.provider_key] || []).some(field => field.key === k && field.sensitive)) {
        filteredConfig[k] = ''
      }
      continue
    }
    filteredConfig[k] = v
  }
  for (const field of PROVIDER_CONFIG_FIELDS[form.provider_key] || []) {
    if (field.clearable && clearedConfigFields[field.key]) filteredConfig[field.key] = ''
  }
  if (form.provider_key === 'easypay') {
    filteredConfig.customMethods = serializeEasyPayCustomMethods(normalizedEasyPayCustomMethods())
  }

  // Inject computed callback URLs (each URL = independent base + fixed path)
  // If base URL is empty, auto-fill with current domain
  const paths = callbackPaths.value
  if (paths) {
    const notifyBase = (notifyBaseUrl.value.trim() || defaultBaseUrl).replace(/\/+$/, '')
    const returnBase = (returnBaseUrl.value.trim() || defaultBaseUrl).replace(/\/+$/, '')
    notifyBaseUrl.value = notifyBase
    returnBaseUrl.value = returnBase
    if (paths.notifyUrl) filteredConfig['notifyUrl'] = notifyBase + paths.notifyUrl
    if (paths.returnUrl) filteredConfig['returnUrl'] = returnBase + paths.returnUrl
  }

  emit('save', {
    provider_key: form.provider_key,
    name: form.name,
    supported_types: form.supported_types,
    enabled: form.enabled,
    payment_mode: supportsPaymentMode.value ? form.payment_mode : '',
    refund_enabled: supportsRefunds.value && form.refund_enabled,
    allow_user_refund: supportsRefunds.value && form.refund_enabled ? form.allow_user_refund : false,
    fee_rate: feeRate,
    method_fee_rates: methodFeeRates,
    config: filteredConfig,
    limits: serializeLimits(),
  })
}

function syncEasyPayCustomMethods(): string[] {
  if (form.provider_key !== 'easypay') return []
  const baseTypes = new Set(PROVIDER_SUPPORTED_TYPES.easypay || [])
  const customTypes: string[] = []
  const seen = new Set<string>()
  for (const method of normalizedEasyPayCustomMethods()) {
    if (!method.type || !method.upstreamType) continue
    if (seen.has(method.type)) continue
    seen.add(method.type)
    customTypes.push(method.type)
  }
  form.supported_types = form.supported_types
    .map(type => normalizeEasyPayCustomMethodCode(type))
    .filter(type => baseTypes.has(type) || customTypes.includes(type))
  for (const customType of customTypes) {
    if (!form.supported_types.includes(customType)) {
      form.supported_types.push(customType)
    }
  }
  return customTypes
}

function validateEasyPayCustomMethods(): string | null {
  const seen = new Set<string>()
  for (const method of normalizedEasyPayCustomMethods()) {
    const hasAnyValue = Boolean(method.type || method.upstreamType || method.displayName)
    if (!hasAnyValue) continue
    if (!method.type || !method.upstreamType) {
      return t('admin.settings.payment.validationEasyPayCustomMethodRequired')
    }
    if (!/^[a-z0-9_-]+$/.test(method.type)) {
      return t('admin.settings.payment.validationEasyPayCustomMethodTypeInvalid')
    }
    if (!/^[a-z0-9_.-]+$/.test(method.upstreamType)) {
      return t('admin.settings.payment.validationEasyPayCustomMethodUpstreamTypeInvalid')
    }
    if ((PROVIDER_SUPPORTED_TYPES.easypay || []).includes(method.type)) {
      return t('admin.settings.payment.validationEasyPayCustomMethodReserved')
    }
    if (method.type.startsWith('alipay') || method.type.startsWith('wxpay')) {
      return t('admin.settings.payment.validationEasyPayCustomMethodPrefixReserved')
    }
    if (seen.has(method.type)) {
      return t('admin.settings.payment.validationEasyPayCustomMethodDuplicate')
    }
    seen.add(method.type)
  }
  return null
}

function emitValidationError(msg: string) {
  // Use a custom event or inject appStore — for now use window alert fallback
  // The parent handles this via the save event validation
  import('@/stores').then(m => m.useAppStore().showError(msg))
}

// --- Public API for parent to call ---
function reset(defaultKey: string) {
  form.name = ''
  form.provider_key = defaultKey
  form.supported_types = getDefaultSupportedTypes(defaultKey)
  form.enabled = true
  form.payment_mode = defaultPaymentMode(defaultKey)
  form.refund_enabled = false
  form.allow_user_refund = false
  clearConfig()
  applyDefaults()
}

function loadProvider(provider: ProviderInstance) {
  form.name = provider.name
  form.provider_key = provider.provider_key
  form.supported_types = Array.isArray(provider.supported_types)
    ? [...provider.supported_types]
    : []
  form.enabled = provider.enabled
  // Coerce to a valid value for this provider. Guards against stale data
  // (e.g. "popup" written by an older client) showing up as an unselected
  // button in the dialog.
  form.payment_mode = isValidPaymentMode(provider.provider_key, provider.payment_mode || '')
    ? (provider.payment_mode || '')
    : defaultPaymentMode(provider.provider_key)
  form.refund_enabled = providerSupportsRefunds(provider.provider_key) && provider.refund_enabled
  form.allow_user_refund = form.refund_enabled && provider.allow_user_refund
  clearConfig()
  feeMode.value = provider.fee_rate == null ? 'inherit' : 'custom'
  feeRateInput.value = String(provider.fee_rate ?? 0)
  for (const [type, rate] of Object.entries(provider.method_fee_rates || {})) {
    methodFeeInputs[type] = String(rate)
  }
  // Pre-fill config from API response. Backend omits sensitive fields entirely,
  // so those inputs stay blank — submitting blank preserves the stored secret.
  if (provider.config) {
    for (const [k, v] of Object.entries(provider.config)) {
      // Skip notifyUrl/returnUrl — they are derived from callbackBaseUrl
      if (k === 'notifyUrl' || k === 'returnUrl') continue
      if (k === 'customMethods' && provider.provider_key === 'easypay') {
        easyPayCustomMethods.push(...parseEasyPayCustomMethods(v))
        continue
      }
      config[k] = v
    }
    // Extract base URLs from existing callback URLs
    savedNotifyUrl.value = provider.config.notifyUrl || ''
    const paths = callbackPaths.value
    if (paths?.notifyUrl && provider.config['notifyUrl']) {
      notifyBaseUrl.value = extractBaseUrl(provider.config['notifyUrl'], paths.notifyUrl)
    }
    if (paths?.returnUrl && provider.config['returnUrl']) {
      returnBaseUrl.value = extractBaseUrl(provider.config['returnUrl'], paths.returnUrl)
    }
  }
  if (provider.provider_key === 'bepusdt' && !config.mode) config.mode = 'external'
  applyDefaults()
  // Parse existing limits
  if (provider.limits) {
    try {
      const parsed = JSON.parse(provider.limits)
      for (const [pt, fields] of Object.entries(parsed as Record<string, Record<string, number>>)) {
        limits[pt] = { ...fields }
      }
      limitsExpanded.value = Object.keys(limits).length > 0
    } catch { /* ignore */ }
  }
}

defineExpose({ reset, loadProvider })
</script>
