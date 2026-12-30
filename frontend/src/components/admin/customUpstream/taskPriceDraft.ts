import type { TaskPriceCurrency, TaskPriceField, TaskPriceProfile } from '@/api/admin/taskPrices'

export const maxTaskPriceFields = 32
export const maxTaskPriceProfiles = 100
export const maxTaskPriceSeconds = 5_529_600
const maxModels = 100
const optionalText = (text: string) => text.trim() || undefined
export const taskPriceList = (text: string) => text.split('\n').map(item => item.trim()).filter(Boolean)
export const taskPriceChoices = (text: string) => text.split(/\r?\n/).filter(Boolean)
let lastId = 0

export function taskPriceDefaultLimit(unit: DraftTaskPriceField['unit'], maxSeconds?: number): number | undefined {
  switch (unit) {
    case 'second': return maxSeconds || 3600
    case 'count': return 128
    case 'token':
    case 'credit': return 2_147_483_647
    default: return undefined
  }
}

export interface DraftTaskPriceField extends Omit<TaskPriceField, 'default' | 'values' | 'unit' | 'request_path' | 'response_path' | 'divide' | 'request_divide' | 'max_seconds' | 'unit_label'> {
  id: number
  unit: NonNullable<TaskPriceField['unit']> | ''
  values: string
  request_path: string
  response_path: string
  default: string | boolean
  divide: string
  request_divide: string
  max_seconds: string
  unit_label: string
}

export interface DraftTaskPriceProfile {
  id: number
  scope: 'default' | 'models'
  models: string
  expression: string
  fields: DraftTaskPriceField[]
  currency: TaskPriceCurrency
}

export function draftTaskPriceField(field?: TaskPriceField): DraftTaskPriceField {
  const value = field?.default
  return {
    id: ++lastId, key: field?.key ?? '', type: field?.type ?? 'number', unit: field?.unit ?? '',
    values: field?.values?.join('\n') ?? '', request_path: field?.request_path ?? '', response_path: field?.response_path ?? '',
    default: typeof value === 'boolean' ? value : String(value ?? ''), divide: String(field?.divide || ''),
    request_divide: String(field?.request_divide || ''), max_seconds: String(field?.max_seconds || ''), unit_label: field?.unit_label ?? ''
  }
}

export function draftTaskPriceProfile(scope: DraftTaskPriceProfile['scope'], profile?: TaskPriceProfile): DraftTaskPriceProfile {
  return {
    id: ++lastId, scope, models: profile?.models?.join('\n') ?? '', expression: profile?.expression ?? '',
    fields: (profile?.fields ?? []).map(draftTaskPriceField), currency: profile?.currency ?? 'USD'
  }
}

export function toTaskPriceDraft(profiles?: TaskPriceProfile[]): DraftTaskPriceProfile[] {
  return (profiles ?? []).map(profile => draftTaskPriceProfile(profile.models?.length ? 'models' : 'default', profile))
}

export class TaskPriceDraftProblem extends Error {
  readonly field = 'task_prices'

  constructor(readonly code: string, readonly profileId: number, readonly fieldId?: number) {
    super(code)
  }
}

type Reject = (code: string) => never

function decimal(text: string, problem: string, reject: Reject) {
  if (!text.trim()) return undefined
  const value = Number(text)
  if (!Number.isFinite(value) || value < 0) return reject(problem)
  return value
}

function buildField(field: DraftTaskPriceField, keys: Set<string>, reject: Reject): TaskPriceField {
  const key = field.key.trim()
  if (!/^[a-zA-Z_][a-zA-Z0-9_]*$/.test(key)) return reject('key')
  if (keys.has(key)) return reject('duplicateKey')
  keys.add(key)
  const requestPath = optionalText(field.request_path)
  const responsePath = optionalText(field.response_path)
  const definition: TaskPriceField = {
    key, type: field.type, request_path: requestPath, response_path: responsePath, unit_label: optionalText(field.unit_label)
  }
  switch (field.type) {
    case 'number': {
      definition.unit = field.unit || undefined
      const defaultValue = decimal(String(field.default), 'number', reject)
      definition.default = defaultValue
      definition.divide = decimal(field.divide, 'divisor', reject) || undefined
      definition.request_divide = decimal(field.request_divide, 'divisor', reject) || undefined
      if (field.unit === 'second') {
        definition.max_seconds = decimal(field.max_seconds, 'seconds', reject) || undefined
        if (definition.max_seconds && (!Number.isInteger(definition.max_seconds) || definition.max_seconds > maxTaskPriceSeconds)) return reject('seconds')
      }
      const limit = taskPriceDefaultLimit(field.unit, definition.max_seconds)
      if (defaultValue !== undefined && limit !== undefined && defaultValue > limit) return reject('defaultLimit')
      break
    }
    case 'boolean':
      definition.default = typeof field.default === 'boolean' ? field.default : undefined
      break
    case 'enum': {
      const values = taskPriceChoices(field.values)
      if (!values.length || new Set(values).size !== values.length) return reject('enumValues')
      definition.values = values
      definition.default = String(field.default) || undefined
      if (definition.default !== undefined && !values.includes(definition.default)) return reject('enumDefault')
    }
  }
  if (!requestPath && definition.default === undefined) return reject('source')
  return definition
}

/** Keeps incomplete or ambiguous drafts from silently turning into a different price. */
export function fromTaskPriceDraft(drafts: DraftTaskPriceProfile[]): TaskPriceProfile[] | undefined {
  const extra = drafts[maxTaskPriceProfiles]
  if (extra) throw new TaskPriceDraftProblem('profiles', extra.id)
  const seenModels = new Set<string>()
  let hasDefault = false
  const profiles = drafts.map(profile => {
    const reject = (code: string): never => { throw new TaskPriceDraftProblem(code, profile.id) }
    const models = profile.scope === 'models' ? taskPriceList(profile.models) : []
    if (profile.scope === 'models' && (!models.length || models.length > maxModels)) return reject('models')
    if (profile.scope === 'default') {
      if (hasDefault) return reject('duplicateDefault')
      hasDefault = true
    }
    for (const model of models) {
      if (/[ \t\r\n*]/.test(model) || new TextEncoder().encode(model).length > 256) return reject('modelId')
      if (seenModels.has(model)) return reject('duplicateModel')
      seenModels.add(model)
    }
    if (!profile.expression.trim()) return reject('expression')
    if (profile.fields.length > maxTaskPriceFields) return reject('fields')
    const keys = new Set<string>()
    return {
      models, expression: profile.expression.trim(), currency: profile.currency === 'CNY' ? profile.currency : undefined,
      fields: profile.fields.map(field => buildField(field, keys, code => { throw new TaskPriceDraftProblem(code, profile.id, field.id) }))
    }
  })
  return profiles.length ? profiles : undefined
}
