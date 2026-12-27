<template>
  <div>
    <label class="mb-2 block text-sm font-medium text-gray-700 dark:text-gray-300">
      {{ t('payment.paymentMethod') }}
    </label>
    <div
      data-testid="payment-method-grid"
      class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4"
    >
      <div
        v-for="method in sortedMethods"
        :key="method.type"
        class="relative min-w-0"
      >
        <button
          type="button"
          :title="methodLabel(method)"
          :disabled="!method.available"
          :class="[
            'relative flex h-[60px] w-full min-w-0 flex-col items-center justify-center rounded-lg border px-3 transition-all',
            isUidMethod(method.type) ? 'pr-10' : '',
            !method.available
              ? 'cursor-not-allowed border-gray-200 bg-gray-50 opacity-50 dark:border-dark-700 dark:bg-dark-800/50'
              : selected === method.type
                ? methodSelectedClass(method.type)
                : 'border-gray-300 bg-white text-gray-700 hover:border-gray-400 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:border-dark-500',
          ]"
          @click="method.available && emit('select', method.type)"
        >
          <span class="flex w-full min-w-0 items-center justify-center gap-2">
            <img
              :src="methodIcon(method.type)"
              :alt="methodLabel(method)"
              class="shrink-0 object-contain"
              :class="isUidMethod(method.type) ? 'h-5 w-5 sm:h-7 sm:w-7' : 'h-7 w-7'"
            />
            <span class="flex min-w-0 flex-col items-start leading-none">
              <span
                data-testid="payment-method-label"
                class="block w-full font-semibold"
                :class="isUidMethod(method.type) ? 'break-words text-sm leading-4 sm:text-base sm:leading-5' : 'truncate text-base'"
              >
                {{ methodLabel(method) }}
              </span>
              <span
                v-if="(method.fee_rate_max ?? method.fee_rate) > 0"
                class="text-[10px] tracking-wide text-gray-500 dark:text-dark-400"
              >
                {{ t('payment.fee') }} {{ methodFeeLabel(method) }}%
              </span>
            </span>
          </span>
        </button>
        <button
          v-if="isUidMethod(method.type)"
          type="button"
          class="absolute right-1 top-1/2 flex h-8 w-8 -translate-y-1/2 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-primary-100 hover:text-primary-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400 dark:hover:bg-primary-900 dark:hover:text-primary-300"
          :aria-label="t('payment.uidTransferHelp.open', { method: methodLabel(method) })"
          :title="t('payment.uidTransferHelp.open', { method: methodLabel(method) })"
          aria-haspopup="dialog"
          @click="openHelp(method.type)"
        >
          <Icon name="questionCircle" size="md" aria-hidden="true" />
        </button>
      </div>
    </div>
    <UIDTransferHelpDialog :method="helpMethod" @close="helpMethod = null" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import UIDTransferHelpDialog from './UIDTransferHelpDialog.vue'
import { METHOD_ORDER, isBuiltInAlipayMethod, isBuiltInWxpayMethod } from './providerConfig'
import alipayIcon from '@/assets/icons/alipay.svg'
import wxpayIcon from '@/assets/icons/wxpay.svg'
import stripeIcon from '@/assets/icons/stripe.svg'
import airwallexIcon from '@/assets/icons/airwallex.svg'
import paymentIcon from '@/assets/icons/payment.svg'
import usdtIcon from '@/assets/icons/usdt.svg'

export interface PaymentMethodOption {
  type: string
  display_name?: string
  fee_rate: number
  fee_rate_min?: number
  fee_rate_max?: number
  available: boolean
}

const props = defineProps<{
  methods: PaymentMethodOption[]
  selected: string
}>()

const emit = defineEmits<{
  select: [type: string]
}>()

const { t } = useI18n()
const helpMethod = ref<'binance_pay' | 'okx_pay' | null>(null)

function isUidMethod(type: string): type is 'binance_pay' | 'okx_pay' {
  return type === 'binance_pay' || type === 'okx_pay'
}

function openHelp(type: string) {
  if (isUidMethod(type)) helpMethod.value = type
}

const METHOD_ICONS: Record<string, string> = {
  alipay: alipayIcon,
  wxpay: wxpayIcon,
  stripe: stripeIcon,
  airwallex: airwallexIcon,
  credit_card: paymentIcon,
}

const sortedMethods = computed(() => {
  const order: readonly string[] = METHOD_ORDER
  return [...props.methods].sort((a, b) => {
    const ai = order.indexOf(a.type)
    const bi = order.indexOf(b.type)
    return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi)
  })
})

function methodIcon(type: string): string {
  if (type === 'binance_pay' || type === 'okx_pay' || type.startsWith('usdt.')) return usdtIcon
  if (isBuiltInAlipayMethod(type)) return METHOD_ICONS.alipay
  if (type === 'liandong' || isBuiltInWxpayMethod(type)) return METHOD_ICONS.wxpay
  if (type === 'airwallex') return METHOD_ICONS.airwallex
  return METHOD_ICONS[type] || paymentIcon
}

function methodLabel(method: PaymentMethodOption): string {
  return method.display_name || t(`payment.methods.${method.type}`, method.type)
}

function methodFeeLabel(method: PaymentMethodOption): string {
  const min = method.fee_rate_min ?? method.fee_rate
  const max = method.fee_rate_max ?? min
  return min === max ? String(min) : `${min}–${max}`
}

function methodSelectedClass(type: string): string {
  if (type.startsWith('usdt.') || type.startsWith('usdc.')) return 'border-[#26A17B] bg-green-50 text-gray-900 shadow-sm dark:bg-green-950 dark:text-gray-100'
  if (isBuiltInAlipayMethod(type)) return 'border-[#02A9F1] bg-blue-50 text-gray-900 shadow-sm dark:bg-blue-950 dark:text-gray-100'
  if (type === 'liandong' || isBuiltInWxpayMethod(type)) return 'border-[#09BB07] bg-green-50 text-gray-900 shadow-sm dark:bg-green-950 dark:text-gray-100'
  if (type === 'stripe') return 'border-[#676BE5] bg-indigo-50 text-gray-900 shadow-sm dark:bg-indigo-950 dark:text-gray-100'
  if (type === 'airwallex') return 'border-[#FF6B3D] bg-orange-50 text-gray-900 shadow-sm dark:border-[#FF8E3C] dark:bg-orange-950 dark:text-gray-100'
  return 'border-primary-500 bg-primary-50 text-gray-900 shadow-sm dark:bg-primary-950 dark:text-gray-100'
}
</script>
