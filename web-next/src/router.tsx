import {
  ErrorComponent,
  createRouter as createTanStackRouter,
} from '@tanstack/react-router'
import { routeTree } from './routeTree.gen'
import { SENTRY_DSN, captureBoundaryError, initSentry } from '@/lib/sentry'

export function getRouter() {
  // Browser error reporting; does nothing on the server or without a DSN.
  void initSentry()

  const router = createTanStackRouter({
    routeTree,
    scrollRestoration: true,
    defaultPreload: 'intent',
    defaultPreloadStaleTime: 0,
    // Only a route with an error component gets an error boundary, and only
    // that boundary calls onCatch. No route has one, so reporting brings the
    // router's own default; without a DSN the router is as it was.
    ...(SENTRY_DSN
      ? {
          defaultErrorComponent: ErrorComponent,
          defaultOnCatch: captureBoundaryError,
        }
      : {}),
  })

  return router
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof getRouter>
  }
}
