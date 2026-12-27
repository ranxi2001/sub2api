<template>
  <fieldset data-testid="group-api-formats">
    <legend class="flex items-center gap-2">
      <span class="input-label mb-0">{{ t('admin.groups.apiFormats.title') }}</span>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamRoutes" :user-id="userId" />
    </legend>
    <p class="input-hint mb-2">{{ t('admin.groups.apiFormats.hint') }}</p>
    <div class="grid gap-2 sm:grid-cols-2">
      <label v-for="format in API_FORMATS" :key="format" class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
        <input
          type="checkbox"
          class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          :checked="offered.includes(format)"
          :disabled="offered.length === 1 && offered[0] === format"
          :data-testid="`group-api-format-${format}`"
          @change="toggle(format)"
        />
        <span>{{ API_FORMAT_LABELS[format] }}</span>
        <span class="truncate font-mono text-xs text-gray-400">{{ API_FORMAT_PATHS[format] }}</span>
      </label>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { API_FORMATS, API_FORMAT_LABELS, API_FORMAT_PATHS, type APIFormat } from '@/utils/upstreamRoutes'

// An empty list means every format, so the last one cannot be unchecked.
const model = defineModel<string[]>({ required: true })
defineProps<{ userId?: number | null }>()
const { t } = useI18n()
const offered = computed(() => API_FORMATS.filter(format => !model.value.length || model.value.includes(format)))

function toggle(format: APIFormat) {
  const next = API_FORMATS.filter(item => offered.value.includes(item) !== (item === format))
  model.value = next.length === API_FORMATS.length ? [] : next
}
</script>
