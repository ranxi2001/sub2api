<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
defineProps<{ userId?: number }>()
const mode = defineModel<'hide' | 'collapse'>({ default: 'hide' })
const { t } = useI18n()
</script>

<template>
  <section class="card p-6" data-testid="error-request-settings">
    <h2 id="settings-section-error-requests" tabindex="-1" class="flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
      {{ t('errorInsights.settingsTitle') }}
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.errorRequestInsights" :user-id="userId" />
    </h2>
    <fieldset class="mt-4 space-y-3">
      <legend class="mb-2 text-sm font-medium text-gray-900 dark:text-white">{{ t('errorInsights.balanceLabel') }}</legend>
      <label v-for="option in (['hide', 'collapse'] as const)" :key="option" class="flex cursor-pointer items-start gap-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600" :class="mode === option ? 'bg-primary-50 dark:bg-primary-900/20' : ''">
        <input v-model="mode" type="radio" name="error-requests-balance-mode" :value="option" class="mt-1" />
        <span><span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t(`errorInsights.${option}`) }}</span><span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t(`errorInsights.${option}Hint`) }}</span></span>
      </label>
    </fieldset>
    <p class="mt-3 text-xs text-gray-500 dark:text-gray-400">{{ t('errorInsights.settingsHint') }}</p>
  </section>
</template>
