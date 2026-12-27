export const API_FORMATS = ['chat_completions', 'responses', 'anthropic', 'gemini', 'openai_images'] as const
export type APIFormat = typeof API_FORMATS[number]
export type UpstreamFormat = APIFormat | 'same'

export const API_FORMAT_LABELS: Record<APIFormat, string> = {
  chat_completions: 'Chat Completions',
  responses: 'Responses',
  anthropic: 'Claude Messages',
  gemini: 'Gemini',
  openai_images: 'OpenAI Images'
}

export const API_FORMAT_PATHS: Record<APIFormat, string> = {
  chat_completions: '/v1/chat/completions',
  responses: '/v1/responses',
  anthropic: '/v1/messages',
  gemini: '/v1beta/models/…',
  openai_images: '/v1/images/…'
}

export const UPSTREAM_ROUTE_AUTH_STYLES = [
  { value: '', label: '' },
  { value: 'bearer', label: 'Authorization: Bearer' },
  { value: 'x-api-key', label: 'x-api-key' },
  { value: 'x-goog-api-key', label: 'x-goog-api-key' },
  { value: 'api-key', label: 'api-key' },
  { value: 'query', label: '?key=' }
] as const

/** One row of the editor. Mirrors the backend's UpstreamRoute; models stay raw text while typing. */
export interface UpstreamRouteRow {
  from: APIFormat[]
  models: string
  to: UpstreamFormat
  url: string
  auth: string
}

export const UPSTREAM_ROUTES_EXTRA_KEY = 'upstream_routes'
export const MAX_UPSTREAM_ROUTES = 64

export const emptyUpstreamRoute = (row: Partial<UpstreamRouteRow> = {}): UpstreamRouteRow => ({
  from: [], models: '', to: 'chat_completions', url: '', auth: '', ...row
})

const IMAGE_MODELS = '*image*, *banana*'
const TEXT_FORMATS: APIFormat[] = ['chat_completions', 'responses', 'anthropic', 'gemini']

/** Ready-made rule sets. Labels live under admin.accounts.upstreamRoutes.templates. */
export const UPSTREAM_ROUTE_TEMPLATES: Record<string, () => UpstreamRouteRow[]> = {
  chatOnly: () => [emptyUpstreamRoute({ from: [...TEXT_FORMATS], to: 'chat_completions' })],
  responsesOnly: () => [emptyUpstreamRoute({ from: [...TEXT_FORMATS], to: 'responses' })],
  claudeOnly: () => [emptyUpstreamRoute({ from: [...TEXT_FORMATS], to: 'anthropic' })],
  geminiOnly: () => [emptyUpstreamRoute({ to: 'gemini' })],
  claudeAndChat: () => [
    emptyUpstreamRoute({ from: ['anthropic'], to: 'same' }),
    emptyUpstreamRoute({ from: ['chat_completions', 'responses', 'gemini'], to: 'chat_completions' })
  ],
  openaiAndChat: () => [
    emptyUpstreamRoute({ from: ['chat_completions', 'responses'], to: 'same' }),
    emptyUpstreamRoute({ from: ['anthropic', 'gemini'], to: 'chat_completions' })
  ],
  allNative: () => [emptyUpstreamRoute({ to: 'same' })],
  imagesOpenAI: () => [emptyUpstreamRoute({ from: ['gemini', 'openai_images'], models: IMAGE_MODELS, to: 'openai_images' })],
  imagesGemini: () => [emptyUpstreamRoute({ from: ['gemini', 'openai_images'], models: IMAGE_MODELS, to: 'gemini' })]
}

export function supportsUpstreamRoutes(platform?: string, type?: string): boolean {
  return type === 'apikey' && (platform === 'openai' || platform === 'anthropic' || platform === 'gemini')
}

const splitModels = (value: string) => [...new Set(value.split(/[\s,，;；]+/).filter(Boolean))]

export function readUpstreamRoutes(extra: unknown): UpstreamRouteRow[] {
  const raw = (extra as Record<string, unknown> | null | undefined)?.[UPSTREAM_ROUTES_EXTRA_KEY]
  if (!Array.isArray(raw)) return []
  return raw.map((route: Record<string, unknown>) => emptyUpstreamRoute({
    from: Array.isArray(route.from) ? (route.from as APIFormat[]) : [],
    models: Array.isArray(route.models) ? route.models.join(', ') : '',
    to: (route.to as UpstreamFormat) || 'same',
    url: typeof route.url === 'string' ? route.url : '',
    auth: typeof route.auth === 'string' ? route.auth : ''
  }))
}

export function buildUpstreamRoutes(rows: UpstreamRouteRow[]): Record<string, unknown>[] {
  return rows.map(row => {
    const models = splitModels(row.models)
    const from = API_FORMATS.filter(format => row.from.includes(format))
    return {
      ...(from.length ? { from } : {}),
      ...(models.length ? { models } : {}),
      to: row.to,
      ...(row.url.trim() ? { url: row.url.trim() } : {}),
      ...(row.auth ? { auth: row.auth } : {})
    }
  })
}

/** Whether a client format can be answered from an upstream format. Keep in step with convertsAPIFormat. */
export function convertsAPIFormat(from: APIFormat, to: UpstreamFormat, image = false): boolean {
  if (to === 'same' || from === to) return true
  if (from === 'openai_images') return to === 'gemini'
  if (from === 'gemini' && image) return to === 'openai_images'
  return to !== 'openai_images'
}

export type UpstreamRouteProblem = 'conversion' | 'address'

/** The first mistake the server would reject, by row. */
export function findUpstreamRouteProblem(rows: UpstreamRouteRow[]): { index: number; problem: UpstreamRouteProblem } | null {
  for (const [index, row] of rows.entries()) {
    const from = row.from.length ? row.from : [...API_FORMATS]
    if (!from.some(format => convertsAPIFormat(format, row.to) || convertsAPIFormat(format, row.to, true))) return { index, problem: 'conversion' }
    const url = row.url.trim()
    if (url && !/^\/(?!\/)|^https?:\/\/[^/{}@]+(\/|\?|$)/.test(url)) return { index, problem: 'address' }
  }
  return null
}

const isImageModel = (model: string) => /image|banana/i.test(model)

/**
 * The formats an earlier rule for all models takes away from a rule. A rule for
 * every format is the usual last resort, so it only counts when nothing is left.
 */
export function shadowedFormats(rows: UpstreamRouteRow[], index: number): APIFormat[] {
  const row = rows[index]
  const models = splitModels(row.models)
  const image = models.length > 0 && models.every(isImageModel)
  const formats = (row.from.length ? row.from : API_FORMATS).filter(from => convertsAPIFormat(from, row.to, image))
  const taken = formats.filter(from => rows.slice(0, index).some(earlier =>
    !splitModels(earlier.models).length && (!earlier.from.length || earlier.from.includes(from)) && convertsAPIFormat(from, earlier.to, image)))
  return row.from.length || taken.length === formats.length ? taken : []
}

/** Case-insensitive; * matches any run of characters. Keep in step with matchModelWildcard. */
function matchesModel(pattern: string, model: string): boolean {
  const parts = pattern.toLowerCase().split('*').map(part => part.replace(/[.+?^${}()|[\]\\]/g, '\\$&'))
  return new RegExp(`^${parts.join('.*')}$`).test(model.toLowerCase())
}

/**
 * The rule that serves a client format and the format it sends, or null when
 * the account's ordinary behavior applies. Without a model only rules for all
 * models count.
 */
export function resolveUpstreamRoute(rows: UpstreamRouteRow[], from: APIFormat, model = ''): { index: number; to: APIFormat } | null {
  const name = model.trim()
  const image = isImageModel(name)
  const index = rows.findIndex(row => {
    const models = splitModels(row.models)
    return (!models.length || (name !== '' && models.some(pattern => matchesModel(pattern, name)))) &&
      (!row.from.length || row.from.includes(from)) && convertsAPIFormat(from, row.to, image)
  })
  if (index < 0) return null
  const { to } = rows[index]
  return { index, to: to === 'same' ? from : to }
}
