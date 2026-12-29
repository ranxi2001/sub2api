<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number }>()
const enabled = defineModel<boolean>({ required: true })
const { t } = useI18n()
</script>

<template>
  <div class="flex items-start justify-between gap-4 border-b border-gray-100 pb-5 dark:border-dark-700 md:col-span-2">
    <div>
      <div class="flex flex-wrap items-center gap-2">
        <label for="openai-preserve-reasoning-id" class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.settings.gatewayForwarding.openaiPreserveReasoningID') }}
        </label>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiPreserveReasoningID" :user-id="userId" />
      </div>
      <p id="openai-preserve-reasoning-id-hint" class="mt-1 max-w-2xl text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.settings.gatewayForwarding.openaiPreserveReasoningIDHint') }}
      </p>
    </div>
    <Toggle
      id="openai-preserve-reasoning-id"
      v-model="enabled"
      :aria-label="t('admin.settings.gatewayForwarding.openaiPreserveReasoningID')"
      aria-describedby="openai-preserve-reasoning-id-hint"
      data-testid="openai-preserve-reasoning-id-toggle"
    />
  </div>
</template>
