import { computed, reactive, ref, watch } from 'vue'
import type { PriceEdit, PriceRow, PriceTariff } from '@/api/admin/priceCatalog'
import { apiTimePricingToForm, formTimePricingToAPI, validateTimePricing, type TimePricingFormEntry } from '../channel/types'
import type { BillingCurrency, SettlementSettings } from '@/api/admin/settlementSettings'
import { modelCurrency, perMillion, rates, settlementPrice } from '../priceCatalogWorkbench/catalogWorkspace'
import type { ExpressionProblem } from '../priceRules/priceErrors'
import { fromDraft, rateGroups, rateLabels, toDraft, type RuleProblem } from '../priceRules/rulesDraft'

export type EditorSection = 'tariffTitle' | 'profileTitle' | 'quoteTitle'
type Translate = (key: string) => string
type OptionalRate = keyof typeof rateLabels
export const baseKeys = rates
const allRates = [...rateGroups.flatMap(group => [...group.fields]), 'per_request'] as const

export function useCatalogPriceDraft(
  row: PriceRow | null,
  rows: () => PriceRow[] | undefined,
  settlement: () => SettlementSettings | undefined,
  p: Translate,
) {
  const form = reactive({
    model: row?.model ?? '', provider: row?.litellm_provider ?? '',
    input: row ? perMillion(row, 'input') : 0, output: row ? perMillion(row, 'output') : 0,
    read: row ? perMillion(row, 'read') : 0, write: row ? perMillion(row, 'write') : 0,
  })
  const initialCurrency = row ? modelCurrency(row) : 'USD'
  const currency = ref<BillingCurrency>(initialCurrency)
  const currencyChanged = computed(() => currency.value !== initialCurrency)
  const settlingInCny = computed(() => settlement()?.currency === 'CNY')
  const fxRate = computed(() => {
    const rate = settlement()?.usdToCnyRate
    return settlingInCny.value && typeof rate === 'number' && Number.isFinite(rate) && rate > 0 ? rate : undefined
  })
  function convertedRate(raw: number | string | undefined) {
    if (raw === '' || raw === undefined || currency.value !== 'USD') return undefined
    const converted = settlementPrice(Number(raw), currency.value, settlement())
    return converted !== undefined && Number.isFinite(converted) && converted >= 0 ? converted : undefined
  }

  const initialTariff = row?.tariff
  const tariffEnabled = ref(!!initialTariff)
  const mode = ref<PriceTariff['mode']>(initialTariff?.mode ?? 'token')
  const selectedMode = computed({
    get: () => tariffEnabled.value ? mode.value : 'token',
    set: (value: PriceTariff['mode']) => {
      mode.value = value
      if (value !== 'token') tariffEnabled.value = true
    },
  })
  const fixed = computed(() => tariffEnabled.value && mode.value === 'per_request')
  const timezone = ref(initialTariff?.timezone ?? '')
  const expression = ref(initialTariff?.expression ?? '')
  const rules = ref(toDraft(initialTariff?.rules))
  const usesClock = computed(() => tariffEnabled.value && (mode.value === 'expression' || mode.value === 'rules'))
  const ruleSources = computed(() => (rows() ?? []).flatMap(candidate =>
    candidate.tariff?.mode === 'rules' && candidate.tariff.rules && candidate.model !== row?.model && modelCurrency(candidate) === currency.value
      ? [{ model: candidate.model, rules: candidate.tariff.rules }] : []))
  const ruleIssue = ref<RuleProblem | null>(null)
  const expressionIssue = ref<ExpressionProblem | null>(null)
  watch(usesClock, uses => {
    if (uses && !timezone.value) timezone.value = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  })
  const amounts = reactive<Partial<Record<OptionalRate, number | string>>>({})
  for (const key of allRates) amounts[key] = initialTariff?.[key] ?? ''
  const priceUnit = ref<PriceTariff['unit'] | ''>(initialTariff?.unit ?? '')
  const timePricing = ref<TimePricingFormEntry>(apiTimePricingToForm(initialTariff?.time_pricing))
  const timePricingEnabled = ref((initialTariff?.time_pricing?.periods?.length ?? 0) > 0)
  const inheritedPrices = computed(() => {
    const { input, output, read, write } = form
    return { ...amounts, input, output, read, write }
  })
  const storageEnabled = computed(() => tariffEnabled.value && !fixed.value && amounts.storage_per_hour !== '')
  const pricingState = computed(() => JSON.stringify([form, currency.value, tariffEnabled.value,
    tariffEnabled.value && [mode.value, amounts, priceUnit.value, timezone.value, expression.value,
      timePricingEnabled.value, timePricing.value, mode.value === 'rules' && rules.value]]))
  const initialState = pricingState.value
  const pricingChanged = computed(() => pricingState.value !== initialState)

  function buildTariff(): PriceTariff {
    const tariff: PriceTariff = { mode: mode.value }
    for (const key of allRates) {
      if (key === 'per_request' ? !fixed.value && mode.value !== 'rules' : fixed.value) continue
      const raw = String(amounts[key] ?? '').trim()
      if (!raw) continue
      const value = Number(raw)
      if (!Number.isFinite(value) || value < 0 || value > 1e9) throw new Error(p('invalidNumber'))
      tariff[key] = value
    }
    if (fixed.value && !tariff.per_request) throw new Error(p('invalidFixed'))
    if (priceUnit.value && tariff.per_request) tariff.unit = priceUnit.value
    if (usesClock.value) {
      const problem = p(mode.value === 'expression' ? 'invalidExpression' : 'rules.invalidZone')
      if ((mode.value === 'expression' && !expression.value.trim()) || !timezone.value.trim()) throw new Error(problem)
      try {
        new Intl.DateTimeFormat('en', { timeZone: timezone.value.trim() })
      } catch {
        throw new Error(problem)
      }
      if (mode.value === 'expression') tariff.expression = expression.value.trim()
      else tariff.rules = fromDraft(rules.value)
      tariff.timezone = timezone.value.trim()
    }
    if (timePricingEnabled.value) {
      const issue = validateTimePricing(timePricing.value, () => '')
      if (issue) throw new Error(p('invalidTimePricing'))
      const configured = formTimePricingToAPI(timePricing.value)
      if (configured) tariff.time_pricing = configured
    }
    return tariff
  }

  function buildPriceEdit(preview = false): PriceEdit {
    const model = form.model.trim() || (preview ? 'preview' : '')
    if (!model || /\s/.test(model)) throw new Error(p('invalidModel'))
    if (baseKeys.some(key => !Number.isFinite(form[key]) || form[key] < 0 || form[key] > 1e9)) throw new Error(p('invalidNumber'))
    const edit: PriceEdit = { ...form, model }
    if (!row || currencyChanged.value) edit.currency = currency.value
    if (tariffEnabled.value) edit.tariff = buildTariff()
    else if (initialTariff) edit.clear_tariff = true
    return edit
  }

  return {
    form, currency, currencyChanged, settlingInCny, fxRate, convertedRate, initialTariff, tariffEnabled, mode, selectedMode,
    fixed, timezone, expression, rules, usesClock, ruleSources, ruleIssue, expressionIssue, amounts, priceUnit, inheritedPrices,
    timePricing, timePricingEnabled,
    storageEnabled, pricingState, pricingChanged, buildPriceEdit,
  }
}

export type CatalogPriceDraft = ReturnType<typeof useCatalogPriceDraft>
