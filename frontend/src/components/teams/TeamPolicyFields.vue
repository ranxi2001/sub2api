<template>
  <div class="space-y-3">
    <div class="grid gap-3 sm:grid-cols-2">
      <label class="space-y-1.5 text-sm">
        <span>{{ t('teams.members.quotaLimitLabel') }}</span>
        <input v-model.number="quota" class="input w-full" type="number" min="0" step="any" required data-testid="policy-limit" />
      </label>
      <label class="space-y-1.5 text-sm">
        <span>{{ t('teams.members.period') }}</span>
        <select v-model="period" class="input w-full" data-testid="policy-period">
          <option value="lifetime">{{ t('teams.members.lifetime') }}</option>
          <option value="monthly">{{ t('teams.members.monthly') }}</option>
        </select>
      </label>
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400">
      {{ t('teams.members.quotaLimitHint') }}
      {{ t(period === 'monthly' ? 'teams.members.monthlyHint' : 'teams.members.lifetimeHint') }}
      {{ editing ? t('teams.members.switchPeriodHint') : '' }}
    </p>
    <fieldset class="space-y-2">
      <legend class="text-sm font-medium">
        {{ t('teams.members.groupScope') }}
        <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.teamMemberPolicy" :user-id="authStore.user?.id" />
      </legend>
      <div class="flex flex-wrap gap-2">
        <button
          v-for="group in groupList" :key="group.id" type="button"
          :aria-pressed="selected.includes(group.id)" :data-testid="`policy-group-${group.id}`"
          class="rounded-lg border px-2.5 py-1.5 text-xs transition-colors"
          :class="selected.includes(group.id)
            ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-950 dark:text-primary-200'
            : 'border-gray-200 text-gray-600 hover:border-gray-400 dark:border-gray-700 dark:text-gray-300'"
          @click="toggle(group.id)"
        >
          {{ selected.includes(group.id) ? '✓ ' : '' }}{{ group.name }}
        </button>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
        {{ selected.length ? t('teams.members.selectedGroups', { count: selected.length }) : t('teams.members.allGroups') }}
      </p>
      <p v-if="editing && wasRestricted && !selected.length" class="text-xs text-amber-700 dark:text-amber-300">
        {{ t('teams.members.removeGroupLimit') }}
      </p>
    </fieldset>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TeamQuotaPeriod } from '@/types/teams'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const props = defineProps<{ groups: { id: number; name: string }[]; editing?: boolean; wasRestricted?: boolean }>()
const quota = defineModel<string | number>('quota', { required: true })
const period = defineModel<TeamQuotaPeriod>('period', { required: true })
const selected = defineModel<number[]>('selected', { required: true })
const { t } = useI18n()
// Keep an existing restriction visible even if the editor cannot use this group.
const groupList = computed(() => [
  ...props.groups,
  ...selected.value.filter(id => !props.groups.some(g => g.id === id)).map(id => ({ id, name: '#' + id })),
])
function toggle(id: number) {
  selected.value = selected.value.includes(id) ? selected.value.filter(x => x !== id) : [...selected.value, id]
}
</script>
