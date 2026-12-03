import { describe, expect, it } from 'vitest'
import { PrivateImageCache } from './privateImageCache'

/** A cache whose loads resolve only when the test says so. */
function harness(max: number) {
  const pending = new Map<
    string,
    { resolve: (b: Blob) => void; reject: (e: Error) => void }
  >()
  const loads: Array<string> = []
  const live = new Set<string>()
  const revoked: Array<string> = []
  let changes = 0
  let n = 0
  const cache = new PrivateImageCache(
    {
      load: (path) => {
        loads.push(path)
        return new Promise<Blob>((resolve, reject) => {
          pending.set(path, { resolve, reject })
        })
      },
      createObjectURL: () => {
        const url = `blob:${++n}`
        live.add(url)
        return url
      },
      revokeObjectURL: (url) => {
        live.delete(url)
        revoked.push(url)
      },
    },
    max,
    () => {
      changes += 1
    },
  )
  const settle = async (path: string, ok = true) => {
    const p = pending.get(path)!
    if (ok) p.resolve(new Blob(['x']))
    else p.reject(new Error('image: 404'))
    await Promise.resolve()
    await Promise.resolve()
  }
  return { cache, loads, live, revoked, settle, changes: () => changes }
}

describe('PrivateImageCache', () => {
  it('fetches each wanted path once and exposes its object URL', async () => {
    const h = harness(4)
    h.cache.want(['a', 'b'])
    h.cache.want(['a', 'b'])
    expect(h.loads).toEqual(['a', 'b'])
    expect(h.cache.url('a')).toBeUndefined()

    await h.settle('a')
    expect(h.cache.url('a')).toBe('blob:1')
    expect(h.changes()).toBe(1)
    expect([...h.cache.snapshot().keys()]).toEqual(['a'])
  })

  it('revokes the least recently wanted images past the cap', async () => {
    const h = harness(2)
    h.cache.want(['a', 'b'])
    await h.settle('a')
    await h.settle('b')

    h.cache.want(['b', 'c'])
    expect(h.revoked).toEqual(['blob:1'])
    expect(h.cache.url('a')).toBeUndefined()
    expect(h.cache.url('b')).toBe('blob:2')
  })

  it('never evicts a path that is wanted right now', async () => {
    const h = harness(1)
    h.cache.want(['a', 'b', 'c'])
    await h.settle('a')
    await h.settle('b')
    await h.settle('c')
    expect(h.revoked).toEqual([])
    expect(h.cache.snapshot().size).toBe(3)
  })

  it('makes no object URL for an image dropped while loading', async () => {
    const h = harness(1)
    h.cache.want(['a'])
    h.cache.want(['b'])
    await h.settle('a')
    expect(h.live.size).toBe(0)
    expect(h.cache.url('a')).toBeUndefined()
  })

  it('does not refetch a failed image while it stays cached', async () => {
    const h = harness(4)
    h.cache.want(['a'])
    await h.settle('a', false)
    h.cache.want(['a'])
    expect(h.loads).toEqual(['a'])
    expect(h.cache.url('a')).toBeUndefined()
  })

  it('reports a failed image and loads it again on retry', async () => {
    const h = harness(4)
    h.cache.want(['a', 'b'])
    await h.settle('a', false)
    await h.settle('b')
    expect([...h.cache.failures()]).toEqual(['a'])

    h.cache.retry('b')
    expect(h.loads).toEqual(['a', 'b'])

    h.cache.retry('a')
    expect(h.loads).toEqual(['a', 'b', 'a'])
    expect(h.cache.failures().size).toBe(0)
    await h.settle('a')
    expect(h.cache.url('a')).toBeDefined()
    expect(h.cache.failures().size).toBe(0)
  })

  it('revokes everything on dispose and ignores late loads', async () => {
    const h = harness(4)
    h.cache.want(['a', 'b'])
    await h.settle('a')
    h.cache.dispose()
    expect(h.revoked).toEqual(['blob:1'])
    await h.settle('b')
    expect(h.live.size).toBe(0)

    h.cache.want(['c'])
    expect(h.loads).toEqual(['a', 'b'])
  })
})
