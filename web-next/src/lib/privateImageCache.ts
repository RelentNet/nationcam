/** How the cache reaches the browser; swapped out in the unit test. */
export interface PrivateImageCacheDeps {
  /** Fetches one image as a blob (with the bearer token). Rejects on failure. */
  load: (path: string) => Promise<Blob>
  createObjectURL: (blob: Blob) => string
  revokeObjectURL: (url: string) => void
}

type Entry =
  { state: 'pending' } | { state: 'failed' } | { state: 'ready'; url: string }

/**
 * A small set of bearer-fetched images held as object URLs, for a viewer that
 * scrubs through many private stills (the member camera page's
 * `SnapshotStrip`). `want()` names the paths needed right now: missing ones
 * are fetched, and once the cache holds more than `max` entries the least
 * recently wanted ones are dropped and their object URLs revoked. A path that
 * is dropped while still loading never gets an object URL at all. A path
 * whose load failed is reported by `failures()` and stays failed until
 * `retry()` or until it is dropped.
 * `dispose()` revokes everything.
 */
export class PrivateImageCache {
  /** Insertion order is recency: a wanted path is re-inserted at the end. */
  private entries = new Map<string, Entry>()
  private disposed = false

  constructor(
    private deps: PrivateImageCacheDeps,
    private max: number,
    /** Called whenever the set of ready URLs or of failed paths changes. */
    private onChange: () => void,
  ) {}

  want(paths: ReadonlyArray<string>): void {
    if (this.disposed) return
    const wanted = new Set(paths)
    let changed = false

    for (const path of paths) {
      const existing = this.entries.get(path)
      if (existing) {
        this.entries.delete(path)
        this.entries.set(path, existing)
        continue
      }
      this.start(path)
    }

    for (const [path, entry] of this.entries) {
      if (this.entries.size <= this.max) break
      if (wanted.has(path)) continue
      this.entries.delete(path)
      if (entry.state === 'ready') {
        this.deps.revokeObjectURL(entry.url)
        changed = true
      }
    }
    if (changed) this.onChange()
  }

  /**
   * Try a failed path again. Does nothing for a path that is loading, loaded
   * or not held: a failure is never retried on its own, so a frame that is
   * really missing costs one request, not one per scrub step.
   */
  retry(path: string): void {
    if (this.disposed || this.entries.get(path)?.state !== 'failed') return
    this.entries.delete(path)
    this.start(path)
    this.onChange()
  }

  private start(path: string): void {
    const entry: Entry = { state: 'pending' }
    this.entries.set(path, entry)
    this.deps.load(path).then(
      (blob) => {
        // Dropped (or disposed) while loading: no object URL to leak.
        if (this.entries.get(path) !== entry) return
        this.entries.set(path, {
          state: 'ready',
          url: this.deps.createObjectURL(blob),
        })
        this.onChange()
      },
      () => {
        if (this.entries.get(path) !== entry) return
        this.entries.set(path, { state: 'failed' })
        this.onChange()
      },
    )
  }

  /** The object URL for a path, once it has loaded. */
  url(path: string): string | undefined {
    const entry = this.entries.get(path)
    return entry?.state === 'ready' ? entry.url : undefined
  }

  /** Every loaded path → object URL. */
  snapshot(): Map<string, string> {
    const out = new Map<string, string>()
    for (const [path, entry] of this.entries) {
      if (entry.state === 'ready') out.set(path, entry.url)
    }
    return out
  }

  /** Every held path whose load failed. */
  failures(): Set<string> {
    const out = new Set<string>()
    for (const [path, entry] of this.entries) {
      if (entry.state === 'failed') out.add(path)
    }
    return out
  }

  dispose(): void {
    this.disposed = true
    for (const entry of this.entries.values()) {
      if (entry.state === 'ready') this.deps.revokeObjectURL(entry.url)
    }
    this.entries.clear()
  }
}
