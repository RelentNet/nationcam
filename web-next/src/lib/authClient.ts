// The browser half of sign-in (DAN-609): one oidc-client-ts UserManager for
// whichever OIDC provider the build was configured with (lib/authConfig.ts).
// Authorization code + PKCE, no client secret; the session (tokens included)
// lives in localStorage so it is shared between tabs and survives a restart;
// renewal is by refresh token only, never an iframe.
//
// Only components/auth/AuthSync.tsx imports this file, and that component is
// loaded lazily, so oidc-client-ts stays out of the main bundle.
import {
  ErrorResponse,
  UserManager,
  WebStorageStateStore,
} from 'oidc-client-ts'
import type { User } from 'oidc-client-ts'
import { needsRenewal, resolveAuthConfig } from '@/lib/authConfig'

export const authConfig = resolveAuthConfig(import.meta.env)

/** Token-request extras: a provider that takes `resource` needs it on every
 *  grant, not only on the authorize request. */
const tokenParams = authConfig.resource
  ? { resource: authConfig.resource }
  : undefined

let manager: UserManager | null = null

export function userManager(): UserManager {
  manager ??= new UserManager({
    authority: authConfig.authority,
    client_id: authConfig.clientId,
    redirect_uri: `${window.location.origin}/callback`,
    post_logout_redirect_uri: window.location.origin,
    response_type: 'code',
    scope: authConfig.scopes,
    resource: authConfig.resource ?? undefined,
    prompt: authConfig.prompt ?? undefined,
    extraTokenParams: tokenParams,
    userStore: new WebStorageStateStore({ store: window.localStorage }),
    // Renewal happens in freshUser(), on demand; nothing runs on a timer and
    // nothing opens an iframe.
    automaticSilentRenew: false,
    monitorSession: false,
    loadUserInfo: false,
  })
  return manager
}

/** localStorage key prefix of the stored session, for cross-tab sync. */
export const USER_STORE_PREFIX = 'oidc.user:'

let callback: Promise<void> | null = null

/** Finish the code exchange on /callback. Runs once however often it is
 *  asked (React StrictMode mounts effects twice; the code is single use). */
export function completeSignIn(): Promise<void> {
  callback ??= userManager()
    .signinRedirectCallback()
    .then(() => undefined)
  return callback
}

function isExpired(user: User): boolean {
  return needsRenewal(user.expires_at, Date.now(), 0)
}

let renewing: Promise<User | null> | null = null

async function renew(): Promise<User | null> {
  const mgr = userManager()
  const before = await mgr.getUser()
  if (!before) return null
  if (!before.refresh_token) {
    // Nothing to renew with: usable until it expires, then signed out.
    if (!isExpired(before)) return before
    await mgr.removeUser()
    return null
  }
  try {
    return await mgr.signinSilent({
      resource: authConfig.resource ?? undefined,
      extraTokenParams: tokenParams,
    })
  } catch (err) {
    // Another tab may have renewed first and rotated the refresh token away
    // from under this one: its result is in the shared store.
    const latest = await mgr.getUser()
    if (
      latest &&
      latest.refresh_token !== before.refresh_token &&
      !isExpired(latest)
    ) {
      return latest
    }
    if (err instanceof ErrorResponse) {
      // The provider refused the refresh token (revoked, expired, signed out
      // elsewhere). The session is over: drop it so the app reads signed-out
      // instead of retrying a token that can never work.
      await mgr.removeUser()
      return null
    }
    // Network trouble says nothing about the session; keep it.
    throw err
  }
}

/**
 * The signed-in user with an access token good for at least another minute,
 * renewed by refresh token first when it is not. Null when signed out, or
 * when the provider refused the renewal (the session is then removed).
 * Rejects only when a needed renewal could not reach the provider.
 */
export async function freshUser(): Promise<User | null> {
  const user = await userManager().getUser()
  if (!user) return null
  if (!needsRenewal(user.expires_at, Date.now())) return user
  renewing ??= renew().finally(() => {
    renewing = null
  })
  return renewing
}

/** A currently valid access token, or null. Never rejects. */
export async function freshAccessToken(): Promise<string | null> {
  try {
    return (await freshUser())?.access_token ?? null
  } catch {
    // Renewal could not reach the provider: the token in hand still works
    // until it actually expires.
    const user = await userManager()
      .getUser()
      .catch(() => null)
    return user && !isExpired(user) ? user.access_token : null
  }
}
