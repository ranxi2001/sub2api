<template>
  <section ref="panel" class="min-w-0 overflow-hidden rounded-xl border border-primary-200 dark:border-primary-800/60" data-testid="task-prices-editor">
    <div class="flex items-start gap-2 bg-primary-50/70 pr-3 dark:bg-primary-950/30">
      <button type="button" class="flex min-w-0 flex-1 items-start gap-3 px-3 py-3.5 text-left sm:px-4" :aria-expanded="expanded" :aria-controls="contentId" data-testid="task-price-panel-toggle" @click="expanded = !expanded">
        <span class="rounded-lg bg-white p-2 text-primary-700 ring-1 ring-primary-100 dark:bg-primary-900/50 dark:text-primary-300 dark:ring-primary-800"><Icon name="calculator" size="md" aria-hidden="true" /></span>
        <span class="min-w-0 flex-1">
          <span class="block pt-0.5 font-semibold text-gray-900 dark:text-white">{{ t('taskPrices.title') }}</span>
          <span class="mt-0.5 block text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t(profiles.length ? 'taskPrices.profilesConfigured' : 'taskPrices.intro', profiles.length) }}</span>
        </span>
        <Icon name="chevronDown" size="sm" class="mt-1.5 shrink-0 text-primary-700 transition-transform dark:text-primary-300" :class="{ 'rotate-180': expanded }" aria-hidden="true" />
      </button>
      <NewFeatureBadge v-if="userId != null" class="mt-4" :notice-id="NEW_FEATURE_NOTICES.customTaskPrices" :user-id="userId" />
    </div>

    <div v-show="expanded" :id="contentId" class="space-y-4 border-t border-primary-100 px-3 py-4 dark:border-primary-900/70 sm:px-4">
      <p class="text-xs leading-5 text-gray-600 dark:text-dark-300">{{ t('taskPrices.priority') }}</p>
      <div class="flex flex-wrap items-center gap-2" role="group" :aria-label="t('taskPrices.profiles')">
        <button v-for="profile in profiles" :key="profile.id" type="button" class="max-w-full truncate rounded-lg border px-2.5 py-1.5 text-xs font-medium" :class="activeId === profile.id ? activeStyle : inactiveStyle" :aria-pressed="activeId === profile.id" :title="profileName(profile)" @click="selectedId = profile.id">
          {{ profileName(profile) }}
        </button>
        <button v-if="!hasDefault" type="button" class="btn btn-secondary btn-sm" :disabled="atCapacity" data-testid="task-price-add-default" @click="add('default')">
          <Icon name="plus" size="sm" aria-hidden="true" /> {{ t('taskPrices.addDefault') }}
        </button>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="atCapacity" data-testid="task-price-add-model" @click="add('models')">
          <Icon name="plus" size="sm" aria-hidden="true" /> {{ t('taskPrices.addModels') }}
        </button>
      </div>

      <template v-for="(profile, index) in profiles" :key="profile.id">
        <TaskPriceProfileEditor v-if="visitedProfiles.has(profile.id)" v-show="activeId === profile.id" v-model="profiles[index]" class="min-w-0 rounded-xl border border-gray-200 p-3 dark:border-dark-600 sm:p-4" :data-task-price-profile="profile.id" :data-task-price-active="activeId === profile.id" :invalid-field="problem?.profileId === profile.id ? problem.fieldId : undefined" @remove="remove(index)" @sample="emit('sample')" />
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import TaskPriceProfileEditor from './TaskPriceProfileEditor.vue'
import { draftTaskPriceProfile, maxTaskPriceProfiles, taskPriceList, type DraftTaskPriceProfile, type TaskPriceDraftProblem } from './taskPriceDraft'

const props = defineProps<{ userId?: number; problem?: TaskPriceDraftProblem }>()
const profiles = defineModel<DraftTaskPriceProfile[]>({ required: true })
const emit = defineEmits<{ sample: [] }>()
const { t } = useI18n()
const panel = ref<HTMLElement>()
const contentId = useId()
const expanded = ref(profiles.value.length > 0)
const selectedId = ref<number>()
const visitedProfiles = reactive(new Set<number>())
const activeId = computed(() => profiles.value.find(profile => profile.id === selectedId.value)?.id ?? profiles.value[0]?.id)
const hasDefault = computed(() => profiles.value.some(profile => profile.scope === 'default'))
const atCapacity = computed(() => profiles.value.length >= maxTaskPriceProfiles)
const activeStyle = 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/30 dark:text-primary-200'
const inactiveStyle = 'border-gray-200 text-gray-700 hover:border-primary-400 dark:border-dark-600 dark:text-dark-200'
const inputForProblem: Record<string, string> = { modelId: 'models', duplicateModel: 'models', defaultLimit: 'number' }

function profileName(profile: DraftTaskPriceProfile) {
  if (profile.scope === 'default') return t('taskPrices.defaultProfile')
  const [first, ...rest] = taskPriceList(profile.models)
  if (!first) return t('taskPrices.modelProfile')
  return rest.length ? t('taskPrices.modelLabel', { first, count: rest.length }) : first
}

function add(scope: DraftTaskPriceProfile['scope']) {
  const profile = draftTaskPriceProfile(scope)
  profiles.value.push(profile)
  selectedId.value = profile.id
}

function remove(index: number) {
  visitedProfiles.delete(profiles.value[index].id)
  profiles.value.splice(index, 1)
}

watch(activeId, id => {
  if (id != null) visitedProfiles.add(id)
}, { immediate: true })

watch(() => props.problem, async problem => {
  if (!problem) return
  expanded.value = true
  selectedId.value = problem.profileId
  await nextTick()
  const profile = panel.value?.querySelector(`[data-task-price-profile="${problem.profileId}"]`)
  const field = problem.fieldId ? profile?.querySelector(`[data-task-price-field="${problem.fieldId}"]`) : profile
  const target = inputForProblem[problem.code] ?? problem.code
  const input = field?.querySelector<HTMLElement>(`[data-task-price-input="${target}"]`) ?? field?.querySelector<HTMLElement>('[data-task-price-input]')
  input?.closest('details')?.setAttribute('open', '')
  input?.focus()
})
</script>
