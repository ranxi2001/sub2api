<template>
  <div class="border-t border-gray-200 pt-4 dark:border-dark-600" :data-testid="`${scope}-audio-input`">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="min-w-0 flex-1 basis-52">
        <div class="flex flex-wrap items-center gap-2">
          <label class="input-label mb-0 flex items-center gap-2">
            <input
              v-if="scope === 'bulk'"
              v-model="apply"
              type="checkbox"
              data-testid="bulk-audio-input-apply"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
            {{ t('admin.accounts.openai.audioInput') }}
          </label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiAudioInputSwitch" :user-id="userId" />
        </div>
        <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.audioInputDesc') }}
        </p>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <!-- In bulk edits an "on" switch could be read as "apply the block". Name the result. -->
        <span class="text-xs font-medium text-gray-600 dark:text-gray-300" role="status">{{ result }}</span>
        <Toggle
          v-model="allowed"
          :disabled="scope === 'bulk' && !apply"
          :aria-label="t('admin.accounts.openai.audioInput')"
          :data-testid="`${scope}-audio-input-toggle`"
        />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

const props = defineProps<{
  scope: 'create' | 'edit' | 'bulk'
  userId?: number | null
}>()
const allowed = defineModel<boolean>('allowed', { required: true })
const apply = defineModel<boolean>('apply', { default: false })
const { t } = useI18n()
const result = computed(() => {
  if (props.scope === 'bulk' && !apply.value) return t('admin.accounts.openai.audioInputUnchanged')
  return t(`admin.accounts.openai.${allowed.value ? 'audioInputAllowed' : 'audioInputDisabled'}`)
})
</script>
