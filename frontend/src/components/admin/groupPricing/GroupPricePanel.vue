<template>
  <div class="relative shrink-0">
    <button type="button" class="btn btn-secondary whitespace-nowrap" data-testid="group-pricing" @click="start">
      <Icon name="calculator" size="md" class="mr-2" />{{ w('entry') }}
    </button>
    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.groupModelPricing" :user-id="userId" compact class="absolute right-0 top-0" />
  </div>
  <BaseDialog :show="show" :title="w('title')" width="extra-wide" :show-close-button="!saving" @close="requestClose">
    <p v-if="loading" role="status" class="py-10 text-center text-sm">{{ w('loading') }}</p>
    <div v-else-if="failed" role="alert" class="space-y-3 py-8 text-center text-sm">
      <p>{{ w('loadError') }}</p>
      <button type="button" class="btn btn-secondary" @click="start">{{ w('retry') }}</button>
    </div>
    <p v-else-if="!rows.length" class="py-8 text-center text-sm">{{ w('none') }}</p>
    <fieldset v-else :disabled="saving" class="min-w-0 space-y-3 text-gray-800 dark:text-gray-200">
      <div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_13rem]">
        <div class="min-w-0" data-testid="group-price-model">
          <span class="input-label">{{ w('model') }}</span>
          <Select
            :aria-label="w('model')" :model-value="model" :options="choices" :disabled="saving || !!changes.length"
            searchable creatable match-trigger-width :creatable-prefix="w('useModel')"
            :placeholder="w('modelHint')" :search-placeholder="w('modelSearch')" @update:model-value="switchModel"
          />
        </div>
        <div class="min-w-0" :class="{ 'hidden md:block': editing }">
          <span class="input-label">{{ w('platform') }}</span>
          <Select v-model="platform" :aria-label="w('platform')" :disabled="saving" :options="[{value: '', label: w('allPlatforms')}, ...platforms]" />
        </div>
      </div>
      <p v-if="refreshFailed" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ w('refreshError') }}</p>
      <p v-if="!validModel(model)" class="py-10 text-center text-sm">{{ w(model ? 'invalidModel' : 'noModel') }}</p>
      <template v-else>
        <p class="text-xs text-gray-500 dark:text-gray-400" :class="{ 'hidden md:block': editing }">
          {{ w(changes.length ? 'saveFirst' : 'intro') }}
        </p>
        <div class="grid gap-5 border-t md:min-h-[min(53vh,31rem)] border-gray-200 pt-4 md:grid-cols-[minmax(0,37%)_minmax(0,1fr)] dark:border-dark-600">
          <GroupPriceList
            v-model:search="groupFilter" :rows="filtered" :current-id="selected?.group.id"
            :class="{ 'hidden md:flex': editing && selected }" @pick="pick" @clear="clearFilters"
          />
          <div v-if="selected" class="min-w-0 md:border-l md:border-gray-200 md:pl-5 dark:md:border-dark-600" :class="{ 'hidden md:block': !editing }">
            <button type="button" class="mb-2 text-sm font-medium text-primary-600 md:hidden dark:text-primary-400" @click="editing = false">
              ← {{ w('back') }}
            </button>
            <GroupRateEditor
              :key="selected.group.id" :row="selected" :has-edits="!!changes.length"
              @update="change(selected, $event)" @reset="reset(selected)" @full="full(selected)" @reload="reload(selected)"
            />
          </div>
        </div>
      </template>
    </fieldset>
    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-between gap-3">
        <div role="status" class="flex flex-wrap gap-2 text-xs">
          <span v-if="saved" class="font-medium text-emerald-700 dark:text-emerald-400">{{ t('admin.groupPricing.saved', { count: saved }) }}</span>
          <span v-if="changes.length" class="font-medium text-amber-700 dark:text-amber-400">{{ t('admin.groupPricing.changed', { count: changes.length }) }}</span>
          <button v-if="review && !saving" type="button" class="text-red-700 underline dark:text-red-400" @click="pick(review)">{{ w('review') }}</button>
          <span v-if="!saved && !changes.length && model" class="text-gray-500 dark:text-gray-400">{{ w('noChange') }}</span>
        </div>
        <div class="ml-auto flex gap-2">
          <button type="button" data-testid="group-pricing-close" class="btn btn-secondary" :disabled="saving" @click="requestClose">{{ w('close') }}</button>
          <button type="button" data-testid="save-group-prices" class="btn btn-primary" :disabled="!canSave" @click="submit">
            {{ w(saving ? 'saving' : 'save') }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
  <ConfirmDialog
    :show="discard" :title="w('discardTitle')" :message="t('admin.groupPricing.discardHint', { count: changes.length })"
    :confirm-text="w('discard')" danger @confirm="discard = false; close()" @cancel="discard = false"
  />
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { AdminGroup, GroupPlatform } from '@/types'
import GroupPriceList from './GroupPriceList.vue'
import GroupRateEditor from './GroupRateEditor.vue'
import { draftFor, pricingIssue, validModel } from './groupPrice'
import { useGroupPricing, type PricingRow } from './useGroupPricing'

const props = defineProps<{ userId?: number | null; initialPlatform?: GroupPlatform | '' }>()
const emit = defineEmits<{ saved: []; edit: [group: AdminGroup] }>()
const { t } = useI18n()
const w = (key: string) => t('admin.groupPricing.' + key)
const {
  show, loading, failed, saving, saved, rows, model, groupFilter, platform, platforms, choices,
  filtered, selected, changes, canSave, open, choose, close, reveal, change, save, reload, refreshFailed,
} = useGroupPricing(() => emit('saved'))
const discard = ref(false)
const editing = ref(false)
const review = computed(() => changes.value.find(row => row.failure || pricingIssue(row.draft)))

function start() {
  editing.value = false
  open(props.initialPlatform || '')
}

function switchModel(value: unknown) {
  editing.value = false
  choose(value)
}

function clearFilters() {
  groupFilter.value = platform.value = ''
}

function pick(row: PricingRow) {
  reveal(row)
  editing.value = true
}

function requestClose() {
  if (saving.value) return
  if (changes.value.length) discard.value = true
  else close()
}

function reset(row: PricingRow) {
  change(row, draftFor(row.group, model.value))
}

async function full(row: PricingRow) {
  if (changes.value.length) return
  const group = await reload(row)
  if (!group) return
  close()
  emit('edit', group)
}

async function submit() {
  if (await save()) editing.value = true
}
</script>
