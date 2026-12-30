import type { TaskPriceField } from '@/api/admin/taskPrices'

export interface MatrixRow {
  id: string
  conditions: { key: string; value: string | boolean }[]
}
export interface MatrixPrice { base: string; rates: Record<string, string> }

/** Stable identities allow removed and subsequently restored dimensions to recover their draft. */
export function buildRows(fields: TaskPriceField[]): MatrixRow[] {
  const keys = fields.map(field => field.key)
  if (keys.some(key => !key) || new Set(keys).size !== keys.length) throw new Error('fields')
  let combinations: MatrixRow['conditions'][] = [[]]
  for (const field of fields) {
    if (field.type === 'number') continue
    const values: (string | boolean)[] = field.type === 'boolean' ? [false, true] : (field.values ?? [])
    if (!values.length || new Set(values).size !== values.length || values.some(value => value === '')) throw new Error('fields')
    if (combinations.length * values.length > 64) throw new Error('limit')
    combinations = combinations.flatMap(conditions => values.map(value => [...conditions, { key: field.key, value }]))
  }
  return combinations.map(conditions => ({
    id: JSON.stringify([...conditions].sort((a, b) => a.key < b.key ? -1 : a.key > b.key ? 1 : 0)),
    conditions,
  }))
}

function amount(value: string | undefined): string {
  const text = value?.trim() ?? ''
  if (!/^(?:\d+(?:\.\d*)?|\.\d+)$/.test(text) || !Number.isFinite(Number(text))) throw new Error('price')
  // Avoid leading zeroes that some expression parsers treat as non-decimal literals.
  const normalized = text.replace(/^0+(?=\d)/, '')
  return normalized.startsWith('.') ? `0${normalized}` : normalized.endsWith('.') ? `${normalized}0` : normalized
}

export function buildExpression(fields: TaskPriceField[], rows: MatrixRow[], prices: Record<string, MatrixPrice>): string {
  if (!rows.length || rows.length > 64) throw new Error('limit')
  const numbers = fields.filter(field => field.type === 'number')
  const terms = rows.map((row, index) => {
    const price = prices[row.id]
    const base = amount(price?.base)
    const rates = numbers.map(field => {
      const rate = amount(price?.rates[field.key])
      return `u(${JSON.stringify(field.key)}) * ${rate}${field.unit === 'token' ? ' / 1000000' : ''}`
    })
    const condition = row.conditions.map(({ key, value }) => `u(${JSON.stringify(key)}) == ${JSON.stringify(value)}`).join(' && ')
    return { condition, leaf: `tier("row_${index + 1}", ${[base, ...rates].join(' + ')})` }
  })
  return terms.reduceRight((result, term, index) => index === terms.length - 1 ? term.leaf : `${term.condition} ? ${term.leaf} : ${result}`, '')
}
