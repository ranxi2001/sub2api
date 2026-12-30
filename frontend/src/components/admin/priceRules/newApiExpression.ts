// New API quotes token rates per million. The catalog evaluates one ledger
// amount. Translate complete tiers only, never execute or splice source text.
type Value = { text: string; boolean?: boolean; literal?: number; depth: number }
const priority = new Map([
  ['||', 1], ['&&', 2], ['==', 3], ['!=', 3], ['<', 3], ['<=', 3], ['>', 3], ['>=', 3],
  ['+', 4], ['-', 4], ['*', 5], ['/', 5]
])
const clock = new Set(['hour', 'minute', 'weekday', 'month', 'day'])
const math = new Set(['ceil', 'floor', 'abs', 'min', 'max'])
const bytes = (s: string) => new TextEncoder().encode(s).length

function requireSyntax(ok: unknown, reason = 'unsupported'): asserts ok {
  if (!ok) throw new Error(reason)
}

function tokenize(raw: string) {
  requireSyntax(bytes(raw) <= 8192, 'size')
  const source = raw.trim().replace(/^v1:\s*/, '')
  requireSyntax(!source.includes('|||'), 'rules')
  const scan = /\s+|"(?:[^"\\\r\n]|\\["\\])*"|[a-zA-Z_]\w*|(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?|<=|>=|==|!=|&&|\|\||\\\*|[(),?:+*/<>-]/y
  const tokens: string[] = []
  while (scan.lastIndex < source.length) {
    const next = scan.exec(source)
    requireSyntax(next)
    const token = next[0]
    // Chat formatting can escape multiplication. Quoted labels are separate tokens.
    if (token.trim()) tokens.push(token === '\\*' ? '*' : token)
    requireSyntax(tokens.length <= 2048, 'size')
  }
  return tokens
}

// A separate rate anywhere in the source (even zero or in another branch)
// removes that category from p or c across the whole expression.
function counters(used: Set<string>): Record<string, string> {
  const sum = (items: string[]) => items.length === 1 ? items[0] : '(' + items.join(' + ') + ')'
  const reads = ['cr', 'ac']
  if (!used.has('img_cr')) reads.splice(1, 0, 'ic')
  const writes = ['cc', 'cc5m', 'cc30m']
  if (!used.has('cc1h')) writes.push('cc1h * 1.6')
  if (!used.has('cc12h')) writes.push('cc12h * 2')
  const input = ['p']
  if (!used.has('img')) input.push('img')
  if (!used.has('ai')) input.push('ai')
  if (!used.has('cr')) input.push(...reads)
  if (!used.has('cc')) input.push(...writes)
  const output = ['c']
  if (!used.has('img_o')) output.push('io')
  if (!used.has('ao')) output.push('ao')
  return {
    p: sum(input), c: output.length === 3 ? 'out' : sum(output), len: 'ctx',
    cr: sum(reads), cc: sum(writes), cc1h: 'cc1h', cc12h: 'cc12h',
    img: 'img', img_cr: 'ic', img_o: 'io', ai: 'ai', ao: 'ao'
  }
}

export function convertNewApiExpression(raw: string, timezone = ''): string {
  const tokens = tokenize(raw)
  const variables = counters(new Set(tokens))
  let offset = 0
  const peek = () => tokens[offset] ?? ''
  const pop = () => {
    requireSyntax(offset < tokens.length)
    return tokens[offset++]
  }
  function expect(token: string) {
    requireSyntax(pop() === token)
  }
  function quoted() {
    const token = pop()
    requireSyntax(token.startsWith('"'))
    const s: string = JSON.parse(token)
    requireSyntax(s && s === s.trim() && !/\p{Cc}|\p{Cs}/u.test(s))
    return s
  }
  function number(token: string): Value {
    const n = Number(token)
    requireSyntax(/^\d/.test(token) && n <= 1e12 && (n > 0 || !/[1-9]/.test(token.split(/[eE]/)[0])))
    return { text: String(n), literal: n, depth: 1 }
  }
  function atom(level: number): Value {
    const token = pop()
    if (token === '(') {
      const inner = expression(level + 1)
      expect(')')
      return { text: '(' + inner.text + ')', boolean: inner.boolean, depth: inner.depth + 1 }
    }
    if (clock.has(token)) {
      expect('(')
      requireSyntax(quoted() === timezone && timezone, 'timezone')
      expect(')')
      return { text: token, depth: 1 }
    }
    if (math.has(token)) {
      expect('(')
      const left = expression(level + 1)
      requireSyntax(!left.boolean)
      let value = left.text
      let depth = left.depth
      if (token === 'min' || token === 'max') {
        expect(',')
        const right = expression(level + 1)
        requireSyntax(!right.boolean)
        value += ', ' + right.text
        depth = Math.max(depth, right.depth)
      }
      expect(')')
      return { text: token + '(' + value + ')', depth: depth + 1 }
    }
    if (Object.prototype.hasOwnProperty.call(variables, token)) {
      return { text: variables[token], depth: 1 }
    }
    return number(token)
  }
  function expression(level: number, min = 1): Value {
    requireSyntax(level <= 36, 'size')
    let left = atom(level)
    while ((priority.get(peek()) ?? 0) >= min) {
      const op = pop()
      const rank = priority.get(op)!
      const right = expression(level + 1, rank + 1)
      requireSyntax(Boolean(left.boolean) === (rank < 3) && Boolean(right.boolean) === (rank < 3))
      if (op === '/') requireSyntax(right.literal !== undefined && right.literal >= 1e-12)
      left = {
        text: left.text + ' ' + op + ' ' + right.text,
        boolean: rank <= 3, depth: Math.max(left.depth, right.depth) + 1
      }
      requireSyntax(left.depth + level <= 40, 'size')
    }
    return left
  }
  function branch(level: number): string {
    requireSyntax(level <= 24, 'size')
    if (peek() !== 'tier') {
      const condition = expression(level)
      requireSyntax(condition.boolean)
      expect('?')
      const yes = branch(level + 1)
      expect(':')
      const no = branch(level + 1)
      const indent = '\n' + '  '.repeat(level + 1)
      return 'choose(' + condition.text + ',' + indent + yes + ',' + indent + no + ')'
    }
    expect('tier')
    expect('(')
    const name = quoted()
    requireSyntax([...name].length <= 40)
    expect(',')
    let amount: string
    if (peek() === 'fixed') {
      pop()
      expect('(')
      amount = number(pop()).text + ' * requests'
      expect(')')
    } else {
      const rate = expression(level)
      requireSyntax(!rate.boolean)
      amount = '(' + rate.text + ') / 1000000'
    }
    expect(')')
    return 'label(' + JSON.stringify(name) + ', ' + amount + ')'
  }

  const result = branch(0)
  requireSyntax(offset === tokens.length)
  requireSyntax(bytes(result) <= 8192, 'size')
  return result
}
