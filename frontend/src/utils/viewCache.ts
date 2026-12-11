/**
 * Scoped, bounded in-memory SWR cache for console route view data.
 *
 * Design invariants:
 * - Every entry is namespaced by the active auth scope (`${userId}:${role}:${origin}`)
 *   and the entire cache + in-flight table is wiped whenever the scope changes or
 *   `clearViewCache()` is called, preventing cross-user / cross-subsite leaks.
 * - Bounded LRU (max 80 entries) keeps memory usage flat across long sessions.
 * - A monotonic generation counter + per-request invalidation flag guarantees stale
 *   in-flight fetches started before a scope change, logout, clear, invalidate, or
 *   newer write can NEVER write back into the cache.
 */

export interface ViewCacheOptions {
  maxAgeMs?: number
  staleTimeMs?: number
  generation?: number
}

export interface ViewCacheEntry<T> {
  data: T
  updatedAt: number
  isStale: boolean
}

interface InternalCacheEntry<T = unknown> {
  data: T
  updatedAt: number
  maxAgeMs: number
  staleTimeMs: number
}

interface InflightRequest<T = unknown> {
  promise: Promise<T | undefined>
  scopeGen: number
  invalidated: boolean
}

const DEFAULT_MAX_AGE_MS = 5 * 60_000
const DEFAULT_STALE_TIME_MS = 15_000
const MAX_ENTRIES = 80

let activeScope = ''
let cacheGeneration = 0

const entries = new Map<string, InternalCacheEntry>()
const inflight = new Map<string, InflightRequest>()

function toScopedKey(key: string): string {
  return `${activeScope}\0${key}`
}

function normalizePositiveMs(value: number | undefined, fallback: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return fallback
  return Math.max(0, value)
}

function invalidateInflightRecord(fullKey: string): void {
  const existing = inflight.get(fullKey)
  if (existing) {
    existing.invalidated = true
    inflight.delete(fullKey)
  }
}

function writeCacheEntry<T>(fullKey: string, data: T, options?: ViewCacheOptions): void {
  const maxAgeMs = normalizePositiveMs(options?.maxAgeMs, DEFAULT_MAX_AGE_MS)
  const staleTimeMs = normalizePositiveMs(options?.staleTimeMs, DEFAULT_STALE_TIME_MS)

  // Delete before set so updated keys move to the MRU tail of the Map.
  entries.delete(fullKey)
  entries.set(fullKey, {
    data,
    updatedAt: Date.now(),
    maxAgeMs,
    staleTimeMs,
  })

  while (entries.size > MAX_ENTRIES) {
    const oldestKey = entries.keys().next().value
    if (oldestKey === undefined) break
    entries.delete(oldestKey)
  }
}

function readValidEntry<T>(fullKey: string): { entry: InternalCacheEntry<T>; ageMs: number } | undefined {
  const entry = entries.get(fullKey) as InternalCacheEntry<T> | undefined
  if (!entry) return undefined

  const ageMs = Math.max(0, Date.now() - entry.updatedAt)
  if (entry.maxAgeMs === 0 || ageMs >= entry.maxAgeMs) {
    entries.delete(fullKey)
    return undefined
  }

  // Refresh LRU recency on hit.
  entries.delete(fullKey)
  entries.set(fullKey, entry)

  return { entry, ageMs }
}

export function getViewCacheGeneration(): number {
  return cacheGeneration
}

export function isViewCacheGenerationCurrent(generation: number): boolean {
  return generation === cacheGeneration
}

export function getViewCacheEntry<T>(key: string): { data: T; updatedAt: number; isStale: boolean } | undefined {
  if (!key) return undefined
  const hit = readValidEntry<T>(toScopedKey(key))
  if (!hit) return undefined

  const { entry, ageMs } = hit
  return {
    data: entry.data,
    updatedAt: entry.updatedAt,
    isStale: ageMs >= entry.staleTimeMs,
  }
}

export function getViewCache<T>(key: string): T | undefined {
  return getViewCacheEntry<T>(key)?.data
}

export function setViewCache<T>(key: string, data: T, options?: ViewCacheOptions): void {
  if (!key) return
  if (options?.generation !== undefined && options.generation !== cacheGeneration) {
    return
  }
  const fullKey = toScopedKey(key)
  // Any older in-flight prefetch for this key must not overwrite this newer explicit write.
  invalidateInflightRecord(fullKey)
  writeCacheEntry(fullKey, data, options)
}

export function invalidateViewCache(keyOrPrefix: string): void {
  if (!keyOrPrefix) return
  const scopedPrefix = toScopedKey(keyOrPrefix)

  for (const fullKey of Array.from(entries.keys())) {
    if (fullKey.startsWith(scopedPrefix)) {
      entries.delete(fullKey)
    }
  }

  for (const [fullKey, record] of Array.from(inflight.entries())) {
    if (fullKey.startsWith(scopedPrefix)) {
      record.invalidated = true
      inflight.delete(fullKey)
    }
  }
}

export function clearViewCache(): void {
  cacheGeneration += 1
  entries.clear()
  for (const record of inflight.values()) {
    record.invalidated = true
  }
  inflight.clear()
}

export function setViewCacheScope(scope: string): void {
  const normalized = scope || ''
  if (normalized === activeScope) return
  activeScope = normalized
  clearViewCache()
}

export function prefetchViewCache<T>(
  key: string,
  fetcher: () => Promise<T>,
  options?: ViewCacheOptions
): Promise<T | undefined> {
  if (!key) return Promise.resolve(undefined)
  if (options?.generation !== undefined && options.generation !== cacheGeneration) {
    return Promise.resolve(undefined)
  }

  const fullKey = toScopedKey(key)
  const hit = readValidEntry<T>(fullKey)
  if (hit) {
    const effectiveStaleTime =
      options?.staleTimeMs !== undefined
        ? normalizePositiveMs(options.staleTimeMs, hit.entry.staleTimeMs)
        : hit.entry.staleTimeMs
    if (hit.ageMs < effectiveStaleTime) {
      return Promise.resolve(hit.entry.data)
    }
  }

  const existingInflight = inflight.get(fullKey)
  if (existingInflight && !existingInflight.invalidated) {
    return existingInflight.promise as Promise<T | undefined>
  }

  const startGen = cacheGeneration
  const startScope = activeScope
  let resolveOuter!: (value: T | undefined) => void
  const outerPromise = new Promise<T | undefined>((resolve) => {
    resolveOuter = resolve
  })

  const record: InflightRequest<T> = {
    promise: outerPromise,
    scopeGen: startGen,
    invalidated: false,
  }
  inflight.set(fullKey, record)

  const finish = (value: T | undefined): void => {
    if (inflight.get(fullKey) === record) {
      inflight.delete(fullKey)
    }
    resolveOuter(value)
  }

  try {
    void Promise.resolve(fetcher()).then(
      (data) => {
        if (cacheGeneration !== startGen || record.invalidated || activeScope !== startScope) {
          finish(undefined)
          return
        }
        writeCacheEntry(fullKey, data, options)
        finish(data)
      },
      () => {
        finish(undefined)
      }
    )
  } catch {
    finish(undefined)
  }

  return outerPromise
}
