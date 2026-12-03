import { useEffect, useRef, useState } from 'react'
import { fetchPrivateImage } from '@/lib/api'
import { PrivateImageCache } from '@/lib/privateImageCache'

const NO_IMAGES: ReadonlyMap<string, string> = new Map()

/**
 * Several private stills at once, as object URLs keyed by path — the
 * many-image sibling of `usePrivateImage`, for a viewer that scrubs through a
 * day of frames. Pass the paths wanted right now (the frame on screen and its
 * neighbours); they are fetched with the bearer token, and the hook keeps at
 * most `max` images, revoking the object URLs of the least recently wanted
 * ones, and all of them on unmount.
 *
 * `getToken` null turns the hook off (nothing is fetched): `SnapshotStrip` on
 * a public page calls it that way.
 */
export function usePrivateImages(
  paths: ReadonlyArray<string>,
  getToken: (() => Promise<string | null>) | null | undefined,
  max = 64,
): ReadonlyMap<string, string> {
  const [urls, setUrls] = useState<ReadonlyMap<string, string>>(NO_IMAGES)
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
      () => setUrls(cache.snapshot()),
    )
    cacheRef.current = cache
    return () => {
      cacheRef.current = null
      cache.dispose()
      setUrls(NO_IMAGES)
    }
  }, [enabled, max])

  const key = paths.join('\n')
  useEffect(() => {
    cacheRef.current?.want(key === '' ? [] : key.split('\n'))
  }, [key, enabled, max])

  return urls
}
