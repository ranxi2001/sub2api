import type { ApiKey, Group } from '@/types'
import { resolveSiteProviderName } from '@/utils/codexQuickConfig'

type ImportKey = Pick<ApiKey, 'id' | 'name' | 'key' | 'group_id' | 'group_ids' | 'group'>
type Endpoint = 'chat' | 'responses' | 'anthropic' | 'gemini'
type Endpoints = Partial<Record<Endpoint, string>>
type ImportResult =
  | { url: string }
  | { error: 'unsupportedGroup' | 'incompatibleGroups' | 'invalidBase' | 'invalidKey' }

function groupEndpoints(group: Group, root: string, allAntigravity: boolean): Endpoints | undefined {
  const v1 = `${root}/v1`
  const openai = { chat: v1, responses: v1 }
  switch (group.platform) {
    case 'anthropic':
      return { anthropic: root }
    case 'openai':
      return group.allow_messages_dispatch ? { ...openai, anthropic: root } : openai
    case 'gemini':
      return { gemini: `${root}/v1beta` }
    case 'antigravity': {
      const dedicated = !allAntigravity || root.endsWith('/antigravity') ? root : `${root}/antigravity`
      return { anthropic: dedicated, gemini: `${dedicated}/v1beta` }
    }
    // These platforms serve Messages without the OpenAI group dispatch switch.
    case 'grok':
    case 'kimi':
    case 'zhipu':
    case 'deepseek':
    case 'minimax':
    case 'opencode_go':
    case 'command_code':
    case 'cline':
    case 'mistral':
    case 'qwen':
    case 'mimo':
    case 'doubao':
    case 'hunyuan':
      return { ...openai, anthropic: root }
  }
}

function resolveEndpoints(row: ImportKey, root: string, groups: readonly Group[] = []) {
  if (!row.group || row.group_id == null || row.group.id !== row.group_id) return
  const ids = row.group_ids?.length ? row.group_ids : [row.group_id]
  if (ids[0] !== row.group_id || ids.length > 20 || new Set(ids).size !== ids.length) return

  const bound: Group[] = []
  for (const id of ids) {
    if (!Number.isSafeInteger(id) || id <= 0) return
    const group = groups.find(g => g.id === id) ?? (id === row.group.id ? row.group : undefined)
    if (!group || group.claude_code_only) return
    bound.push(group)
  }

  const allAntigravity = bound.every(g => g.platform === 'antigravity')
  const endpoints: Endpoints = {}
  for (const group of bound) {
    const next = groupEndpoints(group, root, allAntigravity)
    if (!next) return
    for (const protocol of Object.keys(next) as Endpoint[]) {
      if (endpoints[protocol] && endpoints[protocol] !== next[protocol]) return 'incompatibleGroups'
      endpoints[protocol] = next[protocol]
    }
  }
  if (!allAntigravity && root.endsWith('/antigravity')) return 'incompatibleGroups'
  return { endpoints, allOpenAI: bound.every(g => g.platform === 'openai') }
}

// Match the desktop importer's HTTP exception for loopback and private hosts.
// URL.hostname has already normalized IP literals and lowercased any DNS name.
function isLocalHost(hostname: string): boolean {
  if (hostname === 'localhost' || hostname.endsWith('.local') || hostname === '[::1]' || /^\[f[cd][0-9a-f]{2}:/.test(hostname)) {
    return true
  }
  const mapped = /^\[::ffff:([0-9a-f]+):([0-9a-f]+)\]$/.exec(hostname)
  if (!mapped && !/^\d+\.\d+\.\d+\.\d+$/.test(hostname)) return false
  const firstWord = mapped ? parseInt(mapped[1], 16) : 0
  const [a, b] = mapped ? [firstWord >> 8, firstWord & 255] : hostname.split('.').map(Number)
  return a === 127 || a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168)
}

function normalizeRoot(baseUrl: string): string | undefined {
  const value = baseUrl.trim()
  // Check the raw separators too: URL.search/hash are empty for a lone ? or #.
  if (!/^https?:\/\/[^/]/i.test(value) || /[?#\\\s]/.test(value)) return

  try {
    const url = new URL(value)
    if (!url.hostname || url.username || url.password || (url.protocol === 'http:' && !isLocalHost(url.hostname))) {
      return
    }
    const path = url.pathname.replace(/\/+$/, '').replace(/\/v1(?:beta)?$/, '')
    return `${url.origin}${path}`
  } catch {
    return
  }
}

function instanceId(dashboardOrigin: string, root: string): string {
  // A synchronous fingerprint of public addresses keeps dispatch in the click
  // event. Never derive the provider ID from the credential or display name.
  let hash = 0xcbf29ce484222325n
  for (const byte of new TextEncoder().encode(JSON.stringify([dashboardOrigin, root]))) {
    hash = BigInt.asUintN(64, (hash ^ BigInt(byte)) * 0x100000001b3n)
  }
  return hash.toString(16).padStart(16, '0')
}

export function buildMagpieImportLink(input: {
  dashboardOrigin: string
  baseUrl?: string
  siteName?: string
  row: ImportKey
  groups?: readonly Group[]
}): ImportResult {
  const { row, dashboardOrigin } = input
  const root = normalizeRoot(input.baseUrl?.trim() || dashboardOrigin)
  if (!root) return { error: 'invalidBase' }

  const resolved = resolveEndpoints(row, root, input.groups)
  if (!resolved) return { error: 'unsupportedGroup' }

  if (resolved === 'incompatibleGroups') return { error: resolved }
  const { endpoints, allOpenAI } = resolved
  const key = row.key.trim()
  if (!key || [...row.key].some(c => c.charCodeAt(0) < 32 || c.charCodeAt(0) === 127) || new TextEncoder().encode(key).length > 4096) {
    return { error: 'invalidKey' }
  }

  const site = resolveSiteProviderName(input.siteName)
  const keyName = row.name.trim()
  const name = allOpenAI || !keyName ? site : `${keyName} · ${site}`
  const query = new URLSearchParams({
    name,
    id: `sub2api-${instanceId(dashboardOrigin, root)}-${row.id}`,
    ...endpoints,
    key
  })
  if (allOpenAI) query.set('catalog', 'openai')
  return { url: `magpie://import?${query}` }
}
