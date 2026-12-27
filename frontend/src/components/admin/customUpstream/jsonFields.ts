/** One line of a JSON document as the field picker shows it. */
export interface JsonRow {
  path: string
  key: string
  depth: number
  kind: 'object' | 'array' | 'value'
  value?: string | number | boolean | null
  /** Entries of an object or list. */
  size?: number
  /** False for names that a path cannot contain. */
  pickable: boolean
}

const maxRows = 300
const plainName = /^[A-Za-z0-9_-]{1,64}$/

export function parseJson(text: string): { value: unknown } | undefined {
  if (!text.trim()) return undefined
  try {
    return { value: JSON.parse(text) }
  } catch {
    return undefined
  }
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

export function jsonRows(value: unknown): JsonRow[] {
  const rows: JsonRow[] = []
  const add = (item: unknown, path: string, key: string, depth: number, pickable: boolean) => {
    if (rows.length >= maxRows) return
    if (Array.isArray(item) || isObject(item)) {
      const entries = Object.entries(item)
      const list = Array.isArray(item)
      if (path || !pickable) rows.push({ path, key, depth, kind: list ? 'array' : 'object', size: entries.length, pickable })
      for (const [name, child] of entries) {
        add(child, path ? path + '.' + name : name, name, path ? depth + 1 : depth, pickable && plainName.test(name))
      }
    } else {
      rows.push({ path, key, depth, kind: 'value', value: item as JsonRow['value'], pickable: pickable && !!path })
    }
  }
  add(value, '', '', 0, true)
  return rows
}

/** Reads a path the way the gateway does. "#" stands for every entry, and at the end for their number. */
export function readPath(value: unknown, path: string): unknown {
  if (!path) return undefined
  let current: unknown[] = [value]
  const parts = path.split('.')
  let many = false
  for (const [index, part] of parts.entries()) {
    if (part === '#') {
      if (index === parts.length - 1) return current.reduce<number>((sum, item) => sum + (Array.isArray(item) ? item.length : 0), 0)
      many = true
      current = current.flatMap(item => Array.isArray(item) ? item : [])
    } else {
      current = current.flatMap(item => {
        if (Array.isArray(item) ? /^\d+$/.test(part) && Number(part) < item.length : isObject(item) && Object.prototype.hasOwnProperty.call(item, part)) {
          return [(item as Record<string, unknown>)[part]]
        }
        return []
      })
    }
  }
  return many ? current : current[0]
}

export function shownValue(value: unknown): string {
  if (value === undefined || value === null) return ''
  if (Array.isArray(value)) return value.map(shownValue).join(', ')
  return typeof value === 'object' ? JSON.stringify(value) : String(value)
}

export interface GuessedFields {
  task_id?: string
  status?: string
  result?: string
  error?: string
  /** A quantity such as seconds. */
  units?: string
  input?: string
  cached?: string
  output?: string
}

const names: Record<keyof GuessedFields, RegExp[]> = {
  task_id: [/^task_?id$/i, /^(job|generation|prediction)_?id$/i, /^id$/i, /^request_?id$/i],
  status: [/^(task_?)?status$/i, /^(task_?)?state$/i],
  result: [/^(video|image|audio|file|result|output|download)_?urls?$/i, /^urls?$/i, /^(video|image|audio|output|result)$/i],
  error: [/^(fail(ure)?_?reason|error_?(message|msg))$/i, /^message$/i, /^error$/i],
  units: [/^(video_|audio_)?(duration|seconds)$/i],
  input: [/^(input|prompt)_tokens$/i],
  cached: [/^cached_tokens$/i],
  output: [/^(output|completion)_tokens$/i, /^total_tokens$/i]
}

/** Suggests fields by their usual names. The outermost one wins, and a value has to fit its use. */
export function guessFields(value: unknown, wanted: (keyof GuessedFields)[]): GuessedFields {
  const rows = jsonRows(value).filter(row => row.kind === 'value' && row.pickable && row.value !== null)
  const fits = (use: keyof GuessedFields, row: JsonRow) => {
    const key = /^\d+$/.test(row.key) ? row.path.split('.').at(-2) ?? '' : row.key
    if (use === 'result') return typeof row.value === 'string' && /^(https?:|data:)/.test(row.value) && key
    if (use === 'error') return typeof row.value === 'string' && (key.toLowerCase() !== 'message' || /error/i.test(row.path)) && key
    if (use === 'status') return typeof row.value === 'string' && row.value.length <= 40 && key
    if (use === 'task_id') return typeof row.value !== 'boolean' && String(row.value) !== '' && key
    return Number.isFinite(parseFloat(String(row.value))) && key
  }
  const out: GuessedFields = {}
  for (const use of wanted) {
    for (const pattern of names[use]) {
      const found = rows.filter(row => {
        const key = fits(use, row)
        return key && pattern.test(key)
      }).sort((a, b) => a.depth - b.depth)[0]
      if (found) {
        out[use] = found.path
        break
      }
    }
  }
  return out
}
