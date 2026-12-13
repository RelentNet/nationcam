// Sign-in provider settings (DAN-609). The web app signs in through any
// standard OIDC provider chosen at build time; nothing here names one. Pure
// functions only, so vitest covers both configurations without a browser.

export interface AuthConfig {
  /** OIDC issuer; discovery is read from under it. */
  authority: string
  clientId: string
  /** Space-delimited scopes asked for at sign-in. */
  scopes: string
  /** Sent as the `resource` parameter when the provider needs one. */
  resource: string | null
  /** Sent as the `prompt` parameter when the provider needs one. */
  prompt: string | null
  /** Access-token claim that marks a NationCam admin, and the value in it. */
  adminClaim: string
  adminValue: string
  /** The provider's own profile page, or null when there is none to link. */
  accountUrl: string | null
}

export type AuthEnv = Record<string, string | undefined>

export const DEFAULT_SCOPES = 'openid profile email offline_access'

/** Renew an access token this close (seconds) to its expiry. */
export const RENEW_WITHIN_SECONDS = 60

function read(env: AuthEnv, key: string): string | null {
  const value = env[key]?.trim()
  return value ? value : null
}

/**
 * Resolve the `VITE_AUTH_*` build variables. With `VITE_AUTH_AUTHORITY` unset
 * the build targets Logto from the older `VITE_LOGTO_*` variables, exactly as
 * before the switch: the same endpoint, app id and API resource, the `admin`
 * scope, and `prompt=consent` (Logto only issues a refresh token with it).
 */
export function resolveAuthConfig(env: AuthEnv): AuthConfig {
  const adminClaim = read(env, 'VITE_AUTH_ADMIN_CLAIM') ?? 'scope'
  const adminValue = read(env, 'VITE_AUTH_ADMIN_VALUE') ?? 'admin'
  const authority = read(env, 'VITE_AUTH_AUTHORITY')

  if (authority) {
    return {
      authority,
      clientId: read(env, 'VITE_AUTH_CLIENT_ID') ?? '',
      scopes: read(env, 'VITE_AUTH_SCOPES') ?? DEFAULT_SCOPES,
      resource: read(env, 'VITE_AUTH_RESOURCE'),
      prompt: null,
      adminClaim,
      adminValue,
      accountUrl: read(env, 'VITE_AUTH_ACCOUNT_URL'),
    }
  }

  const endpoint = (
    read(env, 'VITE_LOGTO_ENDPOINT') ?? 'http://localhost:3301'
  ).replace(/\/+$/, '')
  return {
    authority: `${endpoint}/oidc`,
    clientId: read(env, 'VITE_LOGTO_APP_ID') ?? '',
    scopes: read(env, 'VITE_AUTH_SCOPES') ?? `${DEFAULT_SCOPES} admin`,
    resource:
      read(env, 'VITE_LOGTO_API_RESOURCE') ?? 'https://api.nationcam.com',
    prompt: 'consent',
    adminClaim,
    adminValue,
    accountUrl: read(env, 'VITE_AUTH_ACCOUNT_URL') ?? `${endpoint}/account`,
  }
}

/**
 * The claims of a JWT, unverified. UI gating only: the API checks every
 * token itself. Null for anything that is not a decodable JWT.
 */
export function tokenClaims(token: string): Record<string, unknown> | null {
  try {
    const payload = token.split('.')[1]
    if (!payload) return null
    const b64 = payload.replace(/-/g, '+').replace(/_/g, '/')
    const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))
    const claims: unknown = JSON.parse(new TextDecoder().decode(bytes))
    return claims !== null && typeof claims === 'object'
      ? (claims as Record<string, unknown>)
      : null
  } catch {
    return null
  }
}

/**
 * Whether a claim carries a value, by the API's own rule (`claimHasValue` in
 * api/internal/middleware/auth.go): a string matches when one of its
 * space-separated words, or the whole string, is the value; an array matches
 * when one element equals the value exactly (a group name may contain
 * spaces). Anything else grants nothing.
 */
export function claimHasValue(claim: unknown, value: string): boolean {
  if (value === '') return false
  if (typeof claim === 'string') {
    return claim === value || claim.split(/\s+/).includes(value)
  }
  if (Array.isArray(claim)) return claim.includes(value)
  return false
}

/**
 * Whether the access token marks its holder as an admin. Fails closed on a
 * missing or malformed token or claim.
 */
export function tokenIsAdmin(
  token: string | null | undefined,
  config: Pick<AuthConfig, 'adminClaim' | 'adminValue'>,
): boolean {
  if (!token) return false
  const claims = tokenClaims(token)
  if (!claims) return false
  return claimHasValue(claims[config.adminClaim], config.adminValue)
}

/**
 * Whether a token that expires at `expiresAt` (epoch seconds) needs renewing
 * before use. A token with no known expiry is used as it is.
 */
export function needsRenewal(
  expiresAt: number | null | undefined,
  nowMs: number,
  withinSeconds: number = RENEW_WITHIN_SECONDS,
): boolean {
  if (expiresAt == null) return false
  return expiresAt - nowMs / 1000 <= withinSeconds
}
