import type { OpenAIEndpointCapability } from '@/types'

const builtIn: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings', 'seedance', 'videos']
const isCustom = (value: string): value is `custom:${string}` => /^custom:[a-z0-9][a-z0-9-]*$/.test(value)

/** Keeps the usual order. Custom interfaces stay, also those that this page does not know. */
export function normalizeCapabilities(values: readonly unknown[]): OpenAIEndpointCapability[] {
  const names = values.filter((value): value is string => typeof value === 'string')
  const selected = [...builtIn.filter(value => names.includes(value)), ...new Set(names.filter(isCustom))]
  return selected.length ? selected : ['chat_completions', 'embeddings']
}

/** Reads credentials.openai_capabilities, a list or a map of switches. */
export function readCapabilities(raw: unknown): OpenAIEndpointCapability[] {
  if (Array.isArray(raw)) return normalizeCapabilities(raw)
  if (raw !== null && typeof raw === 'object') {
    return normalizeCapabilities(Object.entries(raw).filter(([, on]) => on === true).map(([name]) => name))
  }
  return ['chat_completions', 'embeddings']
}
