import { notFound } from '@tanstack/react-router'
import { ApiV1Error } from '@/lib/v1/http'

/* ════════════════════════════════════════════════
   A page's primary data (the thing the page is about:
   the camera, the location, the list it shows).

   Three outcomes, and they must not be confused:

   - the API says it does not exist (404) → the page is
     a real 404;
   - the API is over its limit (429) or failing (5xx,
     unreachable) → the page fails with that status. It
     is NOT a 404 (a crawler would drop a real page) and
     NOT an empty 200 (a crawler would index nothing);
   - it loads.

   Optional data on a page (weather, lightning, ads,
   related notes and events) is not read through this:
   it keeps degrading to "absent".

   A loader throws `PageDataError`; `src/server.ts`
   gives the server-rendered answer its status.
   ════════════════════════════════════════════════ */

/** Statuses a page may answer with when its primary data could not be read. */
export type PageFailureStatus = 429 | 503

export interface PageFailure {
  status: PageFailureStatus
  /** Seconds, from the API's `Retry-After`; null when it sent none. */
  retryAfter: number | null
}

/** A page's primary data could not be read. `message` is safe to show. */
export class PageDataError extends Error implements PageFailure {
  status: PageFailureStatus
  retryAfter: number | null

  constructor(status: PageFailureStatus, retryAfter: number | null = null) {
    super(
      status === 429
        ? 'Too many requests right now. Please try again in a minute.'
        : 'This page could not be loaded right now. Please try again shortly.',
    )
    this.name = 'PageDataError'
    this.status = status
    this.retryAfter = retryAfter
  }
}

/**
 * Whether the API said the thing asked for does not exist. 400 and 422 count:
 * they are the API refusing the address itself (a slug it cannot be), which
 * for a page is the same as no such page.
 */
export function isMissing(err: unknown): boolean {
  return err instanceof ApiV1Error && [400, 404, 422].includes(err.status)
}

/** What a failed read of primary data means for the page. */
export function toPageDataError(err: unknown): PageDataError {
  if (err instanceof PageDataError) return err
  if (err instanceof ApiV1Error && err.status === 429) {
    return new PageDataError(429, err.retryAfter)
  }
  // 5xx, a refused credential, an unreachable API, an answer that is not
  // JSON: the page exists as far as anyone knows, it just cannot be shown.
  return new PageDataError(503)
}

/**
 * Primary data that may legitimately not exist: null on a 404, the data when
 * it loads, `PageDataError` for anything else.
 */
export async function pageDataOrNull<T>(read: Promise<T>): Promise<T | null> {
  try {
    return await read
  } catch (err) {
    if (isMissing(err)) return null
    throw toPageDataError(err)
  }
}

/**
 * A page's primary data: the not-found page on a 404, `PageDataError` (429 or
 * 503) for any other failure.
 */
export async function pageData<T>(read: Promise<T>): Promise<T> {
  try {
    return await read
  } catch (err) {
    if (isMissing(err)) throw notFound()
    throw toPageDataError(err)
  }
}

/** The page failure among a router's matches after a server load, if any. */
export function pageFailure(
  matches: ReadonlyArray<{ status?: unknown; error?: unknown }>,
): PageFailure | null {
  for (const match of matches) {
    const err = match.error as Partial<PageDataError> | null | undefined
    if (match.status !== 'error' || err?.name !== 'PageDataError') continue
    return {
      status: err.status === 429 ? 429 : 503,
      retryAfter:
        typeof err.retryAfter === 'number' && err.retryAfter > 0
          ? Math.ceil(err.retryAfter)
          : null,
    }
  }
  return null
}

/**
 * `res` (the rendered error page, which the router marks 500) with the
 * failure's own status, `Retry-After` when the API gave one, and no caching.
 */
export function withPageFailure(res: Response, failure: PageFailure): Response {
  const headers = new Headers(res.headers)
  headers.set('Cache-Control', 'no-store')
  if (failure.retryAfter != null) {
    headers.set('Retry-After', String(failure.retryAfter))
  }
  return new Response(res.body, { status: failure.status, headers })
}
