# Engineering decisions

## 2026-12-15 · Recover failed external stills from HLS (REL-1244)

Nevada 511 blocks the API's still requests while its streams remain accessible.
Only when a configured external still fails, try the newest complete HLS segment.
Go fetches every URL through the public-address client with redirects disabled.
Four concurrent attempts share a limit of one variant hop, 10 seconds and 8 MiB
of media per attempt. ffmpeg reads only piped media and returns one frame for
the usual dewarp and watermark. Restreamer and still eligibility stay unchanged.

## 2026-12-14 · One staff door: the /admin Ops tab

Staff were juggling seven `*.nationcam.com` addresses. People use two:
`nationcam.com` (site and customer dashboards) and `nationcam.com/admin`
(staff). The admin console's new Ops tab links every staff tool from there:
Overwatch, the developer docs, Authentik's admin console, camera fleet
command and GlitchTip. `id.nationcam.com` (sign-in) and
`streamer.nationcam.com` (camera ingest) stay as plumbing nobody types.
Logto's `auth.` and `admin.auth.` retire with the move to Authentik, and
`api.` is a duplicate of the same-origin `/api` proxy. The Authentik link is
the origin of the build's `VITE_AUTH_AUTHORITY` plus `/if/admin/`, so it
follows the provider rather than a hard-coded host; a Logto-fallback build
shows no identity card and keeps the old M2M hint on the Users tab.

## 2026-12-14 · REL-1239 · Public poster fallback

Cache public visibility for the same 10 seconds as HLS segments. Keep the
normal 60-second JPEG and a separate last good copy for up to 24 hours.
Key the fallback, retry delay and shared refresh by camera ID and a hash of
both source URLs and the projection so edits isolate old frames. After a
failed refresh, wait 30 seconds before retrying and serve that copy with
`X-Poster-Stale: 1` and a 30-second browser cache lifetime. Only a successful
fetch renews the copy. Without a frame, return 502 so GlitchTip still reports
the outage. Private snapshots and archived frames stay separate.

Nevada 511 returns 403 to the production container's IPv4 address even with
different user agents. The host's IPv6 request succeeds. A cold cache still
needs a successful fetch. Restoring these five cameras requires IPv6 egress
or a proxy for the API, or extracting stills from NDOT's HLS streams.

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
