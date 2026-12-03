import { useCallback, useEffect, useRef, useState } from 'react'
import { fetchPrivateImage } from '@/lib/api'
import { PrivateImageCache } from '@/lib/privateImageCache'

export interface PrivateImages {
  /** Loaded path → object URL. */
  urls: ReadonlyMap<string, string>
  /** Paths whose load failed. They stay failed until `retry`. */
  failed: ReadonlySet<string>
  /** Fetch a failed path again; does nothing for any other path. */
  retry: (path: string) => void
}

const NO_IMAGES: ReadonlyMap<string, string> = new Map()
const NO_FAILURES: ReadonlySet<string> = new Set()

/**
 * Several private stills at once, as object URLs keyed by path — the
 * many-image sibling of `usePrivateImage`, for a viewer that scrubs through a
 * day of frames. Pass the paths wanted right now (the frame on screen and its
 * neighbours); they are fetched with the bearer token, and the hook keeps at
 * most `max` images, revoking the object URLs of the least recently wanted
 * ones, and all of them on unmount. A fetch that fails is reported in
 * `failed` rather than retried silently: the caller shows that and offers
 * `retry`.
 *
 * `getToken` null turns the hook off (nothing is fetched): `SnapshotStrip` on
 * a public page calls it that way.
 */
export function usePrivateImages(
  paths: ReadonlyArray<string>,
  getToken: (() => Promise<string | null>) | null | undefined,
  max = 64,
): PrivateImages {
  const [urls, setUrls] = useState<ReadonlyMap<string, string>>(NO_IMAGES)
  const [failed, setFailed] = useState<ReadonlySet<string>>(NO_FAILURES)
  const cacheRef = useRef<PrivateImageCache | null>(null)
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken

  const enabled = getToken != null

  // One cache per mount; its cleanup revokes every object URL.
  useEffect(() => {
    if (!enabled) return
    const cache: PrivateImageCache = new PrivateImageCache(
      {
        load: async (path) => {
          const token = (await getTokenRef.current?.()) ?? null
          return fetchPrivateImage(path, token)
        },
        createObjectURL: (blob) => URL.createObjectURL(blob),
        revokeObjectURL: (url) => URL.revokeObjectURL(url),
      },
      max,
      () => {
        setUrls(cache.snapshot())
        setFailed(cache.failures())
      },
    )
    cacheRef.current = cache
    return () => {
      cacheRef.current = null
      cache.dispose()
      setUrls(NO_IMAGES)
      setFailed(NO_FAILURES)
    }
  }, [enabled, max])

  const key = paths.join('\n')
  useEffect(() => {
    cacheRef.current?.want(key === '' ? [] : key.split('\n'))
  }, [key, enabled, max])

  const retry = useCallback((path: string) => {
    cacheRef.current?.retry(path)
  }, [])

  return { urls, failed, retry }
}
