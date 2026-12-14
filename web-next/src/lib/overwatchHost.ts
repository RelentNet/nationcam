// The Overwatch address (DAN-585): the same app, served on its own host name
// so a customer can open the camera wall directly. One constant here and one
// in the API's HLS allow-list (`hlsStaticHosts`, api/internal/handler/hls.go);
// there is no env var. Pure functions only, shared by the server entry and
// the browser.

export const OVERWATCH_HOST = 'overwatch.nationcam.com'

/** Where the Overwatch address opens, and where sign-in lands on it. */
export const OVERWATCH_PATH = '/dashboard/overwatch'

/**
 * Whether a host name is the Overwatch address. Takes a `Host` header value
 * or a `location.hostname`: case, a port and a trailing dot are ignored.
 * Only the exact name matches, never a name that merely starts with it.
 */
export function isOverwatchHost(host: string | null | undefined): boolean {
  if (!host) return false
  const name = host.trim().toLowerCase().replace(/:\d+$/, '').replace(/\.$/, '')
  return name === OVERWATCH_HOST
}

/**
 * The page a visitor lands on once sign-in has completed: back to /invite
 * while an invite token is parked (DAN-382), the setup checklist while a
 * plan picked before signing in is parked (DAN-627), the wall on the
 * Overwatch address, else the dashboard.
 */
export function afterSignInPath(
  host: string | null | undefined,
  hasParkedInvite: boolean,
  hasParkedPlan = false,
): '/invite' | '/dashboard/start' | '/dashboard/overwatch' | '/dashboard' {
  if (hasParkedInvite) return '/invite'
  if (hasParkedPlan) return '/dashboard/start'
  return isOverwatchHost(host) ? OVERWATCH_PATH : '/dashboard'
}

/**
 * What the server entry does with a request before the app sees it: a
 * redirect path for `GET /` on the Overwatch address, else null. The path is
 * a constant and relative, so no host from the request ever reaches a
 * `Location` header.
 */
export function overwatchRedirect(
  host: string | null | undefined,
  method: string,
  pathname: string,
): string | null {
  if (!isOverwatchHost(host)) return null
  if (method !== 'GET' && method !== 'HEAD') return null
  return pathname === '/' ? OVERWATCH_PATH : null
}
