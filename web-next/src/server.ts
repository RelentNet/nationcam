import {
  createStartHandler,
  defaultStreamHandler,
} from '@tanstack/react-start/server'
import { createServerEntry } from '@tanstack/react-start/server-entry'
import { isOverwatchHost, overwatchRedirect } from '@/lib/overwatchHost'
import { pageFailure, withPageFailure } from '@/lib/v1/pageData'

/* The server entry. It is the framework's default with two additions, this
   one and the Overwatch address below. When a
   page's primary data could not be read (`PageDataError`, lib/v1/pageData.ts)
   the rendered error page goes out as 429 (with Retry-After) or 503. The
   router alone would answer 500 for any loader error. */
const handle = createStartHandler(async (ctx) => {
  const result = await defaultStreamHandler(ctx)
  const failure = pageFailure(ctx.router.state.matches)
  if (!failure) return result
  // The handler answers with a Response, or with one plus its stream cleanup.
  return result instanceof Response
    ? withPageFailure(result, failure)
    : { ...result, response: withPageFailure(result.response, failure) }
})

/* The Overwatch address (DAN-585, lib/overwatchHost.ts) is this same app on a
   second host name. There, `GET /` goes to the camera wall, and every
   response says `noindex` so the address never competes with nationcam.com
   in search. Every other path is served as it is.

   The host is the request's own `Host` header, which the proxy in front
   (Coolify's Traefik) passes through unchanged. No forwarded-host header is
   read: the app trusts none, and a header any client can set must not change
   what a nationcam.com request gets. The redirect target is a constant
   relative path, so nothing from the request reaches `Location`. */
function requestHost(request: Request): string | null {
  const header = request.headers.get('host')
  if (header) return header
  try {
    return new URL(request.url).host
  } catch {
    return null
  }
}

function pathOf(request: Request): string {
  try {
    return new URL(request.url).pathname
  } catch {
    return ''
  }
}

const NOINDEX = 'noindex'

const fetch: typeof handle = async (request, ...rest) => {
  const host = requestHost(request)
  if (!isOverwatchHost(host)) return handle(request, ...rest)

  const to = overwatchRedirect(host, request.method, pathOf(request))
  if (to) {
    return new Response(null, {
      status: 302,
      headers: {
        Location: to,
        'Cache-Control': 'no-store',
        'X-Robots-Tag': NOINDEX,
      },
    })
  }

  const response = await handle(request, ...rest)
  try {
    response.headers.set('X-Robots-Tag', NOINDEX)
    return response
  } catch {
    // A response whose headers cannot be changed (a passed-through fetch).
    const headers = new Headers(response.headers)
    headers.set('X-Robots-Tag', NOINDEX)
    return new Response(response.body, {
      status: response.status,
      statusText: response.statusText,
      headers,
    })
  }
}

export default createServerEntry({ fetch })
