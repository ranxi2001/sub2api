<template>
  <div class="mt-4 space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="pool-error-guard">
    <div class="flex items-center justify-between gap-3">
      <label class="input-label mb-0">{{ t('admin.accounts.poolErrorGuard.title') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.poolErrorGuard" :user-id="userId" /></label>
      <Toggle :model-value="modelValue.enabled" :aria-label="t('admin.accounts.poolErrorGuard.title')" data-testid="pool-guard-enabled" @update:model-value="update('enabled', $event)" />
    </div>
    <div v-if="modelValue.enabled" class="grid grid-cols-1 gap-3 sm:grid-cols-3">
      <label v-for="field in fields" :key="field.key" class="text-sm">
        {{ t('admin.accounts.poolErrorGuard.' + field.key) }}
        <input :value="modelValue[field.key]" type="number" class="input mt-1" :min="field.min" :max="field.max" :step="field.step" :data-testid="'pool-guard-' + field.key" @input="update(field.key, Number(($event.target as HTMLInputElement).value))" />
      </label>
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.poolErrorGuard.hint') }}</p>
  </div>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { PoolErrorGuardConfig } from '@/utils/poolErrorGuard'
const props = defineProps<{ modelValue: PoolErrorGuardConfig; userId?: number | null }>()
const emit = defineEmits<{ 'update:modelValue': [value: PoolErrorGuardConfig] }>()
const { t } = useI18n()
const fields = [
  { key: 'threshold_percent', min: 0.01, max: 100, step: 0.01 },
  { key: 'window_minutes', min: 1, max: 60, step: 1 },
  { key: 'min_samples', min: 2, max: 10000, step: 1 }
] as const
function update(key: keyof PoolErrorGuardConfig, value: boolean | number) {
  emit('update:modelValue', { ...props.modelValue, [key]: value })
}
</script>
