// The admin console's Ops tab: where each staff tool lives, and the fleet
// numbers it shows. Pure, so vitest covers every build configuration.

import type { AuthConfig, AuthEnv } from '@/lib/authConfig'
import type { Ad, StreamDetail, Video } from '@/lib/types'

export const DEFAULT_IDENTITY_ADMIN_URL = 'https://id.nationcam.com/if/admin/'
export const DEFAULT_COMMAND_URL = 'https://command.nationcam.com'
export const DEFAULT_ERRORS_URL = 'https://errors.relentnet.dev'
export const DEFAULT_ANALYTICS_URL = 'https://analytics.relentnet.dev'

/** An https:// or http:// URL's parsed form, or null for anything else. */
function parseHttpUrl(url: string | null | undefined): URL | null {
  const trimmed = url?.trim()
  if (!trimmed || !/^https?:\/\//i.test(trimmed)) return null
  try {
    const u = new URL(trimmed)
    return u.protocol === 'https:' || u.protocol === 'http:' ? u : null
  } catch {
    return null
  }
}

/** An env URL when it is a valid http(s):// URL (serialized), else the fallback. */
function envUrl(env: AuthEnv, key: string, fallback: string): string {
  const parsed = parseHttpUrl(env[key])
  return parsed ? parsed.href : fallback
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
 * Authentik's admin console for an Authentik issuer such as
 * `https://id.nationcam.com/application/o/nationcam/`: `{origin}/if/admin/`.
 * Null for empty, invalid, or non-Authentik issuers.
 */
export function authentikAdminUrl(authority: string | null | undefined) {
  const parsed = parseHttpUrl(authority)
  if (!parsed || !parsed.pathname.includes('/application/o/')) return null
  return `${parsed.origin}/if/admin/`
}

export interface OpsLinks {
  /** Authentik's admin console; null when the build uses Logto or another OIDC provider. */
  identityAdmin: string | null
  command: string
  errors: string
  analytics: string
}

export function resolveOpsLinks(
  config: Pick<AuthConfig, 'authority' | 'prompt'>,
  env: AuthEnv,
): OpsLinks {
  return {
    identityAdmin: usesLogtoFallback(config)
      ? null
      : authentikAdminUrl(config.authority),
    command: envUrl(env, 'VITE_COMMAND_URL', DEFAULT_COMMAND_URL),
    errors: envUrl(env, 'VITE_ERRORS_URL', DEFAULT_ERRORS_URL),
    analytics: envUrl(env, 'VITE_ANALYTICS_URL', DEFAULT_ANALYTICS_URL),
  }
}

export interface FleetSnapshot {
  camerasActive: number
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
    camerasActive: count(videos, (v) => v.status === 'active'),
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
