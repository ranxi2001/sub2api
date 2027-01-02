<template>
  <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
    <div>
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.errorCode') }}</label>
      <input
        v-model.number="rule.error_code"
        type="number"
        min="100"
        max="599"
        class="input"
        :placeholder="t('admin.accounts.tempUnschedulable.errorCodePlaceholder')"
      />
    </div>
    <div>
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.durationMinutes') }}</label>
      <input
        v-model.number="rule.duration_minutes"
        type="number"
        min="1"
        class="input"
        :placeholder="t('admin.accounts.tempUnschedulable.durationPlaceholder')"
      />
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.durationHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.scope') }}</label>
      <div
        class="grid grid-cols-1 gap-2 sm:grid-cols-2"
        role="radiogroup"
        :aria-label="t('admin.accounts.tempUnschedulable.scope')"
      >
        <button
          v-for="option in scopeOptions"
          :key="option.value"
          type="button"
          role="radio"
          :aria-checked="rule.scope === option.value"
          :data-testid="`temp-unsched-scope-${option.value}`"
          @click="rule.scope = option.value"
          :class="[
            'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
            rule.scope === option.value
              ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
              : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
          ]"
        >
          <span
            :class="[
              'flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2',
              rule.scope === option.value ? 'border-primary-500' : 'border-gray-300 dark:border-dark-500'
            ]"
          >
            <span v-if="rule.scope === option.value" class="h-1.5 w-1.5 rounded-full bg-primary-500" />
          </span>
          <span>
            <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ option.description }}</span>
          </span>
        </button>
      </div>
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.scopeHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <div class="flex items-center gap-2">
        <label class="input-label">{{ t('admin.accounts.tempUnschedulable.streamTiming') }}</label>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.tempUnschedStreamCountWindow" :user-id="userId" />
      </div>
      <div
        class="grid grid-cols-1 gap-2 sm:grid-cols-2"
        role="radiogroup"
        :aria-label="t('admin.accounts.tempUnschedulable.streamTiming')"
      >
        <button
          v-for="option in streamTimingOptions"
          :key="option.value"
          type="button"
          role="radio"
          :aria-checked="rule.stream_timing === option.value"
          :data-testid="`temp-unsched-stream-${option.value}`"
          @click="emit('choose-timing', option.value)"
          :class="[
            'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
            rule.stream_timing === option.value
              ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
              : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
          ]"
        >
          <span
            :class="[
              'flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2',
              rule.stream_timing === option.value ? 'border-primary-500' : 'border-gray-300 dark:border-dark-500'
            ]"
          >
            <span v-if="rule.stream_timing === option.value" class="h-1.5 w-1.5 rounded-full bg-primary-500" />
          </span>
          <span>
            <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ option.description }}</span>
          </span>
        </button>
      </div>
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.streamTimingHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.triggerCount') }}</label>
      <input
        v-model.number="rule.trigger_count"
        type="number"
        min="1"
        max="1000"
        class="input"
        data-testid="temp-unsched-trigger-count"
        :placeholder="t('admin.accounts.tempUnschedulable.triggerCountPlaceholder')"
      />
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.triggerCountHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.triggerWindowMinutes') }}</label>
      <input
        v-model.number="rule.trigger_window_minutes"
        type="number"
        min="1"
        class="input"
        data-testid="temp-unsched-trigger-window"
        :placeholder="t('admin.accounts.tempUnschedulable.triggerWindowPlaceholder')"
      />
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.triggerWindowHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.keywords') }}</label>
      <input
        v-model="rule.keywords"
        type="text"
        class="input"
        :placeholder="t('admin.accounts.tempUnschedulable.keywordsPlaceholder')"
      />
      <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.keywordsHint') }}</p>
    </div>
    <div class="sm:col-span-2">
      <label class="input-label">{{ t('admin.accounts.tempUnschedulable.description') }}</label>
      <input
        v-model="rule.description"
        type="text"
        class="input"
        :placeholder="t('admin.accounts.tempUnschedulable.descriptionPlaceholder')"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { TempUnschedulableStreamTiming } from '@/types'
import {
  tempUnschedScopeOptions,
  tempUnschedStreamTimingOptions,
  type TempUnschedRuleForm
} from './tempUnschedRuleForm'

// The rule object is owned by the modal's reactive list; the editor mutates its fields in place so
// object identity (used for expansion state and stable keys) survives every keystroke.
const rule = defineModel<TempUnschedRuleForm>('rule', { required: true })

defineProps<{
  userId?: number | null
}>()

// The owner decides whether choosing a timing marks the rule as explicit
// (legacy saved rules must keep omitting stream_timing until the operator changes it).
const emit = defineEmits<{ 'choose-timing': [value: TempUnschedulableStreamTiming] }>()

const { t } = useI18n()
const scopeOptions = computed(() => tempUnschedScopeOptions(t))
const streamTimingOptions = computed(() => tempUnschedStreamTimingOptions(t))
</script>
