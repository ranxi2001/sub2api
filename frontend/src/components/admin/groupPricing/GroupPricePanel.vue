<template>
  <div class="relative shrink-0">
    <button type="button" class="btn btn-secondary whitespace-nowrap" data-testid="group-pricing" @click="start">
      <Icon name="calculator" size="md" class="mr-2" />{{ w('entry') }}
    </button>
    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.groupModelPricing" :user-id="userId" compact class="absolute right-0 top-0" />
  </div>
  <BaseDialog :show="show" :title="w('title')" width="extra-wide" :show-close-button="!busy" @close="requestClose">
    <p v-if="loading" role="status" class="py-10 text-center text-sm">{{ w('loading') }}</p>
    <div v-else-if="failed" role="alert" class="space-y-3 py-8 text-center text-sm">
      <p>{{ w('loadError') }}</p>
      <button type="button" class="btn btn-secondary" @click="start">{{ w('retry') }}</button>
    </div>
    <p v-else-if="!rows.length" class="py-8 text-center text-sm">{{ w('none') }}</p>
    <fieldset v-else-if="reviewing" :disabled="busy" class="min-w-0 text-gray-800 dark:text-gray-200">
      <GroupPriceReview :rows="changes" :model="model" :currency="currency" :hidden="hidden" @edit="locate" @undo="reset" />
    </fieldset>
    <fieldset v-else :disabled="busy" class="min-w-0 space-y-3 text-gray-800 dark:text-gray-200">
      <div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_13rem]">
        <div class="min-w-0" data-testid="group-price-model">
          <span class="input-label">{{ w('model') }}</span>
          <Select
            :aria-label="w('model')" :model-value="model" :options="choices" :disabled="busy || !!changes.length"
            searchable creatable match-trigger-width :creatable-prefix="w('useModel')"
            :placeholder="w('modelHint')" :search-placeholder="w('modelSearch')" @update:model-value="switchModel"
          />
        </div>
        <div class="min-w-0" :class="{ 'hidden md:block': editing }">
          <span class="input-label">{{ w('platform') }}</span>
          <Select v-model="platform" :aria-label="w('platform')" :disabled="busy" :options="[{value: '', label: w('allPlatforms')}, ...platforms]" />
        </div>
      </div>
      <p v-if="refreshFailed" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ w('refreshError') }}</p>
      <p v-if="!validModel(model)" class="py-10 text-center text-sm">{{ w(model ? 'invalidModel' : 'noModel') }}</p>
      <template v-else>
        <p class="text-xs text-gray-600 dark:text-gray-300" :class="{ 'hidden md:block': editing }">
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
              ref="editor" :currency="currency"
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
          <span v-if="hidden.size" class="font-semibold text-amber-800 dark:text-amber-300">{{ t('admin.groupPricing.hiddenCount', { count: hidden.size }) }}</span>
          <button v-if="review && !busy" type="button" data-testid="locate-price-error" class="break-all text-red-700 underline dark:text-red-300" @click="locate(review)">
            {{ t('admin.groupPricing.locate', { group: review.group.name }) }}
          </button>
          <span v-if="!saved && !changes.length && model" class="text-gray-600 dark:text-gray-300">{{ w('noChange') }}</span>
        </div>
        <div v-if="reviewing" class="ml-auto flex flex-wrap justify-end gap-2">
          <button type="button" data-testid="review-back" class="btn btn-secondary" :disabled="busy" @click="back">{{ w('reviewBack') }}</button>
          <button type="button" data-testid="confirm-group-prices" class="btn btn-primary" :disabled="!canSave" @click="submit">
            {{ saving ? w('saving') : t('admin.groupPricing.reviewSave', { count: changes.length }) }}
          </button>
        </div>
        <div v-else data-testid="price-actions" class="ml-auto flex flex-wrap items-center justify-end gap-2">
          <button type="button" data-testid="group-pricing-close" class="btn btn-secondary" :disabled="busy" @click="requestClose">{{ w('close') }}</button>
          <NewFeatureBadge v-if="needsCheck" :notice-id="NEW_FEATURE_NOTICES.groupPriceReview" :user-id="userId" />
          <button ref="action" type="button" data-testid="save-group-prices" class="btn btn-primary" :disabled="!canSave" @click="needsCheck ? reviewing = true : submit()">
            {{ w(refreshing ? 'refreshing' : saving ? 'saving' : needsCheck ? 'verify' : 'save') }}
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
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { AdminGroup, GroupPlatform } from '@/types'
import GroupPriceList from './GroupPriceList.vue'
import GroupPriceReview from './GroupPriceReview.vue'
import { needsReview, type Settlement } from './groupPriceReview'
import GroupRateEditor from './GroupRateEditor.vue'
import { draftFor, pricingIssue, validModel } from './groupPrice'
import { useGroupPricing, type PricingRow } from './useGroupPricing'

const props = defineProps<{ userId?: number | null; initialPlatform?: GroupPlatform | ''; currency?: Settlement }>()
const emit = defineEmits<{ saved: []; edit: [group: AdminGroup] }>()
const { t } = useI18n()
const w = (key: string) => t('admin.groupPricing.' + key)
const {
  show, loading, failed, busy, saving, refreshing, saved, rows, model, groupFilter, platform, platforms, choices,
  filtered, selected, changes, canSave, open, choose, close, reveal, change, save, reload, refreshFailed,
} = useGroupPricing(() => emit('saved'))
const reviewing = ref(false)
const action = ref<HTMLButtonElement>()
const editor = ref<InstanceType<typeof GroupRateEditor>>()
const hidden = computed(() => {
  const visible = new Set(filtered.value.map(row => row.group.id))
  return new Set(changes.value.map(row => row.group.id).filter(id => !visible.has(id)))
})
const needsCheck = computed(() => needsReview(changes.value, hidden.value))
const discard = ref(false)
const editing = ref(false)
const review = computed(() => changes.value.find(row => row.failure || pricingIssue(row.draft)))

function start() {
  reviewing.value = editing.value = false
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

async function locate(row: PricingRow) {
  reviewing.value = false
  pick(row)
  await nextTick()
  editor.value?.focusIssue()
}

async function back() {
  reviewing.value = false
  await nextTick()
  action.value?.focus()
}

function requestClose() {
  if (busy.value) return
  if (changes.value.length) discard.value = true
  else close()
}

function reset(row: PricingRow) {
  change(row, draftFor(row.group, model.value))
  if (!changes.value.length) reviewing.value = false
}

async function full(row: PricingRow) {
  if (changes.value.length) return
  const group = await reload(row)
  if (!group) return
  close()
  emit('edit', group)
}

async function submit() {
  const failure = await save()
  reviewing.value = false
  if (failure) await locate(failure)
}
</script>
