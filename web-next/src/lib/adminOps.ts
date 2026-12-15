// The admin console's Ops tab: where each staff tool lives, and the fleet
// numbers it shows. Pure, so vitest covers every build configuration.

import type { AuthConfig, AuthEnv } from '@/lib/authConfig'
import type { Ad, StreamDetail, Video } from '@/lib/types'

export const DEFAULT_IDENTITY_ADMIN_URL = 'https://id.nationcam.com/if/admin/'
export const DEFAULT_COMMAND_URL = 'https://command.nationcam.com'
export const DEFAULT_ERRORS_URL = 'https://errors.relentnet.dev'

/** An https (or http) URL's origin, or null for anything else. */
function originOf(url: string | null | undefined): string | null {
  if (!url) return null
  try {
    const u = new URL(url.trim())
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.origin : null
  } catch {
    return null
  }
}

/** An env URL when it is a valid http(s) URL, else the fallback. */
function envUrl(env: AuthEnv, key: string, fallback: string): string {
  const value = env[key]?.trim()
  return value && originOf(value) ? value : fallback
}

/**
 * Whether the build signs in through the Logto fallback: `resolveAuthConfig`
 * then always asks for `prompt=consent`, which no `VITE_AUTH_AUTHORITY`
 * build does.
 */
export function usesLogtoFallback(config: Pick<AuthConfig, 'prompt'>): boolean {
  return config.prompt === 'consent'
}

/**
 * Authentik's admin console for an issuer such as
 * `https://id.nationcam.com/application/o/nationcam/`: `{origin}/if/admin/`.
 * Null for an empty or invalid issuer.
 */
export function authentikAdminUrl(authority: string | null | undefined) {
  const origin = originOf(authority)
  return origin ? `${origin}/if/admin/` : null
}

export interface OpsLinks {
  /** Authentik's admin console; null when the build signs in through Logto. */
  identityAdmin: string | null
  command: string
  errors: string
}

export function resolveOpsLinks(
  config: Pick<AuthConfig, 'authority' | 'prompt'>,
  env: AuthEnv,
): OpsLinks {
  return {
    identityAdmin: usesLogtoFallback(config)
      ? null
      : (authentikAdminUrl(config.authority) ?? DEFAULT_IDENTITY_ADMIN_URL),
    command: envUrl(env, 'VITE_COMMAND_URL', DEFAULT_COMMAND_URL),
    errors: envUrl(env, 'VITE_ERRORS_URL', DEFAULT_ERRORS_URL),
  }
}

export interface FleetSnapshot {
  camerasLive: number
  camerasDown: number
  camerasPending: number
  streamsRunning: number
  streamsTotal: number
  adsRunning: number
}

/** An ad that is switched on and inside its start/end window at `now`. */
export function adIsRunning(
  ad: Pick<Ad, 'enabled' | 'starts_at' | 'ends_at'>,
  now: number,
): boolean {
  if (!ad.enabled) return false
  if (ad.starts_at && Date.parse(ad.starts_at) > now) return false
  if (ad.ends_at && Date.parse(ad.ends_at) <= now) return false
  return true
}

export function fleetSnapshot(
  videos: Array<Pick<Video, 'status'>>,
  streams: Array<Pick<StreamDetail, 'status'>>,
  ads: Array<Pick<Ad, 'enabled' | 'starts_at' | 'ends_at'>>,
  now: number,
): FleetSnapshot {
  const count = <T>(xs: Array<T>, f: (x: T) => boolean) => xs.filter(f).length
  return {
    camerasLive: count(videos, (v) => v.status === 'active'),
    camerasDown: count(
      videos,
      (v) => v.status === 'paused' || v.status === 'inactive',
    ),
    camerasPending: count(videos, (v) => v.status === 'pending'),
    streamsRunning: count(streams, (s) => s.status === 'running'),
    streamsTotal: streams.length,
    adsRunning: count(ads, (a) => adIsRunning(a, now)),
  }
}
