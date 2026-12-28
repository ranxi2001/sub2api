export type KeyLineError = 'noKey' | 'duplicate'

export interface KeyLine {
  line: number
  name: string
  key: string
  platform: string
  group: string
  error?: KeyLineError
  duplicateOf?: number
}

const looksLikeKey = (part: string) => /^sk-[\x21-\x7e]+$/.test(part) || /^[\x21-\x7e]{16,}$/.test(part)
const isKey = (part: string) => /^[\x21-\x7e]+$/.test(part)
const columns: Record<string, keyof Pick<KeyLine, 'name' | 'key' | 'platform' | 'group'>> = {
  name: 'name', '名称': 'name', '账号名称': 'name',
  key: 'key', api_key: 'key', 'api key': 'key', '密钥': 'key',
  platform: 'platform', '平台': 'platform',
  group: 'group', '分组': 'group', '上游分组': 'group'
}

function splitDelimited(text: string): string[] {
  const parts: string[] = []
  let cell = ''
  let quoted = false
  for (let i = 0; i < text.length; i++) {
    const char = text[i]
    if (char === '"') {
      if (quoted && text[i + 1] === '"') { cell += '"'; i++ }
      else quoted = !quoted
    } else if (!quoted && /[\t,，]/.test(char)) {
      parts.push(cell.trim())
      cell = ''
    } else cell += char
  }
  parts.push(cell.trim())
  return parts
}

function emptyLine(line: number): KeyLine {
  return { line, name: '', key: '', platform: '', group: '' }
}

function checkRows(rows: KeyLine[]): KeyLine[] {
  const seen = new Map<string, KeyLine[]>()
  for (const row of rows) {
    if (!isKey(row.key)) { row.error = 'noKey'; continue }
    const matches = seen.get(row.key) ?? []
    const platform = row.platform.toLowerCase()
    const first = matches.find(prior => !platform || !prior.platform || prior.platform.toLowerCase() === platform)
    if (first) {
      row.error = 'duplicate'
      row.duplicateOf = first.line
    } else seen.set(row.key, [...matches, row])
  }
  return rows
}

export function parseKeyLines(text: string): KeyLine[] {
  const source = text.replace(/^\uFEFF/, '').split(/\r?\n/)
  const firstLine = source.findIndex(line => line.trim() !== '')
  if (firstLine < 0) return []
  const header = splitDelimited(source[firstLine]).map(field => columns[field.toLowerCase()])
  const hasHeader = header.includes('key') && header.filter(Boolean).length === new Set(header.filter(Boolean)).size
  const rows: KeyLine[] = []
  for (const [index, raw] of source.entries()) {
    if (!raw.trim() || (hasHeader && index === firstLine)) continue
    const row = emptyLine(index + 1)
    const cells = splitDelimited(raw)
    if (hasHeader) {
      header.forEach((field, i) => { if (field) row[field] = cells[i] ?? '' })
    } else {
      const parts = cells.length === 1 ? cells[0].split(/\s+/) : cells
      let at = parts.findIndex(part => /^sk-/.test(part))
      if (at < 0 && cells.length > 1 && looksLikeKey(parts[1] || '')) at = 1
      if (at < 0) at = parts.findIndex(looksLikeKey)
      if (at < 0 && cells.length > 1 && isKey(parts[1] || '')) at = 1
      if (at < 0 && parts.length === 1 && isKey(parts[0])) at = 0
      if (at >= 0) {
        row.name = parts.slice(0, at).join(' ')
        row.key = parts[at]
        const platform = parts[at + 1] || ''
        if (!/^[+-]?\d+(?:\.\d+)?$/.test(platform)) {
          row.platform = platform
          row.group = parts[at + 2] || ''
        }
      } else {
        row.name = parts.join(' ')
      }
    }
    rows.push(row)
  }
  return checkRows(rows)
}

export function parseKeyFile(text: string, filename: string): KeyLine[] {
  if (/\.(?:txt|csv|tsv)$/i.test(filename)) return parseKeyLines(text)
  if (!/\.json$/i.test(filename)) throw new TypeError('unsupported file type')

  const input: unknown = JSON.parse(text.replace(/^\uFEFF/, ''))
  if (!Array.isArray(input)) throw new TypeError('expected an array')
  const value = (item: unknown) => typeof item === 'string' ? item.trim() : ''
  return checkRows(input.map((item, index) => {
    const row = emptyLine(index + 1)
    if (typeof item === 'string') row.key = value(item)
    else if (item && typeof item === 'object' && !Array.isArray(item)) {
      row.name = value(item.name)
      row.key = value(item.api_key) || value(item.key)
      row.platform = value(item.platform)
      row.group = value(item.group)
    }
    return row
  }))
}

export const maskKey = (key: string) => (key.length > 14 ? `${key.slice(0, 6)}…${key.slice(-4)}` : '••••')
