import type { CustomApi, CustomApiCall, CustomApiUnit, CustomApiUsage } from '@/api/admin/customUpstream'
import { parseJson } from './jsonFields'
import { fromTaskPriceDraft, toTaskPriceDraft, type DraftTaskPriceProfile } from './taskPriceDraft'

export const methods = ['POST', 'PUT', 'PATCH', 'GET', 'DELETE'] as const
export const submitMethods = ['POST', 'PUT', 'PATCH'] as const
export const units: CustomApiUnit[] = ['second', 'minute', 'image', 'video', 'character', 'other']

export interface DraftCall {
  key: number
  method: string
  path: string
  body: string
}
export interface ApiDraft {
  id: string
  name: string
  note: string
  disabled: boolean
  auth: { in: CustomApi['auth']['in']; name: string; prefix: string }
  headers: { key: number; name: string; value: string }[]
  submit: DraftCall
  model_param: string
  model: string
  async: boolean
  query: DraftCall
  others: DraftCall[]
  response: { task_id: string; status: string; succeeded: string; failed: string; result: string; error: string }
  usage_profiles: string
  task_prices: DraftTaskPriceProfile[]
  usage: {
    kind: CustomApiUsage['kind']
    unit: CustomApiUnit
    response_path: string
    request_path: string
    default: string | number
    divide: string | number
    request_divide: string | number
    input_path: string
    cached_path: string
    output_path: string
  }
}

/** Fields that a click on a JSON value can fill in. */
export type PathField = 'model_param' | 'task_id' | 'status' | 'result' | 'error' | 'response_path' | 'request_path' | 'input_path' | 'cached_path' | 'output_path'
/** Documents of the trial side. */
export type SampleName = 'request' | 'submitted' | 'queried'

let lastKey = 0
export const draftCall = (method: string, call?: Partial<CustomApiCall> | null): DraftCall => ({
  key: ++lastKey, method: call?.method ?? method, path: call?.path ?? '', body: call?.body ? JSON.stringify(call.body, null, 2) : ''
})
export const draftHeader = (name = '', value = '') => ({ key: ++lastKey, name, value })

export function toApiDraft(api?: Partial<CustomApi>): ApiDraft {
  const { auth, response = {}, usage } = api ?? {}
  return {
    id: api?.id ?? '', name: api?.name ?? '', note: api?.note ?? '', disabled: api?.disabled ?? false,
    auth: { in: auth?.in ?? 'bearer', name: auth?.name ?? '', prefix: auth?.prefix ?? '' },
    headers: (api?.headers ?? []).map(header => draftHeader(header.name, header.value)),
    submit: draftCall('POST', api?.submit), model_param: api ? api.model_param ?? '' : 'model', model: api?.model ?? '',
    async: api?.async ?? true, query: draftCall('GET', api?.query), others: (api?.others ?? []).map(call => draftCall('POST', call)),
    response: {
      task_id: response.task_id ?? '', status: response.status ?? '', succeeded: (response.succeeded ?? []).join(', '),
      failed: (response.failed ?? []).join(', '), result: response.result ?? '', error: response.error ?? ''
    },
    usage_profiles: api?.usage_profiles?.length ? JSON.stringify(api.usage_profiles, null, 2) : '',
    task_prices: toTaskPriceDraft(api?.task_prices),
    usage: {
      kind: usage?.kind ?? 'units', unit: usage?.unit ?? 'second', response_path: usage?.response_path ?? '',
      request_path: usage?.request_path ?? '', default: usage?.default ?? '', divide: usage?.divide ?? '', request_divide: usage?.request_divide ?? '',
      input_path: usage?.input_path ?? '', cached_path: usage?.cached_path ?? '', output_path: usage?.output_path ?? ''
    }
  }
}

export const splitList = (text: string) => text.split(/[,，\n]/).map(item => item.trim()).filter(Boolean)

export function addToList(text: string, value: string): string {
  const list = splitList(text)
  return list.some(item => item.toLowerCase() === value.toLowerCase()) ? text : [...list, value].join(', ')
}

export const removeFromList = (text: string, value: string) =>
  splitList(text).filter(item => item.toLowerCase() !== value.toLowerCase()).join(', ')

/** The gateway's address belongs to the account, so only the path of a pasted address counts. */
export function pathOnly(address: string): string {
  const text = address.trim()
  const found = /^[a-z]+:\/\/[^/]*(\/.*)?$/i.exec(text)
  return found ? found[1] ?? '/' : text
}

export const pathParts = (path: string) => [...pathOnly(path).split('?')[0].matchAll(/\{([a-z_]{1,32})\}/g)].map(part => part[1])

export type ApiSection = 'basics' | 'calls' | 'response' | 'usage'
/** Names the field to correct. Code is a text of customUpstream.problems. */
export class ApiProblem extends Error {
  constructor(readonly section: ApiSection, readonly field: string, readonly code: string = field) {
    super(code)
  }
}

const maxUnits = 1e9
function quantity(raw: string | number, field: string, strict: boolean): number | undefined {
  const text = String(raw).trim()
  if (!text) return undefined
  const value = Number(text)
  if (value > 0 && value <= maxUnits) return value
  if (strict) throw new ApiProblem('usage', field, 'quantity')
  return undefined
}

function buildCall(call: DraftCall, field: string, strict: boolean): CustomApiCall {
  const path = pathOnly(call.path)
  if (strict && !path.startsWith('/')) throw new ApiProblem('calls', field, 'path')
  const out: CustomApiCall = { method: call.method, path }
  if (!['GET', 'DELETE'].includes(call.method) && call.body.trim()) {
    const body = parseJson(call.body)?.value
    if (typeof body !== 'object' || body === null || Array.isArray(body)) throw new ApiProblem('calls', field + '_body', 'body')
    out.body = body
  }
  return out
}

/** With strict it has to be complete. Otherwise it is good enough to try it. */
export function fromApiDraft(draft: ApiDraft, strict = true): CustomApi {
  const need = (ok: unknown, section: ApiSection, field: string, code?: string) => {
    if (strict && !ok) throw new ApiProblem(section, field, code)
  }
  const text = (value: string) => value.trim() || undefined
  need(draft.name.trim() && [...draft.name.trim()].length <= 40, 'basics', 'name')
  need(/^[a-z0-9][a-z0-9-]{0,39}$/.test(draft.id.trim()), 'basics', 'id')
  need(['bearer', 'none'].includes(draft.auth.in) || draft.auth.name.trim(), 'basics', 'auth_name')
  for (const header of draft.headers) need(header.name.trim() && header.value.trim(), 'basics', 'headers')

  const submit = buildCall(draft.submit, 'submit', strict)
  need(draft.model_param.trim() || draft.model.trim() || pathParts(submit.path).includes('model'), 'calls', 'model_param')
  const taskCall = (call: DraftCall, field: string) => {
    const built = buildCall(call, field, strict)
    need(built.path.includes('{task_id}') || JSON.stringify(built.body ?? '').includes('"{task_id}"'), 'calls', field, 'task_part')
    return built
  }
  const query = draft.async ? taskCall(draft.query, 'query') : undefined
  const others = draft.async ? draft.others.map(call => taskCall(call, 'others')) : []

  const { response, usage } = draft
  need(!draft.async || response.task_id.trim(), 'response', 'task_id')
  need(!draft.async || response.status.trim() || response.result.trim(), 'response', 'status')
  const succeeded = splitList(response.succeeded)
  const failed = splitList(response.failed)
  need(!response.status.trim() || succeeded.length, 'response', 'succeeded')
  need(!succeeded.some(value => failed.some(other => other.toLowerCase() === value.toLowerCase())), 'response', 'failed', 'status_twice')

  const measured: CustomApiUsage = { kind: usage.kind }
  if (usage.kind === 'units') {
    Object.assign(measured, {
      unit: usage.unit, response_path: text(usage.response_path), request_path: text(usage.request_path),
      default: quantity(usage.default, 'default', strict),
      divide: usage.response_path.trim() ? quantity(usage.divide, 'divide', strict) : undefined,
      request_divide: usage.request_path.trim() ? quantity(usage.request_divide, 'request_divide', strict) : undefined
    })
    need(measured.response_path || measured.request_path || measured.default, 'usage', 'response_path', 'units')
  } else if (usage.kind === 'tokens') {
    Object.assign(measured, {
      input_path: text(usage.input_path), cached_path: text(usage.cached_path), output_path: text(usage.output_path)
    })
    need(measured.input_path || measured.output_path, 'usage', 'output_path', 'tokens')
  }
  let profiles: CustomApi['usage_profiles']
  if (draft.usage_profiles.trim()) {
    const parsed = parseJson(draft.usage_profiles)?.value
    if (!Array.isArray(parsed)) throw new ApiProblem('usage', 'usage_profiles', 'usage_profiles')
    profiles = parsed as CustomApi['usage_profiles']
  }
  return {
    usage_profiles: profiles,
    id: draft.id.trim(), name: draft.name.trim(), note: text(draft.note), disabled: draft.disabled || undefined,
    auth: { in: draft.auth.in, name: text(draft.auth.name), prefix: draft.auth.in === 'header' ? text(draft.auth.prefix) : undefined },
    headers: draft.headers.filter(header => header.name.trim()).map(({ name, value }) => ({ name: name.trim(), value: value.trim() })),
    submit, model_param: text(draft.model_param), model: text(draft.model), async: draft.async, query, others: others.length ? others : undefined,
    response: {
      task_id: text(response.task_id), status: text(response.status), result: text(response.result), error: text(response.error),
      ...(response.status.trim() ? { succeeded, failed } : {})
    },
    usage: measured, task_prices: fromTaskPriceDraft(draft.task_prices)
  }
}

/** An address of its own for a new interface. Names without Latin letters get a number. */
export function suggestId(name: string, taken: string[]): string {
  const base = name.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32).replace(/-+$/, '') || 'api'
  if (base !== 'api' && !taken.includes(base)) return base
  let number = base === 'api' ? 1 : 2
  while (taken.includes(`${base}-${number}`)) number++
  return `${base}-${number}`
}
