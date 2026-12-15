import type * as SentrySdk from '@sentry/browser'

// Vite can drop the SDK import entirely in server builds and when disabled.
export const SENTRY_DSN: string | undefined = import.meta.env.VITE_SENTRY_DSN

type Capture = typeof SentrySdk.captureException

let sdk: Promise<Capture | null> | undefined

const REDACTIONS: Array<[RegExp, string]> = [
  // Camera sources may include a username and password before the host.
  [/(\b[a-z][a-z\d+.-]*:\/\/)[^\s"<>/?#]*@/gi, '$1[redacted]@'],
  // Sign-in codes, invite tokens and signed stream links use queries or fragments.
  [/(\/[^\s"<>?#]*)[?#][^\s"<>]*/g, '$1'],
  [/\bBearer\s+[\w.~+/=-]+/gi, 'Bearer [redacted]'],
  [/\beyJ[\w-]+\.[\w-]+\.[\w-]*/g, '[redacted]'],
  [/\bnc_(?:live|site)_[\w-]+/g, '[redacted]'],
  [/[\w.+-]+@[\w-]+\.[\w.-]+/g, '[redacted]'],
]

export function scrubText(text: string): string {
  return REDACTIONS.reduce((s, [re, to]) => s.replace(re, to), text)
}

/** What an event may carry: the error text and its stack, both redacted. */
export function scrubEvent<T extends SentrySdk.Event>(event: T): T {
  delete event.user
  delete event.request
  delete event.extra
  delete event.breadcrumbs
  if (event.message) event.message = scrubText(event.message)
  for (const ex of event.exception?.values ?? []) {
    if (ex.value) ex.value = scrubText(ex.value)
    for (const frame of ex.stacktrace?.frames ?? []) {
      if (frame.filename) frame.filename = scrubText(frame.filename)
      if (frame.abs_path) frame.abs_path = scrubText(frame.abs_path)
    }
  }
  return event
}

/** Starts error reporting in the browser. Does nothing without a DSN. */
export function initSentry(): Promise<Capture | null> {
  if (sdk) return sdk
  sdk = Promise.resolve(null)
  if (SENTRY_DSN && !import.meta.env.SSR) {
    sdk = import('@sentry/browser')
      .then((Sentry) => {
        const release =
          import.meta.env.VITE_SENTRY_RELEASE?.trim() ||
          import.meta.env.VITE_SOURCE_COMMIT?.trim()
        Sentry.init({
          dsn: SENTRY_DSN,
          ...(release && { release }),
          environment: import.meta.env.MODE,
          sendDefaultPii: false,
          tracesSampleRate: 0,
          // Named one by one: the defaults also record breadcrumbs, console
          // output, the page address and session pings.
          defaultIntegrations: false,
          integrations: [
            Sentry.eventFiltersIntegration(),
            Sentry.globalHandlersIntegration(),
            Sentry.linkedErrorsIntegration(),
            Sentry.dedupeIntegration(),
          ],
          maxBreadcrumbs: 0,
          beforeSend: scrubEvent,
        })
        return Sentry.captureException
      })
      // Reporting is best-effort: a blocked script must not break the page.
      .catch(() => null)
  }
  return sdk
}

/** Reports an error a React error boundary caught (the router's `onCatch`). */
export function captureBoundaryError(error: unknown): void {
  void initSentry().then((capture) => capture?.(error))
}
