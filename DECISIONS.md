# Engineering decisions

## 2026-12-15 · CI coverage and GlitchTip releases

CI checks both npm apps because Compose still builds the rollback SPA.
Only that app allows an empty test suite. The API's live and database
integration tests stay opt-in so pull requests need no credentials.

The browser and API use the public SENTRY_RELEASE label or fall back to
Coolify's SOURCE_COMMIT. The browser reads these at build time. The API
prefers runtime values and keeps the image values as a fallback when
Compose supplies empty strings. Nitro has no Sentry client.

## 2026-12-15 · Visual identity shift: Live US Camera Map + Sharp `0–2px` Interstate Highway Broadcast Control

Following a 3-world visual bake-off (Live Map Radar vs Interstate Highway Broadcast vs Daylight Atlas), Brandon selected the **Live Map Radar + Sharp `0px` Highway Broadcast** mashup to replace the generic dark-SaaS card aesthetic:

- **Sharp `0–2px` Interstate Broadcast tokens (`styles.css`, `__root.tsx`, `Button.tsx`, `Panel.tsx`, `Navbar.tsx`, `Footer.tsx`).** Switched display typography to `Barlow Condensed` (paired with `Inter` and `JetBrains Mono`), deepened dark surfaces to matte anodized carbon (`#08090B` / `#101216`) + stark chalk (`#F3F2EC`) + Federal Signal Orange (`#FF5A00`) + authentic Highway Sign Green (`#0B6E4F`) reserved strictly for real route plates, and raised light-mode small accent ink to `#B4390B` (5.31:1 contrast). Added a live client-hydrated UTC/CST broadcast clock to desktop `Navbar`.
- **Bundled zero-CDN 50-state Albers USA interactive map (`lib/usMapData.ts`, `lib/usMap.ts`, `components/map/UsCameraMap.tsx`, `RouteSign.tsx`).** Bundled pre-projected US Census Albers USA paths (50 states + DC + Alaska/Hawaii insets, 18.3 KB gzipped, zero runtime map CDN calls), matched `projectAlbersUsa`, camera clustering, regional zoom, keyboard accessibility, and strict case-sensitive road/bridge route parsing (`routePlateFor` never assigns fake highway numbers to indoor venues or beaches; Venice Marina explicitly maps to `LA-23`).
- **Live Map homepage & `/locations` (`LiveWall.tsx`, `RevenueLanes.tsx`, `routes/index.tsx`, `routes/locations/index.tsx`).** Homepage defaults to **Radar Map** (interactive US camera map + live Program Monitor without pre-roll + weather/lightning + DOT-safe `wallOffer` + 10-source Multiviewer) with 1-click toggle to **Master Wall** (10-channel Program Bus). `/locations` pairs a compact interactive map bidirectionally synced with state filter pills and search.
- **Commercial & editorial hairline ledgers (`/pricing`, `/free-camera`, `/contact`, `/about`, `/developers`, `/events`, `/notes`).** Eliminated rounded SaaS cards and Lucide icon-in-box triplets; swapped dead Bellagio `id: 20` out of `ConstructionHero` for live Clinton Mississippi River Bridge (`id: 59`); replaced macOS dots with a broadcast `OVERWATCH · 4 SOURCES` header; tracked failed stills on mount so broken images never display fake red live dots; kept Axis model numbers completely off public pricing pages.

## 2026-12-15 · Sitewide redesign: `/pricing` canonicalization, broadcast viewing pages & customer `/dashboard` shell

- **Universal `/pricing` + `/construction` 301 redirect.** Moved the commercial plans, Overwatch proof hero, configurator, quote form, and optional Stripe `StartNow` entry point from `/construction` to `/pricing` (broadened copy for job sites, marinas, yards, and commercial properties while preserving honest monthly pricing, separate hardware lines, and "Recorded video — Coming soon"). Updated nav/footer/home/free-camera/start/sitemap links to `/pricing`; `/construction` now issues a 301 redirect preserving valid `?plan=` values. Made all root surface predicates (`isAdFreeSurface`, `isWorkspaceSurface`, etc.) case-insensitive so `/Pricing` stays ad-free and `/Dashboard` hides the marketing footer.
- **Full-width public canvas without losing ad inventory.** Removed the empty `w-40` wrapper divs in `routes/__root.tsx` by placing sticky gutter classes directly on `<BannerSlot placement="left|right" />` (so 0px is wasted when no side banner is booked, while booked campaigns still render cleanly). Restored `placement="mobile"` (`hidden xl:flex`) on inline location/state slots alongside root `xl:hidden` to prevent duplicate desktop impressions.
- **Strict DOT sponsor compliance.** Gated `LocationsHeroSection` sponsor branding behind `allowSponsorBranding={isSponsorable({ stateSlug, sublocation })}` (default `false`), gated `OfferCard` via `wallOffer` exact slug allowlist (`louisiana/venice-marina`, `michigan/all-in-pickleball-gym---byron-center`), and replaced the global footer sponsor link with `support@nationcam.com` so DOT road-camera pages never display sponsor links.
- **Broadcast viewing & discovery overhaul.** Upgraded `/locations`, `/locations/$slug`, sublocation hubs, camera watch pages, archive, conditions, and `/cameras/popular` to the 1440px dark charcoal + single signal orange grammar with video-first watch headers, right telemetry rail, keyed `CameraPlayer` sessions, HTML-escaped embed snippets, and high-contrast poster scrims.
- **Customer `/dashboard` workspace shell.** Added `DashboardShell` (1600px sticky sidebar + focus-trapped mobile drawer with Ctrl+K coordination) and shared `Workspace` frame across `/dashboard`, Overwatch, site/camera detail, billing, start, and invite flows. Keyed all authenticated inner views by signed-in user identity (`identityKey(user)`) to prevent cross-user private thumbnail leaks, captured explicit `leaveTarget` on account removal, and gated initial load failures away from Personal creation fallbacks.

## 2026-12-15 · /admin console overhaul: app shell, command-center Ops, visual lists

- **App shell, not a marketing page.** `/admin` drops `.page-container`, the hero and the 14 stat tiles for a 1600px workspace with a sticky grouped sidebar (`AdminShell.tsx`; a section bar plus slide-over drawer under 1024px). The marketing footer is hidden on `/admin` only.
- **The tab is in the URL.** `?tab=` through `tabFromSearch` / `searchForTab` (`lib/adminNav.ts`); Ops is the default and keeps the bare `/admin` address, so existing links need no change.
- **One 30-day analytics request** feeds the sidebar badges, Ops and the Analytics tab's first paint (a ref-held promise in `routes/admin.tsx`). Refresh in Analytics and "Refresh all" force a new one.
- **Camera thumbnails come from our own API first** (`snapshot.jpg?w=320`: cached, watermarked, small), falling back to `streamPoster(src, …, still_src)`. Hotlinking a publisher's still or a raw multi-megabyte frame per row was the alternative.
- **Lifetime views show only for the report's top 10 cameras.** `/staff/cameras` carries no `view_count` and this change does not touch `api/`; adding the field there is the follow-up.
- **Ads rows never print `html_code`.** They show type, scope and placement badges, the click destination's domain, and lifetime plays / clicks / CTR. "Copy report" on a row is labelled lifetime (`formatSponsorReport(…, null, …)`); the windowed report stays in Analytics.
- **Row actions are always visible** in every admin list (they were hover-only, which hides them on touch). Streams sort by health by default: failed, then other non-running, then running.
- **Accounts has one primary action** (`New customer`); `Create Account` is secondary.

## 2026-12-15 · Route browser analytics through NationCam

Existing builds can set `VITE_ANALYTICS_URL` to the RelentNet dashboard.
Treat that origin like an empty setting so both use Traefik's `/_rn` routes
without changing the Ops link. A different HTTPS origin still selects a
custom tracker. Filter each event before sending so client-side navigation
into or out of `/admin` keeps staff URLs out of page views and referrers.

## 2026-12-15 · Replace PostHog with self-hosted Umami & add /admin Analytics tab

- **Self-hosted Umami (`analytics.relentnet.dev`).** Deployed Umami (Postgres + Node, ~200 MB RAM) in plain Docker Compose on Hetzner alongside GlitchTip (`errors.relentnet.dev`) to serve all RelentNet & client sites under one cookieless, MIT-licensed instance with a ~3.5 KB script (replacing the 220 KB `posthog-js` bundle).
- **Least-privilege API integration.** Created a `RelentNet` team and `team-view-only` `relentnet-reader` account for the Go API (`GET /v1/staff/analytics?days=7|30|90`), cached 60s in memory with graceful degradation when Umami is unconfigured or unreachable.
- **Native `/admin` Analytics tab.** Combines live Umami web traffic (visitors, pageviews, referrers, top pages, custom events, online count) with exact, unsampled Postgres sponsor billing (`ad_impressions` daily series + per-campaign one-click sponsor report copy), top cameras, and lead counts.

## 2026-12-15 · Brand alignment: full ROUTE NC shield in nav & matching camera watermark

- **Header/footer shield (`Logo.tsx`).** Kept the full `ROUTE NC` shield (`mode="full"`): the `nc`-only variant leaves the letters low in the shield with an empty top gap, whereas the full shield fills the silhouette cleanly.
- **Snapshot/poster watermark (`api/internal/handler/watermark.{svg,png}`).** Replaced the legacy yellow sun/Avenir Next `NationCam.com` pill with pure vector paths matching the full `ROUTE NC` shield + `NATIONCAM` wordmark (`#FFFFFF` / `#F97316` on `#0e1014` charcoal plate, 500×100 RGBA).

## 2026-12-15 · Visual polish: single orange brand accent, unobstructed hero, unified /construction

Live screenshots after PR #171 surfaced six visual flaws that local text checks missed:

- **No pre-roll ad blocking the homepage hero.** Removed `PrerollGate` from `LiveWall` on `/` so visitors immediately see a live camera; pre-roll stays on dedicated camera watch pages.
- **One brand accent (`#f97316` signal orange) on matte charcoal (`#0e1014`).** Replaced the clashing electric cyan (`#38BDF8`) and yellow `Recommended` pill so the UI matches the `ROUTE NC` orange/white shield logo, favicon, and watermark. Removed the solid-white active toggle box and solid-accent right-rail card.
- **Homepage right rail, flagship ranking, and dead-tile guard.** Right rail renders a balanced state directory; `pickWallCameras` prioritizes HD partner feeds and iconic skylines over low-res night overpasses; *Most watched* filters out poster-less cameras (preventing empty black cards); removed the redundant second weather wall at the bottom of `/`.
- **Single unified `/construction` configurator with real visual proof.** Replaced the duplicated `PlanPicker` + `QuoteBuilder` + `ComparePlans` stack (7,313px tall, 0 images) with a visual split hero showing four live NationCam camera posters inside an Overwatch wall frame, followed by one unified `Configurator` + sticky `QuoteSummary` + `QuoteForm`.

## 2026-12-15 · Live Wall redesign (Direction C) and pricing page

Brandon picked Direction C of the redesign mockups: the home page opens on a
six-camera wall. What that settled:

- **Theme.** Dark charcoal is the default (base `#121417`, sky accent
  `#38BDF8`); light is off-white with a cobalt accent (`#0052CC`). Space
  Grotesk for display and figures, Inter for text, JetBrains Mono for data.
  Three families is one more than REVIEW M08 allows; the brief asked for it.
  The logo keeps its orange through `--color-brand`, so it still matches the
  favicon and the watermark on every still. Gold is used for one thing, the
  "Recommended" badge.
- **Two measures.** Prose stays at 1080px. Put `wide` on a wrapper and
  everything inside uses 1440px (navbar, footer, home, construction). The wall
  itself runs edge to edge.
- **No side ad columns on the home page.** The wall needs the width, so `/`
  has one banner slot under the content at every width. Every other public
  page keeps its two 160px columns.
- **The sponsor offer is shown only on cameras we may sell.** `isSponsorable`
  in `lib/homeWall.ts` is an exact list, `CLEARED_SPONSOR_LOCATIONS`, of
  `state/location` slugs (Venice Marina and All In Pickleball today), added
  to by hand when the right is agreed. Nothing is inferred: a host website is
  not permission (Colorado DOT's COtrip is a host website), and neither is a
  slug that starts like a cleared one. Every other camera offers "Host a free
  camera". Sponsoring is $150 a month shared
  or $300 exclusive, the figures in the approved mockup; they are constants in
  that file, not a price list in the API.
- **`/contact?topic=sponsor`** is the sponsor inquiry. `/contact` alone is
  still the host application, which asks for a camera's address and would
  have been a dead end for a sponsor. It posts to the same submissions
  endpoint as kind `contact`, so it shows in the existing Contact inbox.
- **Prices are monthly only and come from `constructionPricing.ts`.** A plan
  is software ($79 / $229 / $349 per camera); the camera is a separate line
  (your own for $0, an Axis kit rented or bought). Nothing says a plan
  includes hardware, and no annual price exists. Recorded video stays "Coming
  soon".
- **"Recommended", not "Most popular".** We have no sales count to back the
  second.
- **Other services' prices** on `/construction` are only the published
  figures in `docs/overwatch-vs-earthcam.md` (TrueLook, Evercam; EarthCam
  publishes none), with the date they were read. No savings claim is made.
- **One quote configuration per page.** `ConstructionPage` owns it; the plan
  cards and estimator at the top and the builder and quote form below edit
  the same object, so the total a visitor sees is the one that is sent. The
  quote request's payload did not change.
- **Section numbers and decorative eyebrows are gone** from public pages
  (`SectionHead` lost `number`). Step numbers stay where the steps really are
  a sequence.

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
