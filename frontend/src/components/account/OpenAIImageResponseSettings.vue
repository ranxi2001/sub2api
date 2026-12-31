<template>
  <div class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-center justify-between gap-4">
      <div class="min-w-0">
        <span class="input-label mb-0">{{ t('admin.accounts.openai.imagesUrlToB64Json') }}</span>
        <p :id="backfillHint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.imagesUrlToB64JsonDesc') }}
        </p>
      </div>
      <Toggle
        :model-value="settings.urlToB64Json"
        data-testid="openai-images-url-to-b64-json-toggle"
        :aria-label="t('admin.accounts.openai.imagesUrlToB64Json')"
        :aria-describedby="backfillHint"
        @update:model-value="settings = { ...settings, urlToB64Json: $event }"
      />
    </div>

    <div class="flex items-center justify-between gap-4">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2">
          <span class="input-label mb-0">{{ t('admin.accounts.openai.imagesNormalizeResponse') }}</span>
          <NewFeatureBadge
            v-if="userId != null"
            :notice-id="NEW_FEATURE_NOTICES.openaiImagesNormalizeResponse"
            :user-id="userId"
          />
        </div>
        <p :id="normalizeHint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.imagesNormalizeResponseDesc') }}
        </p>
      </div>
      <Toggle
        :model-value="settings.normalizeResponse"
        data-testid="openai-images-normalize-response-toggle"
        :aria-label="t('admin.accounts.openai.imagesNormalizeResponse')"
        :aria-describedby="normalizeHint"
        @update:model-value="settings = { ...settings, normalizeResponse: $event }"
      />
    </div>
  </div>
</template>

<script lang="ts">
interface ImageResponseSettings {
  urlToB64Json: boolean
  normalizeResponse: boolean
}

export function readImageResponseSettings(extra?: Record<string, unknown>): ImageResponseSettings {
  return {
    urlToB64Json: extra?.images_url_to_b64_json === true,
    normalizeResponse: extra?.images_normalize_response === true
  }
}

// Strict mode also fills b64_json, but must never change the separate best-effort preference.
export function applyImageResponseSettings(
  extra: Record<string, unknown>,
  settings?: ImageResponseSettings
) {
  if (settings?.urlToB64Json) extra.images_url_to_b64_json = true
  else delete extra.images_url_to_b64_json

  if (settings?.normalizeResponse) extra.images_normalize_response = true
  else delete extra.images_normalize_response
}
</script>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number | null }>()
const settings = defineModel<ImageResponseSettings>({ required: true })
const { t } = useI18n()
const backfillHint = useId()
const normalizeHint = useId()
</script>
