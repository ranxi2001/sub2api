<template>
  <section class="min-w-0 space-y-2 text-xs" data-plaza-expression>
    <div v-if="!compact" class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <h4 class="font-semibold text-gray-800 dark:text-dark-100">{{ t(native ? 'modelPlaza.expression.original' : 'modelPlaza.expression.title') }}</h4>
      <span v-if="native" class="muted">{{ t('modelPlaza.catalog.unscaled') }} · {{ native }}</span>
      <span v-if="hasTokens" class="muted">{{ t('modelPlaza.catalog.tokenUnit', { unit: scale === 1000 ? '1K' : '1M' }) }}</span>
    </div>
    <div v-if="compact && tiers.length" class="flex flex-wrap items-center justify-between gap-1.5">
      <span v-if="hasTokens" class="muted">{{ t('modelPlaza.catalog.tokenUnit', { unit: scale === 1000 ? '1K' : '1M' }) }}</span>
      <select v-if="tiers.length > 1" v-model="selection" data-expression-tier :aria-label="t('modelPlaza.rules.tiers')"
        :title="visibleTiers[0]?.when?.length ? describe(visibleTiers[0].when) : undefined"
        class="relative z-10 min-w-0 max-w-full rounded-md border border-gray-200 bg-white px-2 py-1 text-xs text-gray-800 dark:border-dark-600 dark:bg-dark-800 dark:text-dark-100">
        <option v-for="(tier, index) in tiers" :key="index" :value="index">
          {{ name(tier) }}<template v-if="tier.active && tier.when?.length"> · {{ t('modelPlaza.rules.active') }}</template>
        </option>
      </select>
    </div>
    <div v-for="(tier, index) in visibleTiers" :key="index" class="tier" :class="{ compact }">
      <div class="min-w-0">
        <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5" :class="{ 'sr-only': compact && tiers.length > 1 }">
          <span class="break-words font-semibold text-violet-900 dark:text-violet-200">{{ name(tier) }}</span>
          <span v-if="tier.active && tier.when?.length" :title="observedAt" class="rounded bg-emerald-100 px-1.5 py-0.5 font-medium text-emerald-900 dark:bg-emerald-500/20 dark:text-emerald-200">
            {{ t('modelPlaza.rules.active') }}
          </span>
        </div>
        <p v-if="tier.when?.length && conditions !== false" class="muted whitespace-normal [overflow-wrap:anywhere]" :class="{ 'sr-only': compact }">{{ describe(tier.when) }}</p>
      </div>
      <dl v-if="prices(tier).length" class="tier-prices" :style="{ '--quote-columns': Math.min(4, prices(tier).length) }">
        <div v-for="[metric, amount] in prices(tier)" :key="metric" class="min-w-0">
          <dt class="muted whitespace-normal">{{ priceLabel(metric) }}</dt>
          <dd class="break-words font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-dark-50">{{ format(amount, metric) }}</dd>
        </div>
      </dl>
      <p v-else class="font-mono font-semibold">{{ format(0, 'fixed') }} {{ t('modelPlaza.table.perUnitRequest') }}</p>
    </div>
    <p v-if="pricing.remaining || !tiers.length" class="muted whitespace-normal">{{ t('modelPlaza.expression.variable') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaExpressionPricing, PlazaExpressionTier, PlazaModel } from '@/api/modelPlaza'
import { shortCount } from '@/utils/priceRules'
import { formatPlazaNativePrice, formatPlazaPrice, type PlazaCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'

const props = withDefaults(defineProps<{
  pricing: PlazaExpressionPricing
  scale: number
  rate?: number
  unit?: PlazaModel['price_unit']
  native?: PlazaCurrency
  priceDisplay?: PlazaPriceDisplay
  compact?: boolean
  conditions?: boolean
}>(), { conditions: true })
type Predicate = NonNullable<PlazaExpressionTier['when']>[number]
const { t, te, locale } = useI18n()
const tiers = computed(() => props.pricing.tiers ?? [])
const selected = ref<number>()
const selection = computed({
  get: () => selected.value ?? Math.max(0, tiers.value.findIndex(tier => tier.active)),
  set: index => { selected.value = index }
})
const visibleTiers = computed(() => props.compact
  ? [tiers.value[selection.value] ?? tiers.value[0]].filter(Boolean)
  : tiers.value)
const observedAt = computed(() => props.pricing.observed_at && new Date(props.pricing.observed_at).toLocaleString(locale.value))
const name = (tier: PlazaExpressionTier) => tier.name === 'peak' || tier.name === 'off_peak'
  ? t('modelPlaza.expression.' + tier.name)
  : tier.name || t(tier.when?.length ? 'modelPlaza.expression.conditional' : 'modelPlaza.rules.base')
const ordered = ['input', 'output', 'read', 'write', 'write_5m', 'write_30m', 'write_1h', 'write_12h', 'image_input', 'image_cached', 'image_output', 'audio_input', 'audio_cached', 'audio_output', 'storage_per_hour', 'per_request']
const prices = (tier: PlazaExpressionTier): [string, number][] => [
  ...ordered.flatMap(key => tier.prices?.[key] != null ? [[key, tier.prices[key]] as [string, number]] : []),
  ...(tier.fixed_fee ? [['fixed', tier.fixed_fee] as [string, number]] : [])
]
const flat = (metric: string) => metric === 'per_request' || metric === 'fixed'
const hasTokens = computed(() => tiers.value.some(tier => prices(tier).some(([metric]) => !flat(metric))))

function priceLabel(metric: string) {
  if (metric === 'fixed') return t('modelPlaza.expression.fixed')
  if (flat(metric)) return t(props.unit ? 'modelPlaza.table.billedPer.' + props.unit : 'modelPlaza.table.perRequest')
  return t('modelPlaza.rules.prices.' + metric)
}

function format(amount: number, metric: string) {
  const scale = flat(metric) ? 1 : props.scale
  return props.native
    ? formatPlazaNativePrice(amount, scale, props.native)
    : formatPlazaPrice(amount * (props.rate ?? 1), scale, 'credit', props.priceDisplay)
}

const comparisons: Record<string, string> = { '==': '=', '!=': '≠', '>=': '≥', '<=': '≤', '>': '>', '<': '<' }
const tokenLabels: Record<string, string> = {
  out: 'output', p: 'input', c: 'output', cr: 'read', cc: 'write', cc5m: 'write_5m', cc30m: 'write_30m',
  cc1h: 'write_1h', cc12h: 'write_12h', img: 'image_input', ic: 'image_cached', io: 'image_output',
  ai: 'audio_input', ac: 'audio_cached', ao: 'audio_output'
}
function condition(predicate: Predicate): string {
  if ('all' in predicate) return '(' + predicate.all.map(condition).join(t('modelPlaza.rules.and')) + ')'
  if ('any' in predicate) return '(' + predicate.any.map(condition).join(t('modelPlaza.rules.or')) + ')'
  if ('not' in predicate) return t('modelPlaza.expression.notCondition', { condition: condition(predicate.not) })

  const { kind, metric, timezone, operator, value } = predicate
  const tokenLabel = metric === 'ctx' ? 'modelPlaza.rules.context' : 'modelPlaza.rules.prices.' + tokenLabels[metric]
  const clockLabel = 'modelPlaza.expression.clock.' + metric
  const key = kind === 'clock' ? clockLabel : tokenLabel
  const label = te(key) ? t(key) : metric
  const whole = String(value)
  let amount = kind === 'context' ? shortCount(value, locale.value) : whole
  if (metric === 'weekday' && te('modelPlaza.rules.days.' + value)) amount = t('modelPlaza.rules.days.' + value)
  if (metric === 'minute_of_day') amount = [Math.floor(value / 60), value % 60].map(v => String(v).padStart(2, '0')).join(':')
  if (metric === 'date') amount = [whole.slice(0, 4), whole.slice(4, 6), whole.slice(6)].join('-')
  return [label, comparisons[operator] ?? operator, amount, timezone && '(' + timezone + ')'].filter(Boolean).join(' ')
}

// Match only exact half-open clock ranges. Other Boolean expressions keep their explicit conditions.
function timeRange(node: Predicate): { from: number; to: number; zone: string; metric: string } | undefined {
  if (!('all' in node) || node.all.length !== 2) return
  const leaves = node.all.flatMap(item => 'kind' in item && item.kind === 'clock' ? [item] : [])
  const start = leaves.find(item => item.operator === '>=')
  const end = leaves.find(item => item.operator === '<')
  if (!start || !end || start.metric !== end.metric || start.timezone !== end.timezone || start.value >= end.value) return
  if (start.metric !== 'hour' && start.metric !== 'minute_of_day') return
  return { from: start.value, to: end.value, zone: start.timezone ?? '', metric: start.metric }
}

function describe(predicates: Predicate[]): string {
  const andTerms = (nodes: Predicate[]): Predicate[] => nodes.flatMap(item => 'all' in item ? andTerms(item.all) : [item])
  const all = andTerms(predicates)
  const weekdays = all.filter(item => 'kind' in item && item.kind === 'clock' && item.metric === 'weekday')
  const workdays = weekdays.length === 2 && weekdays.some(item => 'operator' in item && item.operator === '>=' && item.value === 1) &&
    weekdays.some(item => 'operator' in item && item.operator === '<=' && item.value === 5)
  const clock = all.find(item => 'any' in item)
  const branches = clock && 'any' in clock ? clock.any : all.length === 2 ? [{ all }] : []
  const ranges = branches.map(timeRange)
  const first = ranges[0]
  if (first && ranges.every(item => item?.metric === first.metric && item.zone === first.zone) &&
      (all.length === 2 && !clock || all.length === 3 && workdays && weekdays.every(item => 'timezone' in item && item.timezone === first.zone) || all.length === 1 && clock)) {
    const time = (value: number) => {
      const minutes = first.metric === 'hour' ? value * 60 : value
      return [Math.floor(minutes / 60), minutes % 60].map(part => String(part).padStart(2, '0')).join(':')
    }
    const windows = ranges.map(item => `${time(item!.from)}–${time(item!.to)}`).join(t('modelPlaza.rules.daySeparator'))
    return [workdays && t('modelPlaza.rules.workdays'), windows, first.zone].filter(Boolean).join(' ')
  }
  if (all.length === 1 && 'not' in all[0]) {
    const whollyClock = (node: Predicate): boolean => 'kind' in node ? node.kind === 'clock'
      : 'all' in node ? node.all.every(whollyClock) : 'any' in node ? node.any.every(whollyClock) : whollyClock(node.not)
    if (whollyClock(all[0].not)) return t('modelPlaza.expression.outside', { period: describe([all[0].not]) })
  }
  return predicates.map(condition).join(t('modelPlaza.rules.and'))
}
</script>

<style scoped>
.muted { @apply text-gray-600 dark:text-dark-200; }
.tier { @apply space-y-1 border-b border-violet-100 px-1 pb-1.5 last:border-b-0 dark:border-violet-500/20; }
.tier-prices { @apply grid grid-cols-2 gap-x-2 gap-y-0.5; }
.tier.compact { @apply rounded-lg border border-violet-100 bg-violet-50/50 p-2 dark:border-violet-500/20 dark:bg-violet-500/10; }
.compact .tier-prices { grid-template-columns: repeat(var(--quote-columns), minmax(0, 1fr)); }
@media (min-width: 768px) {
  .tier:not(.compact) { @apply grid grid-cols-[minmax(9rem,.9fr)_minmax(0,2fr)] items-center gap-x-3 space-y-0; }
  .tier:not(.compact) .tier-prices { grid-template-columns: repeat(4, minmax(0, 1fr)); }
}
</style>
