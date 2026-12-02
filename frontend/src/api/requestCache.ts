/**
 * Small read-through cache for idempotent list/config GETs that many views and dialogs fetch
 * independently (admin groups, proxies, web-search config, the user's available groups, …).
 *
 * - In-flight dedupe: concurrent callers with the same arguments share one request.
 * - Short TTL: a burst of reads (page load, opening a dialog, switching between pages) hits the
 *   network once; after `ttlMs` the next call refetches.
 * - Invalidation: any non-GET request whose URL starts with one of `invalidateOn` clears the cache
 *   (wired in api/client.ts), so a write in this tab is never followed by a stale read. Login,
 *   logout and account switches clear every cache (see clearRequestCaches).
 * - Isolation: every caller receives its own deep copy, so a caller that mutates the result
 *   (sorts in place, adds UI flags, …) cannot leak into what the next caller sees.
 * - Errors are never cached.
 */

interface CacheEntry<T> {
  value?: T
  expiresAt: number
  inflight?: Promise<T>
}

interface RegisteredCache {
  prefixes: string[]
  clear: () => void
}

const registry = new Set<RegisteredCache>()

const cloneData = <T>(value: T): T => {
  if (value === null || typeof value !== 'object') return value
  if (typeof structuredClone === 'function') return structuredClone(value)
  return JSON.parse(JSON.stringify(value)) as T
}

export interface CachedRequestOptions<A extends unknown[]> {
  /** How long a successful result is served from memory. */
  ttlMs: number
  /** URL prefixes (as passed to apiClient, e.g. '/admin/') whose writes invalidate this cache. */
  invalidateOn: string[]
  /** Cache key for the call arguments; defaults to JSON of the arguments. */
  key?: (...args: A) => string
}

export interface CachedRequest<A extends unknown[], T> {
  (...args: A): Promise<T>
  /** Drops every cached result; requests still in flight will not be stored. */
  invalidate: () => void
}

export function createCachedRequest<A extends unknown[], T>(
  fetcher: (...args: A) => Promise<T>,
  options: CachedRequestOptions<A>
): CachedRequest<A, T> {
  const entries = new Map<string, CacheEntry<T>>()
  let generation = 0

  const call = ((...args: A): Promise<T> => {
    const key = options.key ? options.key(...args) : JSON.stringify(args)
    const entry = entries.get(key)
    if (entry && entry.value !== undefined && entry.expiresAt > Date.now()) {
      return Promise.resolve(cloneData(entry.value))
    }
    if (entry?.inflight) return entry.inflight.then(cloneData)

    const startedIn = generation
    const inflight = fetcher(...args).then(
      (value) => {
        // A write (or logout) that happened while this request was running makes it stale.
        if (startedIn === generation) entries.set(key, { value, expiresAt: Date.now() + options.ttlMs })
        return value
      },
      (error) => {
        if (startedIn === generation) entries.delete(key)
        throw error
      }
    )
    entries.set(key, { expiresAt: 0, inflight })
    return inflight.then(cloneData)
  }) as CachedRequest<A, T>

  call.invalidate = () => {
    generation += 1
    entries.clear()
  }

  registry.add({ prefixes: options.invalidateOn, clear: call.invalidate })
  return call
}

/**
 * POST endpoints that only read (batch lookups, previews). The accounts and dashboard pages send
 * them on every load, so treating them as writes would empty the caches on every navigation.
 */
const READ_ONLY_POSTS = new Set([
  '/admin/accounts/usage/batch',
  '/admin/accounts/today-stats/batch',
  '/admin/accounts/custom-usage-batch',
  '/admin/accounts/models/sync-upstream-preview',
  '/admin/accounts/sync/crs/preview',
  '/admin/clash/profiles/preview',
  '/admin/user-attributes/batch',
  '/admin/dashboard/api-keys-usage',
  '/admin/dashboard/users-usage',
  '/usage/dashboard/api-keys-usage'
])

/** Called for every non-GET request: clears the caches whose data the write may have changed. */
export function invalidateRequestCachesFor(url: string | undefined): void {
  if (!url) return
  const path = url.replace(/^https?:\/\/[^/]+/, '').replace(/^\/api\/v\d+/, '').replace(/[?#].*$/, '')
  if (READ_ONLY_POSTS.has(path)) return
  for (const cache of registry) {
    if (cache.prefixes.some((prefix) => path.startsWith(prefix))) cache.clear()
  }
}

/** Clears every request cache (login, logout, switching accounts, tests). */
export function clearRequestCaches(): void {
  for (const cache of registry) cache.clear()
}

/** Default lifetime for shared list/config reads. */
export const SHARED_LIST_TTL_MS = 30_000
