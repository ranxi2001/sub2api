<template>
  <fieldset class="mt-3 min-w-0 space-y-3" data-testid="key-additional-groups">
    <legend class="input-label">{{ t('keys.additionalGroups') }}</legend>
    <p class="input-hint">{{ t('keys.multiGroupHint') }}</p>
    <div class="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-2">
      <label class="min-w-0 text-xs text-gray-500 dark:text-gray-400">
        {{ t('keys.groupPlatformFilter') }}
        <select v-model="platform" class="input mt-1 w-full min-w-0" data-testid="group-platform-filter">
          <option value="">{{ t('keys.allGroupPlatforms') }}</option>
          <option v-for="item in platforms" :key="item" :value="item">{{ platformLabel(item) }}</option>
        </select>
      </label>
      <label class="min-w-0 text-xs text-gray-500 dark:text-gray-400">
        {{ t('keys.groupRateSort') }}
        <select v-model="sortOrder" class="input mt-1 w-full min-w-0" data-testid="group-rate-sort">
          <option value="default">{{ t('keys.groupDefaultOrder') }}</option>
          <option value="asc">{{ t('keys.groupRateAscending') }}</option>
          <option value="desc">{{ t('keys.groupRateDescending') }}</option>
        </select>
      </label>
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
      {{ t('keys.groupSelectionSummary', { visible: visibleGroups.length, selected: selectedIDs.size, max: maxGroups }) }}
    </p>
    <div class="max-h-60 space-y-1 overflow-y-auto rounded-lg border border-gray-200 p-2 dark:border-dark-600">
      <label
        v-for="group in visibleGroups"
        :key="group.id"
        class="flex min-w-0 cursor-pointer items-start gap-2 rounded-md p-2 text-sm hover:bg-gray-50 dark:hover:bg-dark-800"
        :class="isDisabled(group.id) && 'cursor-not-allowed opacity-50'"
      >
        <input
          type="checkbox"
          :value="group.id"
          :checked="modelValue.includes(group.id)"
          :disabled="isDisabled(group.id)"
          class="mt-1 h-4 w-4 shrink-0 rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
          @change="toggleGroup(group.id, ($event.target as HTMLInputElement).checked)"
        />
        <GroupBadge
          :name="group.name"
          :platform="group.platform"
          :subscription-type="group.subscription_type"
          :rate-multiplier="group.rate_multiplier"
          :user-rate-multiplier="userRates[group.id]"
          :truncate="false"
          always-show-rate
          class="min-w-0 max-w-full [&>span:last-child]:shrink-0 [&>span:last-child]:whitespace-nowrap"
        />
      </label>
      <p v-if="visibleGroups.length === 0" class="px-2 py-4 text-center text-sm text-gray-500 dark:text-gray-400">
        {{ t('keys.noGroupFound') }}
      </p>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import GroupBadge from '@/components/common/GroupBadge.vue'
import type { Group, GroupPlatform } from '@/types'
import { platformLabel } from '@/utils/platformColors'

const props = withDefaults(defineProps<{
  modelValue: number[]
  groups: Group[]
  primaryGroupId: number | null
  userRates: Record<number, number>
  maxGroups?: number
}>(), { maxGroups: 20 })
const emit = defineEmits<{ 'update:modelValue': [value: number[]] }>()
const { t } = useI18n()
const platform = ref<GroupPlatform | ''>('')
const sortOrder = ref<'default' | 'asc' | 'desc'>('default')
const availableGroups = computed(() => props.groups.filter(group => group.id !== props.primaryGroupId))
const platforms = computed(() => [...new Set(availableGroups.value.map(group => group.platform))])
const selectedIDs = computed(() => new Set([
  ...props.modelValue,
  ...(props.primaryGroupId === null ? [] : [props.primaryGroupId])
]))
const visibleGroups = computed(() => {
  const result = availableGroups.value.filter(group => !platform.value || group.platform === platform.value)
  if (sortOrder.value === 'default') return result
  const direction = sortOrder.value === 'asc' ? 1 : -1
  // Match the displayed personal rate, including a valid zero multiplier.
  return result.sort((a, b) => direction * (
    (props.userRates[a.id] ?? a.rate_multiplier) - (props.userRates[b.id] ?? b.rate_multiplier)
  ))
})
// A primary-group change or refreshed catalog may remove the filtered platform.
watch(platforms, values => {
  if (platform.value && !values.includes(platform.value)) platform.value = ''
})
const isDisabled = (id: number) => !props.modelValue.includes(id) && selectedIDs.value.size >= props.maxGroups
const toggleGroup = (id: number, checked: boolean) => {
  if (checked && (isDisabled(id) || props.modelValue.includes(id))) return
  emit('update:modelValue', checked ? [...props.modelValue, id] : props.modelValue.filter(value => value !== id))
}
</script>
