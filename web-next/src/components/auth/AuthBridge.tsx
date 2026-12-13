import { useRouterState } from '@tanstack/react-router'
import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useMemo,
  useState,
} from 'react'
import type { AuthValue } from '@/hooks/useAuth'
import { AuthContext, signedOutAuth } from '@/hooks/useAuth'
import {
  clearSignedInHint,
  hasSignedInHint,
  setSignedInHint,
} from '@/lib/authHint'

// The only reference to the sign-in client on public pages, and it is dynamic.
const AuthSync = lazy(() => import('@/components/auth/AuthSync'))

function isAuthPath(pathname: string): boolean {
  return (
    pathname === '/dashboard' ||
    pathname.startsWith('/dashboard/') ||
    pathname === '/admin' ||
    pathname.startsWith('/admin/') ||
    pathname === '/callback' ||
    pathname === '/invite'
  )
}

/**
 * Lightweight auth context for every page. It reports signed-out until the
 * sign-in client (oidc-client-ts) is needed, and loads it (lazily, once,
 * sticky) when:
 *  - the route is /dashboard, /admin, /callback or /invite,
 *  - this browser carries the signed-in hint (lib/authHint.ts), or
 *  - the visitor clicks Sign In (the click queues a login that runs as soon
 *    as the client is ready).
 * Children are never remounted when the client arrives; the real state is
 * mirrored in through context.
 */
export default function AuthBridge({
  children,
}: {
  children: React.ReactNode
}) {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const onAuthRoute = isAuthPath(pathname)
  const [enabled, setEnabled] = useState(false)
  const [pendingLogin, setPendingLogin] = useState(false)
  const [real, setReal] = useState<AuthValue | null>(null)

  useEffect(() => {
    if (enabled) return
    if (onAuthRoute || hasSignedInHint()) setEnabled(true)
  }, [enabled, onAuthRoute])

  const onValue = useCallback((v: AuthValue) => {
    setReal(v)
    if (!v.isLoading) {
      if (v.isAuthenticated) setSignedInHint()
      else clearSignedInHint()
    }
  }, [])
  const onLoginHandled = useCallback(() => setPendingLogin(false), [])

  const value = useMemo<AuthValue>(() => {
    if (real) return real
    const loading = onAuthRoute || enabled
    return {
      ...signedOutAuth,
      isLoading: loading,
      isAdminLoading: loading,
      login: () => {
        setPendingLogin(true)
        setEnabled(true)
      },
    }
  }, [real, onAuthRoute, enabled])

  return (
    <AuthContext.Provider value={value}>
      {enabled ? (
        <Suspense fallback={null}>
          <AuthSync
            onValue={onValue}
            isCallback={pathname === '/callback'}
            pendingLogin={pendingLogin}
            onLoginHandled={onLoginHandled}
          />
        </Suspense>
      ) : null}
      {children}
    </AuthContext.Provider>
  )
}
