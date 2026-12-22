<template>
  <div class="flex items-center justify-between gap-4">
    <div>
      <div class="flex flex-wrap items-center gap-2">
        <span class="input-label mb-0">{{ t('admin.accounts.openai.azureResponseHeaders') }}</span>
        <NewFeatureBadge
          v-if="userId != null"
          :notice-id="NEW_FEATURE_NOTICES.openaiAzureResponseHeaders"
          :user-id="userId"
        />
      </div>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.openai.azureResponseHeadersDesc') }}
      </p>
    </div>
    <Toggle
      v-model="enabled"
      :disabled="bulk && !apply"
      data-testid="openai-azure-response-headers"
      :aria-label="t('admin.accounts.openai.azureResponseHeaders')"
    />
    <input
      v-if="bulk"
      v-model="apply"
      type="checkbox"
      data-testid="bulk-apply-azure-headers"
      :aria-label="t('admin.accounts.openai.applyAzureHeaders')"
      :title="t('admin.accounts.openai.applyAzureHeaders')"
      class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
    />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number | null; bulk?: boolean }>()
const enabled = defineModel<boolean>({ required: true })
const apply = defineModel<boolean>('apply', { default: false })
const { t } = useI18n()
</script>
