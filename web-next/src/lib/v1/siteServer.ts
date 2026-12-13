/* ════════════════════════════════════════════════
   Server side of the website's own API credential
   (DAN-584). Everything here runs only in the web
   server: the callers are guarded by
   `import.meta.env.SSR`, so the browser bundle keeps
   none of it (checked by grepping the built client
   for the key's name).

   v1 has no anonymous access. Public pages read the
   catalogue as the website itself:
     Authorization: Bearer nc_site_<SITE_API_KEY>
     X-Site-Visitor: <the visitor's address>
   The API rate-limits per visitor, so the address of
   whoever the page is for goes with every call.
   ════════════════════════════════════════════════ */

/** Where dev reads public data when no local API is configured. */
const PRODUCTION_ORIGIN = 'https://nationcam.com'

/** Headers the API's answer may carry back to a browser through `/_site`. */
export const SITE_RESPONSE_HEADERS = [
  'content-type',
  'cache-control',
  'ratelimit-limit',
  'ratelimit-remaining',
  'ratelimit-reset',
  'retry-after',
  'x-request-id',
]

function env(name: string): string {
  return (process.env[name] ?? '').trim()
}

/**
 * The base for unversioned and signed-in calls made from the server (the
 * `/api` proxy, the spec for /developers).
 *
 *   - production: `API_URL` must be the internal address of the Go API
 *     (e.g. `http://api:8080`) and `SITE_API_KEY` the website's credential.
 *     A server missing either would render nothing but errors, or quietly
 *     round-trip every render through the public internet, so it refuses to
 *     start instead.
 *   - dev: with no `API_URL`, production's public address.
 */
export function serverApiBase(): string {
  const url = env('API_URL')
  if (import.meta.env.PROD) {
    if (!url) {
      throw new Error(
        'API_URL is not set. The SSR server needs the internal Go API address ' +
          '(e.g. http://api:8080); refusing to fall back to the public URL in production.',
      )
    }
    siteKey()
  }
  return url || `${PRODUCTION_ORIGIN}/api`
}

/** The website's key, without its prefix. Throws when it is not set. */
function siteKey(): string {
  const key = env('SITE_API_KEY').replace(/^nc_site_/, '')
  if (!key) {
    throw new Error(
      'SITE_API_KEY is not set. The web server needs the same key as the API ' +
        'to read the public catalogue (/api/v1/catalogue); without it every public page fails.',
    )
  }
  return key
}

/**
 * Where the catalogue is read from, and with which credential.
 *
 * With `API_URL` set this is the API itself, with the website's credential.
 * Without it (dev only: production refuses to start) it is production's own
 * `/_site` forwarder, which needs no credential and is read-only.
 */
export function siteUpstream(): { base: string; authorization: string | null } {
  const url = env('API_URL')
  if (!url) {
    serverApiBase() // throws in production
    return { base: `${PRODUCTION_ORIGIN}/_site`, authorization: null }
  }
  return { base: `${url}/v1`, authorization: `Bearer nc_site_${siteKey()}` }
}

/**
 * The visitor a request is for, as the reverse proxy directly in front of
 * the web server saw them. Null when there is none (a direct request in
 * dev): such calls share one allowance.
 *
 * Only what that proxy wrote can be believed, because the API gives every
 * visitor value its own allowance: a value the client can choose is a way
 * around the limit. So:
 *
 *   1. `X-Real-IP` when present. The proxy sets it to the address that
 *      connected to it and replaces whatever the client sent (Traefik, which
 *      Coolify puts in front of this service, does).
 *   2. Otherwise the LAST hop of `X-Forwarded-For`. A proxy appends the
 *      address it saw to the end of that list; everything before it came in
 *      with the request and may be made up. The first hop, which this used
 *      to read, is exactly the part a client controls when the proxy appends.
 *
 * The Go API has no rule of its own to match: it reads no forwarded header
 * and takes the visitor only from `X-Site-Visitor`, which is this value.
 *
 * That is right with ONE proxy in front. With two (production: an nginx
 * proxy, then Coolify's), the nearest proxy's `X-Real-IP` and the last hop
 * both name the outer proxy, so every visitor would look like one address
 * and share one allowance. `SITE_PROXY_HOPS` says how many proxies of ours a
 * request passes through; with 2 or more, `X-Real-IP` is ignored and the
 * visitor is the hop that many places from the end of `X-Forwarded-For`,
 * which is what our outermost proxy saw. With fewer hops in the list than
 * that, the first one is used.
 *
 * If a CDN is ever put in front, count it as one more hop.
 */
export function proxyHops(): number {
  const n = Number.parseInt(process.env.SITE_PROXY_HOPS ?? '', 10)
  return Number.isFinite(n) && n >= 1 && n <= 10 ? n : 1
}

export function visitorFromHeaders(
  headers: Headers,
  trustedHops: number = proxyHops(),
): string | null {
  const real = trustedHops > 1 ? '' : headers.get('x-real-ip')?.trim()
  const hops = (headers.get('x-forwarded-for') ?? '')
    .split(',')
    .map((hop) => hop.trim())
    .filter(Boolean)
  const visitor =
    real || hops[Math.max(0, hops.length - Math.max(1, trustedHops))] || ''
  // The API keeps at most 64 characters; an address is never longer.
  return visitor ? visitor.slice(0, 64) : null
}

/**
 * The visitor of the page being rendered. A loader has no request object, so
 * this asks the framework for the current one; outside a request (a unit
 * test) there is none.
 */
async function renderingVisitor(): Promise<string | null> {
  try {
    const { getRequestHeaders } = await import('@tanstack/react-start/server')
    return visitorFromHeaders(new Headers(getRequestHeaders()))
  } catch {
    return null
  }
}

/**
 * One catalogue request made by the web server. `path` starts with
 * `/catalogue/`. `visitor` is given by `/_site` (it has the browser's
 * request); a server render leaves it out and the current request is used.
 */
export async function siteServerFetch(
  path: string,
  init: RequestInit = {},
  visitor?: string | null,
): Promise<Response> {
  const { base, authorization } = siteUpstream()
  const headers = new Headers(init.headers)
  if (!headers.has('accept')) headers.set('Accept', 'application/json')
  if (authorization) {
    headers.set('Authorization', authorization)
    const who = visitor === undefined ? await renderingVisitor() : visitor
    if (who) headers.set('X-Site-Visitor', who)
  } else if (init.method && init.method !== 'GET') {
    // No local API: the upstream is production. Reads only.
    return new Response(
      JSON.stringify({
        error: {
          code: 'unavailable',
          message:
            'This dev server reads production and does not write to it. Set API_URL and SITE_API_KEY to use a local API.',
        },
      }),
      { status: 503, headers: { 'content-type': 'application/json' } },
    )
  }
  return fetch(`${base}${path}`, { ...init, headers })
}
