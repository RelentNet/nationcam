# Engineering decisions

## 2026-12-14 · REL-1232 · GlitchTip error reports

The API records a stack at the first 5xx header or at panic recovery. Chi
middleware sends the route template, status and request ID so operators can
find the matching log without sending a raw request, response or panic value.
Those can contain camera credentials, signed media links or invite tokens.

The browser uses TanStack Router's existing React error boundaries and loads
the browser SDK only when a public DSN is configured. This preserves the
existing fallback UI and keeps the SDK out of server rendering.

## 2026-12-14 · Recorded video shown as coming soon on /construction

The construction page listed 7 / 30 / 90 days of recorded video on the three
plans and let a quote add Forever video at $99 per camera a month. Recorded
video (P8, DAN-582) is not built, so a customer paying by card would be paying
for something that does not exist: refund and chargeback risk, and a blocker
for switching Stripe on. The days now show on each plan as a "Coming soon"
line and a muted row in the comparison table, and Forever video is a card that
cannot be picked. `foreverVideo` was removed from `QuoteConfig` rather than
kept at `false`, so no estimate, summary or quote request can carry it. Put
both back when recorded video ships.
