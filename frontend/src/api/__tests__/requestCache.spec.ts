import { afterEach, describe, expect, it, vi } from 'vitest'
import { clearRequestCaches, createCachedRequest, invalidateRequestCachesFor } from '@/api/requestCache'

const deferred = <T>() => {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

afterEach(() => {
  vi.useRealTimers()
})

describe('createCachedRequest', () => {
  it('shares one in-flight request between concurrent callers and serves the result until the TTL ends', async () => {
    vi.useFakeTimers()
    const fetcher = vi.fn(async () => [{ id: 1 }])
    const cached = createCachedRequest(fetcher, { ttlMs: 1000, invalidateOn: ['/admin/'] })

    const [a, b] = await Promise.all([cached(), cached()])
    expect(fetcher).toHaveBeenCalledTimes(1)
    expect(a).toEqual([{ id: 1 }])
    expect(b).toEqual([{ id: 1 }])

    await cached()
    expect(fetcher).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(1001)
    await cached()
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('hands every caller its own copy so mutations never leak into the cache', async () => {
    const cached = createCachedRequest(async () => [{ id: 1, name: 'a' }], { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    const first = await cached()
    first[0].name = 'mutated'
    first.push({ id: 2, name: 'extra' })
    expect(await cached()).toEqual([{ id: 1, name: 'a' }])
  })

  it('keys results by arguments', async () => {
    const fetcher = vi.fn(async (platform?: string) => [platform ?? 'all'])
    const cached = createCachedRequest(fetcher, { ttlMs: 60_000, invalidateOn: ['/admin/'], key: (p?: string) => p ?? '' })
    expect(await cached('openai')).toEqual(['openai'])
    expect(await cached()).toEqual(['all'])
    expect(await cached('openai')).toEqual(['openai'])
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('does not cache failures', async () => {
    const fetcher = vi.fn().mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce(['ok'])
    const cached = createCachedRequest(fetcher, { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    await expect(cached()).rejects.toThrow('boom')
    await expect(cached()).resolves.toEqual(['ok'])
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('is invalidated by a write to a matching URL prefix, and ignores other prefixes', async () => {
    const fetcher = vi.fn(async () => ['v'])
    const cached = createCachedRequest(fetcher, { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    await cached()
    invalidateRequestCachesFor('/groups/available')
    await cached()
    expect(fetcher).toHaveBeenCalledTimes(1)
    invalidateRequestCachesFor('/admin/groups/7')
    await cached()
    expect(fetcher).toHaveBeenCalledTimes(2)
    // Absolute URLs (with origin and /api/v1 base) match too.
    invalidateRequestCachesFor('https://example.com/api/v1/admin/accounts')
    await cached()
    expect(fetcher).toHaveBeenCalledTimes(3)
  })

  it('keeps the cache across read-only batch POSTs', async () => {
    const fetcher = vi.fn(async () => ['v'])
    const cached = createCachedRequest(fetcher, { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    await cached()
    invalidateRequestCachesFor('/admin/accounts/usage/batch')
    invalidateRequestCachesFor('/api/v1/admin/accounts/today-stats/batch?x=1')
    await cached()
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('never stores a response that was in flight when the cache was invalidated', async () => {
    const pending = deferred<string[]>()
    const fetcher = vi.fn().mockReturnValueOnce(pending.promise).mockResolvedValueOnce(['fresh'])
    const cached = createCachedRequest(fetcher, { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    const stale = cached()
    invalidateRequestCachesFor('/admin/proxies/1')
    pending.resolve(['stale'])
    await expect(stale).resolves.toEqual(['stale'])
    await expect(cached()).resolves.toEqual(['fresh'])
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('clearRequestCaches drops every cache (login, logout, account switch)', async () => {
    const a = vi.fn(async () => 1)
    const b = vi.fn(async () => 2)
    const cachedA = createCachedRequest(a, { ttlMs: 60_000, invalidateOn: ['/admin/'] })
    const cachedB = createCachedRequest(b, { ttlMs: 60_000, invalidateOn: ['/'] })
    await cachedA()
    await cachedB()
    clearRequestCaches()
    await cachedA()
    await cachedB()
    expect(a).toHaveBeenCalledTimes(2)
    expect(b).toHaveBeenCalledTimes(2)
  })
})
