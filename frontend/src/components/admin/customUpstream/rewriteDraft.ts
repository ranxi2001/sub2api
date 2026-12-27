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

/** Marks the lines of the result that the request did not have. */
export function changedLines(before: string, after: string): { text: string; changed: boolean }[] {
  const plain = (line: string) => line.replace(/,$/, '')
  const left = new Map<string, number>()
  for (const line of before.split('\n')) left.set(plain(line), (left.get(plain(line)) ?? 0) + 1)
  return after.split('\n').map(text => {
    const count = left.get(plain(text)) ?? 0
    left.set(plain(text), count - 1)
    return { text, changed: count <= 0 }
  })
}
