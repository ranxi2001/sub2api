export interface ModelAllowlistConfig {
  enabled: boolean
  models: string[]
}

export interface ModelAllowlistItem {
  id: string
  selected: boolean
}

export interface ModelAllowlistState {
  enabled: boolean
  savedModels: string[]
  candidates: string[]
  items: ModelAllowlistItem[]
}

// 自定义条目校验错误码，由视图映射为 i18n 提示。
export type ModelAllowlistAddError = 'empty' | 'duplicate'

export const createModelAllowlistState = (
  config?: Partial<ModelAllowlistConfig> | null,
): ModelAllowlistState => {
  // Editing an existing group must remain safe when loading candidates fails.
  const savedModels = normalizeModels(config?.models ?? [])
  return {
    enabled: config?.enabled ?? false,
    savedModels,
    candidates: [],
    items: savedModels.map(id => ({ id, selected: true })),
  }
}

export const hydrateModelAllowlistState = (
  config: Partial<ModelAllowlistConfig> | null | undefined,
  candidates: string[],
): ModelAllowlistState => {
  const state = createModelAllowlistState(config)
  setModelAllowlistCandidates(state, candidates)
  return state
}

export const setModelAllowlistCandidates = (
  state: ModelAllowlistState,
  candidates: string[],
) => {
  const normalizedCandidates = normalizeModels(candidates)
  state.candidates = normalizedCandidates
  const existing = new Map(state.items.map(item => [item.id.toLowerCase(), item]))
  const chooseDefaults = !state.enabled && !existing.size && !state.savedModels.length
  state.items = normalizeModels([...state.items.map(item => item.id), ...normalizedCandidates])
    .map(id => existing.get(id.toLowerCase()) ?? { id, selected: chooseDefaults })
}

export const toggleModelAllowlistItem = (
  state: ModelAllowlistState,
  modelID: string,
) => {
  const item = state.items.find(item => item.id === modelID)
  if (item) {
    item.selected = !item.selected
  }
}

export const selectAllModelAllowlistItems = ({ items }: Pick<ModelAllowlistState, 'items'>) => {
  items.forEach(item => {
    item.selected = true
  })
}

export const clearModelAllowlistSelection = ({ items }: Pick<ModelAllowlistState, 'items'>) => {
  items.forEach(item => { item.selected = false })
}

// Use the same anchored, case-insensitive star matching as groupAllowlistPatternMatches.
// This preview is limited to concrete candidates and does not expand protocol aliases.
function matchesParts(candidate: string, parts: string[]): boolean {
  if (!candidate.startsWith(parts[0])) return false
  let pos = parts[0].length
  for (let i = 1; i < parts.length - 1; i++) {
    const at = candidate.indexOf(parts[i], pos)
    if (at === -1) return false
    pos = at + parts[i].length
  }
  const end = parts[parts.length - 1]
  return candidate.length - pos >= end.length && candidate.endsWith(end)
}

export const previewModelAllowlist = (state: ModelAllowlistState) => {
  const candidates = new Map<string, string>()
  for (const id of state.candidates) {
    if (!id.includes('*')) candidates.set(id.toLowerCase(), id)
  }
  const covered = new Map<string, string>()
  const matches = new Set<string>()
  // Match the listing order: rule order first, then candidate order within each wildcard.
  for (const item of state.items) {
    if (!item.selected) continue
    const rule = item.id.toLowerCase()
    if (!rule.includes('*')) {
      const candidate = candidates.get(rule)
      if (candidate) matches.add(candidate)
      continue
    }
    const parts = rule.split('*')
    for (const [name, candidate] of candidates) {
      if (covered.has(name) || !matchesParts(name, parts)) continue
      covered.set(name, item.id)
      matches.add(candidate)
    }
  }
  return { matches: [...matches], covered }
}

export const matchesModelAllowlistSearch = (id: string, query: string): boolean =>
  id.toLowerCase().includes(query.trim().toLowerCase())

export const invertModelAllowlistSelection = ({ items }: Pick<ModelAllowlistState, 'items'>) => {
  items.forEach(item => {
    item.selected = !item.selected
  })
}

export const moveModelAllowlistItem = (
  state: ModelAllowlistState,
  fromIndex: number,
  toIndex: number,
) => {
  if (
    fromIndex === toIndex ||
    fromIndex < 0 ||
    toIndex < 0 ||
    fromIndex >= state.items.length ||
    toIndex >= state.items.length
  ) {
    return
  }
  const [item] = state.items.splice(fromIndex, 1)
  state.items.splice(toIndex, 0, item)
}

// addCustomModelAllowlistItem 把手工输入的条目追加到白名单末尾（选中状态）。
// 去重；`*` 可出现在任意位置。返回错误码或 null（成功）。
export const addCustomModelAllowlistItem = (
  state: ModelAllowlistState,
  raw: string,
): ModelAllowlistAddError | null => {
  const entry = raw.trim()
  if (!entry) {
    return 'empty'
  }
  if (
    state.items.some(item => item.id.toLowerCase() === entry.toLowerCase()) ||
    state.savedModels.some(model => model.toLowerCase() === entry.toLowerCase())
  ) {
    return 'duplicate'
  }
  state.items.push({ id: entry, selected: true })
  return null
}

export const buildModelAllowlistConfig = (
  state: ModelAllowlistState,
): ModelAllowlistConfig => ({
  enabled: state.enabled,
  models: state.items.length > 0
    ? state.items.filter(item => item.selected).map(item => item.id)
    : [...state.savedModels],
})

export const selectedModelAllowlistCount = (state: ModelAllowlistState): number =>
  state.items.filter(item => item.selected).length

const normalizeModels = (models: string[]): string[] => {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of models) {
    const model = raw.trim()
    if (!model || seen.has(model.toLowerCase())) {
      continue
    }
    seen.add(model.toLowerCase())
    out.push(model)
  }
  return out
}
