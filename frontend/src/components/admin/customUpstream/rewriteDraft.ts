import type { RewriteAction, RewriteChange, RewriteRule, RewriteTarget } from '@/api/admin/customUpstream'
import { buildCondition, draftCondition, type ConditionField, type DraftCondition } from '../priceRules/rulesDraft'
import { splitList } from './customApiDraft'
import { parseJson } from './jsonFields'

export const rewriteFields = ['header', 'param'] as const
export const paramActions: RewriteAction[] = ['set', 'default', 'remove', 'rename']
export const headerActions: RewriteAction[] = ['set', 'default', 'append', 'remove']
export type ValueKind = 'text' | 'number' | 'boolean' | 'json'

export interface DraftChange {
  id: number
  target: RewriteTarget
  action: RewriteAction
  key: string
  text: string
  kind: ValueKind
  to: string
}
export interface DraftRule {
  id: number
  name: string
  enabled: boolean
  models: string
  hosts: string
  accounts: number[]
  groups: number[]
  when: DraftCondition[]
  changes: DraftChange[]
}
/** Code is a text of customUpstream.rewrite.problems. */
export class RewriteProblem extends Error {
  constructor(readonly rule: number, readonly code: string) {
    super(code)
  }
}

let lastId = 0
export const draftChange = (change: Partial<RewriteChange> = {}): DraftChange => {
  const { target = 'param', action = 'set', key = '', value, to = '' } = change
  const kind = value === undefined ? 'text' : valueKind(value)
  return { id: ++lastId, target, action, key, to, kind, text: value === undefined ? '' : kind === 'text' ? String(value) : JSON.stringify(value) }
}

const valueKind = (value: unknown): ValueKind =>
  typeof value === 'string' ? 'text' : typeof value === 'number' ? 'number' : typeof value === 'boolean' ? 'boolean' : 'json'

/** What a typed value most likely is. The administrator can choose otherwise. */
export function guessKind(text: string): ValueKind {
  const trimmed = text.trim()
  if (/^-?\d+(\.\d+)?$/.test(trimmed) && String(Number(trimmed)) === trimmed) return 'number'
  if (trimmed === 'true' || trimmed === 'false') return 'boolean'
  return /^[{[]/.test(trimmed) && parseJson(trimmed) ? 'json' : 'text'
}

export const needsValue = (change: DraftChange) => ['set', 'default', 'append'].includes(change.action)

export function draftRule(rule: Partial<RewriteRule> = {}): DraftRule {
  return {
    id: ++lastId, name: rule.name ?? '', enabled: !rule.disabled, models: (rule.models ?? []).join(', '), hosts: (rule.hosts ?? []).join(', '),
    accounts: [...rule.accounts ?? []], groups: [...rule.groups ?? []],
    when: (rule.when ?? []).map(item => draftCondition(item.field as ConditionField, item)),
    changes: (rule.changes ?? [{}]).map(draftChange)
  }
}

function buildChange(change: DraftChange): RewriteChange {
  const { target, action } = change
  const key = change.key.trim()
  if (!key) throw new Error('key')
  if (target === 'param' && ['model', 'stream', 'stream_options'].includes(key.split('.')[0].toLowerCase())) throw new Error('fixed')
  if (action === 'rename') {
    if (!change.to.trim()) throw new Error('to')
    return { target, action, key, to: change.to.trim() }
  }
  if (!needsValue(change)) return { target, action, key }
  if (target === 'header' || change.kind === 'text') {
    if (!change.text.trim()) throw new Error('value')
    return { target, action, key, value: target === 'header' ? change.text.trim() : change.text }
  }
  const parsed = parseJson(change.text)
  if (!parsed || change.kind !== 'json' && typeof parsed.value !== change.kind) throw new Error(change.kind)
  return { target, action, key, value: parsed.value }
}

export function buildRules(drafts: DraftRule[]): RewriteRule[] {
  return drafts.map((draft, index) => {
    try {
      const name = draft.name.trim()
      if (!name || [...name].length > 40) throw new Error('name')
      if (!draft.changes.length) throw new Error('changes')
      const models = splitList(draft.models)
      const hosts = splitList(draft.hosts)
      return {
        name, ...(draft.enabled ? {} : { disabled: true }), ...(models.length ? { models } : {}), ...(hosts.length ? { hosts } : {}),
        ...(draft.accounts.length ? { accounts: [...draft.accounts] } : {}), ...(draft.groups.length ? { groups: [...draft.groups] } : {}),
        ...(draft.when.length ? { when: draft.when.map(buildCondition) } : {}), changes: draft.changes.map(buildChange)
      }
    } catch (error) {
      throw new RewriteProblem(index, (error as Error).message)
    }
  })
}

export const rewriteExamples = {
  priority: { when: [{ field: 'header', key: 'x-priority', op: 'is', values: ['fast'] }], changes: [{ target: 'param', action: 'set', key: 'service_tier', value: 'priority' }] },
  fallback: { changes: [{ target: 'param', action: 'default', key: 'reasoning.effort', value: 'medium' }] },
  unsupported: { changes: [{ target: 'param', action: 'remove', key: 'temperature' }] },
  rename: { changes: [{ target: 'param', action: 'rename', key: 'max_tokens', to: 'max_completion_tokens' }] },
  forward: { changes: [{ target: 'header', action: 'set', key: 'x-trace-id', value: '{{header.x-trace-id}}' }] }
} satisfies Record<string, Partial<RewriteRule>>
export type RewriteExampleName = keyof typeof rewriteExamples

export interface ChangedLine { text: string; change?: 'added' | 'removed' }

/** Compares two texts line by line. A comma at the end does not count. */
export function changedLines(before: string, after: string): ChangedLine[] {
  const left = before.split('\n')
  const right = after.split('\n')
  if (left.length * right.length > 400_000) return right.map(text => ({ text }))
  const same = (a: number, b: number) => left[a].replace(/,$/, '') === right[b].replace(/,$/, '')
  // common[a][b] is how many lines the rests from a and b share.
  const common = Array.from({ length: left.length + 1 }, () => new Uint32Array(right.length + 1))
  for (let a = left.length - 1; a >= 0; a--) {
    for (let b = right.length - 1; b >= 0; b--) common[a][b] = same(a, b) ? common[a + 1][b + 1] + 1 : Math.max(common[a + 1][b], common[a][b + 1])
  }
  const out: ChangedLine[] = []
  let a = 0
  let b = 0
  while (a < left.length || b < right.length) {
    if (a < left.length && b < right.length && same(a, b)) {
      out.push({ text: right[b++] })
      a++
    } else if (a < left.length && (b === right.length || common[a + 1][b] >= common[a][b + 1])) out.push({ text: left[a++], change: 'removed' })
    else out.push({ text: right[b++], change: 'added' })
  }
  return out
}
