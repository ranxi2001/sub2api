<template>
  <div ref="root" class="space-y-5" data-testid="price-rules-editor">
    <section class="space-y-2">
      <h3 class="font-medium">{{ r('addTitle') }}</h3>
      <p class="hint">{{ r('addHint') }}</p>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="chip strong" :disabled="room < 1" :aria-expanded="byValue" data-testid="rule-by-value" @click="byValue = !byValue">+ {{ r('byValue.title') }}</button>
        <button type="button" class="chip strong" :disabled="room < 1" data-testid="rule-custom-adjustment" @click="addAdjustment(draft); showLast('rule-adjustment')">+ {{ r('customAdjustment') }}</button>
        <button type="button" class="chip strong" :disabled="draft.tiers.length >= 20" data-testid="rule-custom-tier" @click="addTier(draft); showLast('rule-tier')">+ {{ r('customTier') }}</button>
      </div>
      <PriceValueMultipliers v-if="byValue" :room="room" @add="(field, key, rows) => { addValueMultipliers(draft, field, key, rows); showLast('rule-adjustment') }" @close="byValue = false" />
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="text-xs text-gray-500 dark:text-dark-300">{{ r('templates') }}</span>
        <button v-for="name in templateNames" :key="name" type="button" class="chip" :data-testid="'rule-template-' + name" @click="useTemplate(name)">
          + {{ r('template.' + name) }}
        </button>
      </div>
      <label v-if="sources?.length" class="flex flex-wrap items-center gap-2 text-xs">
        {{ r('copyFrom') }}
        <select class="input !w-auto max-w-full !py-1.5 text-xs" data-testid="rules-copy-from" @change="copyFrom($event.target as HTMLSelectElement)">
          <option value="">{{ r('chooseModel') }}</option>
          <option v-for="source in sources" :key="source.model" :value="source.model">{{ source.model }}</option>
        </select>
      </label>
    </section>

    <section class="space-y-2" data-testid="rule-tiers">
      <h3 class="font-medium">{{ r('tiersTitle') }}</h3>
      <p class="hint">{{ r('tiersHint') }}</p>
      <article v-for="(tier, index) in draft.tiers" :key="tier.id" class="rule" :class="{ wrong: isWrong('tiers', index) }" data-testid="rule-tier">
        <div class="flex items-center gap-1">
          <span class="w-5 shrink-0 text-center text-xs tabular-nums text-gray-500 dark:text-dark-300">{{ index + 1 }}</span>
          <input v-model="tier.name" class="input min-w-0 flex-1 font-medium" maxlength="40" :placeholder="r('tierName')" :aria-label="r('tierName')" data-testid="rule-name" />
          <button type="button" class="icon" :disabled="!index" :aria-label="r('moveUp')" :title="r('moveUp')" @click="moveRule(draft.tiers, index, -1)"><Icon name="chevronUp" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon" :disabled="index === draft.tiers.length - 1" :aria-label="r('moveDown')" :title="r('moveDown')" @click="moveRule(draft.tiers, index, 1)"><Icon name="chevronDown" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon hover:text-red-600" :aria-label="r('remove')" :title="r('remove')" data-testid="rule-remove" @click="draft.tiers.splice(index, 1)"><Icon name="trash" size="sm" aria-hidden="true" /></button>
        </div>
        <PriceConditions v-model="tier.when" required />
        <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
          <label v-for="key in basePrices" :key="key" class="min-w-0 text-xs">
            {{ p(key) }}
            <input v-model="tier.prices[key]" type="number" min="0" step="any" class="input mt-1 w-full" :placeholder="inherited(key)" :data-testid="'tier-' + key" />
          </label>
        </div>
        <details :open="extraPrices.some(key => String(tier.prices[key] ?? '') !== '')">
          <summary class="cursor-pointer text-xs text-gray-500 dark:text-dark-300">{{ r('morePrices') }}</summary>
          <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4">
            <label v-for="key in extraPrices" :key="key" class="min-w-0 text-xs">
              {{ p(extraLabels[key]) }}
              <input v-model="tier.prices[key]" type="number" min="0" step="any" class="input mt-1 w-full" :placeholder="inherited(key, tier)" :data-testid="'tier-' + key" />
            </label>
          </div>
        </details>
        <p v-if="coveredBy(draft.tiers, index)" class="warning" data-testid="rule-covered">{{ t('priceCatalog.rules.covered', { name: coveredBy(draft.tiers, index)!.name || r('unnamed') }) }}</p>
        <p v-if="isWrong('tiers', index)" class="text-xs text-red-600 dark:text-red-300">{{ problemText }}</p>
      </article>
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1 rounded-xl border border-dashed border-gray-200 px-4 py-2.5 text-xs text-gray-600 dark:border-dark-700 dark:text-dark-200">
        <span class="font-medium">{{ r(draft.tiers.length ? 'otherRequests' : 'allRequests') }}</span>
        <span v-for="key in basePrices" :key="key">{{ p(key) }} {{ base[key] === '' ? 0 : base[key] }}</span>
      </div>
      <button v-if="draft.tiers.length < 20" type="button" class="link" data-testid="add-tier" @click="addTier(draft)">+ {{ r('addTier') }}</button>
    </section>

    <section class="space-y-2" data-testid="rule-adjustments">
      <h3 class="font-medium">{{ r('adjustmentsTitle') }}</h3>
      <p class="hint">{{ r('adjustmentsHint') }}</p>
      <article v-for="(rule, index) in draft.adjustments" :key="rule.id" class="rule" :class="{ wrong: isWrong('adjustments', index) }" data-testid="rule-adjustment">
        <div class="flex items-center gap-1">
          <input v-model="rule.name" class="input min-w-0 flex-1 font-medium" maxlength="40" :placeholder="r('adjustmentName')" :aria-label="r('adjustmentName')" data-testid="rule-name" />
          <button type="button" class="icon" :disabled="!index" :aria-label="r('moveUp')" :title="r('moveUp')" @click="moveRule(draft.adjustments, index, -1)"><Icon name="chevronUp" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon" :disabled="index === draft.adjustments.length - 1" :aria-label="r('moveDown')" :title="r('moveDown')" @click="moveRule(draft.adjustments, index, 1)"><Icon name="chevronDown" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon hover:text-red-600" :aria-label="r('remove')" :title="r('remove')" data-testid="rule-remove" @click="draft.adjustments.splice(index, 1)"><Icon name="trash" size="sm" aria-hidden="true" /></button>
        </div>
        <PriceConditions v-model="rule.when" />
        <div class="grid grid-cols-2 gap-2">
          <label class="min-w-0 text-xs">
            {{ r('multiplier') }}
            <input v-model="rule.multiplier" type="number" min="0" max="1000" step="any" class="input mt-1 w-full" placeholder="1" data-testid="rule-multiplier" />
            <span v-if="discount(rule.multiplier)" class="mt-1 block text-gray-500 dark:text-dark-300">{{ discount(rule.multiplier) }}</span>
          </label>
          <label class="min-w-0 text-xs">
            {{ r('fee') }} ({{ currency }})
            <input v-model="rule.fee" type="number" min="0" step="any" class="input mt-1 w-full" placeholder="0" data-testid="rule-fee" />
          </label>
        </div>
        <p v-if="isWrong('adjustments', index)" class="text-xs text-red-600 dark:text-red-300">{{ problemText }}</p>
      </article>
      <fieldset v-if="draft.adjustments.length > 1" class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
        <legend class="float-left mr-4">{{ r('combine') }}</legend>
        <label v-for="way in (['all', 'first'] as const)" :key="way" class="flex items-center gap-1.5">
          <input v-model="draft.combine" type="radio" :value="way" :data-testid="'combine-' + way" />{{ r('combineWays.' + way) }}
        </label>
      </fieldset>
      <button v-if="draft.adjustments.length < 20" type="button" class="link" data-testid="add-adjustment" @click="addAdjustment(draft)">+ {{ r('addAdjustment') }}</button>
    </section>

    <label class="block sm:w-1/2">
      {{ r('minCharge') }} ({{ currency }})
      <input v-model="draft.min_charge" type="number" min="0" step="any" class="input mt-1 w-full" :placeholder="r('noMinCharge')" data-testid="rule-min-charge" />
      <span class="hint mt-1 block">{{ r('minChargeHint') }}</span>
    </label>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { PriceRules } from '@/utils/priceRules'
import PriceConditions from './PriceConditions.vue'
import PriceValueMultipliers from './PriceValueMultipliers.vue'
import {
  addAdjustment, addTemplate, addTier, addValueMultipliers, basePrices, coveredBy, extraPrices, moveRule, templateNames, toDraft,
  type Amount, type DraftTier, type RulePrice, type RuleProblem, type RulesDraft, type TemplateName
} from './rulesDraft'

const draft = defineModel<RulesDraft>({ required: true })
const props = defineProps<{
  /** The card's own prices, which every tier inherits. */
  base: Partial<Record<RulePrice, Amount>>
  currency: string
  problem: RuleProblem | null
  sources?: { model: string; rules: PriceRules }[]
}>()
const { t } = useI18n()
const byValue = ref(false)
const room = computed(() => 20 - draft.value.adjustments.length)
const p = (key: string) => t('priceCatalog.' + key)
const r = (key: string) => t('priceCatalog.rules.' + key)
const extraLabels: Record<typeof extraPrices[number], string> = {
  write_5m: 'write5m', write_30m: 'write30m', write_1h: 'write1h', write_12h: 'write12h',
  image_input: 'imageInput', image_cached: 'imageCached', image_output: 'imageOutput',
  audio_input: 'audioInput', audio_cached: 'audioCached', audio_output: 'audioOutput', per_request: 'flatPrice'
}
const general: Partial<Record<RulePrice, RulePrice>> = {
  write_5m: 'write', write_30m: 'write', write_1h: 'write', write_12h: 'write',
  image_input: 'input', audio_input: 'input', image_cached: 'read', audio_cached: 'read', image_output: 'output', audio_output: 'output'
}
const filled = (value?: Amount) => String(value ?? '').trim() !== ''
// The same order as the gateway: the tier, the card, then the general price.
function inherited(key: RulePrice, tier?: DraftTier): string {
  if (filled(props.base[key])) return String(props.base[key])
  const fallback = general[key]
  if (!fallback) return '0'
  return String(filled(tier?.prices[fallback]) ? tier!.prices[fallback] : filled(props.base[fallback]) ? props.base[fallback] : 0)
}
const isWrong = (kind: string, index: number) => props.problem?.kind === kind && props.problem.index === index
const problemText = computed(() => props.problem ? r('problems.' + props.problem.code) : '')
function discount(value: Amount) {
  const multiplier = Number(value)
  if (!filled(value) || !Number.isFinite(multiplier) || multiplier < 0 || multiplier === 1) return ''
  const percent = Number((Math.abs(multiplier - 1) * 100).toFixed(2))
  return multiplier === 0 ? r('free') : t(multiplier < 1 ? 'priceCatalog.rules.cheaper' : 'priceCatalog.rules.dearer', { percent })
}
function useTemplate(name: TemplateName) {
  showLast('prices' in addTemplate(draft.value, name, r('template.' + name), props.base) ? 'rule-tier' : 'rule-adjustment')
}
// A new rule is the last of its list, often below the visible part.
const root = ref<HTMLElement>()
async function showLast(kind: 'rule-tier' | 'rule-adjustment') {
  await nextTick()
  const added = root.value?.querySelectorAll<HTMLElement>(`[data-testid="${kind}"]`)
  added?.[added.length - 1]?.querySelector<HTMLInputElement>('[data-testid="rule-name"]')?.focus()
}
function copyFrom(select: HTMLSelectElement) {
  const source = props.sources?.find(item => item.model === select.value)
  select.value = ''
  if (!source) return
  const copy = toDraft(source.rules)
  draft.value.tiers.push(...copy.tiers)
  draft.value.adjustments.push(...copy.adjustments)
  if (!filled(draft.value.min_charge)) draft.value.min_charge = copy.min_charge
  if (copy.combine === 'first') draft.value.combine = 'first'
}
</script>

<style scoped>
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
.link { @apply text-sm font-medium text-primary-700 hover:underline dark:text-primary-300; }
.chip { @apply rounded-lg border border-gray-200 px-2.5 py-1.5 text-xs transition hover:border-primary-400 hover:text-primary-700 dark:border-dark-600 dark:hover:text-primary-200; }
.chip.strong { @apply border-primary-300 bg-primary-50 font-medium text-primary-700 disabled:opacity-40 dark:border-primary-700 dark:bg-primary-500/10 dark:text-primary-200; }
.rule { @apply space-y-3 rounded-xl border border-gray-200 p-3 dark:border-dark-700; }
.rule.wrong { @apply border-red-300 dark:border-red-700; }
.icon { @apply flex h-9 w-8 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 disabled:opacity-30 disabled:hover:bg-transparent dark:text-dark-300 dark:hover:bg-dark-700; }
.warning { @apply rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:bg-amber-500/10 dark:text-amber-200; }
</style>
