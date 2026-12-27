import { describe, expect, it } from 'vitest'
import { describeConditions, shortCount } from '@/utils/priceRules'
import { addTemplate, addTier, addValueMultipliers, coveredBy, draftCondition, fromDraft, moveRule, RuleProblem, templateNames, toDraft } from '../rulesDraft'

const t = (key: string, values?: Record<string, unknown>) => key.replace('modelPlaza.rules.', '') + (values ? JSON.stringify(values) : '')

describe('price rule drafts', () => {
  it('keeps saved rules unchanged through the editor', () => {
    const rules = {
      tiers: [{ name: 'Long', when: [{ field: 'context', op: 'gt', value: 200000 }], prices: { input: 0, write_1h: 4 } }],
      adjustments: [
        { name: 'Night', when: [{ field: 'time', from: '23:00', to: '08:00' }, { field: 'weekday', values: ['1', '2'] }], multiplier: 0.5 },
        { name: 'Search', when: [{ field: 'param', op: 'contains', key: 'tools.*.type', values: ['web', 'search'] }], fee: 0.01 },
        { name: 'Budget', when: [{ field: 'param', op: 'gte', key: 'thinking.budget_tokens', value: -1 }, { field: 'header', op: 'exists', key: 'x-a' }], multiplier: 0 },
        { name: 'Offer', when: [{ field: 'date', to: '2026-01-07' }], multiplier: 0.9, fee: 1 },
        { name: 'Always', multiplier: 2 }
      ],
      combine: 'first', min_charge: 0
    }
    expect(fromDraft(toDraft(rules))).toEqual(rules)
  })

  it('names the rule that needs attention', () => {
    const problem = (change: (draft: ReturnType<typeof toDraft>) => void) => {
      const draft = toDraft({
        tiers: [{ name: 'a', when: [{ field: 'context', op: 'gt', value: 1 }], prices: { input: 1 } }],
        adjustments: [{ name: 'b', multiplier: 1 }]
      })
      change(draft)
      try {
        fromDraft(draft)
      } catch (error) {
        expect(error).toBeInstanceOf(RuleProblem)
        const { kind, index, code } = error as RuleProblem
        return [kind, index, code]
      }
      return null
    }
    expect(problem(() => {})).toBeNull()
    expect(problem(draft => { draft.tiers[0].name = ' ' })).toEqual(['tiers', 0, 'name'])
    expect(problem(draft => { draft.tiers[0].when = [] })).toEqual(['tiers', 0, 'condition'])
    expect(problem(draft => { draft.tiers[0].prices = { input: '' } })).toEqual(['tiers', 0, 'price'])
    expect(problem(draft => { draft.tiers[0].prices = { input: -1 } })).toEqual(['tiers', 0, 'number'])
    expect(problem(draft => { draft.tiers[0].when[0].value = 1.5 })).toEqual(['tiers', 0, 'count'])
    expect(problem(draft => { draft.adjustments[0].multiplier = '' })).toEqual(['adjustments', 0, 'effect'])
    expect(problem(draft => { draft.adjustments[0].multiplier = 1001 })).toEqual(['adjustments', 0, 'number'])
    for (const [field, code] of [['time', 'time'], ['date', 'date'], ['weekday', 'choice'], ['param', 'key']] as const) {
      expect(problem(draft => { draft.adjustments[0].when = [draftCondition(field)] })).toEqual(['adjustments', 0, code])
    }
    expect(problem(draft => { draft.adjustments[0].when = [draftCondition('param', { key: 'a', op: 'gt' })] })).toEqual(['adjustments', 0, 'compare'])
    expect(problem(draft => { draft.adjustments[0].when = [draftCondition('param', { key: 'a' })] })).toEqual(['adjustments', 0, 'value'])
    expect(problem(draft => { draft.min_charge = 'x' })).toEqual(['rules', 0, 'number'])
    expect(problem(draft => { draft.tiers = []; draft.adjustments = [] })).toEqual(['rules', 0, 'empty'])
  })

  it('turns the values of one field into multipliers', () => {
    const draft = toDraft()
    addValueMultipliers(draft, 'header', 'x-priority', [{ value: 'fast', multiplier: 2.5 }, { value: 'flex', multiplier: '0.5' }])
    addValueMultipliers(draft, 'service_tier', '', [{ value: 'priority', multiplier: 2 }])
    expect(fromDraft(draft)).toEqual({
      adjustments: [
        { name: 'fast', when: [{ field: 'header', op: 'is', key: 'x-priority', values: ['fast'] }], multiplier: 2.5 },
        { name: 'flex', when: [{ field: 'header', op: 'is', key: 'x-priority', values: ['flex'] }], multiplier: 0.5 },
        { name: 'priority', when: [{ field: 'service_tier', values: ['priority'] }], multiplier: 2 }
      ]
    })
  })

  it('offers templates that can be saved as they are', () => {
    const draft = toDraft()
    for (const name of templateNames) addTemplate(draft, name, name, { input: 3, output: 15, read: 0.3, write: 0 }, new Date(2026, 11, 29))
    const rules = fromDraft(draft)
    expect(rules.tiers).toEqual([{ name: 'longContext', when: [{ field: 'context', op: 'gt', value: 200000 }], prices: { input: 6, output: 22.5, read: 0.6 } }])
    expect(rules.adjustments).toHaveLength(6)
    expect(rules.adjustments?.find(rule => rule.name === 'promotion')?.when).toEqual([{ field: 'date', from: '2026-12-29', to: '2027-01-04' }])
  })

  it('finds a tier that an earlier one always covers', () => {
    const tier = (value: number, extra: ReturnType<typeof draftCondition>[] = []) => ({ id: value, name: String(value), when: [draftCondition('context', { op: 'gt', value }), ...extra], prices: { input: 1 } })
    const tiers = [tier(100), tier(200), tier(50)]
    expect(coveredBy(tiers, 0)).toBeUndefined()
    expect(coveredBy(tiers, 1)?.name).toBe('100')
    expect(coveredBy(tiers, 2)).toBeUndefined()
    moveRule(tiers, 1, -1)
    expect(tiers.map(item => item.name)).toEqual(['200', '100', '50'])
    expect(tiers.map((_, index) => coveredBy(tiers, index))).toEqual([undefined, undefined, undefined])
    moveRule(tiers, 0, -1)
    expect(tiers[0].name).toBe('200')
    const night = draftCondition('time', { from: '01:00', to: '02:00' })
    expect(coveredBy([tier(100, [night]), tier(200)], 1)).toBeUndefined()
    expect(coveredBy([tier(100), tier(200, [night])], 1)?.name).toBe('100')
    const draft = toDraft()
    addTier(draft)
    expect(coveredBy([tier(100), draft.tiers[0]], 1)).toBeUndefined()
  })

  it('describes conditions in words', () => {
    expect(shortCount(200000)).toBe('200K')
    expect(shortCount(1_050_000)).toBe('1.05M')
    expect(shortCount(1234, 'en')).toBe('1,234')
    expect(describeConditions([], t)).toBe('always')
    expect(describeConditions([{ field: 'context', op: 'gt', value: 200000 }, { field: 'weekday', values: ['0', '6'] }], t)).toBe('context > 200Kandweekend')
    expect(describeConditions([{ field: 'weekday', values: ['3', '1'] }], t)).toBe('days.1daySeparatordays.3')
    expect(describeConditions([{ field: 'weekday', values: ['0', '1', '2', '3', '4', '5', '6'] }], t)).toBe('everyDay')
    expect(describeConditions([{ field: 'header' }], t)).toBe('privateHeader')
    expect(describeConditions([{ field: 'param', key: 'n', op: 'gt', value: 1 }], t)).toBe('n > 1')
    expect(describeConditions([{ field: 'param', key: 'a', op: 'is', values: ['x', 'y'] }], t)).toBe('ops.is{"key":"a","value":"xory"}')
  })
})
