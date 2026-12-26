export type KeyLineError = 'noKey' | 'badConcurrency' | 'duplicate'

export interface KeyLine {
  line: number
  name: string
  key: string
  /** null means "use the shared setting". */
  concurrency: number | null
  error?: KeyLineError
  /** The earlier line holding the same key. */
  duplicateOf?: number
}

const looksLikeKey = (part: string) => /^[\x21-\x7e]{16,}$/.test(part) || /^sk-[\x21-\x7e]+$/.test(part)

/**
 * Reads pasted account lines. Accepts a bare key, or name / key / concurrency
 * in that order, separated by commas, tabs or spaces, so a column copied from
 * a spreadsheet works unchanged.
 */
export function parseKeyLines(text: string): KeyLine[] {
  const seen = new Map<string, number>()
  const rows: KeyLine[] = []
  text.split(/\r?\n/).forEach((raw, index) => {
    if (!raw.trim()) return
    let parts = raw.split(/[\t,，]/).map(part => part.trim()).filter(Boolean)
    if (parts.length === 1) parts = parts[0].split(/\s+/)
    const row: KeyLine = { line: index + 1, name: '', key: '', concurrency: null }
    rows.push(row)
    let at = parts.findIndex(part => part.startsWith('sk-'))
    if (at < 0) at = parts.findIndex(looksLikeKey)
    if (at < 0) {
      row.name = parts.join(' ')
      row.error = 'noKey'
      return
    }
    row.key = parts[at]
    row.name = parts.slice(0, at).join(' ')
    const rest = parts.slice(at + 1)
    if (rest.length) {
      const value = Number(rest[0])
      if (rest.length > 1 || !Number.isInteger(value) || value < 1 || value > 1_000_000) row.error = 'badConcurrency'
      else row.concurrency = value
    }
    const first = seen.get(row.key)
    if (first !== undefined) {
      row.error = 'duplicate'
      row.duplicateOf = first
    } else seen.set(row.key, row.line)
  })
  return rows
}

export const maskKey = (key: string) => (key.length > 14 ? `${key.slice(0, 6)}…${key.slice(-4)}` : '••••')
