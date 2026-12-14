import { useNavigate } from '@tanstack/react-router'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { User } from 'oidc-client-ts'
import type { AuthValue, UserInfo } from '@/hooks/useAuth'
import {
  USER_STORE_PREFIX,
  authConfig,
  completeSignIn,
  freshAccessToken,
  freshUser,
  userManager,
} from '@/lib/authClient'
import { tokenIsAdmin } from '@/lib/authConfig'
import { clearSignedInHint } from '@/lib/authHint'
import { readStoredInviteToken } from '@/lib/inviteToken'
import { readParkedPlan } from '@/lib/onboarding'
import { afterSignInPath } from '@/lib/overwatchHost'

function text(value: unknown): string | null {
  return typeof value === 'string' && value !== '' ? value : null
}

interface SessionState {
  /** True until the stored session has been read (and, on /callback, the
   *  code exchange has finished). */
  loading: boolean
  user: User | null
}

/**
 * Auth state from the OIDC client. `getToken`, `login` and `logout` keep one
 * identity for the life of the page, and a token renewal changes nothing a
 * screen can see, so effects keyed on them do not re-run.
 */
function useRealAuth(isCallback: boolean): AuthValue {
  const [state, setState] = useState<SessionState>({
    loading: true,
    user: null,
  })
  // Only the first render's route decides whether a code exchange runs.
  const startedOnCallback = useRef(isCallback)

  useEffect(() => {
    const mgr = userManager()
    let cancelled = false
    const set = (user: User | null) => {
      if (!cancelled) setState({ loading: false, user })
    }

    const onLoaded = (user: User) => set(user)
    const onUnloaded = () => set(null)
    mgr.events.addUserLoaded(onLoaded)
    mgr.events.addUserUnloaded(onUnloaded)

    // Another tab signed in, renewed or signed out: the store is shared.
    const onStorage = (e: StorageEvent) => {
      if (e.key === null || e.key.startsWith(USER_STORE_PREFIX)) {
        mgr
          .getUser()
          .then(set)
          .catch(() => {})
      }
    }
    window.addEventListener('storage', onStorage)

    const init = async () => {
      if (startedOnCallback.current) {
        try {
          await completeSignIn()
        } catch (err) {
          // A reloaded or hand-typed /callback, or a refused sign-in. Carry
          // on with whatever session there is; the next page shows sign-in.
          console.error('sign-in did not complete', err)
        }
      }
      try {
        set(await freshUser())
      } catch {
        // The provider could not be reached to renew. Keep the stored
        // session; getToken retries when a call needs a token.
        set(await mgr.getUser().catch(() => null))
      }
      mgr.clearStaleState().catch(() => {})
    }
    void init()

    return () => {
      cancelled = true
      mgr.events.removeUserLoaded(onLoaded)
      mgr.events.removeUserUnloaded(onUnloaded)
      window.removeEventListener('storage', onStorage)
    }
  }, [])

  const { loading, user: session } = state
  const isAuthenticated = session !== null
  const accessToken = session?.access_token ?? null

  // Admin gate, from the configured claim of the access token. UI gating
  // only; the API enforces it. Closed while loading and on any odd token.
  const isAdmin = useMemo(
    () => tokenIsAdmin(accessToken, authConfig),
    [accessToken],
  )

  const profile = session?.profile
  const sub = profile?.sub ?? null
  const name = text(profile?.name)
  const picture = text(profile?.picture)
  const email = text(profile?.email)
  const username =
    text(profile?.['username']) ?? text(profile?.preferred_username)
  // Rebuilt only when a field changes, not on every token renewal.
  const user = useMemo<UserInfo | null>(
    () => (sub === null ? null : { sub, name, picture, email, username }),
    [sub, name, picture, email, username],
  )

  const login = useCallback(() => {
    userManager()
      .signinRedirect()
      .catch((err: unknown) => {
        console.error('sign-in could not start', err)
      })
  }, [])

  const logout = useCallback(() => {
    clearSignedInHint()
    const mgr = userManager()
    mgr.signoutRedirect().catch(async () => {
      // No end-session endpoint, or it could not be reached: still end the
      // session in this browser.
      await mgr.removeUser().catch(() => {})
      window.location.assign(window.location.origin)
    })
  }, [])

  /** The access token the API checks, renewed first when it is about to
   *  expire. Null when signed out. */
  const getToken = useCallback(() => freshAccessToken(), [])

  return useMemo(
    () => ({
      isAuthenticated,
      isLoading: loading,
      isAdmin,
      isAdminLoading: loading,
      user,
      login,
      logout,
      getToken,
    }),
    [isAuthenticated, loading, isAdmin, user, login, logout, getToken],
  )
}

interface SyncProps {
  onValue: (v: AuthValue) => void
  isCallback: boolean
  pendingLogin: boolean
  onLoginHandled: () => void
}

/**
 * The lazily loaded half of auth: owns the OIDC client and mirrors its state
 * into the lightweight AuthBridge context. Everything that imports
 * oidc-client-ts lives behind this file.
 */
export default function AuthSync({
  onValue,
  isCallback,
  pendingLogin,
  onLoginHandled,
}: SyncProps) {
  const value = useRealAuth(isCallback)
  const navigate = useNavigate()

  useEffect(() => {
    onValue(value)
  }, [onValue, value])

  // A visitor clicked Sign In before the client was loaded: do it now.
  useEffect(() => {
    if (pendingLogin && !value.isLoading) {
      onLoginHandled()
      value.login()
    }
  }, [pendingLogin, value, onLoginHandled])

  // Once the code exchange on /callback has settled: back to /invite when an
  // invite token is parked in sessionStorage (DAN-382), else the setup
  // checklist when a plan picked before sign-in is parked (DAN-627), else the
  // wall on the Overwatch address (DAN-585), else /dashboard.
  useEffect(() => {
    if (isCallback && !value.isLoading) {
      navigate({
        to: afterSignInPath(
          window.location.hostname,
          readStoredInviteToken() !== null,
          readParkedPlan() !== null,
        ),
        replace: true,
      })
    }
  }, [isCallback, value.isLoading, navigate])

  return null
}
