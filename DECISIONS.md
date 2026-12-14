# Engineering decisions

## 2026-12-14 · REL-1232 · GlitchTip error reports

The API records a stack at the first 5xx header or at panic recovery. Chi
middleware sends the route template, status and request ID so operators can
find the matching log without sending a raw request, response or panic value.
Those can contain camera credentials, signed media links or invite tokens.

The browser uses TanStack Router's existing React error boundaries and loads
the browser SDK only when a public DSN is configured. This preserves the
existing fallback UI and keeps the SDK out of server rendering.
