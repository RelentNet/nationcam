import type { V1Page } from '@/lib/v1/shapes'
import { serverApiBase, siteServerFetch } from '@/lib/v1/siteServer'

/* ════════════════════════════════════════════════
   Transport for `/api/v1` (DAN-584). Two kinds of call:

   - `v1`: a signed-in person's call. The browser sends
     it to the same-origin `/api/v1/...` proxy with the
     session's bearer token.
   - `catalogue`: a public read (or one of the two public
     writes). v1 has no anonymous access, so these go as
     the website itself: a server render calls the API
     directly with the website's credential; the browser
     calls the web server's `/_site/...` route, which
     adds the credential there. The credential never
     reaches the browser.

   `import.meta.env.SSR` is replaced at build time, so
   the browser bundle keeps only the browser branches.
   ════════════════════════════════════════════════ */

/**
 * Base of the unversioned API and of `/v1` for signed-in calls: the
 * same-origin `/api` proxy in the browser (see `routes/api.$.ts`), the API's
 * own address on the server.
 */
export const API_BASE = import.meta.env.SSR ? serverApiBase() : '/api'

/** An error answer from v1. `message` is safe to show; `requestId` is what
 *  to quote when reporting a problem. */
export class ApiV1Error extends Error {
  status: number
  code: string
  requestId: string | null
  /** Seconds to wait, from `Retry-After` (a 429 carries one); else null. */
  retryAfter: number | null
  /** The first field a validation failure names, as the API wrote it
   *  (`body.name`); else null. */
  field: string | null

  constructor(
    status: number,
    code: string,
    message: string,
    requestId: string | null,
    retryAfter: number | null = null,
    field: string | null = null,
  ) {
    super(message)
    this.name = 'ApiV1Error'
    this.status = status
    this.code = code
    this.requestId = requestId
    this.retryAfter = retryAfter
    this.field = field
  }
}

interface ErrorEnvelope {
  error?:
    | {
        code?: string
        message?: string
        request_id?: string
        fields?: Array<{ field?: string; message?: string }>
      }
    // The unversioned routes (media) answer `{ error, detail }`.
    | string
  detail?: string
}

/**
 * Turns a failed response into an `ApiV1Error` carrying the API's own
 * message. A validation failure shows its first field problem, which says
 * more than "validation failed".
 */
export async function v1Error(res: Response): Promise<ApiV1Error> {
  const requestId = res.headers.get('X-Request-Id')
  let code = 'unknown'
  let message = res.statusText || `Request failed (${res.status})`
  let field: string | null = null
  try {
    const body = (await res.json()) as ErrorEnvelope
    if (typeof body.error === 'string') {
      message = body.detail || body.error
    } else if (body.error) {
      code = body.error.code ?? code
      message = body.error.message ?? message
      const first = body.error.fields?.[0]
      field = first?.field ?? null
      if (first?.message) {
        const where = first.field?.replace(/^body\.?/, '')
        message = where ? `${where}: ${first.message}` : first.message
      }
    }
  } catch {
    // Not JSON (a proxy error page, say): keep the status text.
  }
  if (res.status >= 500 && requestId) {
    message = `${message} (reference ${requestId})`
  }
  const wait = Number(res.headers.get('Retry-After'))
  const retryAfter = Number.isFinite(wait) && wait > 0 ? wait : null
  return new ApiV1Error(res.status, code, message, requestId, retryAfter, field)
}

/**
 * What to show a person when a call failed: the API's own reason (an
 * `ApiV1Error`'s message is written to be shown), else `fallback`.
 */
export function errorText(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback
}

export type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

async function parse<T>(res: Response): Promise<T> {
  if (!res.ok) throw await v1Error(res)
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

/** A signed-in call to `/api/v1{path}`. Throws `ApiV1Error`. */
export async function v1<T>(
  method: Method,
  path: string,
  token: string | null | undefined,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${API_BASE}/v1${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  return parse<T>(res)
}

/**
 * The raw response of a catalogue call, for the few callers that read the
 * status themselves (lightning, the ad beacon). `path` starts with
 * `/catalogue/`.
 */
export function catalogueFetch(
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  const headers = { Accept: 'application/json', ...init.headers }
  if (import.meta.env.SSR) return siteServerFetch(path, { ...init, headers })
  return fetch(`/_site${path}`, { ...init, headers })
}

/** A catalogue read. Throws `ApiV1Error`. */
export async function catalogue<T>(path: string): Promise<T> {
  return parse<T>(await catalogueFetch(path))
}

/** One of the catalogue's public writes. Throws `ApiV1Error`. */
export async function cataloguePost<T>(
  path: string,
  body?: unknown,
): Promise<T> {
  return parse<T>(
    await catalogueFetch(path, {
      method: 'POST',
      headers:
        body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    }),
  )
}

/** The most rows v1 gives in one page. */
export const MAX_PAGE = 200

/** `path` with `limit` and, after the first page, `cursor` added. */
export function pagePath(path: string, limit: number, cursor?: string): string {
  const q = new URLSearchParams({ limit: String(limit) })
  if (cursor) q.set('cursor', cursor)
  return `${path}${path.includes('?') ? '&' : '?'}${q.toString()}`
}

/**
 * Every row of a v1 list: follows `next_cursor` until it is absent. `stop`
 * ends the walk early once enough rows are in hand. A cursor that repeats
 * (which would loop for ever) and `maxPages` both end it too.
 */
export async function followCursor<T>(
  fetchPage: (cursor: string | undefined) => Promise<V1Page<T>>,
  options: { stop?: (rows: Array<T>) => boolean; maxPages?: number } = {},
): Promise<{ rows: Array<T>; more: boolean }> {
  const rows: Array<T> = []
  const seen = new Set<string>()
  let cursor: string | undefined
  for (let page = 0; page < (options.maxPages ?? 500); page++) {
    const res = await fetchPage(cursor)
    rows.push(...(res.data ?? []))
    cursor = res.next_cursor || undefined
    if (!cursor || seen.has(cursor)) return { rows, more: false }
    seen.add(cursor)
    if (options.stop?.(rows)) return { rows, more: true }
  }
  return { rows, more: cursor !== undefined }
}

/** Every row of a signed-in list. */
export async function v1All<T>(
  path: string,
  token: string | null | undefined,
): Promise<Array<T>> {
  const { rows } = await followCursor<T>((cursor) =>
    v1<V1Page<T>>('GET', pagePath(path, MAX_PAGE, cursor), token),
  )
  return rows
}

/** Every row of a catalogue list. */
export async function catalogueAll<T>(path: string): Promise<Array<T>> {
  const { rows } = await followCursor<T>((cursor) =>
    catalogue<V1Page<T>>(pagePath(path, MAX_PAGE, cursor)),
  )
  return rows
}
