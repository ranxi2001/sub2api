<template>
  <BaseDialog
    :show="method !== null"
    :title="t(`payment.uidTransferHelp.${provider}.title`)"
    close-on-click-outside
    @close="emit('close')"
  >
    <ol class="space-y-4">
      <li v-for="(step, index) in steps" :key="step" class="flex gap-3">
        <span class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-primary-50 text-sm font-semibold text-primary-700 dark:bg-primary-950 dark:text-primary-300" aria-hidden="true">
          {{ index + 1 }}
        </span>
        <p class="text-sm leading-6 text-gray-700 dark:text-gray-300">{{ t(`payment.uidTransferHelp.${step}`) }}</p>
      </li>
    </ol>
    <p class="mt-5 rounded-xl bg-amber-50 p-3 text-sm leading-6 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
      {{ t(`payment.${provider}Pay.amountNote`) }}
    </p>
    <div class="mt-5 border-t border-gray-200 pt-4 dark:border-dark-700">
      <p class="mb-3 text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('payment.uidTransferHelp.download') }}</p>
      <div class="flex flex-wrap gap-3">
        <a
          v-for="app in apps"
          :key="app.name"
          :href="app.url"
          target="_blank"
          rel="noopener noreferrer"
          class="btn btn-secondary inline-flex items-center gap-2"
        >
          {{ t(`payment.uidTransferHelp.${app.name}.download`) }}
          <Icon name="externalLink" size="sm" aria-hidden="true" />
        </a>
      </div>
    </div>
    <template #footer>
      <button type="button" class="btn btn-primary" @click="emit('close')">{{ t('payment.uidTransferHelp.close') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ method: 'binance_pay' | 'okx_pay' | null }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const provider = computed(() => props.method === 'okx_pay' ? 'okx' : 'binance')
const steps = computed(() => ['prepare', 'order', `${provider.value}.transfer`, 'confirm'])
const apps = [
  { name: 'binance', url: 'https://www.bsmkweb.net/register?ref=TOSKY' },
  { name: 'okx', url: 'https://www.okx.com/join/88596413' },
] as const
</script>
