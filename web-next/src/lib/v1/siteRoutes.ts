/* ════════════════════════════════════════════════
   What the web server's `/_site/*` route will forward
   to the API with the website's credential (DAN-584).

   An explicit list: the Catalogue reads, its two
   public writes and the one-line billing config,
   nothing else. The credential itself
   could call no more than the catalogue anyway; the
   list keeps the forwarder from being a general way
   into the API, and from ever passing on a path it
   was not written for.
   ════════════════════════════════════════════════ */

/** `:x` matches one path segment; `:id` one that is all digits. */
const ALLOWED: Record<string, Array<string>> = {
  GET: [
    '/catalogue/states',
    '/catalogue/states/:x',
    '/catalogue/states/:x/locations',
    '/catalogue/locations/:x',
    '/catalogue/locations/:x/weather',
    '/catalogue/locations/:x/conditions',
    '/catalogue/locations/:x/lightning',
    '/catalogue/locations/:x/alerts',
    '/catalogue/cameras',
    '/catalogue/cameras/:x/:x/:x',
    '/catalogue/cameras/:x/:x/:x/frames',
    '/catalogue/cameras/:x/:x/:x/frames/days',
    '/catalogue/posts',
    '/catalogue/posts/:x',
    '/catalogue/events',
    '/catalogue/audio-stations',
    '/catalogue/ads/next',
    '/catalogue/ads/banner',
    // Whether card payment is on (DAN-627): one boolean and four constants,
    // so a signed-out marketing page can decide to show "Start now".
    '/billing/config',
  ],
  POST: ['/catalogue/ads/:id/impression', '/catalogue/submissions'],
}

const SEGMENT = /^[A-Za-z0-9][A-Za-z0-9._~-]*$/

function matches(template: string, segments: Array<string>): boolean {
  const want = template.split('/').slice(1)
  if (want.length !== segments.length) return false
  return want.every((w, i) => {
    const got = segments[i]
    if (w === ':id') return /^\d+$/.test(got)
    if (w === ':x') return SEGMENT.test(got) && got !== '..'
    return w === got
  })
}

/**
 * Whether `/_site{path}` may be forwarded for this method. `path` is the
 * part after `/_site`, without the query string, exactly as it arrived (so
 * an encoded slash or a dot segment never matches).
 */
export function isSitePath(method: string, path: string): boolean {
  const templates = ALLOWED[method.toUpperCase()] as Array<string> | undefined
  if (!templates || !path.startsWith('/')) return false
  const segments = path.split('/').slice(1)
  return templates.some((t) => matches(t, segments))
}
