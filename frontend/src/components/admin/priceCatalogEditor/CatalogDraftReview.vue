<template>
  <BaseDialog :show="true" :title="e(added ? 'existingTitle' : 'reviewTitle')" width="wide" @close="emit('close')">
    <template #header="{ titleId }">
      <div class="flex flex-wrap items-center gap-2">
        <h3 :id="titleId" class="modal-title">{{ e(added ? 'existingTitle' : 'reviewTitle') }}</h3>
        <NewFeatureBadge class="!text-amber-800 dark:!text-amber-200" :notice-id="NEW_FEATURE_NOTICES.pricingDraftRecovery" :user-id="userId" />
      </div>
    </template>
    <div class="space-y-4 text-sm">
      <div class="space-y-1.5">
        <strong class="break-all font-mono text-base">{{ model }}</strong>
        <p :data-testid="removed ? 'recover-removed' : 'recover-summary'" class="text-gray-600 dark:text-dark-200">{{ e(hint) }}</p>
      </div>
      <template v-if="!removed">
        <fieldset v-for="group in changes" :key="group.key" class="min-w-0 space-y-2">
          <legend class="w-full">
            <span class="flex flex-wrap items-center gap-x-3 gap-y-1">
              <strong>{{ e(group.key === 'prices' ? 'priceTitle' : 'profileTitle') }}</strong>
              <span v-if="group.conflict" class="text-xs font-medium text-amber-800 dark:text-amber-200">{{ e('chooseOne') }}</span>
              <span v-else class="text-xs text-gray-600 dark:text-dark-200">{{ e(group.localChanged ? 'useLocal' : 'useLatest') }}</span>
            </span>
          </legend>
          <div class="grid grid-cols-2 items-stretch gap-2 sm:gap-3">
            <label
              v-for="side in sides" :key="side" :data-testid="'recover-' + group.key + '-' + side"
              class="min-w-0 rounded-xl border p-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary-500"
              :class="[
                group.conflict && 'cursor-pointer hover:border-primary-500',
                chosen(group) === side
                  ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/30'
                  : 'border-gray-200 dark:border-dark-600',
              ]"
            >
              <span class="mb-2 flex flex-wrap items-center gap-2 font-medium">
                <input v-if="group.conflict" v-model="picks[group.key]" type="radio" class="size-4 accent-primary-700" :value="side" :name="'version-' + group.key" />
                <Icon v-else-if="chosen(group) === side" name="check" size="sm" class="text-primary-700 dark:text-primary-300" />
                {{ e(side) }}
              </span>
              <span v-for="item in group.fields" :key="item.name" class="block py-1 [overflow-wrap:anywhere]">
                <span class="block text-xs text-gray-600 dark:text-dark-200">{{ p(item.name) }}</span>
                <span v-if="isPrice(item.name) && present(item[side])" class="flex flex-wrap items-baseline gap-x-1.5">
                  <b class="text-lg tabular-nums">{{ item[side] }}</b>
                  <span class="text-xs text-gray-600 dark:text-dark-200">{{ unit(item.name, side) }}</span>
                </span>
                <span v-else class="block whitespace-pre-wrap font-medium tabular-nums">{{ formatted(item, side) }}</span>
              </span>
            </label>
          </div>
        </fieldset>
      </template>
    </div>
    <template #footer>
      <span v-if="!ready" role="status" class="mr-auto text-xs text-gray-600 dark:text-dark-200">{{ e('reviewPending') }}</span>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="emit('close')">{{ p('cancel') }}</button>
      <button type="button" class="btn btn-primary" data-testid="recover-continue" :disabled="!ready || busy" @click="resume">
        {{ e(removed ? 'reviewNew' : 'reviewNext') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PriceRow } from '@/api/admin/priceCatalog'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { rateLabels } from '../priceRules/rulesDraft'
import { describeDraftRules } from './draftRuleComparison'
import { baseKeys, useCatalogPriceDraft } from './useCatalogPriceDraft'
import { useCatalogProfileDraft } from './useCatalogProfileDraft'
import { compareSection, existingModel, snapshot, type Carry, type Choice, type Snapshot } from './catalogDraftRecovery'

const props = defineProps<{
  row: PriceRow | null; rows?: PriceRow[]; base: Snapshot; local: Snapshot; userId?: number; busy: boolean
}>()
const emit = defineEmits<{ close: []; resume: [row: PriceRow | undefined, carry: Carry] }>()
const { t, locale } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => p('editorWorkspace.' + key)
const model = props.local.prices.form.model.trim()
const current = existingModel(props.rows, model)
const removed = !!props.row && !current
const added = !props.row && !!current
const latest = snapshot(
  useCatalogPriceDraft(current ?? null, () => props.rows, () => undefined, p),
  useCatalogProfileDraft(current ?? null, p),
)
const sides: Choice[] = ['local', 'latest']
const picks = reactive<Partial<Record<keyof Snapshot, Choice>>>({})
const changes = computed(() => (['prices', 'profile'] as const).map(key => {
  const group = compareSection(key, props.base, props.local, latest, p)
  const conflict = (added && key === 'prices') || (group.localChanged && group.latestChanged)
  return { ...group, conflict }
}).filter(group => group.fields.length))
type Group = typeof changes.value[number]
const hint = computed(() => {
  if (removed) return 'reviewRemoved'
  if (added) return 'reviewAdded'
  if (!changes.value.length) return 'reviewSame'
  if (changes.value.some(group => group.conflict)) return 'reviewHint'
  return changes.value.some(group => group.latestChanged) ? 'reviewSafe' : 'reviewUnrelated'
})
const chosen = (group: Group) => group.conflict ? picks[group.key] : group.localChanged ? 'local' : 'latest'
const ready = computed(() => removed || changes.value.every(group => !!chosen(group)))
const rates = new Set<string>([...baseKeys, ...Object.values(rateLabels)])
const isPrice = (name: string) => rates.has(name)
const present = (value: unknown) => value != null && value !== ''
const pricesFor = (side: Choice) => (side === 'local' ? props.local : latest).prices
const unitLabel = (key?: string) => key ? t('customUpstream.units.' + key) : p('requestUnit')
function unit(name: string, side: Choice) {
  const prices = pricesFor(side)
  const measure = name === 'flatPrice' ? unitLabel(prices.priceUnit) : p('tokenUnit')
  return prices.currency + ' · ' + measure
}
function formatted(field: Group['fields'][number], side: Choice) {
  const value = field[side]
  if (!present(value)) return e('empty')
  if (field.name === 'rulesMode') return describeDraftRules(pricesFor(side), t, locale.value)
  if (field.name === 'priceUnit') return unitLabel(pricesFor(side).priceUnit)
  return value
}
function resume() {
  if (!ready.value || props.busy) return
  const carry: Carry = {}
  for (const group of changes.value) {
    if (chosen(group) !== 'local') continue
    if (group.key === 'prices') carry.prices = props.local.prices
    else carry.profile = props.local.profile
  }
  emit('resume', current, current ? carry : props.local)
}
</script>
