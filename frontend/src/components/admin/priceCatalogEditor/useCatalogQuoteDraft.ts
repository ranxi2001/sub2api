import { computed, onBeforeUnmount, reactive, ref, watch, type Ref } from 'vue'
import { priceCatalogAPI as api, type PriceEdit, type PriceQuote, type PriceQuoteRequest } from '@/api/admin/priceCatalog'
import type { SettlementSettings } from '@/api/admin/settlementSettings'
import { RuleProblem } from '../priceRules/rulesDraft'
import type { CatalogPriceDraft, EditorSection } from './useCatalogPriceDraft'

export const usageLabels = {
  p: 'textInput', c: 'textOutput', cr: 'textRead', cc: 'otherWrite',
  cc5m: 'write5m', cc30m: 'write30m', cc1h: 'write1h', cc12h: 'write12h',
  img: 'imageInput', ic: 'imageCached', io: 'imageOutput',
  ai: 'audioInput', ac: 'audioCached', ao: 'audioOutput', requests: 'requests', units: 'meteredUnits',
} as const
export type UsageKey = keyof typeof usageLabels
type QuoteOptions = {
  prices: CatalogPriceDraft
  section: Ref<EditorSection>
  settlement: () => SettlementSettings | undefined
  busy: () => boolean
  profileState: Ref<string>
  buildEdit: () => PriceEdit
  report: (error: unknown) => string
  validation: Ref<string>
  p: (key: string) => string
}

const usageSamples: Record<string, Partial<Record<UsageKey, number>>> = {
  chat: { p: 1000, c: 500 }, cached: { p: 2000, cr: 50000, c: 800 }, long: { p: 300000, c: 2000 },
}

export function useCatalogQuoteDraft(options: QuoteOptions) {
  const { prices, section, settlement, profileState, buildEdit, report, validation, p } = options
  const { fixed, priceUnit, mode, amounts, expression, rules, storageEnabled, usesClock, pricingState, ruleIssue, expressionIssue } = prices
  const visibleUsage = computed<UsageKey[]>(() => fixed.value ? [priceUnit.value ? 'units' : 'requests']
    : (Object.keys(usageLabels) as UsageKey[]).filter(key => key !== 'units' || mode.value === 'rules' && String(amounts.per_request ?? '') !== '' || /\bunits\b/.test(expression.value)))
  const least = (key: UsageKey) => key === 'requests' || fixed.value ? 1 : 0
  const quantities = reactive<Partial<Record<UsageKey, string | number>>>({})
  const quoteAt = ref('')
  const simulation = reactive({ service_tier: '', effort: '', request: '', headers: '' })
  const readsHeaders = computed(() => mode.value === 'expression' ? /\bheader\s*\(/.test(expression.value)
    : [...rules.value.tiers, ...rules.value.adjustments].some(rule => rule.when.some(item => item.field === 'header')))
  const storageHours = ref<string | number>('')
  const quoteBusy = ref(false)
  const result = ref<PriceQuote | null>(null)
  const preview = ref<PriceQuote | null>(null)
  const previewNote = ref('')
  const converting = ref(false)
  let version = 0
  let previewVersion = 0
  let previewTimer: ReturnType<typeof setTimeout> | undefined

  function fillUsage(sample: Partial<Record<UsageKey, number>>) {
    for (const key of visibleUsage.value) quantities[key] = sample[key] ?? ''
  }

  function simulated(): Partial<PriceQuoteRequest> {
    if (!usesClock.value) return {}
    const out: Partial<PriceQuoteRequest> = {}
    if (quoteAt.value) {
      const date = new Date(quoteAt.value)
      if (!Number.isFinite(date.getTime())) throw new Error(p('invalidDate'))
      out.at = date.toISOString()
    }
    if (simulation.service_tier) out.service_tier = simulation.service_tier
    if (simulation.effort) out.effort = simulation.effort
    if (simulation.request.trim()) {
      try {
        out.request = JSON.parse(simulation.request)
      } catch {
        throw new Error(p('rules.invalidRequest'))
      }
    }
    if (readsHeaders.value && simulation.headers.trim()) {
      out.headers = Object.fromEntries(simulation.headers.split('\n').filter(line => line.includes(':')).map(line => {
        const at = line.indexOf(':')
        return [line.slice(0, at).trim(), line.slice(at + 1).trim()]
      }))
    }
    return out
  }

  const draftQuote = (): PriceQuoteRequest => ({
    ...prices.buildPriceEdit(true), usage: { p: 1000, c: 1000 }, ...simulated(),
  })

  async function runPreview() {
    const current = ++previewVersion
    try {
      const quote = await api.quote({ ...draftQuote(), compare: true })
      if (current !== previewVersion) return
      preview.value = quote
      previewNote.value = ''
    } catch (error) {
      if (current !== previewVersion) return
      preview.value = null
      previewNote.value = mode.value === 'expression' && !expression.value.trim() && !(error instanceof RuleProblem) ? '' : report(error)
    }
  }

  async function convertToExpression() {
    validation.value = ''
    converting.value = true
    const snapshot = version
    try {
      const quote = await api.quote(draftQuote())
      if (snapshot !== version || !quote.expression) return
      expression.value = quote.expression
      mode.value = 'expression'
    } catch (error) {
      if (snapshot === version) validation.value = report(error)
    } finally {
      converting.value = false
    }
  }

  async function runQuote() {
    if (quoteBusy.value || options.busy()) return
    validation.value = ''
    result.value = null
    const snapshot = version
    try {
      const payload = buildEdit()
      const usage: Record<string, number> = {}
      for (const key of visibleUsage.value) {
        const raw = String(quantities[key] ?? '').trim()
        const value = raw ? Number(raw) : least(key)
        if (!Number.isSafeInteger(value) || value < least(key) || value > 1e12) throw new Error(p('invalidUsage'))
        usage[key] = value
      }
      const hours = storageEnabled.value ? Number(storageHours.value) : 0
      if (!Number.isFinite(hours) || hours < 0 || hours > 1e12) throw new Error(p('invalidStorage'))
      const request: PriceQuoteRequest = {
        ...payload, usage, ...simulated(), ...(usesClock.value ? { compare: true } : {}), ...(hours ? { storage_token_hours: hours } : {}),
      }
      quoteBusy.value = true
      const quote = await api.quote(request)
      if (snapshot === version) result.value = quote
      else validation.value = p('quoteStale')
    } catch (error) {
      validation.value = snapshot === version ? report(error) : p('quoteStale')
    } finally {
      quoteBusy.value = false
    }
  }

  watch([pricingState, profileState, quantities, storageHours, quoteAt, simulation, settlement], () => {
    version++
    result.value = null
    validation.value = ''
    ruleIssue.value = null
    expressionIssue.value = null
  }, { deep: true, flush: 'sync' })
  watch([pricingState, quoteAt, simulation, section, settlement], () => {
    clearTimeout(previewTimer)
    previewVersion++
    preview.value = null
    previewNote.value = ''
    if (usesClock.value && section.value === 'tariffTitle') previewTimer = setTimeout(runPreview, 500)
  }, { deep: true, immediate: true })
  onBeforeUnmount(() => {
    clearTimeout(previewTimer)
    previewVersion++
    version++
  })

  return {
    visibleUsage, least, quantities, quoteAt, usageSamples, fillUsage, simulation, readsHeaders,
    storageHours, quoteBusy, result, preview, previewNote, converting, runQuote, convertToExpression,
  }
}

export type CatalogQuoteDraft = ReturnType<typeof useCatalogQuoteDraft>
