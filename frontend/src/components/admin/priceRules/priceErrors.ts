type Translate = (key: string, values?: Record<string, unknown>) => string

export interface ExpressionProblem {
  text: string
  /** Offset in the text field. Missing when the whole expression is meant. */
  position?: number
  length?: number
}

interface ServerError {
  reason?: string
  message?: string
  metadata?: Record<string, string>
}

const read = (error: unknown) => (typeof error === 'object' && error ? error : {}) as ServerError

/** Turns the gateway's answer about an expression into the reader's language. */
export function expressionProblem(error: unknown, expression: string, t: Translate): ExpressionProblem | null {
  const { reason, metadata } = read(error)
  if (reason !== 'INVALID_PRICE_EXPRESSION' || !metadata?.kind) return null
  const { kind, name = '' } = metadata
  const text = t('priceCatalog.rules.expressionProblems.' + kind, { name })
  if (kind === 'empty' || kind === 'too_long') return { text }
  // The gateway counts characters of the trimmed expression.
  const lead = expression.length - expression.trimStart().length
  const position = lead + [...expression.trim()].slice(0, Number(metadata.position) || 0).join('').length
  const line = expression.slice(0, position).split('\n')
  return {
    text: t('priceCatalog.rules.at', { line: line.length, column: line[line.length - 1].length + 1, text }),
    position, length: name.length || 1
  }
}

/** A message for a failed save or quote. */
export function priceErrorText(error: unknown, t: Translate): string {
  const { reason, message, metadata } = read(error)
  if (reason === 'INVALID_PRICE_EXPRESSION' && metadata?.kind) {
    return t('priceCatalog.rules.expressionProblems.' + metadata.kind, { name: metadata.name ?? '' })
  }
  if (reason === 'INVALID_PRICE_RULE' && (metadata?.kind === 'tier' || metadata?.kind === 'adjustment')) {
    return t('priceCatalog.rules.serverProblem.' + metadata.kind, { number: Number(metadata.index) + 1, message })
  }
  return message ? String(message) : t('priceCatalog.failed')
}
