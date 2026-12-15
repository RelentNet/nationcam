# AGENTS.md

## Project Overview

NationCam — a live camera aggregation platform. React 19 + TanStack Start (SSR on Nitro) in `web-next/`, backed by a custom Go API (Chi router) with PostgreSQL and Redis. The original client-only SPA in `web/` (nginx) is kept built and running purely as a rollback target. Authentication via self-hosted Logto (OIDC), deployed as a separate Coolify service. The main stack is deployed via Docker Compose on Coolify.

## Architecture

```
Browser ──▶ web-next (TanStack Start SSR on Nitro)
               │
               ├── /api/*  ──▶  Go API (Chi) ──▶ PostgreSQL + Redis
               │     (signed-in /api/v1 calls with the session's bearer
               │      token, and media: streams, stills, uploads)
               │                  └─ /api/streams/* ──▶ Restreamer Core API
               │
               ├── /_site/* ─▶  Go API /v1/catalogue/* with the website's own
               │                credential (public reads for browsers that are
               │                not signed in; the key stays on the web server)
               │
               └── /*      ──▶  server-rendered React
                                (/dashboard, /admin, /callback are ssr:false —
                                 shell renders, page mounts client-side)

Server loaders ──▶ http://api:8080/v1/catalogue/* (internal, never the public
                   URL), as the website: Bearer nc_site_<SITE_API_KEY> plus
                   X-Site-Visitor

Browser ──▶ auth.nationcam.com ──▶ Logto (separate Coolify service, not in this compose)

Browser ──▶ overwatch.nationcam.com ──▶ the same web-next app on a second host
                                        name: `/` → 302 /dashboard/overwatch,
                                        every response `X-Robots-Tag: noindex`
                                        (see "Overwatch address")
```

### Services (Docker Compose — 5 total)

| Service    | Image / Build            | Purpose                          | Port  |
| ---------- | ------------------------ | -------------------------------- | ----- |
| `postgres` | postgres:17-alpine       | App database (states, videos)     | 5432  |
| `redis`    | redis:7-alpine           | Response cache (5-min TTL)        | 6379  |
| `api`      | ./api (Go, built)        | Custom REST API                   | 8080  |
| `web-next` | ./web-next (Node/Nitro)  | SSR frontend + /api/ proxy        | 3000  |
| `web`      | ./web (nginx + SPA)      | Legacy SPA — rollback target only | 80    |

**Cutover / rollback.** The domain `https://nationcam.com` lives on `web-next`.
To roll back, move that domain back onto `web` in Coolify's general tab and
redeploy — both services stay built and running, so it is a config flip with no
code change.

### Auth Flow

1. User clicks "Sign In" on admin page
2. Browser redirects to the sign-in provider the build was configured with (`/callback` route handles return): any OIDC provider, authorization code + PKCE through `oidc-client-ts`; Logto at `auth.nationcam.com` unless `VITE_AUTH_AUTHORITY` is set — see "Web sign-in" under "Sign-in provider settings"
3. The provider issues a JWT access token (Logto: scoped to the API resource `https://api.nationcam.com`; Authentik: `aud` = the client id)
4. Frontend sends `Authorization: Bearer <token>` on admin write requests
5. Go API validates JWT via Logto's JWKS endpoint (cached 1 hour), checking `exp`/`nbf`/`iss`/`aud`
6. `RequireAdmin` requires the `admin` permission in the token's `scope` claim (space-delimited) — write endpoints fail closed with 403 without it
7. `RequireUser` (the owner endpoints under `/me`, the account and invite endpoints) accepts any validated token that carries a `sub`, whatever its scope — the `sub` is the user id matched against account members — and answers 401 otherwise. See "Owner accounts and review" and "Accounts and members" below

**Admin RBAC — required Logto console setup.** `RequireAdmin` keys on the `scope`
claim of the API-resource access token. Logto only puts a permission there if it
is (a) defined on the API resource, (b) granted to the user via a role, **and**
(c) requested by the client. All three are required:

1. API resources → `https://api.nationcam.com` → Permissions → add `admin`
   ("Full administrative access to NationCam write endpoints").
2. Roles → create `admin` → assign the `admin` permission from that API resource.
3. Users → your account → Roles → assign `admin`.
4. The client must ask for the `admin` scope: `resolveAuthConfig` in
   `web-next/src/lib/authConfig.ts` adds it in the Logto fallback (and
   `web/src/components/LogtoProvider.tsx` → `scopes` must include `'admin'`).
   Logto's *scope subset rule* means a token can only carry scopes the client
   asked for at sign-in, so without this the claim is empty no matter what roles
   the user has. Existing sessions must sign out and back in after this changes.

Symptom if any step is missing: every admin write endpoint returns
`403 {"error":"forbidden","detail":"missing required permission: admin"}`, and
the API logs `WARN admin access denied` with the scopes it actually saw.

Logto is a **separate Coolify service** (not part of this docker-compose stack). The Go API reaches Logto via the public URL (`https://auth.nationcam.com`), not an internal Docker network address.

#### Sign-in provider settings

How the API checks a sign-in token is configuration, not code (DAN-609, the
first step of moving sign-in from Logto to Authentik). Five optional `AUTH_*`
variables on the `api` service; unset, each takes the Logto value, so a deploy
that sets none of them behaves exactly as before.

| Variable | What it is | Default (Logto) | Authentik example |
| --- | --- | --- | --- |
| `AUTH_ISSUER` | The exact `iss` a token must carry (compared as written, trailing slash included) | `{LOGTO_ENDPOINT}/oidc` | `https://id.example.com/application/o/nationcam/` |
| `AUTH_JWKS_URL` | Where the signing keys are | `{LOGTO_ENDPOINT}/oidc/jwks`; with `AUTH_ISSUER` set and this unset, the `jwks_uri` in `{AUTH_ISSUER}/.well-known/openid-configuration` | leave unset, or `https://id.example.com/application/o/nationcam/jwks/` |
| `AUTH_AUDIENCE` | The expected `aud` | `LOGTO_API_RESOURCE` | the provider's client id |
| `AUTH_ADMIN_CLAIM` | The claim that carries the NationCam staff permission | `scope` | `groups` |
| `AUTH_ADMIN_VALUE` | The value in that claim that means staff | `admin` | `NationCam Staff` (the group's name) |

- **One staff decision.** `validateToken` in `middleware/auth.go` applies
  `claimHasValue(configured claim, configured value)` once and puts the answer
  in the request context; `IsAdmin` reads it. `RequireAdmin`,
  `RequireAPIKeyOrAdmin`, `GET /me`'s `is_admin` and the v1 principal's `admin`
  scope (`apiv1/principal.go`) all call `IsAdmin`, so the two API surfaces
  cannot disagree. Add no second check of a claim anywhere.
- **Claim shapes.** Any claim may be a space-delimited string (`scope`) or a
  JSON array of strings (`groups`). A string matches when one of its
  space-separated words, or the whole string, is the value; an array matches
  when one element equals the value exactly, so a group name may contain
  spaces. Anything else (missing, a number, an object) grants nothing.
- **Discovery** happens on the first token, not at boot, and makes no call
  when `AUTH_JWKS_URL` is set or nothing is. The document must name the same
  issuer (a trailing slash aside). If it cannot be read, the API still starts
  and every sign-in token is refused (requests are treated as signed out: 401
  on user routes, 403 on admin ones) until it can; account API tokens, the
  website's key and the API keys are not affected.
- The API logs one `sign-in token checking configured` line at boot with the
  five resolved values (none is a secret).
- **Not done yet for the move.** These settings only change how the API
  checks a token. Still Logto-only, each a later step:
  - the legacy `web/` SPA (`@logto/react`): it can only sign in through
    Logto, so it stops being a working rollback target for signed-in use the
    moment the API checks another provider's tokens (`web-next` is done, see
    "Web sign-in" below);
  - stored user ids: `owner_id`, `created_by`, `account_members.user_id`,
    `accounts.personal_owner_id` and the invite columns hold Logto `sub`
    values, and the same person has a different `sub` at another provider, so
    memberships and ownership need a mapping or a migration;
  - the admin Users panel (`logtoadmin`, `/admin/users`, `/admin/roles`),
    which reads Logto's Management API;
  - moving the existing users themselves into the new provider.
  Do not point production at another provider until those exist: every
  current user would lose their cameras and accounts.

**Web sign-in** (DAN-609). `web-next` signs in through any standard OIDC
provider with `oidc-client-ts` (authorization code + PKCE S256, public client,
no secret); `@logto/react` is gone from it. Which provider is build-time
configuration, baked into the client bundle like the `VITE_LOGTO_*` values
always were. `docker-compose.yml` passes each `VITE_AUTH_*` build arg from the
Coolify variable in the second column.

| Build arg | Coolify variable | What it is | Default | Authentik (production target) |
| --- | --- | --- | --- | --- |
| `VITE_AUTH_AUTHORITY` | `AUTH_AUTHORITY` | Issuer; discovery is read from under it | unset = the Logto fallback below | `https://id.nationcam.com/application/o/nationcam/` |
| `VITE_AUTH_CLIENT_ID` | `AUTH_CLIENT_ID` | Public client id | — | the Authentik provider's client id |
| `VITE_AUTH_SCOPES` | `AUTH_SCOPES` | Scopes asked for at sign-in | `openid profile email offline_access` | `openid profile email offline_access nationcam` |
| `VITE_AUTH_RESOURCE` | `AUTH_RESOURCE` | Sent as the `resource` parameter (authorize and every token request) when set | none | leave unset |
| `VITE_AUTH_ADMIN_CLAIM` | `AUTH_ADMIN_CLAIM` (the api's) | Access-token claim that shows `/admin` | `scope` | `groups` |
| `VITE_AUTH_ADMIN_VALUE` | `AUTH_ADMIN_VALUE` (the api's) | The value in it | `admin` | the staff group's name |
| `VITE_AUTH_ACCOUNT_URL` | `AUTH_ACCOUNT_URL` | The provider's profile page, the user menu's "Account Settings" link | no link | optional |

- **Logto fallback.** With `VITE_AUTH_AUTHORITY` empty the build targets
  Logto from the three older args: authority `{VITE_LOGTO_ENDPOINT}/oidc`,
  client id `VITE_LOGTO_APP_ID`, resource `VITE_LOGTO_API_RESOURCE`, scopes
  the default plus `admin`, `prompt=consent` (Logto issues a refresh token
  only with it), account link `{VITE_LOGTO_ENDPOINT}/account`. A deploy that
  sets none of the new variables keeps signing in through Logto. The session
  is stored by the new client under a new key, so everyone signs in once more
  after the deploy that ships it.
- **Files.** `lib/authConfig.ts` (pure, unit-tested: `resolveAuthConfig`, the
  admin-claim reader `tokenIsAdmin`/`claimHasValue` — the same rule as the
  API's — and `needsRenewal`), `lib/authClient.ts` (the one `UserManager`;
  session in localStorage, shared between tabs), `components/auth/AuthSync.tsx`
  (lazy; mirrors the client's state into `AuthBridge`'s context and finishes
  the code exchange on `/callback`), `components/auth/AuthBridge.tsx` (loads
  `AuthSync` only on `/dashboard`, `/admin`, `/callback`, `/invite`, with the
  signed-in hint, or on a Sign In click), `hooks/useAuth.ts` (the context;
  its shape did not change).
- **The bearer** is the provider's access token (a JWT), sent exactly where
  the Logto API-resource token was. `getToken()` returns one good for at
  least 60 s: closer to expiry than that, it is renewed by refresh token
  first (one renewal at a time; no timer, no iframe). If the provider refuses
  the refresh token the stored session is removed and the app reads
  signed-out (hint cleared, sign-in prompt); if the provider cannot be
  reached the session is kept and the token in hand is used until it expires.
- **`isAdmin`** is read from the access token's configured claim — UI gating
  only, the API decides. `user.sub` is the id token's `sub`, which is not the
  NationCam user id at every provider (Authentik carries that as `nc_uid`):
  take the user id from the API (`/me`, v1 credential answers), never from
  `useAuth().user`.
- **Redirect URIs** to register at the provider: `{origin}/callback`;
  post-logout returns to `{origin}`.
- `web/` (the legacy rollback SPA) is untouched and still Logto-only.

### Deployment (Coolify)

**Domains** — set in Coolify's general tab per service (NOT env vars):
- `web-next`: `https://nationcam.com` (port 3000), and `https://overwatch.nationcam.com`
  as a second domain on the same service (see "Overwatch address")
- `web`: no domain — legacy SPA kept only as a rollback target
- `api`: `https://api.nationcam.com` (optional — the frontend reaches the API via the same-origin `/api/*` proxy)

Logto is deployed as a separate Coolify service with its own domains:
- Auth endpoint: `https://auth.nationcam.com`
- Admin console: `https://admin.auth.nationcam.com`

Coolify auto-generates `SERVICE_URL_WEB`, `SERVICE_URL_API`, etc. The docker-compose references `SERVICE_URL_WEB` for CORS origins.

**Custom env vars** — 4 required + 4 optional for streaming:
```
POSTGRES_PASSWORD=<strong password>
LOGTO_ENDPOINT=https://auth.nationcam.com
LOGTO_APP_ID=<from Logto admin console>
LOGTO_API_RESOURCE=https://api.nationcam.com
API_URL=http://api:8080   # internal Go API address for SSR; web-next 500s without it in production

# Optional — how the API checks sign-in tokens (see "Sign-in provider settings"); unset = Logto as above
AUTH_ISSUER=         # exact `iss` expected; default {LOGTO_ENDPOINT}/oidc
AUTH_JWKS_URL=       # signing keys; default {LOGTO_ENDPOINT}/oidc/jwks, or discovered from AUTH_ISSUER when that is set
AUTH_AUDIENCE=       # expected `aud`; default LOGTO_API_RESOURCE
AUTH_ADMIN_CLAIM=    # claim carrying the staff permission (string or array); default scope
AUTH_ADMIN_VALUE=    # value in that claim meaning NationCam staff; default admin

# Optional — which provider the website signs in through (see "Web sign-in"); build-time, baked into
# web-next's client bundle (rebuild to change); unset = Logto from the three LOGTO_* values above
AUTH_AUTHORITY=      # OIDC issuer, e.g. https://id.nationcam.com/application/o/nationcam/
AUTH_CLIENT_ID=      # public client id (code + PKCE, no secret)
AUTH_SCOPES=         # default: openid profile email offline_access
AUTH_RESOURCE=       # sent as `resource` when set; default none
AUTH_ACCOUNT_URL=    # provider profile page for the "Account Settings" link; default no link
                     # (the site also reads AUTH_ADMIN_CLAIM / AUTH_ADMIN_VALUE above to gate /admin)

# Optional — enable RTSP-to-HLS stream management
RESTREAMER_URL=https://streamer.nationcam.com
RESTREAMER_USER=admin
RESTREAMER_PASS=<Restreamer password>
STREAMER_API_KEY=<secret key for /api/streams/* endpoints>

# Optional — snapshot archive location (docker-compose mounts the `snapshots` volume here)
SNAPSHOTS_DIR=/app/data/snapshots

# Optional — how many stills the archive's fast lane (cameras photographed every
# 1 or 5 minutes, DAN-208) fetches at once; the 15-minute lane keeps its own 4
ARCHIVE_FAST_CONCURRENCY=4

# Optional — Logto management connection (admin console Users panel + Home)
LOGTO_M2M_APP_ID=<Logto machine-to-machine app ID>
LOGTO_M2M_APP_SECRET=<Logto machine-to-machine app secret>
OPS_API_KEY=<32+ random chars — X-API-Key for /api/admin/* endpoints>

# Optional — satellite lightning (NOAA GOES GLM, public S3, no credentials)
LIGHTNING_ENABLED=true          # false turns the job off; the endpoint then answers 503
LIGHTNING_BUCKET=noaa-goes19    # GOES-East; noaa-goes18 (GOES-West) has the same layout

# Optional — weather recording (DAN-587, see "Weather recording")
WEATHER_RECORDER_ENABLED=true   # false is the kill switch; nothing recorded is touched
OPEN_METEO_API_KEY=             # a commercial Open-Meteo key; one key for the recorder AND the live
                                # weather/conditions/air-quality/marine fetches (customer-* hosts, apikey=).
                                # Unset: the recorder never calls Open-Meteo; live fetches use the free hosts
WEATHER_RECORDER_SOURCES=open-meteo,nws,goes-glm   # which sources it may use
NWS_USER_AGENT_CONTACT=         # who the recorder says it is to api.weather.gov; default nationcam.com.
                                # A site or a shared mailbox, never a person's own address

# Signed HLS URLs (DAN-242) — set it in production
HLS_SIGNING_KEY=<32+ random chars — HMAC key for /api/hls tokens and signed URLs>
                                # unset: random per-process key + one WARN line; streams play,
                                # but issued URLs die on restart and differ across replicas

# The website's credential for /api/v1 (DAN-584) — REQUIRED, same value on api and web-next
SITE_API_KEY=<32+ random chars — web-next sends "Bearer nc_site_<key>" for /api/v1/catalogue>
                                # unset on api: the credential does not exist (401)
                                # unset on web-next: every page answers 500 in production

# Optional — the website's allowance per visitor on /api/v1/catalogue, api only
SITE_RATE_LIMIT=1800            # requests a minute for one visitor; unset or 0 = 1800
SITE_PROXY_HOPS=2               # web-next only: proxies of ours in front of it (nginx + Coolify's = 2).
                                # Too low and every visitor looks like the outer proxy and shares one allowance

# Optional — the deprecated unversioned JSON routes (DAN-584), api only
LEGACY_ROUTES=on                # on (default): they answer, marked deprecated, one log line a call
                                # off: they answer 410; media and /api/v1 are not affected

# Optional — card payments through Stripe (DAN-627), api only. Shipped unset.
# Any of the first three unset: card payment is not set up (one info line at boot,
# self_serve false, checkout/portal/sync/webhook answer 503, nothing else changes).
STRIPE_SECRET_KEY=<restricted key rk_live_... (rk_test_... in test mode)>
STRIPE_WEBHOOK_SECRET=<whsec_... of the endpoint /api/v1/billing/stripe/webhook>
STRIPE_PRICES=essential=price_...,pro=price_...,premium=price_...
                                # checked against the plan table at boot; a mismatch keeps self-serve off
STRIPE_AUTOMATIC_TAX=false      # true adds Stripe Tax to checkout
BILLING_RETURN_ORIGIN=https://nationcam.com
                                # where a customer returns after paying; an https origin, never from the request
```

**First deploy steps:**
1. Deploy Logto as a separate Coolify service first
2. Open Logto admin console (`admin.auth.nationcam.com`)
3. Create a "React" application, set redirect URI to `https://nationcam.com/callback`
4. Set post sign-out redirect URI to `https://nationcam.com`
5. Set CORS allowed origins to `https://nationcam.com`
6. Create an API resource with identifier `https://api.nationcam.com`, add the
   `admin` permission to it, and assign it via an `admin` role (see Auth Flow above)
7. Copy the App ID → set `LOGTO_APP_ID` in Coolify env vars → redeploy the main stack

**Technical notes:**
- **Go API LOGTO_ENDPOINT**: Points to the public Logto URL (`https://auth.nationcam.com`). Unless `AUTH_ISSUER`/`AUTH_JWKS_URL` say otherwise, the API fetches the signing keys from `{LOGTO_ENDPOINT}/oidc/jwks` and expects the issuer `{LOGTO_ENDPOINT}/oidc`.
- **Go API DATABASE_URL**: Uses pgx key-value DSN format (`host=... password=...`) instead of URL format to avoid issues with special characters in passwords.
- **Web Dockerfile build args**: `VITE_LOGTO_ENDPOINT`, `VITE_LOGTO_APP_ID`, and `VITE_LOGTO_API_RESOURCE` are passed as build args and baked into the client bundle at build time — for both `web` and `web-next`. `web-next` also takes the seven `VITE_AUTH_*` args (see "Web sign-in"); when `VITE_AUTH_AUTHORITY` is set they replace the Logto three.
- **web-next API_URL**: read at *runtime*, not baked in, so one image works anywhere. It has no production fallback on purpose: a deploy that forgot it would otherwise silently round-trip every server render out to the public internet, so `web-next` returns 500 with `API_URL is not set...` instead.
- **web-next SITE_API_KEY**: the same, and for the same reason: read at runtime on the server only (`web-next/src/lib/v1/siteServer.ts`), never baked in and never in the client bundle (after a build, `grep -r SITE_API_KEY web-next/.output/public` must find nothing). Every public page reads the catalogue with it, so in production a server without it answers 500 with `SITE_API_KEY is not set...` rather than rendering pages of errors. It must be set on `web-next` before this version is deployed.

## Commands

### Frontend (from `web/` directory, npm)

```bash
npm run dev          # Vite dev server on port 3000
npm run build        # Production build (outputs to dist/)
npm run preview      # Preview production build
npm run test         # Run vitest
npm run lint         # ESLint check
npm run check        # Prettier write + ESLint fix
```

### Go API (from `api/` directory)

```bash
go build ./...                    # Compile all packages
go run ./cmd/server               # Run the API server locally
go test ./...                     # Run tests (when added)
```

**Important:** Go is installed at `$HOME/.local/go/bin` — you may need:
```bash
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"
```
On some machines Go instead lives at `$HOME/.gotoolchain/go/bin` (it does on
this one) — run `go version` first to check which applies before assuming
Go is missing.

### sqlc (from `api/` directory)

```bash
sqlc generate        # Regenerate Go code from SQL queries
```

sqlc binary is at `$HOME/go/bin/sqlc`.

### Docker (from repo root)

```bash
docker compose up -d             # Start all services
docker compose up -d --build     # Rebuild and start
docker compose down              # Stop all services
docker compose logs -f api       # View Go API logs
docker compose logs -f web       # View nginx/SPA logs
```

## Project Structure

```
new-nationcam/                        # Repo root
  AGENTS.md                           # This file
  docker-compose.yml                  # 4 services: postgres, redis, api, web
  .env.example                        # Docker env vars template
  .gitignore
  api/                                # Go API
    go.mod / go.sum
    sqlc.yaml                         # sqlc config (generates internal/db/)
    Dockerfile                        # Multi-stage Go build → alpine runtime
    cmd/
      server/
        main.go                       # Entry point: config, DB pool, Redis, router, HTTP server
    sql/
      schema.sql                      # Source of truth for DB schema
      queries/                        # sqlc query files
        states.sql
        sublocations.sql
        videos.sql
        ads.sql
        me.sql                        # Owner (/me) queries — DAN-39
        review.sql                    # Admin review queue + reject cascade — DAN-39
        accounts.sql                  # Accounts, members, picks, invites, ownership moves — DAN-381
        siteweather.sql               # Weather recording: who is recorded, samples, alerts, placements — DAN-587; latest stored readings — DAN-588
    internal/
      config/config.go                # Env var loading
      cache/redis.go                  # Redis client wrapper (GET/SET/Invalidate)
      db/                             # GENERATED BY sqlc — DO NOT EDIT
        db.go
        models.go
        states.sql.go
        sublocations.sql.go
        videos.sql.go
      middleware/
        auth.go                       # Logto JWT validation via JWKS + RequireAdmin / RequireUser / IsAdmin
        apikey.go                     # X-API-Key verification for stream endpoints
        ratelimit.go                  # Sliding-window rate limiter
        cors.go                       # CORS middleware
        logger.go                     # Request logging (slog)
      restreamer/
        client.go                     # Restreamer API client + JWT token lifecycle
        types.go                      # Request/response types for Restreamer Core API
        validate.go                   # Stream name + RTSP URL validation
      logtoadmin/
        client.go                     # Logto Management API client (M2M token lifecycle)
      billing/                        # Billing state (DAN-627): columns → plans.Resolve, the hourly job, stream stop/start, Notifier
        provider.go                   # Card payments: the Provider interface, Subscription, Event, Payments (configured / ready)
        stripe.go                     # The only Stripe code: hand-written net/http client + webhook signature check (no SDK)
        apply.go                      # Apply: what a subscription does to an account (pure, the one place)
        sync.go                       # Reconciler: event / re-read → lock → fetch → Apply → ledger → streams
        fake.go                       # In-memory Provider for tests
        testdata/                     # Recorded-shape Stripe events (fake ids), signed in the tests
      siteweather/                    # Weather recording for paying accounts' locations (DAN-587)
        model.go                      # Reading, sources, kinds, gap reasons, Precedence, EffectiveSources (the licence rule)
        link.go                       # Link: a photo's time → the stored conditions of where the camera stood (pure); LocalInstant
        recorder.go                   # Job: 15-minute passes, every source bounded, gap rows, placements
        fill.go                       # Gap fill after boot and for staff: NWS history (7 d, once per station), Open-Meteo past_days (92 d, batched), backfill: rows, own pause + lower priority (DAN-577 step 5)
        openmeteo.go                  # Slim Open-Meteo client: 10 current variables, 50 points a request, key required; Past (past_days)
        nws.go                        # NWS client: nearest station per point, a station's latest observation, its history
        http.go                       # Shared fetch: 15 s, one retry on 5xx, a 429 is never retried
        stats.go                      # What staff see (get-weather-recorder)
        pgstore.go                    # The Store on Postgres (sqlc queries)
        testdata/                     # Recorded Open-Meteo and NWS payloads
      lightning/                      # NOAA GOES GLM satellite lightning (DAN-34)
        lightning.go                  # Flash/Site types, haversine, the 10 mi/30 mi/30 min policy
        reader.go                     # Pure-Go NetCDF4 parser for GLM LCFA files
        store.go                      # 60-min in-memory flash buffer + Redis mirror
        s3.go                         # Public-bucket lister/fetcher, hour prefixes, key parsing
        job.go                        # 60s tick: list → fetch (4-wide) → parse → store → mirror
        testdata/                     # One real GLM LCFA file (~230 KB)
      handler/
        router.go                     # Chi router wiring all routes
        legacy.go                     # Marks the unversioned JSON routes deprecated; LEGACY_ROUTES=off answers 410 (media list lives here)
        health.go                     # GET /health
        state.go                      # GET/POST /states
        sublocation.go                # GET/POST /sublocations
        video.go                      # GET/POST /videos
        ad.go                         # /ads/next, impression + click tracking, admin CRUD
        stream.go                     # CRUD handlers for /streams (Restreamer proxy); createIngestStream shared with /me/videos
        me.go                         # Owner endpoints: GET /me, /me/sublocations, /me/videos, pause/resume (DAN-39)
        mestatus.go                   # GET /me/videos/status — Overwatch live/offline badges (DAN-207)
        review.go                     # GET /review, approve/reject for videos and sublocations (DAN-39)
        status.go                     # Owner limits + the status transition tables (the one place they live)
        ownerstore.go                 # ownerStore interface (sqlc queries + Tx) so handler tests run on a fake
        access.go                     # Account roles + CanViewCamera (the one access check) — DAN-381
        private.go                    # Private cameras: /private/videos/* routes, admin visibility switch, member src redaction — DAN-205
        accounts.go                   # /me/accounts, /accounts/*, /invites/accept, ownership moves — DAN-381
        admin_users.go                # GET /admin/users, /admin/users/stats, /admin/roles (Logto management)
        json.go                       # JSON read/write helpers
        cached.go                     # Response caching wrapper
        lightning.go                  # GET /sublocations/{slug}/lightning
        alerts.go                     # GET /sublocations/{slug}/alerts
        sitefeed.go                   # sitePoint, strikes, and the by-id feed behind /v1 site conditions — DAN-588
  web/                                # React SPA
    package.json
    Dockerfile                        # Multi-stage: npm build → nginx serve
    nginx.conf                        # SPA + /api/ proxy to Go API
    .env.example                      # Frontend env vars (VITE_LOGTO_*)
    vite.config.ts
    tsconfig.json
    src/
      main.tsx                        # Client-side mount
      router.tsx                      # Router factory
      routeTree.gen.ts                # AUTO-GENERATED by TanStack Router — DO NOT EDIT
      styles.css                      # Tailwind v4 + Observatory theme
      components/
        AdvertisementLayout.tsx       # Ad placement layout
        Button.tsx                    # Generic button
        ContactCTA.tsx                # Contact call-to-action section
        Dropdown.tsx                  # Custom select
        Footer.tsx                    # 4-column footer
        GrainOverlay.tsx              # Film grain visual effect
        LiveBadge.tsx                 # "LIVE" indicator badge
        LocationsHeroSection.tsx      # Hero section for locations pages
        Logo.tsx                      # NationCam logo component
        LogtoProvider.tsx             # Logto OIDC config + provider wrapper
        Navbar.tsx                    # Main nav
        Reveal.tsx                    # Scroll animation wrapper
        StreamPlayer.tsx              # HLS/MP4 player
        ThemeProvider.tsx             # Dark/light theme context
      hooks/
        useAuth.ts                    # Logto auth wrapper (login, logout, getToken)
        useReveal.ts                  # IntersectionObserver hook
      lib/
        api.ts                        # Go API fetch wrapper (GET/POST with token)
        buttonRedirects.ts            # Button link/redirect config
        types.ts                      # TypeScript interfaces (State, Sublocation, Video)
        utils.ts                      # Utility functions
      routes/
        __root.tsx                    # Root layout (LogtoProvider → ThemeProvider → Navbar)
        index.tsx                     # Home page
        callback.tsx                  # Logto sign-in callback handler
        admin.tsx                     # Admin dashboard (Logto-protected)
        contact.tsx                   # Contact form
        locations/
          index.tsx                   # States grid
          $slug.tsx                   # State detail (videos by sublocation)
          $slug.$sublocationSlug.tsx  # Sublocation detail (video grid)
    public/                           # Static assets
      ads/                            # Advertisement images
      buttons/                        # Button assets
      logos/                          # Logo variations
      videos/                         # Video assets
      favicon.ico
      favicon.svg
      logo192.png
      logo512.png
      manifest.json                   # PWA manifest
      robots.txt
```

### Generated Files — Do NOT Edit

- `web/src/routeTree.gen.ts` — Auto-generated by TanStack Router plugin
- `api/internal/db/*` — Generated by sqlc from `api/sql/queries/`

## Database Schema

Tables (no users table — Logto handles authentication; accounts reference Logto `sub`s):

- **states**: `state_id`, `name`, `description`, `slug`, `created_at`, `updated_at`
- **sublocations**: `sublocation_id`, `name`, `description`, `state_id` (FK), `slug`, `lat`/`lng` (nullable, unlock the weather panel), `host_name`, `host_url`, `host_since` (nullable date), `address`, `noaa_station_id`/`usgs_site_id` (nullable, pin or disable the conditions page's tide station / river gauge — see API Endpoints), `status` (`pending` | `approved` | `rejected`, default `approved`), `owner_id` (Logto `sub` of the creator; `''` = admin-owned), `account_id` (nullable FK → accounts, `ON DELETE SET NULL`; NULL = admin-owned), `review_note`, `visibility` (`public` | `private`, default `public` — a private location hides itself and every camera in it, DAN-205), `project_end_date` (nullable `DATE` — the day the project here ends; wins over the account's for this location's cameras, DAN-586), `created_at`, `updated_at`
- **videos**: `video_id`, `title`, `src`, `type`, `state_id` (FK), `sublocation_id` (nullable FK), `status` (`pending` | `active` | `inactive` | `paused` | `rejected`), `owner_id` (Logto `sub` of the creator; `''` = admin-owned), `account_id` (nullable FK → accounts, `ON DELETE SET NULL`), `stream_id` (nullable — the Restreamer process UUID when the API created the ingest), `review_note`, `visibility` (`public` | `private`, default `public`; see "Private cameras"), `projection` (nullable `JSONB` — how a multi-sensor camera's frame is dewarped, NULL = no dewarp; see "Camera projection (dewarp)"), `capture_interval_minutes` (`SMALLINT NOT NULL DEFAULT 15`, CHECK 1 | 5 | 15 — how often the archive photographs the camera; what is stored is the setting, the job captures at the slower of it and the plan's fastest, DAN-208, see "Plans and retention"), `created_by`, `created_at`, `updated_at`
- **ads**: `ad_id`, `name`, `video_url`, `click_url`, `weight`, `starts_at`, `ends_at`, `enabled`, `state_id` / `sublocation_id` / `video_id` (all nullable FKs — at most one set, this is the targeting scope), `created_by`, `created_at`, `updated_at`
- **ad_impressions**: `impression_id`, `ad_id` (FK), `video_id` (nullable FK), `kind` (`impression` | `click`), `created_at`
- **videos**: `video_id`, `title`, `src`, `type`, `state_id` (FK), `sublocation_id` (nullable FK), `status`, `slug`, `view_count`, `created_by`, `created_at`, `updated_at`
- **posts**: `post_id`, `title`, `slug`, `body_md`, `excerpt`, `cover_url`, `state_id` / `sublocation_id` / `video_id` (all nullable FKs, `ON DELETE SET NULL` — at most one set, this is the "Field notes" attachment), `status` (`draft` | `published`), `published_at` (nullable), `created_by`, `created_at`, `updated_at`
- **events**: `event_id`, `title`, `description_md`, `starts_at` (`TIMESTAMPTZ NOT NULL`), `ends_at` (nullable), `url` (nullable), `sublocation_id` (FK, `NOT NULL ON DELETE CASCADE` — an event always belongs to one place), `video_id` (nullable FK, `ON DELETE SET NULL` — an optional "watch here" pointer to a camera in that sublocation), `created_by`, `created_at`, `updated_at`
- **audio_stations**: `audio_station_id`, `name`, `stream_url` (https only), `enabled`, `sort_order`, `state_id` / `sublocation_id` (both nullable FKs, `ON DELETE CASCADE` — at most one set, optional single-level scope; no per-camera scope), `created_at`, `updated_at`

- **accounts** (DAN-381): `account_id`, `name`, `personal_owner_id` (nullable, unique — the Logto `sub` whose personal account this is; NULL = shared account), `api_access`, `plan` (nullable: `essential` | `pro` | `premium`; NULL = no plan), `photo_retention` (nullable override: `standard` | `project_plus_1y` | `3y` | `permanent`; NULL = what the plan says), `project_end_date` (nullable `DATE`; NULL = project still running) — the last three are DAN-586, see "Plans and retention" — `created_by`, `created_at`, `updated_at`
- **account_members**: (`account_id` FK `ON DELETE CASCADE`, `user_id` Logto `sub`) primary key, `role` (`admin` | `viewer`), `all_cameras` (an admin is always TRUE — CHECK), `created_at`, `updated_at`
- **account_member_videos**: (`account_id`, `user_id`, `video_id`) — a restricted viewer's picked cameras; cascades from the member and the video
- **accounts — billing** (DAN-627): `billing_status` (default `exempt`), `billing_source`, `camera_seats`, `paid_through`, `grace_ends_at`, `frozen_at`, `hold_ends_at`, `cancel_at_period_end`, `service_override` / `_until` / `_note`, `stripe_customer_id`, `stripe_subscription_id`, `streams_stopped_at` — see "Billing state"
- **auto_approved** (DAN-627) on `videos` and `sublocations`: `BOOLEAN NOT NULL DEFAULT FALSE`. TRUE on a row that went live with no review (a paying account's private location or camera); cleared when staff confirm it public. See "Self-serve accounts and the review rule"
- **billing_events**: `event_id` (bigint), `account_id` (nullable FK, `ON DELETE SET NULL`), `provider` (`staff` | `job` | `stripe`), `provider_event_id` (nullable; unique per provider), `kind`, `from_status`, `to_status`, `detail` (JSONB), `actor`, `created_at`
- **account_review_blocks** (DAN-627): `block_id`, `account_id` (FK, cascade), `kind` (`camera` | `location`), `match_key` (the normalised camera address without credentials, or the lower-cased location name; never empty), `note`, `created_by`, `created_at`; unique on `(account_id, kind, match_key)`. See "Self-serve accounts and the review rule". The same schema section adds `accounts.over_seats_since` (nullable) and `accounts.always_review` (default false), `videos.source_key` and `videos.review_reason`, `sublocations.review_reason` (all `TEXT NOT NULL DEFAULT ''`) and the SQL function `account_seat_cameras(account_id)`
- **account_invites**: `invite_id`, `account_id` (FK, cascade), `token_hash` (unique hex SHA-256; the token is never stored), `role`, `all_cameras`, `video_ids` (`INT[]`), `created_by`, `expires_at`, `accepted_by`/`accepted_at` (NULL until used), `created_at`
- **site_observations** (DAN-587): one row per location, source and sample time: (`sublocation_id`, `source`, `observed_at`) primary key, `account_id` (the owner at the time), `kind` (`observed` | `model` | `reanalysis`), `recorded_at`, `status` (`ok` | `failed`), `error` (a fixed reason on a gap row), `backfilled`, `lat`/`lng`, `distance_mi`, the readings (`temp_f`, `feels_f`, `humidity_pct`, `wind_mph`, `gust_mph`, `wind_dir_deg`, `precip_in` + `precip_interval_s`, `visibility_mi`, `cloud_cover_pct`, `weather_code`) and the lightning sample (`lightning_status`, `lightning_nearest_mi`, `strikes_10mi`, `strikes_30mi`, `lightning_alert_min`, `lightning_caution_min`), all nullable. No foreign key, never pruned. See "Weather recording"
- **site_alerts**: (`sublocation_id`, `source`, `alert_id`) primary key, `event`, `severity`, `headline`, `onset`, `ends`, `first_seen_at`, `last_seen_at` — NWS products seen in force at a recorded location
- **camera_placements**: (`video_id`, `from_at`) primary key, `sublocation_id`, `to_at` (NULL = still there; one open row per camera) — which recorded location a camera stood at, and when
- **site_days**: (`sublocation_id`, `day`, `source`) primary key, `timezone`, `rain_in`, `rain_hours`, `max_wind_mph`, `max_gust_mph`, `min_temp_f`, `max_temp_f`, `lightning_alert_min`, `lightning_caution_min` (on the `goes-glm` row), `samples`, `expected_samples`, `rain_samples`, `rain_expected` (the rain rule's own coverage, in the table since it was first deployed; 0 of 0 reads as rain unknown), `alerts` (JSONB), `computed_at` — one source's summary of a closed local day, written by the recorder's day-close pass (DAN-577 step 4, see "Site history and weather days"); never deleted, replaced only by a summary of at least as many samples
- **site_weather_meta** (DAN-587): `sublocation_id` (primary key, no foreign key), `timezone` (IANA), `nws_station_id`, `nws_station_mi`, `looked_up_at`, `alerts_checked_at` (when the NWS alerts were last fetched for it and what they listed was stored, a fetch that found none included; never set by a fetch that failed or was not made), `updated_at` — what the recorder found out about a location; no row until it has. Deliberately not columns on `sublocations`: the recorder never writes a location's row, so `sublocations.updated_at` (in public responses) does not move
- Also from DAN-587: `accounts.weather_day_rules` (`JSONB`, NULL = defaults) — the account's weather-day rules, read and set since DAN-577 step 4
- **submissions**: `submission_id`, `name`, `email`, `message` (readable summary, always kept), `kind` (`construction` | `free-camera` | `camera` from /contact | default `contact`), `handled`, `company`, `phone`, `site_city`, `site_state` (all `TEXT NOT NULL DEFAULT ''`), `details` (`JSONB NOT NULL DEFAULT '{}'` — a flat object of readable per-form answers, DAN-226), `created_at`; index on `(kind, created_at DESC)`. The DAN-226 `ALTER ... ADD COLUMN IF NOT EXISTS` statements sit right after the table in its own schema.sql section (the "Column additions" section runs before the table exists on a fresh DB). Old rows keep the empty defaults.

Video slugs are generated from `title` and are unique per `(state_id, sublocation_id)`;
duplicate titles get a `-2`, `-3`, … suffix. Columns added after the first production
deploy live in the "Column additions" section of `schema.sql` as
`ALTER TABLE ... ADD COLUMN IF NOT EXISTS`, since `CREATE TABLE IF NOT EXISTS` is a
no-op against an existing table.

Slugs are auto-generated by database triggers on INSERT/UPDATE.

## API Endpoints

**The table below is the unversioned surface, and its JSON routes are
deprecated (DAN-584).** `/api/v1` replaces them: the web app (`web-next`)
calls only `/api/v1` plus media, and new work goes in `api/internal/apiv1`
only, never in `handler/router.go`. The v1 operations are described in
`docs/api-v1-conventions.md`, in the spec at `/api/v1/openapi.json` and on the
site's `/developers` page; `docs/api-v1-web-mapping.md` pairs each old route
with its v1 operation. The deprecated routes still answer exactly as the
table says, with `Deprecation: true` and a `Link` to the v1 spec, and each
call logs one `deprecated route called` line (method, route pattern, request
id, user agent, whether a key or bearer was sent). `LEGACY_ROUTES=off` makes
them answer 410. Media is not deprecated and stays for good: `/health`,
`/hls/*`, `/videos/{id}/stream-token`, `stream.m3u8`, `snapshot.jpg`,
`/snapshots/*`, `/private/videos/{id}/snapshot.jpg` and
`/frames/{day}/{HHMM}.jpg`, `/uploads`, `/ads/{id}/click`, `/stream-proxy`.
The list is `mediaRoutes` in `api/internal/handler/legacy.go`
(`legacy_test.go` holds it to the router); how to retire the rest is in the
conventions doc, "The older unversioned routes".

All endpoints are under `/api/` (nginx strips the prefix before forwarding to Go API).

| Method | Endpoint                         | Description                    | Auth          |
| ------ | -------------------------------- | ------------------------------ | ------------- |
| GET    | `/health`                        | Liveness check                 | None          |
| GET    | `/states`                        | List all states + video counts | None          |
| GET    | `/states/{slug}`                 | Single state by slug           | None          |
| POST   | `/states`                        | Create state                   | Admin (Logto) |
| GET    | `/states/{slug}/sublocations`    | Sublocations for a state       | None          |
| GET    | `/sublocations/{slug}`           | Single sublocation by slug     | None          |
| GET    | `/sublocations/{slug}/weather`   | Current conditions plus outdoor-activity estimates — dew point, UV, wet-bulb, heat stress, cloud cover, visibility, pressure + trend, precip, rain next hour, storm potential, US AQI (Open-Meteo, 10-min Redis cache; every added field is nullable and best-effort — see "Outdoor-activity stats" below); 404 without lat/lng | None |
| GET    | `/sublocations/{slug}/conditions` | 3-day forecast, a 12-hour hourly strip (temp/rain/wind/UV), plus NOAA tide predictions and USGS river stage from the nearest station/gauge (30-min Redis cache), or from the sublocation's `noaa_station_id`/`usgs_site_id` when set (`none` disables that source); 404 without lat/lng | None |
| GET    | `/sublocations/{slug}/lightning` | Satellite lightning status from NOAA GOES-19 GLM — `status` (`clear`/`caution`/`alert`), nearest strike (mi), last strike time, strike counts within 10 mi/30 mi over 30 min, `all_clear_at` (see "Lightning" below); evaluated per request from the in-memory store, never Redis-cached; 404 without lat/lng, 503 `{error, updated_at}` when the feed is older than 5 min | None |
| GET    | `/sublocations/{slug}/alerts` | Active NWS watches/warnings/advisories for the sublocation's coordinates (api.weather.gov), most severe then soonest-ending first (5-min Redis cache); 404 without lat/lng, upstream failure/timeout answers `{ alerts: [] }` rather than an error | None |
| POST   | `/sublocations`                  | Create sublocation             | Admin (Logto) |
| GET    | `/videos`                        | All active videos              | None          |
| GET    | `/videos?state_id=N`             | Videos by state                | None          |
| GET    | `/videos?sublocation_id=N`       | Videos by sublocation          | None          |
| GET    | `/videos/{state}/{sub}/{slug}`   | Single camera + related cameras | None         |
| GET    | `/videos/{state}/{sub}/{slug}/snapshot.jpg` | Latest still, watermarked (60s Redis cache) — the stable URL for Windy/Ventusky. `?w=320` or `?w=640` returns a JPEG resized to that width (aspect kept, never upscaled; cached 60s per width; any other `w` is 400) | None |
| GET    | `/videos/{state}/{sub}/{slug}/stream.m3u8`  | 302 (`Cache-Control: no-store`) to a **signed** `/api/hls/{id}/index.m3u8?exp=&sig=` valid 12 h, whose rewrite carries signed segment URIs — works in any plain HLS player; 404 for non-Restreamer cameras | None |
| GET    | `/videos/{id}/stream-token`      | Uncached (`no-store`) player token: `{ video_id, token, header: "X-HLS-Token", expires_at, ttl_seconds: 300, manifest_url, signed_manifest_url, native_ttl_seconds: 3600 }`; 404 unless the camera is live (active/paused, place approved) and proxied. A **private** camera needs a bearer token (401 without) and `CanViewCamera` (404 otherwise); its token/URL are private-scope | None (public) / User + `CanViewCamera` (private) |
| GET    | `/hls/{video_id}/index.m3u8`     | Proxied HLS manifest, URIs rewritten; 403 without a valid unexpired signature (player token + Referer/Origin, or a signed URL); 404 unless the camera is live, or when the signature's scope (public/private) is not the camera's current visibility | Signed (see "HLS proxy") |
| GET    | `/hls/{video_id}/{segment}`      | Proxied variant playlist / segment, same gate | Signed |
| GET    | `/hls/{video_id}/poster.jpg`     | Latest watermarked still for a public Restreamer camera (404 for a private one) | None |
| GET    | `/private/videos/{id}/snapshot.jpg` | Latest watermarked still of a camera the caller can view (`?w=320\|640` as `snapshot.jpg`), `Cache-Control: private` — the private camera's still (DAN-205) | User + `CanViewCamera` (401 / 404) |
| GET    | `/private/videos/{id}/frames?day=` | Archived stills for one day, same body as the public `frames`, URLs on the route below | User + `CanViewCamera` |
| GET    | `/private/videos/{id}/frames/days` | Days with at least one archived still | User + `CanViewCamera` |
| GET    | `/private/videos/{id}/frames/{day}/{HHMM}.jpg` | One archived still (`?w=320\|640`), `Cache-Control: private, max-age=3600` | User + `CanViewCamera` |
| PUT    | `/videos/{id}/visibility`        | `{ visibility: public\|private, confirm_unreviewed? }` (422 without the confirmation when the row was never reviewed, DAN-627); flushes `videos:*`, `sublocations:*`, `states:*` | Admin (Logto) |
| PUT    | `/sublocations/{id}/visibility`  | Same, for a location (a private one hides every camera in it) | Admin (Logto) |
| PUT    | `/videos/{id}/projection`        | `{ projection: {profile, ...tuning} \| null }` — set or clear the camera's dewarp (DAN-567); validated by `internal/dewarp` (400 with the reason), 404 for an unknown id; responds `{ video_id, projection }`; flushes `videos:*`, `sublocations:*`, `states:*` | Admin (Logto) |
| GET    | `/videos/paginated?page=&per_page=` | Every camera, any status and visibility, with raw `src`, `visibility` and `sublocation_visibility` — the admin list | Admin (Logto) |
| GET    | `/videos/{state}/{sub}/{slug}/frames?day=YYYY-MM-DD` | Archived stills for one local day (default today), sorted by time | None |
| GET    | `/videos/{state}/{sub}/{slug}/frames/days`  | Days with at least one archived still, newest first | None |
| GET    | `/snapshots/{video_id}/{day}/{HHMM}.jpg` | One archived still (immutable, 1-year cache header); 404 for a private camera. `?w=320` or `?w=640` serves a resized copy, made on first request and kept at `{video_id}/{day}/thumbs/{HHMM}.w{W}.jpg` (retention deletes thumbs with the frame; other `w` is 400) | None |
| POST   | `/videos`                        | Create video                   | Admin (Logto) |
| GET    | `/me`                            | `{ user_id, is_admin, limits: { max_cameras, per_day }, counts: { sublocations, videos }, personal_account_id, accounts: [...] }` — counts are the personal account's; `accounts` as `/me/accounts` | User (Logto) |
| GET    | `/me/accounts`                   | Every account the caller belongs to: `{ account_id, name, personal, role, all_cameras, sublocation_count, video_count }` | User (Logto) |
| GET    | `/me/sublocations`               | Sublocations of the caller's accounts (a restricted viewer: only those holding a picked camera), any status, with `review_note` and `account_id` | User (Logto) |
| POST   | `/me/sublocations`               | `{ name, description, state_id, account_id?, address?, lat?, lng?, host_name?, host_url?, host_since?, visibility? }` → status `pending` (or `approved` and private on a paying account, DAN-627; 403 on an unpaid or frozen one), in `account_id` (must be an admin of it) or the caller's personal account (created on first use) | User (Logto) |
| PUT    | `/me/sublocations/{id}`          | Same fields (not `account_id`); status unchanged (403 unless an admin of its account) | User (Logto) |
| DELETE | `/me/sublocations/{id}`          | Only while it has no cameras (409 otherwise) | User (Logto) |
| GET    | `/me/videos/status`              | `[{ video_id, state }]` for every camera `/me/videos` lists; `state` is `live`/`offline` (Restreamer process exec state for cameras with a `stream_id`, probed 5 at a time, cached 15 s per stream), `paused`, `pending`, or `unknown` (non-Restreamer src, Restreamer unset or unreachable — never an error for the list); rejected/inactive read `offline` | User (Logto) |
| GET    | `/me/videos`                     | Cameras the caller can view through their accounts (`CanViewCamera`), any status, with `review_note`, `account_id` and `sublocation_status` | User (Logto) |
| POST   | `/me/videos`                     | `{ title, rtsp_url, sublocation_id (caller must be an admin of its account), about? }` → validates RTSP, creates the Restreamer ingest, status `pending`, same account as the sublocation; 429 past 10 cameras or 5 per 24 h **per account**; 503 without Restreamer | User (Logto) |
| PUT    | `/me/videos/{id}`                | `{ title, about }`             | User (Logto) |
| POST   | `/me/videos/{id}/pause`          | `active → paused`; Restreamer `stop` (409 otherwise) | User (Logto) |
| POST   | `/me/videos/{id}/resume`         | `paused → active`; Restreamer `start` (409 otherwise) | User (Logto) |
| DELETE | `/me/videos/{id}`                | Deletes the Restreamer process when `stream_id` is set (404 ignored), then the row | User (Logto) |
| GET    | `/review`                        | `{ sublocations: [pending…], videos: [pending… with owner_id + sublocation] }` | Admin (Logto) |
| POST   | `/videos/{id}/approve`           | `pending → active`; a pending sublocation is approved in the same transaction | Admin (Logto) |
| POST   | `/videos/{id}/reject`            | `{ note? }` — `pending`/`active`/`paused → rejected`; Restreamer process stopped (not deleted) | Admin (Logto) |
| POST   | `/sublocations/{id}/approve`     | `pending → approved`; its cameras stay pending | Admin (Logto) |
| POST   | `/sublocations/{id}/reject`      | `{ note? }` — `pending → rejected`; its pending cameras are rejected too and their processes stopped | Admin (Logto) |
| GET    | `/accounts/{id}/members`         | `[{ account_id, user_id, role, all_cameras, video_ids, created_at, updated_at }]` | Account admin or Admin (Logto) |
| PUT    | `/accounts/{id}/members/{user_id}` | `{ role: admin\|viewer, all_cameras?, video_ids? }` — picks must be the account's cameras (400); demoting the last admin is 409 | Account admin or Admin (Logto) |
| DELETE | `/accounts/{id}/members/{user_id}` | Remove a member (any member may remove themselves); removing the last admin is 409 | Account admin, self, or Admin (Logto) |
| POST   | `/accounts/{id}/invites`         | `{ role, all_cameras?, video_ids? }` → 201 `{ invite_id, account_id, token, role, all_cameras, video_ids, expires_at }`; the token is shown once (only its SHA-256 is stored), single use, 7 days | Account admin or Admin (Logto) |
| POST   | `/invites/accept`                | `{ token }` → the new membership with the invite's role and picks; 404 unknown, 409 used or already a member, 410 expired (30/min limiter) | User (Logto) |
| GET    | `/accounts`                      | Every account with member/sublocation/video counts | Admin (Logto) |
| POST   | `/accounts`                      | `{ name, admin_user_id? }` — first admin is `admin_user_id` or the caller | Admin (Logto) |
| PUT    | `/accounts/{id}`                 | `{ name }` (trimmed, 1–120 chars) → the account in the `GET /accounts` shape; 404 unknown id, 409 for a personal account | Admin (Logto) |
| DELETE | `/accounts/{id}`                 | 204; removes the account with its members, their camera picks and its invites. 409 `{ error, sublocation_count, video_count }` while it still owns a location or camera (move or delete them first); 409 for a personal account; 404 unknown id | Admin (Logto) |
| PUT    | `/videos/{id}/account`           | `{ account_id }` — the camera now belongs to that account (`owner_id` untouched); flushes the catalog caches | Admin (Logto) |
| PUT    | `/sublocations/{id}/account`     | `{ account_id }` — the location and every camera in it move to that account; flushes the catalog caches | Admin (Logto) |
| POST   | `/submissions`                   | Public form submit (rate-limited, 16 KB cap): `{ name, email, message, kind?, company?, phone?, site_city?, site_state?, details? }`. Caps: company 200, phone 40, city 100, state 60 chars; `details` = flat object, ≤30 keys matching `^[a-z0-9_]{1,40}$`, values string (≤500) / number / boolean / array of ≤20 strings (≤100 each), else 400 | None |
| GET    | `/submissions?kind=a,b`          | Latest 200 submissions, newest first, with the structured fields; optional comma-separated `kind` filter (each ≤40 chars) | Admin (Logto) |
| PATCH  | `/submissions/{id}`              | `{ handled }`                  | Admin (Logto) |
| GET    | `/streams`                       | List all active streams        | API Key or Admin (Logto) |
| POST   | `/streams`                       | Create RTSP-to-HLS stream      | API Key or Admin (Logto) |
| GET    | `/streams/{id}`                  | Get stream status              | API Key or Admin (Logto) |
| DELETE | `/streams/{id}`                  | Remove a stream                | API Key or Admin (Logto) |
| POST   | `/streams/{id}/restart`          | Restart a stream               | API Key or Admin (Logto) |
| GET    | `/ads/next?video_id=N`           | Ad to play before this camera  | None          |
| POST   | `/ads/{id}/impression?video_id=N`| Record one impression          | None          |
| GET    | `/ads/{id}/click?video_id=N`     | Record a click, then redirect  | None          |
| GET    | `/ads`                           | All ads + impression counts    | Admin (Logto) |
| POST   | `/ads`                           | Create ad                      | Admin (Logto) |
| PUT    | `/ads/{id}`                      | Update ad                      | Admin (Logto) |
| DELETE | `/ads/{id}`                      | Delete ad (409 once it billed) | Admin (Logto) |
| GET    | `/posts?limit=&offset=`          | Published posts, newest first (default limit 20) | None |
| GET    | `/posts/{slug}`                  | Single published post (404 if draft/missing) | None |
| GET    | `/posts?video_id=\|sublocation_id=\|state_id=` | Published posts for that scope, limit 3 (related notes) | None |
| GET    | `/posts/all`                     | Every post, any status          | Admin (Logto) |
| POST   | `/posts`                         | Create post                    | Admin (Logto) |
| PUT    | `/posts/{id}`                    | Update post                    | Admin (Logto) |
| DELETE | `/posts/{id}`                    | Delete post                    | Admin (Logto) |
| GET    | `/events?upcoming=1`             | Every upcoming event sitewide, soonest first (limit 50) | None |
| GET    | `/events?sublocation_id=\|video_id=` | Upcoming events for that scope, limit 3 ("Upcoming" block) | None |
| GET    | `/events/all`                    | Every event, upcoming or past, newest starts_at first | Admin (Logto) |
| POST   | `/events`                        | Create event                   | Admin (Logto) |
| PUT    | `/events/{id}`                   | Update event                   | Admin (Logto) |
| DELETE | `/events/{id}`                   | Delete event                   | Admin (Logto) |
| GET    | `/audio/stations?video_id=N`     | DB-backed stations (scoped to that camera's state/sublocation, plus unscoped) then AzuraCast's list, same JSON shape | None |
| GET    | `/audio/stations/all`            | Every DB-backed station, any scope | Admin (Logto) |
| POST   | `/audio/stations`                | Create station                 | Admin (Logto) |
| PUT    | `/audio/stations/{id}`           | Update station                 | Admin (Logto) |
| DELETE | `/audio/stations/{id}`           | Delete station                 | Admin (Logto) |
| GET    | `/admin/users?page=&page_size=`  | Logto users, newest role data resolved per user | Admin (Logto) or Ops key |
| GET    | `/admin/users/stats`             | `{ total, new_7d, new_30d, admins }` | Admin (Logto) or Ops key |
| GET    | `/admin/roles`                   | Every Logto role + user count + scopes | Admin (Logto) or Ops key |

### Owner accounts and review

Any signed-in Logto user can add their own sublocations and cameras (DAN-39).
Both enter review and stay invisible to every public endpoint until an admin
approves them; owners pause, resume, edit and delete their own cameras; admins
work a queue. Admin-only writes (`POST/PUT/DELETE /videos`, `/sublocations`,
everything else in the table above marked Admin) are unchanged.

- **Auth**: `/me/*` is behind `RequireUser` — a validated token with a `sub`,
  any scope (the frontend must request an API-resource token for these calls
  too). Since DAN-381 a row belongs to an **account** (see "Accounts and
  members" below); `owner_id` stays the creating user's `sub`. Every `/me`
  write 403s unless the caller is an admin of the row's account (a viewer
  gets "account viewers cannot change this …") and 404s on no row.
  Admin-owned legacy rows have `owner_id = ''` and no account, so they are
  unreachable under `/me` by construction. `GET /me` works for admins
  and reports `is_admin` from the scope claim. `/review` and the four
  approve/reject endpoints are `RequireAdmin`.
- **Statuses** (tables in `handler/status.go`; anything not drawn is a 409):

  ```
  videos:        pending ──approve──▶ active ──pause──▶ paused
                    │                   ▲                 │
                    │                   └────resume───────┘
                    └──reject──▶ rejected ◀──reject── active | paused
                 ('inactive' is the pre-existing admin switch-off; no owner or
                  review action produces or leaves it)

  sublocations:  pending ──approve──▶ approved
                    └──────reject───▶ rejected
  ```

  Approving a camera whose sublocation is still `pending` approves the
  sublocation in the same transaction; a camera in a `rejected` sublocation
  cannot be approved. Rejecting a sublocation rejects its still-pending
  cameras with the same note (its active ones are left alone). Reject
  **stops** the Restreamer process (best-effort — the moderation decision
  lands even if Restreamer is down); the owner's delete **removes** it
  (a 404 from Restreamer is fine). Pause/resume send `stop`/`start` and
  fail without changing the row if Restreamer refuses, so the row never
  claims a state the stream is not in.
- **Public visibility**: a camera is public when `status IN ('active',
  'paused')` **and** its sublocation (if any) is `approved`; a sublocation is
  public when `approved`. The predicate lives in every public query in
  `videos.sql`/`sublocations.sql` — lists (which feed the sitemap and the
  search index), the per-camera page and everything keyed off
  `GetVideoBySlug` (frames, snapshot.jpg, stream.m3u8), related cameras, the
  popular/newest sorts, and the sublocation slug lookup behind
  weather/conditions/lightning — so a pending sublocation's slug 404s. Paused
  cameras list (the player shows a placeholder, DAN-40) but do not count in
  `video_count`/`first_src`, and the snapshot archive (`ListArchiveSources`)
  captures active cameras only. Since DAN-205 the predicate also requires
  `visibility = 'public'` on the camera and its sublocation — see "Private
  cameras" below.
- **Creating a camera** (`POST /me/videos`) validates the RTSP URL with the
  same `restreamer.ValidateRTSPURL` as `/streams`, creates the ingest through
  the same `createIngestStream` (passthrough codec, auto-reconnect, UI
  metadata), stores `stream_id` and `src = rc.HLSURL(id)`, and files it under
  the sublocation's state and account. Limits are constants in `status.go`:
  **10 cameras per account** (any status, whoever created them; deleting
  frees a slot) and **5 creations per account per rolling 24 h**, both 429 with a clear message, checked before anything
  is created on Restreamer; the same 10/min limiter as `/streams` sits in
  front. If the row insert fails after the process was created, the process
  is deleted again.
- **Caches**: nothing under `/me` or `/review` is cached (per user / live
  queue). Every owner write and every transition flushes `videos:*`,
  `sublocations:*` and `states:*`.
- **Tests**: `handler/me_test.go` and `review_test.go` run the real handlers
  on an in-memory `ownerStore` (`owner_fakes_test.go`) with a fake Restreamer
  and the fake Redis; `status_test.go` pins the transition tables;
  `sql/owner_review_test.go` checks the visibility predicate and the CHECKs
  against a scratch Postgres when `TEST_DATABASE_URL` is set.

### Accounts and members

DAN-381: a location and a camera belong to an **account**, not a single Logto
user, so a customer's team can share them.

- **Roles**: members are `admin` or `viewer` (several admins allowed, no
  per-camera roles). Admins create, edit, pause, resume and delete the
  account's locations and cameras, manage members and invites, and always
  see every camera. A viewer with `all_cameras` sees every camera of the
  account, including ones added later; a restricted viewer sees only the
  cameras picked for them (`account_member_videos`). An account always keeps
  at least one admin — removing or demoting the last one is a 409
  (membership changes lock the account row).
- **The access check** is `handler.CanViewCamera(ctx, q, userID, isAdmin,
  videoID)` in `handler/access.go`: NationCam admins (admin scope) always
  yes, otherwise the membership rule above. It is about account-only access,
  not public visibility; DAN-205 calls it from `GET /videos/{id}/stream-token`.
  `GET /me/videos` and `/me/sublocations` list by the same rule.
- **Invites** are single-use links, valid 7 days, carrying the role and the
  camera selection; no email, no Logto Management API. The 32-byte token is
  returned once by `POST /accounts/{id}/invites`; only its hex SHA-256 is
  stored. `POST /invites/accept` (token in the body, never the URL) marks it
  accepted with a conditional `UPDATE … WHERE accepted_at IS NULL`, so two
  concurrent accepts cannot both win. An existing member cannot accept (409,
  the invite stays usable). Picks on an invite that no longer belong to the
  account are dropped silently.
- **Personal accounts and migration**: every distinct non-empty `owner_id`
  gets one personal account (`accounts.personal_owner_id` = that `sub`) with
  an admin membership, and its rows get that `account_id`; a new user's
  personal account is created on their first `POST /me/sublocations`. The
  migration is the last section of `schema.sql` and is idempotent (it runs on
  every boot): only a freshly created personal account gets its membership,
  so a removed member is never resurrected, and the backfill only fills
  `account_id IS NULL` rows — which also catches rows the previous image
  wrote after a rollback. `owner_id` is never dropped or rewritten, so
  rolling back is redeploying the previous image. Admin-owned rows (`''`)
  get no account.
- **NationCam admins** list, create, rename and delete accounts and move an
  existing camera (`PUT /videos/{id}/account`) or location with its cameras
  (`PUT /sublocations/{id}/account`); a move drops viewers' now-stale picks.
  They may also manage any account's members and invites.
- **Rename and delete** (`PUT`/`DELETE /accounts/{id}`, NationCam admins
  only — an account's own admins cannot):
  - Delete is refused with 409 while the account owns any location or
    camera. The foreign keys are `ON DELETE SET NULL`, so deleting anyway
    would silently turn a customer's rows into admin-owned ones; the admin
    moves them with the two move endpoints (or deletes them) first. The
    counts and the delete run in one transaction under `LockAccount`, and a
    new row pointing at the account needs a key-share lock on that row, so
    nothing can be added in between.
  - An empty account is removed with its members, their camera picks and
    its invites (all `ON DELETE CASCADE`); an unused invite link answers 404
    afterwards. No camera, location or Restreamer process is touched.
  - **Personal accounts are neither deleted nor renamed (409).** A personal
    account belongs to its user, not to an admin: `POST /me/sublocations`
    creates a missing one, and so does the boot-time backfill for any
    `owner_id` that still has rows (`owner_id` survives a move to another
    account), so a delete would be undone on the next boot. Refusing keeps
    that backfill simple, with no tombstone table. Every screen shows a
    personal account as "Personal", so its stored name is not editable.
    A shared account is never recreated by the backfill.
- **Caches**: nothing under `/me`, `/accounts` or `/invites` is cached. The
  two ownership moves flush `videos:*`, `sublocations:*`, `states:*`;
  member and invite changes, a rename (the name is in no public response)
  and a delete (the account owns no rows by then) touch no public data.
- **Not here**: the dashboard screens (the sibling UI issue). The capture
  interval per camera (DAN-208) is under "Plans and retention". Private visibility is DAN-205, "Private cameras"
  below.
- **Tests**: `handler/accounts_test.go` (on the same fake store, account half
  in `account_fakes_test.go`) and `sql/accounts_test.go` (migration and
  queries, `TEST_DATABASE_URL`).

### Owner dashboard and admin console

The frontend for the owner-accounts API above (DAN-41) and the accounts API
(DAN-382): a signed-in user gets an owner dashboard grouped by the accounts
they belong to, and an admin gets the full
console with a review queue and a users panel. Both routes are `ssr:false`
(see Architecture) and live in `web-next/src/routes/`.

**Every JSON call the web app makes is an `/api/v1` operation (DAN-584)**; see
"How the web app calls the API" below. The paths named in this section are v1
paths under `/api/v1` unless they start with `/api/` (media). The screens keep
their own words (`video`, `sublocation`) in code; `lib/v1/mappers.ts` is where
v1's `camera`/`location` shapes become them.

- **`/dashboard`** (`routes/dashboard.tsx`) — owner dashboard. Behind the
  same sign-in gate as before; any signed-in user lands here (Sign In
  redirects to `/dashboard`, see `routes/callback.tsx`, except while an
  invite token is parked, see `/invite`). It reads who the caller is
  (`GET /credential`) and their accounts (`GET /accounts`, each with its
  `limits`), then one list of cameras and one of locations **per account**
  (`GET /accounts/{id}/cameras`, `/accounts/{id}/locations`), and groups the
  panels **by account** (DAN-382): one `components/owner/AccountSection.tsx`
  per account, personal account first, picking its own rows out of the shared
  lists by `account_id`. A brand-new user with no account yet gets an empty
  "Personal" section whose first location creates the personal account. Each
  section has a header (name — "Personal" for the personal account — the
  caller's role pill, "View only" for viewers, a limits line "3 of 10 cameras
  · 2 locations" using the account's `limits.max_cameras`, a read-only plan
  line when the account is on a plan — "Pro plan · Photos kept 3 years ·
  Project ends Mar 31, 2027", from `plan` on `GET /accounts`, nothing with no
  plan and no control: only NationCam staff change it (DAN-586) — and "Leave
  account" for non-personal accounts), then **Locations**
  (`components/owner/MyLocationsPanel.tsx` — `POST /accounts/{id}/locations`,
  `PATCH`/`DELETE /locations/{id}`, creates under the section's `account_id`
  (a user with no account yet gets one from `POST /accounts/personal` first), status pill +
  review note, delete only while it has no cameras), **Cameras**
  (`components/owner/MyCamerasPanel.tsx` — `POST /accounts/{id}/cameras`
  (the account of the picked location), `PATCH /cameras/{id}` +
  pause/resume, a location picker scoped to the account's locations, an "Embed
  code" box once a camera is not pending/rejected) and, for account admins,
  **Members** (`components/owner/MembersPanel.tsx`). A **viewer** gets the
  same lists with no add, edit, pause, resume, delete or embed controls
  (`canEdit` is false) and no Members section. The page also keeps the link to
  `/admin` for NationCam admins and the "How review works" note.
  `components/owner/ownerUi.tsx` holds the shared `StatusPill`/`RolePill`/
  `ReviewNote`.
- **Members and invites** (`MembersPanel.tsx`, admins of that account, or a
  NationCam admin): the list from `GET /accounts/{id}/members` shows each
  member by Logto `sub` only (names would need the Logto management
  connection) with role and "All cameras" / "N picked cameras"; the edit
  dialog sets role, "can watch every camera" and, for a restricted viewer, a
  checkbox picker of **that account's** cameras (from the dashboard's camera lists) via `PUT /accounts/{id}/members/{user_id}`; remove is
  `DELETE` on another member (the caller's own row has no remove — "Leave
  account" in the section header is the same `DELETE`). A last-admin 409 and
  every other API error shows the API's own message. **Invite someone**
  (`POST /accounts/{id}/invites`) reveals the link once,
  `${origin}/invite#t=<token>` — the token is in the URL **fragment**, never
  the query string, lives only in component state (never stored, gone on
  "Done"), with copy button and the 7-day, single-use note.
- **`/invite`** (`routes/invite.tsx`, `ssr:false`) — accepting a link
  (DAN-382). On mount it reads `#t=` (`lib/inviteToken.ts`), parks the token
  in `sessionStorage` (`nc_invite_token`) and strips the fragment from the
  address bar. Signed out it shows "Sign in to join"; on `/callback`,
  `components/auth/AuthSync.tsx` sends the user to
  `/invite` instead of `/dashboard` when a token is parked, so the sign-in round
  trip lands back here. Signed in it POSTs `/invites/accept` (token in the
  body) once, clears the stored token and shows "You've joined" with a
  `/dashboard` link; 404/409/410 show the API's message (and clear the token),
  other failures offer "Try again". `/invite` is in `AuthBridge`'s auth-path
  list so the sign-in client loads there.
- **`/admin`** (`routes/admin.tsx`) — the full console, guarded by `isAdmin`
  (`useAuth`'s token-scope check); a signed-in non-admin is redirected to
  `/dashboard`, a signed-out visitor sees a sign-in prompt. Twelve tabs: the
  original Cameras/States/Sublocations/Streams/Ads/Notes/Events/Audio panels
  (moved, unchanged, into `components/admin/*Panel.tsx`), the existing
  `SubmissionsInbox`, **Review queue** (`components/admin/
  ReviewQueuePanel.tsx` — `GET /review-queue`, an HLS preview of a pending camera
  via `StreamPlayer`, Approve / Reject-with-note calling `POST /cameras/{id}/approve|reject` and
  `POST /locations/{id}/approve|reject`), **Users** (`components/admin/UsersPanel.tsx` —
  `GET /staff/users(/stats)` + `/staff/roles`, the users paged by cursor;
  renders "Not configured" when those answer 503 `unavailable`, since the Logto management connection is optional server-side
  config) and **Accounts** (`components/admin/AccountsPanel.tsx`, DAN-382 —
  `GET /staff/accounts` list with member/location/camera counts, **Create Account**
  with a name and an optional first-admin Logto user id (`POST /staff/accounts`),
  per-row **Rename** (`PATCH /staff/accounts/{id}`) and **Delete**
  (`DELETE /staff/accounts/{id}`) on every non-personal account — the delete
  dialog says what goes (members, unused invite links; no camera or
  location), explains up front when the listed counts show the account
  still owns locations or cameras, and shows the API's 409 reason
  otherwise — a **Plan** column on every row (the plan's name from
  `GET /plans`, or "No plan", and the photo retention rule in force, marked
  "Custom:" when it is an override) with a per-row **Plan and photos** dialog,
  below — and two move forms: camera → account (`PUT /cameras/{id}/account`) and
  location with its cameras → account (`PUT /locations/{id}/account`); the
  pickers list the console's shared camera/location lists, which since
  DAN-383 are the admin lists, so private and still-pending ones are offered).
- **Admin shell** (2026-12): `/admin` is a full-width workspace, not a
  marketing page. `components/admin/AdminShell.tsx` draws a sticky grouped
  sidebar on `lg+` (Overview: Ops, Analytics; Network: Cameras, Streams,
  Locations, States; Revenue & Leads: Ads, Accounts, Inbox, Review; Content &
  Access: Notes, Events, Audio, Users) and, under 1024px, a section bar with a
  slide-over drawer. The section list, the default (`ops`) and the `?tab=`
  parsing are `lib/adminNav.ts` (`ADMIN_NAV`, `tabFromSearch`,
  `searchForTab`; unit tested); the route's `validateSearch` uses them, and
  Ops keeps the bare `/admin` address. The marketing footer is not rendered
  on `/admin` (`isAdminSurface` in `__root.tsx`). `routes/admin.tsx` loads the
  shared lists once and makes one 30-day `fetchStaffAnalytics` request that
  the sidebar badges, Ops and the Analytics tab share (`loadReport`). The
  list rules staff see are pure helpers in `lib/adminOps.ts` (camera and ad
  filters and counts, `cameraThumbUrls`, `cameraPublicPath`,
  `adDisplayDomain`, `sortStreamsByHealth`, `attentionItems`; unit tested).
  `PanelHeader` / `PanelHeaderStatic` (`dashboardUi.tsx`) are one compact
  header bar shared with `/dashboard`; `PanelHeaderStatic` takes `actions`.
  Row actions in every admin list are always visible, never hover-only.
- **Photo interval and capture health** (DAN-208, API in "Plans and
  retention" → "Capture interval" and "Snapshot archive"):
  - **Edit Camera → "Photo every"** (`components/admin/
    CaptureIntervalEditor.tsx`): three choices, every 15 (Standard), 5 or 1
    minute, saved on its own with `setVideoCaptureInterval` (`PUT
    /cameras/{id}/capture-interval`), like the dewarp section below it. It
    looks up the camera's account (`fetchAllAccounts`) and `GET /plans` when
    the dialog opens and disables what the plan does not allow, with the
    reason under the choice ("This camera has no account", "This account has
    no plan", "The Essential plan captures every 15 minutes";
    `captureOptions` in `lib/capture.ts`, unit tested). The page decides
    nothing: if the lookup fails nothing is disabled, and the API's 403
    message shows in the section's banner. A line under the choices says the
    stored setting and, when the plan makes it slower, the effective one.
    The admin `Video` row carries `account_id`, `capture_interval_minutes`
    (effective) and `capture_interval_set_minutes` (stored); a camera faster
    than 15 gets a "Photo every N min" chip in the Cameras list.
  - **Capture health** (`components/admin/CaptureHealthPanel.tsx`, under the
    Streams tab): one table from `fetchCaptureHealth` (`GET
    /staff/archive/stats`), a row per camera the job has tried since the API
    started: interval, photos, average and largest photo (`formatBytes`,
    KB/MB), average and slowest capture (`formatMs`), failed, dropped (the
    API's `late`), unchanged, last capture. The header says the numbers are
    since the last restart, with the time. A 503 `unavailable` (no capture
    job on that server) reads "Not available"; any other failure shows the
    API's message. Fetched on mount and from its Refresh button, not polled.
  - **Customers, read-only**: "Photo every N min" (`photoEvery`) after the
    place name on each `MyCamerasPanel` row and in the head of
    `/dashboard/cameras/$videoId`, from `OwnerVideo.capture_interval_minutes`
    (15 when an older API sends none). No control: only staff set it.
- **Storage line** (DAN-585): each row of the Accounts list says how much
  disk the account's archived photos take, "Storage: 3.2 GB · 12,400 photos
  · measured Dec 13, 3:00 AM" (`storageSummary`, `photoCount`, `formatBytes`
  in `lib/capture.ts`; the size is photos plus their smaller copies, split
  in the tooltip). It comes from `fetchAccountStorage` (`GET
  /staff/accounts/{account_id}/storage` → `toAccountStorage`), read once per
  account after the list loads, four at a time. A 503 `unavailable` reads
  "Not measured yet", and since the measurement covers the whole archive
  the remaining accounts are not asked; any other failure reads "could not
  be read" on that row only. The per-camera breakdown (size, photos, first
  and last day, largest first; a camera no longer in the admin list reads
  "Deleted camera") is the Storage box of the "Plan and photos" dialog.
  The archive is measured once a day, so nothing re-reads it.
- **Plan and photos** (DAN-586, API in "Plans and photo retention"): the
  dialog in `AccountsPanel.tsx`, for any account, personal ones included. It
  holds the plan (the options are `GET /plans` plus "No plan"), photo
  retention ("Follow the plan" or one of the four rules as an override) and
  the project end date (`ClearableDateField` in `dashboardUi.tsx`), and one
  sentence saying what the draft does ("Photos are kept 3 years."). It sends
  only the fields that changed (`planChanges`) through `updateAccountPlan`
  (`PATCH /staff/accounts/{id}`). When the API refuses the change with 422 on
  `body.confirm_shorter_retention` (`needsRetentionConfirm`; `ApiV1Error`
  carries the first field as `field`), the form is replaced by
  `ShorterRetentionConfirm` (`dashboardUi.tsx`): photos older than the new
  rule are deleted within the hour and cannot be recovered; only its "Delete
  older photos" button resends with `confirm_shorter_retention: true`. The
  page never decides by itself that a change is shorter: the API does. Every
  other error shows the API's message. Edit Sublocation has the location's
  own **Project end date** (clearable; sent as `project_end_date` on `PATCH
  /staff/locations/{id}`, never on a create) with the same confirm step, and
  now shows the API's own message when a save fails. The words live in
  `lib/plans.ts` (`retentionSentence`, `retentionShort`, `retentionLabel`,
  `effectiveRetention`, `planChanges`; unit tested): it describes rules, it
  does not decide them, and `effectiveRetention` there only previews an
  unsaved draft in the API's order (override, else the plan's, else
  `standard`).
- **Billing screens** (DAN-627, API in "Billing state"). `lib/billing.ts`
  (pure, unit tested) holds every word and date sum these screens use: the
  state as a label and a sentence, the banner lines, "3 of 4 cameras", the
  staff list's filters and counts, the bodies the staff dialog sends, and
  the ledger rows as sentences. It decides nothing: what a state gives is
  the API's answer. An instant is printed as a day in the **viewer's own
  time zone**; a date input's day is sent as the end of that day in the
  viewer's time.
  - **Exempt accounts see nothing new.** Every account from before billing
    is `exempt`: no banner, no Billing link, no placeholder. An API older
    than billing sends no `billing`/`service`/`billing_state`, and the
    mappers read that as `exempt` / `on`.
  - **New customer** (`components/admin/NewCustomerDialog.tsx`, the button
    above the Accounts list): company name, plan, "Billed by invoice" (on by
    default) with optional cameras paid for and paid-through day, and the
    first person's role → one `createCustomer` call (`POST /staff/accounts`
    with `invite`). The dialog then shows the invite link once
    (`components/InviteLinkBox.tsx`, the same `${origin}/invite#t=<token>`
    box and copy button the Members panel uses; the token lives only in
    component state). Staff are not added to the account. The older "Create
    Account" form (name + first admin user id) is unchanged.
  - **State column and filter** (`AccountsPanel.tsx`): each row shows
    `BillingStatePill` (`ownerUi.tsx`) and the date that matters next
    ("Paid through …", "Cameras stop …", "Photos held until …"; hidden below
    the `md` width). The filter buttons All / Past due / Frozen / Hold
    ending, each with its count, filter the loaded list in the page
    (`matchesBillingFilter`); "Hold ending" is a frozen account whose hold
    ends within 14 days, the API's own notice window.
  - **Billing dialog** (`components/admin/AccountBillingDialog.tsx`, the
    receipt button on any row): the state in a sentence, how the account is
    billed, cameras used of paid, the dates, any override, then what staff
    can do, each one `PATCH /staff/accounts/{id}/billing`: **Bill by
    invoice** on an account not billed (cameras, paid through); **Record
    payment** on an invoice account (moves `paid_through`, default one month
    on; a lapsed account is back in service at once) and **Stop billing**
    (asks once more, then `exempt`); the **Override** (keep active / freeze,
    until, note; "No override" clears it); and the **History** (the newest
    50 ledger rows). A card account gets the override only. Every refusal
    shows the API's message.
  - **Customer banner** (`components/owner/BillingBanner.tsx`, on
    `/dashboard`, Overwatch and the member camera page, from `billing` on
    `GET /accounts`): "Payment is overdue. Private cameras stop on Mar 3,
    2027." for a past-due account, "This account is frozen. Photos are kept
    until Jun 1, 2027." for a frozen one, a line for an ended one, each with
    a link to that account's billing page; the account's name is put in
    front when the viewer belongs to several. Rendered only after mount (the
    dates are local). The camera page shows its camera's account only.
  - **Frozen cameras** (`service: "frozen"` on the camera): an Overwatch
    tile shows a "Frozen" placeholder and badge and asks for no still and no
    player; the member camera page shows one placeholder in place of the
    player, the latest still and the archive (the API would answer 403 to
    each). NationCam staff still get the player on the camera page, as the
    API still serves them.
  - **Billing page** `/dashboard/billing/$accountId`
    (`routes/dashboard_.billing.$accountId.tsx`, `ssr:false`, underscore
    pattern; `components/owner/BillingPanel.tsx`), read-only, from `GET
    /accounts/{id}/billing`: the state pill and sentence; for an account
    admin the plan, cameras used of paid, paid-through and the state's own
    dates; for an invoice account "Billed by invoice. Contact NationCam to
    change your plan." A viewer sees the state only. Linked from the
    account section's header ("Billing", only when the account is billed)
    and from the banner. There is nothing to pay or change on it yet.
- **Private cameras UI** (DAN-383, API in "Private cameras"):
  - **Admin lists**: `routes/admin.tsx` loads cameras with `GET
    /staff/cameras`, locations with `GET /staff/locations` and states with
    `GET /staff/states` (`fetchAllVideosAdmin`/`fetchAllSublocationsAdmin`
    follow the cursor, 200 a page) instead of the public lists, so every status and visibility reaches
    the Cameras, Locations, Ads/Notes/Events and Accounts panels. Admin rows
    carry the stored source as `src`. Each Cameras and Locations row has an always-visible
    Public/Private switch (`VisibilitySwitch` in `dashboardUi.tsx`, `PUT
    /cameras/{id}/visibility`, `PUT /locations/{id}/visibility`; the API's
    message shows in a banner on failure); a camera that is private only
    through its location reads "Private via location". Private cameras get no
    Embed button or directory links (their public page, still and stream
    404).
  - **Customers see visibility read-only**: `VisibilityPill` (`ownerUi.tsx`)
    on each dashboard camera row (`isPrivateCamera` in `lib/types.ts`). A
    member's camera carries v1's effective `visibility` (private when the
    camera or its location is); a staff row carries the two switches apart
    (`camera_visibility`, `location_visibility`), mapped to
    `visibility`/`sublocation_visibility`. Only NationCam
    admins change it. A live camera also gets a **Watch** link: its public
    page, or `/dashboard/cameras/$videoId` when private; a private camera has
    no Embed code.
  - **`/dashboard/cameras/$videoId`** (`routes/dashboard_.cameras.$videoId.tsx`,
    `ssr:false`; the trailing underscore keeps it out of `/dashboard`'s
    layout, DAN-207's Overwatch links to it): asks for the camera with `GET
    /cameras/{id}` (one call: a member's camera, or any camera for NationCam
    staff; 404 otherwise), else "Camera not found" (a restricted viewer opening an unpicked
    camera lands there too). It shows the live `StreamPlayer`, the latest
    still with Refresh, and the archive: a day picker over the public camera
    page's still viewer (`SnapshotStrip` in member mode, below), one day at
    a time, for every camera the member can view, public ones included.
    "Full size" on the still opens a lightbox with Download. A paused or
    not-yet-live camera shows a placeholder instead of the player. There is
    no thumbnail grid, and no sunrise/sunset marks (the page has no weather
    for a private location).
  - **`SnapshotStrip` member mode**: the `member` prop (`getToken`,
    `dayLabel`, optional `onOpen`) makes the strip load its frames with the
    bearer instead of as plain `<img>` URLs, and drops the section head and
    the public archive link (the page supplies its own). Only frames near
    the scrub position are fetched: the selected one, one behind and six
    ahead at `?w=640`, and the thumbnails six either side at `?w=320`;
    other thumbnails are time-labelled placeholders, and the thumbnail row
    scrolls itself to keep the selected one in view. The preview holds the
    last loaded frame until the next arrives, so scrubbing and playback
    never flash empty. Without `member` the strip renders and loads exactly
    as before (plain `/api/snapshots` URLs, no object URLs).
  - **`SnapshotStrip` on a dense day** (DAN-208; a camera photographed every
    minute has 1,440 stills a day): past 200 stills the thumbnail row
    renders only the 40 either side of an anchor, plus one spacer before and
    one after that keep the row's full scroll width, in public and member
    mode alike. The anchor is the selected still, or where the row was
    scrolled to by hand since the selection last changed, so the row never
    shows an empty stretch. On such a day the row scrolls itself to the
    selected still (as member mode always does), a clicked thumbnail hands
    keyboard focus to the strip (the button may be unmounted as the
    selection moves on), and the speed choices gain 24×. The arithmetic is
    `lib/thumbWindow.ts` (`thumbWindow`, `spacerWidth`, `indexAtScroll`;
    unit tested at 96, 288 and 1,440); `THUMB_LAYOUT` in the component must
    match the row's class names (98px thumbnail, 8px gap, 20px padding). A
    row of up to 200 stills (96 a day at 15 minutes, 192 for "last 24
    hours") is rendered whole, exactly as before. The slider, preview,
    preload and sunrise/sunset marks work by index and did not change; a
    mark outside the window is simply not rendered until the window reaches
    it.
  - **Bearer-token player**: `StreamPlayer` takes an optional `getToken`;
    when set, every `GET /videos/{id}/stream-token` (mount, 60 s-early
    renewal, fatal-network-error recovery) sends `Authorization: Bearer`, and
    the native-HLS fallback still plays the token's `signed_manifest_url`. A
    public camera passes none and sends no header, as before. The review
    queue passes it too (its raw `src` still plays through
    `/api/stream-proxy`; the bearer only matters for an `/api/hls` src).
    `MyCamerasPanel` has no player; its **Watch** link is the preview
    path for private cameras, since a member's camera carries its `src` in the
    `/api/hls` form that `/api/stream-proxy` cannot play.
  - **Private stills and frames**: the latest still is
    `/api/private/videos/{id}/snapshot.jpg` (media); the archive lists are
    `GET /cameras/{id}/frames/days` and `/frames?day=`, whose frame `url`s
    are `/api/v1/cameras/{id}/frames/{day}/{HHMM}.jpg`. All are fetched
    with the bearer (`fetchPrivateImage`, `fetchPrivateFrames`,
    `fetchPrivateFrameDays`) and are shown from object URLs
    (`hooks/usePrivateImage.ts`), revoked when the image unmounts, its path
    changes or the still is refreshed. The viewer's many frames go through
    `hooks/usePrivateImages.ts` over `lib/privateImageCache.ts` (unit
    tested): it holds at most 64 object URLs, revokes the least recently
    wanted past that and all of them on unmount (a day change remounts the
    strip), and never creates one for a frame dropped while still loading.
    A frame that fails to load is reported (`failed`) and never silently
    retried: the strip shows "could not be loaded" with a Try again button
    in place of the previous still, and retries once each time that frame
    is selected again. Never show the previous still under a new time.
- **Shared UI**: `components/dashboardUi.tsx` holds every building block
  used by more than one panel — `PanelHeader`, `CreatePanel`, `AboutField`,
  `FormField`/`FormFooter`, `ConfirmDeleteDialog`/`ModalShell`, `ToggleRow`,
  `StatusDot`/`ActionBtn`, the `toISO`/`toLocalInput` datetime helpers (Ads +
  Events), and the branding form (`useBranding`, `UploadField`,
  `BrandingFields`, shared by States + Sublocations). A panel-local helper
  (a form's own field list, its row component, its edit modal) stays in that
  panel's own file.
- **Errors**: the owner/review/admin API functions in `lib/api.ts` (`fetchMe`,
  `fetchMy*`, `create/update/deleteMy*`, `pause/resumeMyVideo`,
  `fetchReviewQueue`, `approve/rejectVideo`, `approve/rejectSublocation`,
  `fetchAdminUsers`/`fetchAdminUserStats`/`fetchAdminRoles`,
  `fetchMyAccounts`, `fetch/update/removeAccountMember`,
  `createAccountInvite`, `acceptInvite`, `fetchAllAccounts`, `createAccount`,
  `fetchPlans`, `updateAccountPlan`,
  `moveVideoToAccount`/`moveSublocationToAccount`) throw `ApiV1Error` (`lib/v1/http.ts`) carrying the API's own
  `error.message` (for a 422 the first field problem, for a 5xx with the
  request id to quote) rather than a generic "request failed" string, so a
  401/403/409/422/429 shows inline as the exact reason — a missing permission, a camera limit, an invalid status
  transition, a sublocation that still has cameras.
- **Navbar/UserMenu**: `components/UserMenu.tsx`'s dropdown shows "My
  cameras" → `/dashboard` for every signed-in user, and "Admin" → `/admin`
  only when `isAdmin`. `Navbar.tsx` itself carries no auth-aware links (both
  its desktop and mobile menus render `UserMenu`).
- **Overwatch** (DAN-207; named "command center" until 2026-12, and
  `/dashboard/command-center` still redirects; also reachable at its own
  address, see "Overwatch address"): `/dashboard/overwatch`
  (`routes/dashboard_.overwatch.tsx`, `ssr:false`, underscore pattern as
  above; linked from a card on `/dashboard` and "Overwatch" in
  `UserMenu`). Every camera the caller can view (`GET /accounts/{id}/cameras` per account) in one
  account on one wall. The account picker appears with more than one account;
  with no saved choice the first account that has cameras is shown. Tiles are
  grouped under location headings (sorted by location, then title) and paged
  by layout: 1, 4, 9 or 16 tiles per screen, 1/2/3/4 columns. **Wall mode**
  is a fixed full-viewport grid (plus the browser Fullscreen API when it
  grants it; Esc leaves) without headings, since each tile names its
  location. Layout and account choice live in localStorage
  (`nationcam.wall.layout`, `nationcam.wall.account`, every access in
  try/catch; `lib/wall.ts`). `components/wall/WallTile.tsx`: the 320-wide still
  by default (public camera: `cameraStill(..., 320)` with a cache-buster,
  falling back to the bearer route if it fails; private or unapproved-location
  camera: `/api/private/videos/{id}/snapshot.jpg?w=320` with the bearer into an
  object URL that is swapped in place and revoked on replace/unmount), refreshed
  every 60 s while the tab is visible and skipped while the tile is live.
  Live playback (`StreamPlayer`, muted, no controls, `getToken`) starts after
  400 ms of hover or from the tile's play button (first tap on touch screens)
  and stops from the same button; at most 4 players run at once
  (`startLive` in `lib/wall.ts`: the oldest is dropped when a fifth starts;
  tiles that leave the page release their slot). Only `active` cameras not
  reported offline can go live. The badge (`StateBadge` in `ownerUi.tsx`) comes
  from `GET /accounts/{id}/cameras/status` for the shown account, polled every
  30 s while the tab is visible, again when it becomes visible and when the
  shown account changes. The whole tile is a link to
  `/dashboard/cameras/$videoId`. A user with no cameras sees an empty state
  pointing at `/dashboard`.
- **Camera page for public cameras**: v1 gives every camera on our streaming
  server, public or private, its `playback.url` in the `/api/hls/{id}/index.m3u8`
  form (mapped to `src`), so the camera page and the wall play them all
  through the signed proxy with a bearer-authenticated stream token, with no
  rewriting in the browser (the old `watchSrc` is gone); other sources are
  left as stored.

### Overwatch address

DAN-585: `https://overwatch.nationcam.com` is the customers' front door to
the camera wall. It is **the same `web-next` app on a second host name**: the
same build, the same `/api` proxy (so no CORS change), no env var. The name
is one constant on each side: `OVERWATCH_HOST` in
`web-next/src/lib/overwatchHost.ts` and the entry in `hlsStaticHosts`
(`api/internal/handler/hls.go`). Change both together.

- **Server entry** (`web-next/src/server.ts`): when the request's `Host` is
  the Overwatch host, `GET`/`HEAD /` answers `302 Location:
  /dashboard/overwatch` (`Cache-Control: no-store`), and every response the
  app produces from that host (pages, `/api/*`, `/_site/*`, the redirect)
  carries `X-Robots-Tag: noindex`, so the address never competes with
  nationcam.com in search. Every other path is served as it is, and
  `/dashboard/overwatch` on nationcam.com is untouched (no redirect, no
  header). Files Nitro serves straight from `public/` and `/assets/`
  (favicon, `robots.txt`, bundles) do not pass through the entry and get no
  header. Canonical links come from the constant `SITE_URL`, so they still
  point at nationcam.com.
- **Reading the host**: the `Host` header only, which Coolify's Traefik
  passes through unchanged. No `X-Forwarded-Host` is read (the app trusts
  none, and a header any client can send must not change what a
  nationcam.com request gets). The match is exact (`isOverwatchHost`: case, a
  port and a trailing dot ignored; `overwatch.nationcam.com.evil.example`
  is not it), and the redirect target is a constant relative path, so
  nothing from the request reaches `Location`.
- **Sign-in**: `redirect_uri` and the post-sign-out address follow the page
  origin (`lib/authClient.ts`), so the provider must list the Overwatch
  addresses too (owner actions below). The session is per origin: someone
  signed in on nationcam.com signs in once more here (one click while the
  provider session is alive). After sign-in on this host `AuthSync` lands on
  `/dashboard/overwatch` instead of `/dashboard` (`afterSignInPath`; a parked
  invite still wins and goes to `/invite`).
- **Ads**: `AdSenseLoader` in `__root.tsx` never loads the AdSense library
  on the Overwatch host, whatever page a link there leads to. Nothing else
  in the root layout looks at the host: analytics, the navbar and the
  dashboard's own ad-free layout are as on nationcam.com.
- **Players**: `overwatch.nationcam.com` is in `hlsStaticHosts`, so the
  wall's and the camera page's players pass the HLS Referer/Origin gate.
- **Tests**: `lib/overwatchHost.test.ts` (the host match, the landing page,
  the redirect rule) and `TestHLSRefererGate` (the host and a look-alike).
  Checking the host without DNS: `npm run build`, start
  `.output/server/index.mjs` on a spare port with `API_URL` and
  `SITE_API_KEY` set to anything, then `curl -I -H 'Host:
  overwatch.nationcam.com' http://127.0.0.1:<port>/`. `vite dev` answers 403
  to a foreign `Host` (its own host check), so use the built server.
- **Owner actions** (once, outside the code):
  1. DNS: nothing to do, `*.nationcam.com` is already a wildcard.
  2. Coolify → `web-next` → general tab → Domains: add
     `https://overwatch.nationcam.com` beside `https://nationcam.com`, then
     redeploy.
  3. Sign-in provider → the web application: add
     `https://overwatch.nationcam.com/callback` as a redirect URI and
     `https://overwatch.nationcam.com` as a post-sign-out URI.
  4. Deploy order as always: api first (the HLS allow-list), then web-next.

### How the web app calls the API

DAN-584: `web-next` makes no unversioned JSON call. `docs/api-v1-web-mapping.md`
lists every function in `lib/api.ts` with its v1 operation.

- **`lib/api.ts`** keeps the function names and types the screens were written
  with. `lib/v1/shapes.ts` declares what v1 answers, `lib/v1/mappers.ts` (pure,
  unit-tested) turns that into `lib/types.ts` and form inputs into v1 bodies,
  `lib/v1/http.ts` is the transport. A create leaves optional values out; an
  edit is a `PATCH` that sends the whole form, `null` clearing an optional
  object or id.
- **Signed-in calls** (`v1(...)`): browser → `/api/v1/...` through the `/api`
  proxy (`routes/api.$.ts`) with the session's bearer token.
- **Public reads** (`catalogue(...)`) are Catalogue operations made as the
  website. A server render calls `${API_URL}/v1/catalogue/...` with
  `Authorization: Bearer nc_site_${SITE_API_KEY}` and `X-Site-Visitor` set to
  the address the proxy in front of `web-next` saw: the page request's
  `X-Real-IP`, else the last hop of its `X-Forwarded-For`, never the first,
  which a client can forge (`visitorFromHeaders`; the API limits per visitor,
  and with no forwarded address the call lands in the shared allowance,
  which is ten times one visitor's).
  The same loader running in the browser (a client-side navigation), and the
  browser-only calls (weather/lightning/alerts re-polls, ads, the audio
  picker, the public forms, the ad impression), go to **`/_site/...`**
  (`routes/[_]site.$.ts`), which forwards only the paths in
  `lib/v1/siteRoutes.ts` (the Catalogue GETs plus `POST
  /catalogue/ads/{id}/impression` and `POST /catalogue/submissions`; anything
  else, and any other method, is 404) with the credential and the visitor's
  address. It passes on nothing else the browser sent (no cookies, no
  `Authorization`) and returns the API's status, body, `RateLimit-*`,
  `Retry-After` and `X-Request-Id`. Adding a public call means adding its
  path to `siteRoutes.ts` (and its test).
- **A failed catalogue read is not a 404 and not an empty page.** Every route
  loader reads its primary data through `pageData(...)` /
  `pageDataOrNull(...)` (`lib/v1/pageData.ts`): an API 404 (also 400/422)
  throws `notFound()`; a 429 throws `PageDataError(429)` with the API's
  `Retry-After`; anything else throws `PageDataError(503)`. `src/server.ts`
  (the server entry) gives the server-rendered error page that status and
  header, `Cache-Control: no-store`; the router alone would say 500.
  `sitemap.xml` answers the same way. Optional data (weather, conditions,
  lightning, alerts, ads, related notes/events, the home page's popular row,
  the camera page's stills strip) keeps resolving to null/`[]`. Do not write
  `.catch(() => null)` + `notFound()` or `.catch(() => [])` on primary data.
- **The key never reaches the browser.** `siteServer.ts` is only reached
  behind `import.meta.env.SSR`, so the client build drops it. Check after a
  build: `grep -rE "SITE_API_KEY|nc_site_" web-next/.output/public` finds
  nothing.
- **Lists** are followed by cursor to the end where a screen needs all rows
  (`v1All`, `catalogueAll`: 200 a page; catalogue posts give at most 100).
  `/notes?page=N` keeps its page numbers: `fetchPosts` reads from the start
  to the page asked for and slices, never past `POSTS_REACHABLE` (1000 posts,
  11 requests at most); a page beyond that is a 404 with no API call. Anything
  that needs every post (the sitemap) calls `fetchAllPublishedPosts`, one
  cursor walk; do not loop `fetchPosts` over offsets, which restarts from the
  first post each time.
- **Media stays unversioned**: `/api/hls/*`, `/api/videos/{id}/stream-token`,
  `/api/stream-proxy`, `snapshot.jpg`, `stream.m3u8`, `/api/snapshots/*`,
  `/api/private/videos/{id}/snapshot.jpg`, `/api/uploads`, `/api/ads/{id}/click`.
- **Dev.** With `API_URL` and `SITE_API_KEY` set, dev talks to that API. With
  no `API_URL` (the usual case: no local API), public data comes from
  production's own `https://nationcam.com/_site` (read-only: the two public
  writes answer 503 locally and are never sent), and `/api/*` media from
  production as before (`devApiProxy` in `vite.config.ts`, GET only, no
  headers passed, so signed-in screens do not work in dev). That fallback
  only works once this version is deployed.
- **Tests**: `lib/v1/mappers.test.ts`, `http.test.ts` (errors, credential,
  visitor, cursor following), `siteRoutes.test.ts` (the allow-list) and
  `lib/api.test.ts` (signed-in and public functions against a stubbed
  fetch: path, credential, body, and what each makes of the answer).


### Ads

Ads are sold by locality. Which of `video_id` / `sublocation_id` / `state_id` is set
on the row *is* the targeting scope; all three NULL is a global house ad. `/ads/next`
takes the most specific scope that has any eligible ad — camera, then sublocation,
then state, then global — and picks among that scope's ads by weight.

- **Caching**: Redis holds the winning scope's *candidate set* (60s TTL), not the
  chosen ad, so the weighted draw still happens per request. Cached rows are
  re-checked against their active window, and an empty result re-queries live so a
  broader scope can take over the moment a narrower one expires. Ad writes flush `ads:*`.
- **Impressions and clicks** are written straight to Postgres, one row per event.
  They bill advertisers, so they never use the approximate Redis-buffered counter
  that backs `videos.view_count`.
- **Google AdSense** fills the banner slots behind direct-sold ads. The publisher
  ID (`ca-pub-…`) lives in three places that must match: `ADSENSE_CLIENT` and the
  `google-adsense-account` meta tag in `web-next/src/routes/__root.tsx`, and
  `web-next/public/ads.txt`, served at `/ads.txt`. The meta tag and ads.txt are
  what Google's site verification checks. The library itself is loaded by the
  `AdSenseLoader` effect after hydration, on public pages only (not
  `/dashboard`, `/admin`, `/callback`) — never as a server-rendered
  `<script async src>`, because the AdSense library inserts its own script
  before the first `<script>` in the document, and if that happens mid-hydration
  it breaks React's positional matching of the inline theme/JSON-LD scripts.
  Ad units are created in the AdSense console
  and pasted into Dashboard → Ads as `banner_html` House ads with a placement;
  `injectCreative` drops the loader tag from pasted unit code because the root
  layout already loads it once. Do not enable AdSense Auto ads: they place anchor
  and vignette ads over the player and the search dialog.

### Field notes

A small blog ("Field notes"), written in the dashboard's Notes panel and published
at `/notes`. Each post is optionally attached to one state, sublocation, or camera —
whichever of `state_id`/`sublocation_id`/`video_id` is set on the row is the
attachment, same "at most one" CHECK as ads — and shows up as a "Field notes" block
(up to 3 posts) on that camera/sublocation page; all three NULL is an unscoped post,
visible only in the main `/notes` feed. `status` is `draft` or `published`, no
scheduling; publishing a post fills `published_at` the first time only (a later
edit or a draft/republish cycle never resets it). The body is written as the same
light markdown `EditorialText` renders elsewhere on the site, and the cover image
reuses the existing upload flow (`POST /uploads`). Public listings and the
single-post lookup only ever return `status = 'published'` rows, so a draft's slug
is never reachable outside the dashboard; writes flush `posts:*`.

### Events

Hosts' events (tournaments, rodeos, festivals) written in the dashboard's Events
panel, shown on the cameras that can watch them and at the sitewide `/events`
page. Unlike ads/posts, the attachment is not "at most one of three":
`sublocation_id` is required (an event always belongs to one place) and
`video_id` is an optional, additional "watch here" pointer to a specific camera
in that sublocation — the API rejects a `video_id` that doesn't belong to the
chosen `sublocation_id`. `starts_at`/`ends_at` are stored as `timestamptz` and
rendered in the viewer's own local time zone on the frontend, not the camera's.
An event counts as "upcoming" until it ends (or, with no end time, until it
starts) — `GET /events?upcoming=1` backs the sitewide page (limit 50, soonest
first) and the two scoped listings back the "Upcoming" block on a
camera/sublocation page (limit 3); writes flush `events:*`.

### Outdoor-activity stats

`GET /sublocations/{slug}/weather` answers "is it safe and pleasant to be
outside here right now" alongside the existing temp/wind/humidity fields, all
from Open-Meteo and cached the same 10 minutes. Every added field is a
`*float64`/pointer type in Go (nullable JSON, omitted when unavailable) —
each is independent best-effort: a source Open-Meteo doesn't offer for that
model/region, or an upstream call that fails, only nulls that one field and
never fails the response.

- **Fields**: `dew_point_f`, `uv_index` (current, falling back to the nearest
  hourly reading when the model doesn't offer it in `current`), `uv_index_max`
  (today), `wet_bulb_f`, `heat_stress` (`{level, label}`), `cloud_cover_pct`,
  `visibility_mi`, `pressure_inhg`, `pressure_trend` (`rising`/`steady`/
  `falling` vs. the hourly reading ~3h ago), `precip_last_hour_in`,
  `rain_next_hour_pct` (from the 15-minutely forecast where Open-Meteo offers
  it, else the next hourly reading), `storm_potential` (`{level}`), `us_aqi`
  (`{value, category}`).
- **Sources**: the same Open-Meteo forecast call's `current`/`hourly`/`daily`/
  `minutely_15` blocks, plus one extra call to the Air Quality API
  (`air-quality-api.open-meteo.com`) for `us_aqi` — the only new upstream
  request DAN-32 adds. With `OPEN_METEO_API_KEY` set these (and the marine
  call) go to the `customer-` hosts with the key; see "Weather recording".
- **Visibility unit**: Open-Meteo has no unit parameter for visibility; it
  follows `precipitation_unit`. This request asks for inches, so the reading
  comes in **feet** (`current_units.visibility` is `"ft"`; metres without
  `precipitation_unit=inch`). `visibilityMiles` in `handler/weather.go` reads
  the unit from the answer (`ft` or missing: feet; `m`: metres; anything
  else: no value). Until DAN-588 the reading was taken as metres, so the
  public `visibility_mi` was 3.28 times too high (10 mi shown for 3.05 mi);
  `public_weather.golden` was updated for that one field. The recorder's own
  client (`siteweather/openmeteo.go`) always read the unit, so stored
  observations were never wrong. The conditions page's forecast and hourly
  strip do not ask for visibility.
- **Heat stress** is a standard WBGT flag-condition estimate from wet-bulb
  temperature when the forecast offers it, else apparent ("feels like")
  temperature as a stand-in: low < 80°F, moderate 80–84.9°F, high 85–87.9°F,
  extreme ≥ 88°F. Every label says "(estimate)" — this is a forecast reading,
  not a measured globe-thermometer WBGT.
- **Storm potential** is CAPE-based: low < 500 J/kg, moderate 500–1500 J/kg
  (or any 15-minutely lightning potential > 0), high > 1500 J/kg. This is a
  forecast-model signal, not real strike detection — Open-Meteo has no
  lightning sensor network, so the wording (API and frontend both) must never
  imply live lightning detection or an on-site station.
- **US AQI category** follows the standard EPA bands (Good/Moderate/Unhealthy
  for Sensitive Groups/Unhealthy/Very Unhealthy/Hazardous).
- **NowPanel** shows these as a second row of color-coded tiles (Heat stress,
  UV, Air quality, Rain next hour, Storm potential — tiles with a null value
  are omitted, the whole row is omitted when every one is) with a one-line
  legend, plus dew point/pressure+trend/visibility/cloud cover added to the
  existing detail stats. The conditions page's 12-hour strip (hour, temp,
  rain %, wind, UV) is server-rendered from `GET .../conditions`'s `hourly`
  array, which reuses the same forecast call as the 3-day forecast.
- Active NWS watches/warnings for the same coordinates are a separate
  endpoint (`GET .../alerts`, see API Endpoints) — official NWS products
  from api.weather.gov, not an Open-Meteo forecast estimate like the fields
  above, so they are never folded into this response.

### Logto management connection

`api/internal/logtoadmin` reads Logto's user/role data server-side through a
Logto **machine-to-machine (M2M) app**, so the admin console's Users panel
(and Home) can answer "how many users, who is admin, is any role a default"
without console access. It is entirely optional: unset `LOGTO_M2M_APP_ID`/
`LOGTO_M2M_APP_SECRET` and the `/admin/*` routes below are not mounted at
all (a request 404s, same as any undefined route) — the API logs one info
line at startup either way, and never logs the app secret or an issued token.

- **Token lifecycle**: `logtoadmin.Client` exchanges the M2M app's
  credentials for a Management API access token via the `client_credentials`
  grant (`POST {LOGTO_ENDPOINT}/oidc/token`, HTTP Basic auth = app ID/secret,
  `resource=https://default.logto.app/api`, `scope=all`), caches it, and
  refreshes 60s before expiry. A request that still gets a 401 (revoked
  token, clock skew) invalidates the cache and retries once. Every request —
  token exchange and each Management API call — has its own 10s timeout.
- **Endpoints**: `GET /admin/users`, `/admin/users/stats`, and `/admin/roles`
  (see API Endpoints above) are guarded by `RequireAPIKeyOrAdmin(OPS_API_KEY)`
  — the same pattern as `/streams` — so either an admin sign-in (a token
  carrying the admin permission, as `RequireAdmin` checks) or the
  `X-API-Key: $OPS_API_KEY` header gets in; with `OPS_API_KEY` unset, only an
  admin sign-in does. A signed-in user without the admin permission gets 403. Per-user and per-role role/scope lookups run
  with bounded concurrency (5 at a time) since Logto has no batch endpoint
  for "roles for these users". Responses are cached 60s in Redis
  (`admin:users:*`, `admin:roles`), shorter than the usual 5 minutes since
  this backs a live admin console.
- **Console setup**: Logto admin console → Applications → Create application
  → **Machine-to-machine** → name it (e.g. "NationCam API") → in the new
  app's **Roles** tab, assign the built-in **"Logto Management API access"**
  role → copy the **App ID** and **App Secret** → set `LOGTO_M2M_APP_ID` /
  `LOGTO_M2M_APP_SECRET` in Coolify → generate an `OPS_API_KEY` (32+ random
  chars) and set it too → redeploy the `api` service.

### Lightning

`api/internal/lightning` turns NOAA's GOES-East Geostationary Lightning Mapper
into a live per-sublocation status (DAN-34). This is the real strike feed the
storm-potential tile above explicitly is not — but it is **satellite**
detection, informational only. The API, the UI copy and this file must never
call it ground-based detection or a certified safety system; the card's
footnote ("Satellite-detected (NOAA GOES). Informational only — not a
certified safety system.") is part of the contract.

- **Source**: GLM Level-2 LCFA files on NOAA Open Data — public S3
  (`https://noaa-goes19.s3.amazonaws.com`, `LIGHTNING_BUCKET`), no
  credentials, no SDK. One ~230 KB NetCDF4 file per 20-second window under
  `GLM-L2-LCFA/YYYY/DDD/HH/` (UTC day-of-year and hour), appearing ~20 s after
  the window ends; the key encodes the window as `sYYYYDDDHHMMSSt`. GOES-19
  covers all of CONUS. Parsed with a pure-Go NetCDF4/HDF5 reader
  (`github.com/batchatco/go-native-netcdf`, no CGO): `flash_lat`/`flash_lon`,
  `flash_time_offset_of_first_event` (an `_Unsigned` int16 with
  `scale_factor`/`add_offset`, seconds since the epoch in its `units`),
  `flash_quality_flag` (only `0` = good is kept). Flashes in a file are ordered
  by id, not time.
- **Cadence**: `lightning.Job` (started from `main.go`, same lifecycle as the
  snapshot job) ticks once at boot and then every 60 s on the minute. It
  lists the current UTC hour prefix — plus the previous hour within 2 min of
  the boundary, and every hour back to the last processed key, floored at 60
  min (so a cold start fills the whole buffer) — fetches keys newer than the
  last processed one four at a time with a 15 s per-request timeout, and
  files the good flashes within **100 km of any sublocation with
  coordinates** (site list refreshed every 10 min) into a 60-minute in-memory
  buffer. One file or listing failing is one warn line and never stops the
  tick; each tick logs one `lightning tick` info line (files, failed,
  flashes, kept, buffered, newest_age). The buffer is mirrored to Redis
  (`lightning:store`, one JSON value, 65-min TTL) after every tick and loaded
  at startup, so a restart does not blank the status. `LIGHTNING_ENABLED=false`
  skips the job; the route still mounts and answers 503.
- **Policy** (constants in `lightning.go`, the one place they live): `alert` =
  any flash within **10 mi** in the last **30 min**, with `all_clear_at` = the
  latest such flash + 30 min; `caution` = any flash within **30 mi** in the
  last 30 min; `clear` otherwise. `nearest_mi` is the closest flash within 30
  mi in the window, `last_strike_at` the most recent; both null when there
  were none. Distances are haversine, reported in statute miles. The endpoint
  answers 503 when the newest successful fetch is older than 5 min, so a
  stalled feed reads "unavailable" rather than a false "clear".
- **UI**: `LightningCard` in `NowPanel.tsx` — one card above the outdoor row on
  the sublocation and camera pages, and on the conditions page with the two
  strike counts. Server-rendered from the route loader's `fetchLightning`
  (null on 404 → no card; `'unavailable'` on 503 → muted card), then
  re-polled every 60 s while mounted; the alert state shows a live mm:ss
  countdown to `all_clear_at` and refetches the moment it hits zero. Times
  are the viewer's local time and are only rendered after mount (the server
  cannot know the viewer's zone). Colors reuse the theme's calm/caution/
  alert tone tokens.

### Embed widget

`web-next/src/routes/embed.$slug.$sublocationSlug.$cameraSlug.tsx` (route
`/embed/{state}/{sublocation}/{camera}`, DAN-33) renders a self-contained
card — still (or live player with `?player=1`), a compact conditions row,
`LightningCard` when available, and a "Watch live on NationCam" link — meant
to sit in another site's `<iframe>`. It reuses `__root.tsx`'s single root
route rather than a second document shell: `isEmbedSurface` there strips the
navbar/footer/ad slots/AdSense/PostHog/devtools for `/embed/*` and sets the
theme class straight from `?theme=` (default dark) instead of localStorage,
so every viewer of a host's page sees the same theme. Fetching the camera is
what records the view (same endpoint the camera page loader uses), and there
is no ad slot in the card, so an embed load never touches the ad-impression
path. `web-next/vite.config.ts`'s `nitro({ routeRules })` sets
`Content-Security-Policy: frame-ancestors 'self'` on `/**` and
`frame-ancestors *` on `/embed/**` (the more specific rule wins), so no
NationCam page except the embed can be iframed on another origin (DAN-241; no
`X-Frame-Options` is set anywhere). **Licensing rule:** the route's loader
reads the framing page from the SSR request (`Referer`, plus `Sec-Fetch-Dest`
to tell a frame from a direct visit; `document.referrer` on a client
navigation) and compares its host (ignoring `www.`) to the sublocation's
`host_url` domain; nationcam.com and localhost always pass. A mismatch — or a
framed request with no Referer — renders a "This camera is not licensed for
this site" card with a link to the camera page and no player, still or
conditions. A sublocation with no `host_url` (free-camera hosts) may be
embedded anywhere, and a page opened directly is always shown. The live
player inside a licensed embed streams through `/api/hls/...` (see "HLS
proxy" below); the player runs on nationcam.com, so its Referer passes, and
fetches its own short-lived token at mount like every other player. `EmbedSnippet.tsx` builds the `<iframe>` snippet
(400×360 default) and a copy-to-clipboard box shown behind "Embed this
camera" on the camera page and an "Embed code" button on Dashboard →
Cameras. Embed pages are not in the sitemap and set
`<meta name="robots" content="noindex">`.

### HLS proxy

Restreamer-backed cameras are never handed out by their public Restreamer URL
(DAN-241). Every public video response — `GET /videos...`, the camera page,
related cameras — carries `src` = `/api/hls/{video_id}/index.m3u8`
(`hlsPublicSrc` in `handler/hls.go`); that URL plays nothing by itself — see
"Signed URLs" below. External HLS/MP4 sources are left as stored. `snapshot.jpg`, the snapshot archive and `first_src` keep reading
Restreamer directly server-side and stay public (Windy/Ventusky). Admin
`PUT /videos/{id}` treats a `src` equal to the proxy form as "unchanged" and
keeps the stored URL, since the admin list reads the public endpoint.

- **Routes**: `/hls/{video_id}/index.m3u8` (manifest), `/hls/{video_id}/{segment}`
  (variant playlists, segments, init maps — filename must match
  `^[A-Za-z0-9][A-Za-z0-9._-]*\.(m3u8|ts|m4s|mp4|aac|mp3|vtt|webvtt)$`) and
  `/hls/{video_id}/poster.jpg` (watermarked still, public, 60 s Redis cache;
  what `streamPoster` returns for a proxied src).
- **Upstream is pinned**: the URL comes from `videos.src` (via
  `GetPlayableVideoSource`: a live camera — active/paused, place approved —
  of either visibility, plus whether it is private; anything else is 404.
  The public poster uses `GetPublicVideoSource`, which also requires
  `visibility = 'public'`), the segment resolves to a file beside the manifest,
  redirects are not followed. Manifests (≤1 MB) are rewritten so each URI
  becomes `/api/hls/{id}/{file}` (URIs leaving the directory/host are
  dropped); segments are streamed (≤50 MB, 15 s timeout) through one pooled
  32 KB buffer (`hlsCopy`, no body buffering) with `Cache-Control: private`
  and `Vary: Origin, Referer`. id → src is memoized in memory for 10 s
  (`hlsSrcCache`), so a segment costs no Postgres round trip; a rejected or
  paused camera stops being served within that window. The upstream client
  has its own transport (256 idle conns per host — the default 2 would open
  a new connection per segment under load).
- **Signed URLs** (DAN-242, `handler/hlssign.go`; `hlsGuard` is the single
  verification hook). HMAC-SHA256 with `HLS_SIGNING_KEY` over
  `(video_id, path, exp)`, compared constant-time, accepted up to 30 s past
  `exp` (clock skew) and never with an `exp` further out than 12 h + 1 min.
  A request carries one of two shapes, else 403 (`missing stream signature`
  / `invalid stream signature` / `stream link expired`):
  - **Player token** — header `X-HLS-Token: {exp}.{sig}` signed over path
    `*` (any file of that camera), 5 min, from the uncached
    `GET /videos/{id}/stream-token`. `StreamPlayer` fetches it at mount for any
    `/api/hls/{id}/index.m3u8` src, attaches it to every manifest/segment
    request via hls.js `xhrSetup`, renews it 60 s before expiry, and renews
    immediately on a fatal network error (a laptop waking from sleep). These
    requests must **also** pass the Referer/Origin gate below (defence in
    depth). A live viewer watches for hours; a copied URL carries no token,
    and a copied token is dead within ~5 min.
  - **Signed URL** — `?exp=&sig=` signed over that exact file name. Used by the
    `stream.m3u8` 302 (manifest valid **12 h**) and by `StreamPlayer`'s
    native-HLS fallback for browsers without MSE/MMS (`signed_manifest_url`,
    1 h). The proxy rewrites such a manifest with a signed URI per entry:
    playlists inherit the manifest's `exp`, segments/init maps get
    `min(now + 2 min, manifest exp)`, re-signed on every manifest fetch, so a
    plain HLS player keeps playing while a copied segment URL dies in 2 min.
    These requests **skip** the Referer gate on purpose: their consumers
    (third-party players behind `stream.m3u8`) send no nationcam Referer, and
    the file-bound, expiring signature is the gate. Why 12 h: consumers
    re-resolve the stable `stream.m3u8` URL each time they start playback, so
    the window only has to cover one long session (a wall display through a
    working day) while a URL copied out of the redirect still dies the same
    day. The redirect is public, so its signature buys expiry, not exclusivity.
  - **Private scope** (DAN-205): a private camera's token and signed URLs are
    signed over `private/*` / `private/{file}` instead, and are minted only
    by `stream-token` after `CanViewCamera`. The guard accepts either scope
    and the lookup then requires it to match the camera's current
    visibility (else 404), so a public-era URL or token dies the moment a
    camera turns private and a private one never plays a public camera. A
    private signed URL is never valid longer than 1 h + 1 min (the
    native-HLS window), so the 12 h `stream.m3u8` shape can never exist for
    a private camera — and `stream.m3u8` itself 404s for one, since it is
    keyed off `GetVideoBySlug`. Otherwise private playback is identical:
    same Referer gate on token requests, same rewriting, same proxy.
  - Unset `HLS_SIGNING_KEY` → random per-process key + one WARN at boot; URLs
    die on restart and differ across replicas (fails closed). Rotating the key
    ends every outstanding token/URL; live players recover by renewing.
  - `/hls/{id}/poster.jpg`, `snapshot.jpg` and the snapshot archive stay
    unsigned and public for public cameras (all three 404 for a private
    one). Admin/owner/review previews play the raw `src` from
    `/review` and `/me` through `/api/stream-proxy`, unchanged — except that
    `/me` returns a private camera's `src` in the proxy form and its
    `stream_id` as null, so a private camera plays there with a stream token.
- **Referer/Origin gate** (player-token requests only): a request must carry a
  Referer or Origin and
  every one it carries must be nationcam.com / www.nationcam.com,
  overwatch.nationcam.com (the Overwatch address, DAN-585; no other
  subdomain), localhost / 127.0.0.1 (dev), or a licensed embed host;
  otherwise 403. The fixed names are `hlsStaticHosts` in `handler/hls.go`. Licensed hosts are
  the `host_url` domains of approved sublocations
  (`ListLicensedHostURLs`), compared without `www.`, cached in memory for 5
  minutes (same TTL as the stream-proxy allow-list, stale set kept if a refresh
  fails). Spoofing the header alone no longer fetches anything.
- **Load** (`hls_load_test.go`): `HLS_LOAD=1 go test ./internal/handler -run
  TestHLSLoadHarness -v` relays a 512 KB segment from a fake upstream through
  the proxy at 50 and 200 concurrent clients and compares with direct upstream
  fetches; `go test ./internal/handler -run '^$' -bench HLSSegment -benchmem`
  reports per-segment allocations.

### Private cameras

DAN-205: a camera or a location can be **private** — for construction
customers whose cameras only their own team may see. `visibility`
(`public` | `private`, default `public`) on `videos` and `sublocations`,
added idempotently in `schema.sql`; every existing row stays public.

- **Who sets it**: NationCam admins only, `PUT /videos/{id}/visibility` and
  `PUT /sublocations/{id}/visibility` (flush `videos:*`, `sublocations:*`,
  `states:*`). Customers see it read-only; their own "make public" request
  through review is a later unit. The admin camera list is
  `GET /videos/paginated` (every status and visibility).
- **Effective visibility**: a camera is private when its own visibility or
  its location's is `private` — a private location hides itself and every
  camera in it.
- **Public surfaces**: the public-visibility predicate (see "Owner accounts
  and review") also requires `visibility = 'public'` on the camera and its
  location, in every public query: the lists (so the sitemap and search),
  popular/newest, related, `GetVideoBySlug` and everything keyed off it
  (camera page, embed, frames, `snapshot.jpg`, `stream.m3u8`), the location
  slug lookup (weather, conditions, lightning, alerts 404),
  `video_count`/`first_src` on locations and states, and
  `GetPublicVideoSource` (the public poster). Events in a private location
  are dropped from the public listings, and an event or post pointing at a
  private camera/location shows without its title/slug. `/snapshots/{id}/…`
  404s for a private camera (`IsVideoPrivate`).
- **Who can view**: `CanViewCamera` (see "Accounts and members"): members of
  the camera's account by their role and picks, and NationCam admins for
  support. Live stream: `GET /videos/{id}/stream-token` (401 without a
  bearer token, 404 to anyone else) → a private-scope token that plays
  through `/api/hls` like any camera (see "HLS proxy"). Still and archive:
  the bearer-authenticated `/private/videos/{id}/snapshot.jpg`,
  `/frames?day=`, `/frames/days`, `/frames/{day}/{HHMM}.jpg` (any camera the
  caller can view; `Cache-Control: private`). The private still is cached in
  Redis as `videos:private-snapshot:{id}`, never under the public poster key.
- **The archive keeps capturing** private cameras (`ListArchiveSources`
  ignores visibility); their frames are served only by the private routes.
- **Restreamer UUID**: no public or account-member response carries a
  private camera's raw Restreamer `src` or `stream_id` (`/me/videos` redacts
  both). Restreamer's memfs itself stays world-readable to anyone who
  learns the UUID — accepted for now; the UUID only lives server-side and in
  admin responses (`/videos/paginated`, `/review`, account moves).
- **Tests**: `handler/private_test.go` (token 401/404/200, private playback
  through the proxy, scope mismatch, poster/archive 404, the private
  routes, the admin switch, redaction) and `sql/private_test.go` (the
  predicate, CHECKs, counts, archive, events/posts — `TEST_DATABASE_URL`).

### Stream Management

The `/streams` endpoints proxy to a self-hosted datarhei Restreamer instance. They are only
available when `RESTREAMER_URL` and `STREAMER_API_KEY` are configured. Auth is via the `X-API-Key`
header, or an admin sign-in (the admin console); a signed-in user without the admin permission gets 403. Stream creation is rate-limited to 10 requests per minute.

- **HLS output**: Streams are accessible at `{RESTREAMER_URL}/memfs/{streamId}.m3u8`
- **Codec**: Passthrough (`-codec:v copy -codec:a copy`) by default — no re-encoding
- **Reconnect**: Auto-reconnect on failure with 15-second delay
- **Token management**: The Go API manages Restreamer JWT tokens internally (auto-refresh)

### Snapshot archive

`api/internal/archive` keeps a browsable history of every camera's watermarked
stills on the `snapshots` Docker volume (`SNAPSHOTS_DIR`, default
`/app/data/snapshots`, `./snapshots` outside Docker). A background job started
from `main.go` runs on the server's root context and stops with it:

- **Capture**: every 15 minutes, aligned to :00/:15/:30/:45, one still per active
  video via the same `SnapshotForSource` pipeline as `snapshot.jpg` (Restreamer
  `memfs/{id}.jpg` + watermark; non-Restreamer sources are skipped). Written to
  `{video_id}/{YYYY-MM-DD}/{HHMM}.jpg` with day and time in **America/Chicago**,
  atomically (temp file in `{SNAPSHOTS_DIR}/.tmp`, then a rename into the
  day; thumbnails the same way through `Store.WriteThumb`, so no temp file is
  ever made beside the frames). Four captures run at once, each with a 20s
  timeout; one camera failing is logged and never stops the rest. A camera
  that belongs to an account is written to its account's area instead (see
  "Two areas" below).
- **Two areas** (DAN-585), on the one volume:

  ```
  {SNAPSHOTS_DIR}/{video_id}/{day}/{HHMM}.jpg                        public area: cameras with no account
  {SNAPSHOTS_DIR}/accounts/{account_id}/{video_id}/{day}/{HHMM}.jpg  an account's area: every camera it owns
  ```

  Keyed by **account, not plan**: every account-owned camera, personal
  accounts included, is in its account's area, and the plan only picks the
  retention rule, so setting or clearing a plan moves no file. A camera with
  no account is where it always was and behaves exactly as before.
  `archive.Key{VideoID, AccountID}` (`AccountID` 0 = public area) names one
  camera's frames; `Store.Write`, `Days`, `Frames` and `Resolve` take it, and
  `archive.KeyOf(videoID, row.AccountID)` builds it from a row. Thumbnails
  stay beside their frames in either area.
- **URLs do not change.** `/api/snapshots/{video_id}/…`,
  `/api/v1/cameras/{id}/frames/…`, `/api/private/videos/{id}/…` and the frame
  lists name the camera only and answer the same bodies whichever area holds
  the frames. Each read gets the camera's `account_id` first: the v1 archive
  operations from the camera row, everything that starts from a camera id
  (`/snapshots/*`, the public and catalogue frame lists, the private routes)
  from `GetVideoArchiveOwner` (private flag + `account_id`, the one query
  `/snapshots/*` already made as `IsVideoPrivate`). Only the owner's area is
  read: there is no fallback to the other one.
- **Path safety.** The camera and account parts of a path are printed from
  integers (`Key`), never taken from a request string. `archive.ParseRel`
  checks a `/snapshots/*` path and returns the id as a number;
  `Store.Resolve(key, day, file)` checks the day and the file against the
  exact shape the archive writes. No request can name `accounts/`.
- **Capture** reads each camera's `account_id` with the source list on every
  tick (`archive.Source.AccountID`, both lanes), so an account camera is
  filed in its account's area from the first capture after deploy and a moved
  camera from the next tick.
- **Moving frames never deletes or overwrites** (`archive/move.go`). A move
  is a rename on the one volume: a day the destination does not have is
  renamed whole, a day both sides have is merged frame by frame (a hard link
  under the new name, then the old name removed, so an existing file cannot
  be replaced), thumbnails follow their frame. Where both sides hold the
  **same frame**, the destination's is kept, the source's is left where it
  is, and it is counted as a collision and logged (WARN). The only things
  removed are directories the move emptied. A move cut short is safe to run
  again.
  - `Store.Relocate(videoID, from, to)`: every route that moves a camera
    calls it right after the database change, through the one helper
    `Store.MoveCamera(videoID, row.AccountID before, to)`: the two v1 staff
    operations (`move-camera`, `move-location`) and the unversioned
    `PUT /videos/{id}/account` and `/sublocations/{id}/account`. It moves from
    the old account's area, or from the public area when the camera had no
    account. If it fails the move still stands, one WARN is logged, and the
    next reconcile finishes it. The frames then follow the **new** account's
    retention rule.
  - `Store.Reconcile(owners)`: runs when the job starts, before anything is
    captured or pruned, and before every retention pass (hourly). It moves a
    camera in the public area that has an account to its account's area (the
    frames from before the areas existed, anything a rolled-back build wrote,
    a move cut short), and a camera in one account's area that now belongs to
    another. One `snapshot archive reconciled` info line per pass:
    `cameras_moved`, `days_moved`, `days_merged`, `frames_moved`,
    `collisions`, `failed`. If the owners cannot be read it does nothing.
  - **Locks** (`Store`, comment at the top of `archive/store.go`). The
    **area lock** is held by `Relocate`, `Reconcile` and `Prune`, and the job
    takes it once (`Store.Exclusive`) around "read the policies, reconcile,
    prune" and around the boot "read, reconcile". A `Relocate` follows the
    commit of its database change, so it runs either wholly before that read
    (which then sees the new account) or wholly after the pass: a reconcile
    can never move frames back to where an older read says they belong,
    retention never judges frames by a policy read before they moved, and
    retention's tidying of empty directories never removes one a move has
    just made. The policy read made under the lock is limited to 30 s. A
    staff move therefore waits for a running retention pass. A **per-camera
    lock** is held while that camera's directory is moved and while a capture
    renames its finished frame into place. Capture never takes the area lock,
    so a long reconcile or retention pass does not delay it; it waits only
    for a move of its own camera.
  - **A capture in flight during a move** loses nothing. Each move records
    the camera's new area for an hour (`Store.current`), so a capture that
    was started with the old account files its frame in the new area. If its
    day directory is removed under it anyway (retention tidying, another
    process), `Store.Write` makes it again and places the frame once more:
    one retry, then the error, and the staged temp file is removed either
    way. `moveDay` treats a "not found" from the rename as "already moved"
    only when the source day itself is gone; otherwise it makes the
    destination's camera directory again, retries once, and counts a failure
    if that fails too.
  - **Temp files** (`.tmp-*`) are never frames: every listing, move and
    retention rule ignores them. Ones older than 10 minutes (left by a
    process that died, or by a build that wrote them beside the frames) are
    removed by retention from the staging directory, from thinned days and
    from the last two days of every camera, and by a move from a day it
    merges.
  - **Known, not fixable in code: a deploy overlap.** While an old and a new
    container both run, both capture. If the old one is a build from before
    the areas (or has not seen a move yet), it writes an account camera's
    frame to the public area while the new one writes the same minute to the
    account's area. The account-area copy is the one served. The next
    reconcile finds the public-area copy, leaves it where it is, and reports
    it as a collision on every hourly pass (`collisions` on the info line and
    one WARN) until someone removes it by hand; retention never thins it
    there. Nothing is lost.
  - **A camera that loses its account** (only through `ON DELETE SET NULL`)
    and **a deleted camera or account**: the directory stays in the old
    account's area and is not served; new captures of a camera with no
    account go to the public area. Moving the old frames to the public area
    would hand paid-for photos to the 14-day rule. Nothing removes such a
    directory automatically; it shows up as an orphan (below).
- **Rollback.** The build before the areas walks only all-digit top-level
  directories, so its retention pass cannot touch `accounts/`
  (`TestLegacyPruneLeavesAccountAreasAlone` runs that build's pass, kept in
  the tests as `legacyPrune`, over a tree with `accounts/`). While rolled
  back, account cameras' frames are safe but not shown, and new captures land
  in the public area under the 14-day rule; the next roll-forward's reconcile
  moves them. A rollback of more than 14 days loses the thinned frames of
  that window.
- **Two lanes** (DAN-208). The loop above is the **standard lane**
  (`Job.CaptureAll`) and is what every camera at 15 minutes gets, unchanged:
  same ticks, same file names, same pipeline
  (`TestStandardLaneUnchangedFor15MinuteSources` compares it with the old
  loop, kept there as `legacyCaptureAll`). A camera whose effective interval
  is 1 or 5 minutes (see "Plans and retention") is captured by the **fast
  lane** instead (`Job.CaptureFast`): a second loop ticking every minute,
  capturing the sources that are due (`archive.Due`: minutes since the epoch
  modulo the interval, so 5-minute cameras land on :00/:05/…), 1-minute ones
  first, with its own pool (`ARCHIVE_FAST_CONCURRENCY`, default 4) and the
  same 20 s timeout. The lanes share no pool and no lock, so a slow fast lane
  cannot hold up the standard one. A fast capture that has not **started**
  within 30 s of its tick is dropped and counted as `late`: nothing is queued,
  a late frame is never filed under the wrong minute, and a pass ends within
  50 s so passes never overlap. Each minute starts one camera further along
  the list, so an overloaded lane does not always drop the same cameras. The
  fast lane reads the source list once a minute (5 s limit) and logs nothing
  on a minute with nothing due.
- **Measurement** (`archive.Stats`, in memory, since the process started):
  per camera `frames`, `bytes`, average and largest frame, average and
  slowest capture (ms, from asking for the still to the file being on disk),
  `failed`, `late`, `unchanged` and the last capture time. `unchanged` counts
  a frame whose JPEG is byte-identical to that camera's previous one (the
  frame is still written): it says whether the streaming server really
  produces a new still that often. Staff read it at `GET
  /api/v1/staff/archive/stats`. Each lane's `snapshot archive tick` log line
  carries `lane`, `ok`, `failed`, `skipped`, `late`, `unchanged`, `bytes`,
  `ms_avg`, `ms_max`. Streaming-server CPU is not visible from this process:
  capture time and failures are the proxy, the host graph is the real number.
  Read these before selling one photo a minute.
- **Retention** runs hourly (and one minute after boot), after a reconcile,
  area by area (see "Plans and retention" below). The public area always
  gets the `standard` rule, which is what every camera had before plans:
  frames older than 14 days are deleted except the frame closest to 12:00
  local per day, which is kept for 365 days. Each `accounts/{account_id}`
  gets that account's rule (an account with no plan: `standard`), for every
  camera directory in it: retention goes **by the account in the path**, so
  a deleted camera's directory is still pruned by its account's rule and the
  account's own end date. A directory whose account does not exist is kept
  whole and reported (`orphan_accounts`, one WARN). An account camera's
  frames still in the public area (not yet reconciled, or left by a
  collision) are never thinned there. Empty day and camera directories are
  removed. The rule per day is the pure `archive.Decide(rule, day, today,
  projectEnd)`; `Store.Prune(now, policies)` walks the tree with it. Each
  pass logs one `snapshot archive pruned` line: `days_kept`, `days_thinned`,
  `days_deleted`, `frames_deleted`, `cameras_skipped`, `orphan_accounts`.
- **Disk use** (`archive/usage.go`): `Store.Measure` walks the archive and
  adds up, per account and per camera directory, `bytes`, `frames`,
  `thumb_bytes`, `oldest_day`, `newest_day`, plus one figure for the public
  area and the list of **orphans** (a directory under `accounts/` whose
  account is gone, or whose camera is no longer that account's). The job runs
  it on a goroutine of its own, 5 minutes after it starts and daily at 03:00
  archive time, so it never holds up capture or retention; the result sits in
  `archive.UsageTracker` (a mutex around a value) and is mirrored to Redis
  (`archive:usage`, one JSON value, 50 h TTL, loaded at boot like
  `lightning:store`). No table. One `snapshot archive measured` info line
  with the totals. Staff read it at `GET
  /api/v1/staff/accounts/{account_id}/storage` (404 unknown account, 503
  `unavailable` before the first measurement) and, for the public area and
  the orphans, in `GET /api/v1/staff/archive/stats`.
- **Reads**: the directory tree is the only index — no table backs it. The two
  `/frames` listings are cached under `videos:*` (today's frame list for 60s,
  everything else the usual 5 min); frame URLs in the JSON are `/api/snapshots/...`,
  the same browser-facing form as `/api/uploads/...`. `/snapshots/*` only serves a
  path that matches `{digits}/{YYYY-MM-DD}/{HHMM}.jpg` exactly, so traversal never
  reaches the filesystem. A day's frame list is one unpaged array (1,440
  entries for a one-minute camera). `Store.Days` stops at the first frame of
  each day directory instead of reading it whole.
- **Private cameras** (DAN-205) are captured like any other active camera,
  but `/snapshots/*` 404s for them; members read them through
  `/private/videos/{id}/frames…` (see "Private cameras").

### Plans and retention

DAN-586: how long a camera's archived photos are kept follows its account's
plan. DAN-208: so does how often it can be photographed. DAN-585: one gate
refuses a paid setting a camera is not entitled to, and each account's photos
are in its own area of the archive (see "Snapshot archive"), which retention
prunes by that account's rule.

- **The one rule**: `api/internal/plans` (pure, no database). `plans.For(
  hasAccount, plan, retentionOverride)` returns `{Plan, Retention,
  FastestCaptureMinutes, Paid}`; the retention job, the capture job and the
  API all call it, and nothing else decides what a plan gives. `Paid` is true
  only for a camera that has an account whose plan this build knows. `GET /api/v1/plans` serves the
  table. Plan ids match `web-next/src/lib/constructionPricing.ts` and the
  CHECK on `accounts.plan`: add a plan in all three.

  | Plan | Retention | Fastest capture |
  | --- | --- | --- |
  | none, or no account | `standard` (14 days whole, noon frame to 365 days) | 15 min |
  | `essential` | `project_plus_1y` (everything until 1 year after the project end; no end date = keep everything) | 15 min |
  | `pro` | `3y` (everything for 3 years, no thinning) | 1 min |
  | `premium` | `permanent` | 1 min |

- **Effective rule** = `accounts.photo_retention` if set (an override for a
  custom deal), else the plan's, else `standard`. **Project end date** of a
  camera = `COALESCE(sublocations.project_end_date,
  accounts.project_end_date)`. A photo taken after the end date is kept one
  year from its own day.
- **The job** (`archive.Job.Policies`, wired in `cmd/server/main.go` from
  `ListAccountRetention` and `ListCameraRetention` through
  `retentionPolicies`): two queries before each pass list every account with
  its plan, override and end date (`Policies.Accounts`: the rule of each
  account's area) and every camera that has an account with that account and
  its own end date (`Policies.Cameras`: who owns what, for the reconcile, and
  the location's end date where it has one). The accounts are read first, so
  an account created in between is at worst treated as unknown and kept.
- **Never delete on missing data.** If either query fails, nothing is moved
  between areas, nothing under `accounts/` is touched in that pass, nor the
  public-area frames of cameras that belonged to an account at the last read
  that worked; the rest of the public area is pruned under `standard` as
  always. If no read has worked since the process started, the whole pass is
  skipped. One WARN either way. A plan or rule this build does not know (one a newer image
  stored, after a rollback) keeps everything, with one WARN per pass.
- **Staff set it** with `PATCH /api/v1/staff/accounts/{account_id}` (`plan`,
  `photo_retention`, `project_end_date`, beside `name`; operation id still
  `rename-account`) and `project_end_date` on `PATCH
  /api/v1/staff/locations/{location_id}`. A change that could delete photos
  the current rule keeps answers 422 unless the body has
  `confirm_shorter_retention: true` (`plans.Shorter`, which errs towards
  asking): the next hourly pass deletes for good, with no grace period.
  Customers read `plan` on `GET /api/v1/accounts` and `project_end_date` on a
  location; they cannot change either.
- **The gate** (DAN-585): `Deps.entitled(ctx, cameraRow, plans.Need)` in
  `apiv1/entitlement.go` is the single check in front of every paid setting.
  It answers **403** when the camera has no account ("camera 42 is not on a
  paid plan: it has no account"), when its account has no plan, or when the
  plan does not cover the need ("the Essential plan captures every 15 minutes
  at most", from `Spec.Covers`). **Staff do not bypass it**: it is about what
  the camera is entitled to, not who asks, and staff are the ones who would
  switch a paid feature on for a free camera by mistake. It takes the camera
  row, so it runs after `oneCamera` and leaks nothing. A new paid operation
  (time-lapse export, share links) calls it with its own `Need`; existing
  frame reads are not gated.
- **Capture interval** (DAN-208): `videos.capture_interval_minutes` (1, 5 or
  15; default 15) is the **setting**, written only by staff with `PUT
  /api/v1/cameras/{camera_id}/capture-interval` `{ "minutes": 1|5|15 }` →
  `{ camera_id, capture_interval_minutes, effective_minutes }` (emits
  `camera.updated`). Anything under 15 goes through the gate; 15 is always
  allowed. The **effective** interval is `plans.EffectiveCaptureMinutes(
  stored, spec)` = the slower of the setting and the plan's fastest, worked
  out at each capture (`archiveSources` in `cmd/server/retention.go`, from
  `ListArchiveSources`' `account_id`, `capture_interval_minutes` and
  `account_plan`) and at each read (`ListCamerasV1` carries the same two
  columns). A setting the plan no longer allows is **never rewritten**: the
  camera is captured at 15 and goes back to its setting when the plan
  returns. `Camera.capture_interval_minutes` in v1 is the effective one; the
  staff camera shape adds `capture_interval_set_minutes`. The Catalogue's
  public camera does not carry it. How the job runs the faster cameras is
  under "Snapshot archive" ("Two lanes"). Nothing sets a camera faster than
  15 except that staff call.
- **Rollback**: the columns are nullable and added idempotently at the end of
  `schema.sql`; the previous image ignores them. But the previous image prunes
  every camera under `standard`, so a rollback of more than an hour thins a
  paying customer's frames older than 14 days. Roll forward, or stop the
  `api` service, rather than leave the old image running.
- **Known limits on the flat layout**: a camera row that is deleted leaves its
  directory behind with no account to look up, so its frames fall to
  `standard`. The customer storage area (the next units) fixes that by
  putting the account in the path. The autumn clock change repeats 01:00 to
  01:59 in Chicago, so a one-minute camera overwrites 60 frames that night (a
  15-minute one already overwrites 4). `capture_interval_minutes` is `NOT
  NULL DEFAULT 15`, so the previous image runs against it and captures every
  camera at 15.
- **Tests**: `plans/plans_test.go` (the table, `For`, `Shorter`),
  `archive/retention_test.go` (`Decide` at every boundary day; `Prune` per
  plan on one tree; a no-account camera and a no-plan account leave a tree
  identical to the pre-plans pass, which is kept there as `legacyPrune`; the
  failed policy read), `cmd/server/retention_test.go`,
  `apiv1/plans_test.go` (the PATCH, the confirm guard, the account and
  location shapes) and `sql/plans_test.go` (CHECKs, the retention query, the
  schema applied twice; `TEST_DATABASE_URL`). For the gate and the interval:
  `apiv1/entitlement_test.go` (`TestPaidSettingGate` is DAN-585's done-when:
  403 for a public camera with no account, for an account with no plan and
  for Essential, 200 for Pro), `archive/capture_test.go` (`Due`, the fast
  lane and its late-drop on a fake clock, the standard lane against the old
  loop, the counters, a 1,440-frame day through `Frames` and `Days`),
  `cmd/server/retention_test.go` (`TestArchiveSources`) and
  `sql/capture_interval_test.go` (the CHECK, both queries;
  `TEST_DATABASE_URL`).

### Weather recording

DAN-587, the first step of Overwatch phase 3. `api/internal/siteweather`
stores what the weather was at each location of a paying account, every 15
minutes, for good. A photo is linked to its conditions **by time**, so nothing
here touches the capture path, a stored frame or any public response: no
conditions are shown anywhere yet (that is the next steps of the phase).
Recording ships first because a day not recorded cannot be got back.

- **What is stored.** `site_observations`: one row per location, per source,
  per sample (see Database Schema). Imperial units, every value nullable (a
  source that lacks one leaves it NULL). `observed_at` is the upstream's own
  valid time and `recorded_at` when the row was written. `site_alerts`: each
  NWS product seen in force at a location, with when it was first and last
  seen. `camera_placements`: which recorded location a camera stood at, so a
  camera moved to another site keeps its old site's weather on its old photos.
  `site_weather_meta`: the location's timezone and nearest NWS station, as
  the recorder found them. `site_days`: one row per location, local day and
  source, written by the day-close pass (see "Site history and weather
  days").
- **Sources and what each may be called** (the label is stored in `kind`, and
  every screen and report built on this must keep it):

  | `source` | `kind` | What it is |
  | --- | --- | --- |
  | `open-meteo` | `model` | A weather model's value for the location's own coordinates, on 15-minute steps. Not a measurement |
  | `nws:{station}` | `observed` | A measurement at the nearest National Weather Service station, which is some miles away: `distance_mi` and the station's `lat`/`lng` are stored with it. Stations often report no precipitation; cloud cover and weather code are not stored from this source |
  | `goes-glm` | `observed` | Satellite-detected lightning from the in-memory GLM buffer (see "Lightning"): status on the quarter hour, nearest strike, the two counts, and the minutes spent in alert and in caution in the 15 minutes up to it. Informational only, never a safety system |

  `siteweather.Precedence` is the one order in which a reading is preferred
  when several sources have one: a station on the site (a later phase), the
  model at the site, the nearest NWS station, anything filled in later.
- **Who is recorded.** A location with coordinates and at least one `active`
  or `paused` camera whose account `plans.Resolve` says records the weather
  right now (`Spec.WeatherRecording`: true for Essential, Pro and Premium, in
  service; `GET /v1/plans` shows it as `weather_recording`). A camera with no
  account, a free personal account, a company account that never paid, and a
  frozen or ended account are **never recorded**. `ListRecorderSites`
  (`sql/queries/siteweather.sql`) returns only cameras of accounts with a
  plan; `recorderSitesAt` in `cmd/server/retention.go`, beside
  `archiveSourcesAt`, applies `Resolve` and is the one place the rule lives. A
  paying location with no coordinates is not recorded and is listed for staff.
  An account whose billing status this build does not know is **not
  recorded** (fail closed). That check is in `recorderSitesAt`, not in
  `plans.Resolve`, which serves such an account like an exempt one so that
  nothing of a customer's media is switched off or deleted on a guess. The
  `account_id` stored with a location's rows is the location's own account
  when it has one, else the lowest account id among its recorded cameras.
- **The licence rule.** Open-Meteo's free API is for non-commercial use only.
  The recorder calls Open-Meteo **only when `OPEN_METEO_API_KEY` is set**, and
  then only the paid host (`customer-api.open-meteo.com`). With no key the
  sources in use are `nws,goes-glm` whatever `WEATHER_RECORDER_SOURCES` says,
  and one INFO line at boot says so. The rule is held in two places, each with
  its own test: `siteweather.EffectiveSources` leaves the source out, and the
  client itself makes no request without a key.
- **One key for both.** The same `OPEN_METEO_API_KEY` moves the live
  weather, conditions, air-quality and marine fetches (`handler/weather.go`,
  `conditions.go`, public and member routes alike) to Open-Meteo's customer
  hosts: `customer-api.open-meteo.com`, `customer-air-quality-api.open-meteo.com`
  and `customer-marine-api.open-meteo.com`, with `apikey=`
  (`handler/openmeteo.go`: `SetOpenMeteoKey` at boot, `openMeteoURL` for every
  call). Unset, those URLs are byte for byte what they were (the public
  goldens pin the bodies). The key is only ever in the request URL: every
  error `fetchJSON` returns names the URL with `apikey=REDACTED`, so it
  reaches no log line, error body, cache key or response
  (`handler/openmeteo_test.go`).
- **The job** (`siteweather.Job`, started from `main.go` on the root context
  like the archive and billing jobs): one pass 60 s after boot, then one on
  every :00/:15/:30/:45. Per pass: Open-Meteo once for all locations, exactly
  10 `current` variables, 50 coordinates to a request (one call unit per
  location per pass, 96 a day); NWS `/points` once per location ever (the
  station, its distance and the location's timezone are stored in
  `site_weather_meta`, never on the location's own row, and looked up again
  if the location's coordinates move), then
  `/stations/{id}/observations/latest` once per **distinct** station; NWS
  alerts once per location (`NWS.Alerts`: the public route's request, through
  the recorder's own client and without that route's per-slug cache);
  lightning from memory. A `/points` lookup that fails is remembered in memory:
  for 24 hours when the point is outside NWS coverage (`/points` answered
  404, `UpstreamError.OutsideCoverage`), for 1 hour for anything that passes
  (a timeout, a 5xx, the network, a bad answer), so an NWS outage does not
  cost a location a day of observations. A change of the location's
  coordinates or a restart asks again at once. Until then the location gets
  its gap row each pass and the NWS is not asked.
  Two requests in flight per upstream, 15 s each, one retry on a 5xx or a
  transport failure, the whole pass capped at 5 minutes. A 429 is never
  retried: it pauses that source for what `Retry-After` asks (10 minutes when
  it does not say, never more than 30), and the other sources go on. Stations
  and alerts are one source for this: a 429 on either pauses the NWS, and a
  paused NWS gets no request at all. Every database write has its own
  10-second bound, apart from the pass's cap. A panic in a pass or in any of
  its goroutines is one ERROR line with the stack; the pass's other work goes
  on, the next pass runs, and the API process is never taken down by it.
- **Lightning is sampled per quarter hour.** The row sits on the boundary
  and counts the 15 minutes up to it, from the buffer alone: nothing depends
  on when a server started, so two servers, or the pass after boot (which
  samples the quarter hour before it), offer the same key for the same window
  and no minute is counted twice. Known undercount: a flash reaches the
  buffer 1 to 2 minutes after it happened, so the pass on the boundary can
  read the last minute or two as clear when they were not, and they are not
  counted again.
- **Gaps are rows.** A sample that could not be taken is stored with `status =
  'failed'`, no values, and `error` = one of `timeout`, `upstream 5xx`, `rate
  limited`, `feed stale` (lightning older than 5 minutes: never a recorded
  "clear"), `station silent` (the station's latest observation is over 2 hours
  old), `upstream error`, `bad response`. Those fixed words are all that is
  ever stored: never an upstream's text, never `err.Error()`. So no row at all
  means the recorder was not running. Gap rows sit on the quarter hour.
- **A stored value is never changed; only gaps and NULLs are filled.**
  `InsertSiteObservation` on a key that is already there: a reading (`ok`)
  over a gap row (`failed`) replaces it, and `recorded_at` becomes the time
  of the fill, so the lateness shows; a reading over a reading fills only the
  columns that are NULL in the stored row (the NWS first publishes an
  observation with values missing) and leaves every stored value and
  `recorded_at` alone; a gap row over anything changes nothing. So two
  servers running during a deploy store each sample once, and a failure
  never hides a reading. Alerts keep their first sighting. A camera's move
  (old placement closed, new one opened) is one transaction.
- **Nothing is deleted.** No job prunes these tables and none has a foreign
  key: the record outlives the photos, the camera, the location and the
  account. Placements are closed, never removed.
- **The NWS User-Agent** the recorder sends is `NationCam weather recorder
  ({NWS_USER_AGENT_CONTACT})`, default `nationcam.com`; never a person's own
  address. The public alerts route still sends its own older constant
  (`nwsUserAgent` in `handler/alerts.go`), which this step deliberately did
  not change.
- **Staff view.** `get-weather-recorder`, `GET /api/v1/staff/weather/recorder`
  (admin, sign-in only): whether it is on, the sources in use, whether a
  commercial Open-Meteo key is set, the last pass, locations and cameras
  recorded, per source `ok`/`failed`/`last_ok_at`/`paused_until` since the
  server started, Open-Meteo call units today, locations with failed samples
  in the last 24 hours (read from the table), and paying locations without
  coordinates. Each pass also logs one `weather recorder tick` line (`sites`,
  `ok`, `failed`, `stations`, `calls`, `alerts`, `ms`) and one WARN per failed
  source, not per location.
- **Env.** `WEATHER_RECORDER_ENABLED` (default `true`; `false` is the kill
  switch, and the staff view then answers `enabled: false`),
  `OPEN_METEO_API_KEY`, `WEATHER_RECORDER_SOURCES` (default
  `open-meteo,nws,goes-glm`; `goes-glm` also needs the lightning job),
  `NWS_USER_AGENT_CONTACT`.
- **Rollback** is redeploying the previous image: it ignores the new tables
  and columns, no public route changed, and nothing is deleted. Recording
  stops, which is a permanent gap for those hours (no rows). The schema is
  additive and idempotent: one nullable column (`accounts.weather_day_rules`)
  and five tables, all `IF NOT EXISTS`, at the end of `schema.sql`.
- **Gap fill** is "Gap fill and staff backfill" below. Day
  summaries and weather days are "Site history and weather days". Site conditions for members are the next section,
  conditions on frames the one after.
- **Tests**: `internal/siteweather/recorder_test.go` (the real clients against
  the recorded payloads in `testdata/`, a fake store and a fake clock:
  batching, one call per distinct station, gap rows, the 429 pause, the second
  write, placements, no key means no call), `review_test.go` beside it (a
  reading replaces a gap, NULLs filled, alerts and the NWS pause, one lookup
  for a failing location, the write bound, panics, the one-transaction move,
  lightning minutes never counted twice), `cmd/server/retention_test.go`
  (`TestRecorderSites`), `internal/plans` (`TestWeatherRecording`),
  `apiv1/weather_recorder_test.go`,
  `lightning` (`TestMinutesIn`) and `sql/siteweather_test.go`
  (`TEST_DATABASE_URL`).

### Site conditions for members

DAN-588, step 2 of Overwatch phase 3. The weather, forecast, lightning and
alerts of a location, for the people and tokens of its account, by location
id. The four public routes (`/sublocations/{slug}/weather` and the rest, and
`/v1/catalogue/locations/{slug}/…`) read by slug and 404 for a private
location; nothing about them changed.

- **One core per reading, two ways in.** `handler/weather.go`,
  `conditions.go`, `alerts.go` and `lightning.go` each keep their public
  handler, which now only resolves the slug and calls `weatherAt`,
  `conditionsAt`, `alertsAt` or `lightningAt` with a `sitePoint` (cache key
  part, coordinates, pinned tide station and river gauge). `handler/sitefeed.go`
  holds `sitePoint`, `strikesAt` and `v1SiteFeed`, which runs the same cores
  for `apiv1.Deps.SiteFeed`. The public responses are pinned byte for byte by
  `handler/site_golden_test.go` and `testdata/golden/*.golden`, written before
  the refactor: change a public body and those fail. `UPDATE_GOLDEN=1`
  rewrites them; do that only for a change that is meant.
- **Operations** (`apiv1/siteconditions.go`, tag "Site conditions", scope
  `read:weather`, which needs no plan): `get-location-weather`,
  `get-location-conditions`, `get-location-lightning`,
  `list-location-lightning-strikes`, `list-location-alerts` under
  `/v1/locations/{location_id}/…`, and `list-account-site-conditions`,
  `GET /v1/accounts/{account_id}/site-conditions`. The contract is in
  `docs/api-v1-conventions.md`, "Site conditions".
- **The order of the checks is the security of it.** `siteLocation` is the one
  way in for the five location operations: `oneLocation` first (the membership
  rule every v1 location operation uses, so a non-member, another account's
  token and an unknown id get the identical 404). When that says 404,
  `publicLocationOfACamera` is asked: a location that is **public and
  approved** is also read by a caller who may view a camera standing there
  now (`CanViewACameraAt` in `v1_cameras.sql`: a token of the camera's
  account, or a member of it by the `oneCamera` rule), because a camera can
  stand at a location of another account or of none and its viewer is shown
  the conditions where it stands. That gives away nothing the catalogue does
  not serve by slug; a private or unapproved location is never reached this
  way, and a caller with no such camera gets `oneLocation`'s own 404
  unchanged. It opens only these five reads: not the location, not the
  account's list. Then `siteAllowed` (a
  private location of an account whose `billing…Resolve().PrivateOn` is false
  is the 403 `billing.FrozenViewing` the media routes give; staff pass), and
  only then the coordinates check, whose 404 says coordinates are missing.
  Checking coordinates earlier would tell a stranger the location exists.
- **Cache keys.** The member path passes `loc:{id}` where the public path
  passes the slug: `conditions:loc:{id}`, `conditions:tide-station:loc:{id}`,
  `conditions:river-site:loc:{id}`, `alerts:loc:{id}`. `generate_slug` strips
  `:`, so no slug can equal one and no public route can read them
  (`TestMemberSiteFeedKeepsNoSlug`, `TestPrivateSlugIs404OnEveryPublicRouteDB`).
  Current weather stays keyed by rounded coordinates
  (`weather:v2:{lat}:{lng}`, and `stale:weather:v2:{lat}:{lng}` for the last
  good one, six hours), which names no location. `weatherKeyPrefix` in
  `weather.go` holds the version: bump it when what is cached changes meaning
  (v2: visibility read in the right unit), so an older build's entries are
  never read; keep it starting `weather:` so a `weather:*` flush still
  matches. Lightning is never cached.
  Member responses are `Cache-Control: private, no-store` (`no-store` for
  lightning and strikes).
- **Strikes**: every flash in the in-memory GLM buffer within
  `StrikesRadiusMi` (30) of the location in the last `StrikesWindow` (60 min),
  newest first, with distance and bearing; 503 when the feed is stale. The
  buffer only holds flashes within 100 km of a location with coordinates, and
  the job's site list refreshes every 10 minutes, so a location that just got
  its coordinates reads "clear" with no strikes until then.
- **`list-account-site-conditions` reads the database only**
  (`ListLatestSiteObservations`, `CountSiteAlertsInForce` in
  `sql/queries/siteweather.sql`): no weather service is called, so a wall of
  locations costs two queries. `siteSummaries` picks, per location, the
  good sample of the source `siteweather.Rank` prefers among those of the
  last 30 minutes (when none is that new, the newest of the last 90 minutes,
  whatever its source, so a preferred source that went quiet never hides a
  newer reading), the stored lightning status if under 20 minutes old, and
  the count of alerts seen in the last 35 minutes that have not ended. Each
  part is left out when not known; a location is only given `alerts_in_force`
  (even 0) when `site_weather_meta.alerts_checked_at` is within 35 minutes,
  which the recorder sets only after a successful alerts fetch for that
  location. A weather sample says nothing about alerts: with the NWS down,
  paused or not a source the count is absent, never 0. The account's plan is
  resolved once per call (`privateOff`), not per private location, and staff
  asking for an account that does not exist get 404. Without
  `OPEN_METEO_API_KEY` the reading is the nearest NWS station's, with its
  distance. A frozen location is a row with `service: "frozen"` and nothing
  else; staff get `service: "frozen"` too (the truth), with its readings.
- **Web** (`web-next` only): `fetchSiteWeather`, `fetchSiteConditions`,
  `fetchSiteLightning`, `fetchSiteLightningStrikes`, `fetchSiteAlerts` and
  `fetchAccountSiteConditions` in `lib/api.ts` go to `/api/v1` with the
  bearer, never through `/_site`. `NowPanel`, `LightningCard` and
  `AlertsBanner` take an optional member mode (`member` / `refetch`): they
  poll through the by-id functions, and the panel drops the hosted-by row, the
  link to the public conditions page and the Windy map (which would send a
  private site's coordinates to a third party), and credits "Weather data by
  Open-Meteo.com". Without it they behave exactly as before.
  `/dashboard/cameras/$videoId` shows the panel for the camera's location
  (`SiteConditions`; nothing when the location has no coordinates or the API
  refuses). Overwatch shows `components/wall/SiteBadge.tsx` on each location
  heading (temperature, lightning dot, alert count) from one
  `fetchAccountSiteConditions` call per shown account, refreshed every 5
  minutes while the tab is visible; `lib/siteBadge.ts` holds the rules: a
  part that is missing or too old is not drawn, and with nothing to draw
  there is no badge. The lightning footnote ("Satellite-detected (NOAA GOES).
  Informational only — not a certified safety system.") shows under the wall
  whenever a lightning dot does.
- **Step 4** added the site page, alert history, a location's observations
  and weather days: "Site history and weather days". None of the new paths
  is in `siteRoutes.ts`.
- **Deploy order**: api first, then web-next. An old API 404s the new calls,
  and the screens then show nothing, not an error.
- **Tests**: `handler/site_golden_test.go` and `sitefeed_test.go`,
  `apiv1/siteconditions_test.go`, `sql/siteconditions_test.go`
  (`TEST_DATABASE_URL`); `web-next/src/lib/siteBadge.test.ts`,
  `lib/v1/siteConditions.test.ts` and the site cases in `lib/api.test.ts`.

### Conditions on frames

DAN-577 step 3. A member's archived photo says what the weather recorder
stored for the place and the time it was taken. **Nothing is stored per
photo and no stored photo is touched**: `handler/snapshot.go`, the capture
path and the files on disk are exactly as before. The link is made by time,
in memory, at read.

- **`siteweather.Link(frames, placements, observations, alerts)`**
  (`internal/siteweather/link.go`) is pure and is the one place the rules
  live. Per photo time:
  - **Where.** The `camera_placements` row that covers the time, so a camera
    moved to another site keeps the old site's conditions on its old photos.
    A time before the camera's first row gets nothing (`weather was not
    being recorded yet`): where the camera stands now is **never** used,
    since a moved camera would then show another site's weather, possibly
    another account's record. A time after the first row began that no row
    covers (the account was frozen, the camera stood somewhere unrecorded)
    has **no location and gets nothing**: it never borrows another site's
    weather.
  - **Which sample.** Per source, the latest good sample at or before the
    photo and no further back than its tolerance, inclusive:
    `ToleranceModel` 20 minutes for the model, lightning and anything else,
    `ToleranceStation` 75 minutes for an NWS station. Every NWS station of a
    location is one series (with the bare `nws` gap rows), so a changed
    station still gives one NWS answer. A sample from after the photo is
    never used and **nothing is interpolated**: a reading keeps its own
    `observed_at` and says how long before the photo that was.
  - **Gap rows** are never values. A source with no good sample in its
    window but a gap row there is listed as unavailable, with the stored
    reason. An older good sample still inside the window is the reading
    instead (it is real, and labelled with its time).
  - **Primary** is the good reading of the source `siteweather.Precedence`
    ranks best **among those not filled in later**. A reading with
    `backfilled` set, or from a `backfill:` source, is returned last and is
    never primary, however good its source.
  - **Lightning** is the `goes-glm` sample by the same rule; none stored
    means unknown, never clear.
  - **Alerts in force** come from `site_alerts`: begun (its `onset`, else
    `first_seen_at`), not past `ends`, and last seen by the recorder no more
    than `AlertSeenGrace` (20 minutes) before the photo or later, so an
    alert cancelled early ends when the recorder stopped seeing it. One line
    per event and severity, most severe first.
- **Frame times.** The archive names a photo by the wall clock of
  America/Chicago. On the day the clock is set back, 01:00 to 02:00 happens
  twice and the file may hold either pass's photo (normally the second's,
  which replaced the first under the same name). `frameOf` in
  `apiv1/archive.go` gives the frame **one** moment, used both as its
  `taken_at` and to link its conditions: for such a name the candidate
  (`siteweather.LocalCandidates`) nearer the file's modification time
  (`archive.Store.ModTime`, one stat, made only for a name that happens
  twice; the single-frame operation reuses the stat it already makes), the
  later one when that is not known. Every other name's `taken_at` is exactly
  what it always was (`testdata/golden/frames_*.golden`; only the 01:30 line
  of `frames_clocks_back.golden` changed). The public catalogue's frame
  lists are untouched.
- **Operations** (`apiv1/frame_conditions.go`, tag Archive, `read:archive`):
  `list-camera-frames?include=conditions` adds `conditions` and
  `conditions_note` to each frame, and `get-camera-frame-conditions`,
  `GET /v1/cameras/{camera_id}/frames/{day}/{file}/conditions`, answers one
  frame the same way (404 for a frame the archive does not hold). Both run
  `oneCamera` then `mediaAllowed` first, exactly as the frames themselves:
  whoever may have the photo may have its conditions, a stranger gets the
  same 404 as for a camera that does not exist, and a frozen private camera
  is 403 for everyone but staff. The shapes are in
  `docs/api-v1-conventions.md`, "Archive".
- **Without `include=conditions` the frame list is byte for byte what it
  was.** `Frame.Conditions` is a `frameConditionsRefsField` with `omitzero`
  and the list's table a pointer with `omitempty`: left out unless asked
  for.
- **Each stored value once.** With `include=conditions` the list carries a
  top-level `conditions` table (`FrameConditionsTable`: readings, lightning
  statuses, gap rows, alerts, each distinct one once) and each frame's
  `conditions` holds indexes into it with its own `offset_seconds`
  (`FrameConditionsRefs`, built by `conditionsTable`). Written out on every
  frame, a 1-minute camera's day was about 2 MB; it is now under 600 KB
  (`TestFrameConditionsDayOfMinutes`). `get-camera-frame-conditions` answers
  `FrameWithConditions`, written out in full.
  `apiv1/frames_golden_test.go` and `testdata/golden/frames_*.golden` pin
  it; the golden files were written by that test on the commit before this
  step. The public catalogue's frame lists use `PublicFrame`, which has no
  such field, and ignore `include`.
- **Three reads a day, not one per frame.** `Deps.frameConditions` asks for
  the camera's placements, then one range of `site_observations`
  (`ListSiteObservationsBetween`: the placements' locations, from 75 minutes
  before the first frame to the last) and one of `site_alerts`
  (`ListSiteAlertsBetween`; both halves of its span are ranges on an index,
  `site_alerts_began` on the expression the query compares and
  `site_alerts_seen` on `last_seen_at`, pinned by
  `sql/frame_conditions_test.go` `TestSiteAlertsReadByIndex`). A 1-minute
  camera's 1,440 frames cost the same three reads as one frame (`TestFrameConditionsDayOfMinutes`;
  `BenchmarkLinkDay` links such a day in about a millisecond).
- **Who gets conditions.** A camera that was never recorded has no
  `camera_placements` row, and gets none, whatever is stored for the location
  it stands at (a free account's camera beside a paying account's is not
  given the paying account's record); the samples are then not even read.
  Reading is not gated by the plan in force now: an account that leaves its
  plan keeps the conditions of the photos taken while it was recorded.
- **`conditions: null` always comes with a `conditions_note`**, one of the
  fixed sentences in `frame_conditions.go`: `camera has no location`,
  `location has no coordinates`, `weather is not recorded for this camera's
  account` (those three only for a camera never recorded), `weather was not
  being recorded yet` (a photo older than the camera's first recorded stay,
  or a camera the recorder has not reached), `weather was not being recorded
  at this time` (recorded before, nothing stored then). Conditions that hold
  only gap rows are an object with `primary: null` and the note `weather
  service unavailable at this time`.
- **Web** (`web-next` only): `fetchPrivateFrames(videoId, day, token, true)`
  asks for conditions; `toFrames` writes each frame's conditions back out
  from the list's table (`toFrameConditionsFromRefs`; an index the table
  lacks is dropped, never guessed) and adds `conditions` to a frame only
  when the API sent the field, so every public frame list is still exactly
  `{ time, url }`. `SnapshotStrip` in member mode renders
  `components/FrameConditionsRow.tsx` under the picture for the selected
  still; without `member` the strip renders and fetches as before. The
  wording is `lib/frameConditions.ts` (pure, vitest): "Model reading for
  2:00 PM CDT · Open-Meteo", "Measured at KMSY, 6 mi away, 1:53 PM CDT",
  "No lightning detected within 30 mi as of 2:00 PM CST", "Weather was not
  being recorded yet", "Weather service unavailable at this time", "Filled
  in later from …" for a backfilled reading; reading times are on the
  archive's clock, beside the still's own, and **always carry the zone
  abbreviation**, and a lightning status always says when it was for. The lightning footnote shows
  whenever a lightning status does, and "Weather data by Open-Meteo.com"
  whenever an Open-Meteo reading does. A value the source did not give is
  not drawn (a station that reports no precipitation says nothing about
  rain).
- **Not here**: the strip printed on a downloaded photo (phase 4.4, which
  composes it in `handler/snapshot.go` from `Link`'s answer), day summaries.
  No row is ever written by this step; rows filled in later come from "Gap
  fill and staff backfill" and show as "Filled in later from …".
- **Deploy order**: api first, then web-next. An older API ignores
  `include` and answers plain frames, and the viewer then draws no line.
- **Tests**: `internal/siteweather/link_test.go` (tolerances to the second,
  the 1-minute lane, a moved camera, gap rows, backfilled never primary,
  precedence, alerts in force, both clock-change days),
  `apiv1/frame_conditions_test.go` (the shape on the wire, who may read,
  frozen, every reason for null, the three-reads guard, the clocks-back
  hour), `apiv1/frames_golden_test.go`, `sql/frame_conditions_test.go`
  (`TEST_DATABASE_URL`); `web-next/src/lib/frameConditions.test.ts` and the
  frame cases in `lib/v1/mappers.test.ts` and `lib/api.test.ts`.

### Site history and weather days

DAN-577 step 4. What the weather recorder stored for a location, read back
by members and tokens, and each local day summed up and judged by the
account's rules for a weather day (delay evidence). No weather service is
asked by any of it, nothing public changed, and nothing is ever deleted from
a weather table.

- **`siteweather.Summarise(rows, alerts, day, tz)`** (`internal/siteweather/
  days.go`, pure) is the one place a day is added up. A day is the
  location's **own local day**, midnight to midnight in its IANA zone from
  `site_weather_meta.timezone` (23 or 25 hours when the clocks change), not
  the archive's Chicago day. A sample belongs to the time it ends at, so a
  span is `(from, to]` and the midnight sample closes the day before. Per
  source (the NWS stations of a location are one lane): rain total, hours
  with rain, max wind and gust, min/max temperature, `samples` (distinct
  steps with a good sample; gap rows are not samples) and `expected_samples`
  (steps in the span: 15 minutes for the model, an hour for a station, so
  92/96/100 and 23/24/25). **Rain has its own coverage**, `rain_samples` of
  `rain_expected`: a sample with no precipitation value is not a rain sample
  (stations often send none). The model's rain is bucketed on its lane's
  fixed 15-minute step (one sample's own interval never moves it). A
  **station's** rain is one report per clock hour (`stationRain`): the
  report nearest the top of the hour within ±10 minutes (`RainKeySlack`,
  ties to the earlier), whose precipitation-last-hour is that hour's rain;
  an hourly METAR at :51–:59 is its hour's, a SPECI at :20 is no hour's,
  and a 20-minute station counts only its report nearest :00, so a 0.5 in
  shower is 0.5 in, not the 1.0 in that summing every rolling-hour report
  gave. The rows read for a span reach 10 minutes past each end so the hour
  at either edge has its report. Satellite lightning: alert and caution
  minutes summed from the samples, with its own coverage; nil (unknown,
  never 0) with no sample. Alerts in force during the span, merged per event
  and severity; an alert counts from its **onset** only on a day the
  location has recorded (not filled-in) ok samples, otherwise from
  `first_seen_at`, so an alert first seen on the 3rd with an onset on the
  1st does not mark the 1st when nothing was watching then.
  `SummariseSpan` is the same for part of a day (working hours);
  `DaySlices` cuts time-sorted rows into many days in one pass.
- **The flag** (`Evaluate`, `Rules`, `DefaultRules`, `Rules.Validate`,
  `Rules.Window` in the same file) is worked out at read time and never
  stored. **Every source is judged on its own**: a rule met by any source
  makes `weather_day` however little was recorded, and the reason names the
  source, its kind ("measured" for a station, "model") and its coverage. A
  rule not met counts only when some source with `MinCoverage` (75%) of what
  that rule reads (rain: its rain samples) gave the figure. `none` needs at
  least one source (or the satellite) with 75% of its samples and no rule
  met by any; a day with nothing or too little recorded is `unknown`
  **whatever the rules**, an NWS-only rule set included. `Primary()` (the
  figures a row shows) is the best-ranked source with 75% of its samples,
  else none. An unfinished day is `unknown` (`in_progress`) unless a rule is
  already met. Defaults: 0.10 in rain, 30 mph gust, 30 minutes of lightning
  alert, NWS `Severe` or worse. Working hours (`hours`) are wall-clock times
  on the location's clock, placed with `LocalInstant` (the clock-change
  hours handled there).
- **Day-close pass** (`closeDays` in `recorder.go`): after each tick, one
  query (`Store.ChangedDays`, `ListChangedSiteDays`) lists, for every
  location whose zone is known, each local day of the last
  `DayCloseLookback` (7) whose newest stored sample or alert
  (`recorded_at`, `first_seen_at`) is later than its `site_days`
  `computed_at`, or that has none. Of those, a day before yesterday, or
  yesterday from 02:00 local (`DayCloseHour`, `closable`), is summarised from
  the stored samples (`Store.Stored`) and written (`Store.WriteDay`, one
  transaction, one row per source plus a `goes-glm` row). So a day is closed
  once, and closed again whenever a row lands in it later (a gap filled in, a
  late station report); a restart rewrites nothing that has not changed (the
  old unconditional 7-day catch-up is gone). An in-memory memo (day → newest
  row offered) keeps a day the never-poorer upsert refused from being
  offered every pass. Stored and worked-out figures are the same sums
  (tested). The upsert (`UpsertSiteDay`) only replaces a stored row with one of **at
  least as many samples**, so two servers, a restart or a second pass leave
  the same rows and a closed day is never made poorer. A location with no
  known zone is never closed (its days are worked out at read, in UTC, and
  said so). A failed write is one WARN and the next tick tries again.
- **Operations** (`apiv1/sitehistory.go`, tag "Site conditions", scope
  `read:weather`): `list-location-observations` (31 days a call, gap rows
  included, cursor paged), `list-location-alert-history` (366 days, cursor
  paged), `list-location-weather-days` (366 days; timezone, the rules used,
  per day per source figures, coverage, `weather_day: {flag, reasons}`),
  `get-account-weather-day-rules`, `set-account-weather-day-rules` (also
  `write:locations`, and an admin of the account, via `mayManage`; staff
  pass). The three location operations start with `siteRow` (`siteAccess`
  also says whether access came through a camera), the first half
  of the live readings' `siteLocation` (same 404 for a non-member and an
  unknown id, frozen private 403, staff pass), but do not need coordinates.
  History reads are not plan-gated; no data is an empty list and a `note`.
  **Whose rules**: the caller's own account that gives them access
  (`rulesAccount`), returned as `rules_account_id`: a token's own account;
  a member of the location's account and staff, the location's account; a
  caller who reaches another account's public location through a camera of
  theirs standing there, that camera's account (`ViewableCameraAccountAt`,
  the lowest). Another account's rules are never used for, or returned to, a
  non-member. Weather days read the span's samples once (at most
  `StoredMax`, 250 000; past that a 422 asks for fewer days, never a short
  answer) and cut them per day with `DaySlices`. Weather days use `site_days` for closed days cut in the location's current
  zone with whole-day rules, and `Summarise` over the samples for today, any
  day not closed, and every day when the rules have working hours. The
  contract is `docs/api-v1-conventions.md`, "History and weather days".
- **Web** (`web-next` only): `/dashboard/sites/$locationId`
  (`routes/dashboard_.sites.$locationId.tsx`, `ssr:false`, underscore
  pattern), linked from each Overwatch location heading and from the member
  camera page ("Site weather and history"). It shows the live panel
  (`components/site/SiteConditions.tsx`, moved out of the camera page
  unchanged), a lightning range plot (`StrikeRangePlot.tsx`: SVG, 10 and 30
  mile rings, the strikes of `list-location-lightning-strikes`, no map tiles,
  no outside request), the forecast (`SiteForecast.tsx`), the weather days
  table with coverage and reasons (`WeatherDaysTable.tsx`; low coverage in
  the alert colour, a station's rain coverage on its own line, `unknown`
  never shown as workable), the rules summary headed by whose they are
  (`rulesOwner`: the response's `rules_account_id`, "Your account's rules",
  "Acme's rules", "Default rules (… has none of its own)") and, for an admin
  of that account or staff, the rules dialog (`DayRulesDialog.tsx`); a span
  that fails to load says so above the table, which keeps the last days
  loaded,
  the alert history, and the location's cameras linking to their member
  pages. Every time is in the site's zone and labelled with it. The logic is
  `lib/siteHistory.ts` (pure, vitest): zone labels, the plot geometry, the
  flag and coverage wording, the rules form with the API's ranges. The
  lightning footnote and "Weather data by Open-Meteo.com" show where that
  data does. No CSV or PDF (DAN-598).
- **Filled-in sources.** A day's `sources` carry `backfilled` (the source
  id starts `backfill:`); such a source is listed after the recorded ones
  and is primary only on a day no recorded source has 75% of its samples. The table
  labels it "Filled in later from …" under Coverage, and under the day when
  the figures are its ("Figures: Filled in later from …").
- **Not here**: CSV/PDF (6.3), the download strip (4.4). Gap fill is the
  next section.
- **Deploy order**: api first, then web-next. An old API 404s the new calls
  and the site page then says "Site not found".
- **Tests**: `internal/siteweather/days_test.go` (both clock-change days,
  local midnight, coverage, per-source figures, lightning and alerts, rules
  validation, unknown on thin evidence, working hours, the round trip
  through rows, `closable`, the close pass on a fake clock: before 02:00,
  once, idempotent, never poorer, retried after a failure),
  `days_review_test.go` (nothing recorded is unknown whatever the rules,
  per-source judging and primary, the 20-minute station shower and 3 of 24
  rain hours, the fixed rain step, alert onset before first seen, a closed
  day closed again after a fill with one query per pass and no rewrite on
  restart, stored = worked out, `DaySlices` over 366 days in one pass),
  `apiv1/sitehistory_review_test.go` (whose rules, a year in one read, the
  422 cap), `sql/review_days_test.go` (`ListChangedSiteDays`, the rain
  columns, `ViewableCameraAccountAt`),
  `apiv1/sitehistory_test.go` (who may read incl. restricted viewer and
  staff, outsider 404 identical to an unknown id, scope, frozen, paging and
  span limits, weather days, closed days, unknown zone, rules validation and
  who may set them, the spec), `sql/sitehistory_test.go`
  (`TEST_DATABASE_URL`: the pages, the never-poorer upsert, the rules
  column); `web-next/src/lib/siteHistory.test.ts` and the history cases in
  `lib/api.test.ts`.


### Gap fill and staff backfill

DAN-577 step 5: fetching after the fact what the recorder missed (the server
was down, a source failed), from the two upstreams that keep a past.
`internal/siteweather/fill.go`.

- **Sources.** The NWS station history
  (`/stations/{id}/observations?start=&end=&limit=500`, the last **7 days**,
  one request per day of missing hours **per station**, read once and shared
  by every location that uses the station, at most 14 per station), written
  as `backfill:nws:{station}`, `kind: observed`; and the Open-Meteo forecast
  API's past 15-minute steps (`minutely_15` with `past_days` up to **92** and
  `forecast_days=1`, nine of the ten recorded variables: the 15-minute series
  has no cloud cover), **batched by coordinates** like the live recorder:
  locations needing the fewest days first, at most `OpenMeteoBatch` (50) to a
  request and at most `PastBatchLocationDays` (400) location-days (past_days
  + the forecast day), since a location-day is about 6 KB of JSON and the
  client reads at most 4 MB of an answer (50 locations after a short outage,
  4 for the whole 92-day record), written as
  `backfill:open-meteo`, `kind: model`, **only with `OPEN_METEO_API_KEY`**,
  on the paid host. Without the key Open-Meteo is never asked: open-meteo is
  not among the recorder's sources, `PastModel` is not set, and `Past` makes
  no request without a key. No lightning backfill (the GLM files are not
  replayed). Every row has `backfilled = true`. A step or observation with
  no non-null value is no reading: the clients drop it, it is never stored,
  counts as unanswered and is asked for again by a later fill.
- **Sanity check.** Every time in an answer must be inside what was asked:
  for the model on the 15-minute grid, from `past_days` days before today to
  the end of tomorrow (a day of slack for the location's clock); for a
  station inside the request's `start`–`end`. An answer that fails is
  discarded whole with one WARN per fill and upstream, writes nothing, and
  its source's `note` is `bad response`.
- **Owner.** A filled-in row's `account_id` is that of the recorder's own row
  nearest it in time at the location (the owner then), read from the rows
  of the fill's span and the day before it; only when there is none, the
  location's owner now. Limitation: an ownership change inside a long gap is
  placed at its middle (each half takes its nearer side's account), and a
  gap that reaches further back than any recorded row read takes today's.
- **What is filled.** Only locations recorded now (the recorder's own
  `ListSites`: coordinates, a plan that records, in service), only while the
  location was recorded (its cameras' `camera_placements` stays, which close
  when an account stops being recorded), never before the first stay nor
  the first row the recorder stored for it (`FirstSiteRecorded`), never the
  last 30 minutes (the recorder's next pass covers them). A step is missing
  when its lane has no good sample in it: 15-minute steps `(t-15m, t]` over
  `open-meteo` and `backfill:open-meteo`, clock hours over `nws:*` and
  `backfill:nws:*`. A gap row is not a good sample, so a failed step is
  filled too, and the gap row stays. Only missing steps are asked for and
  written; a second run asks for nothing.
- **Never presented as recorded.** A filled-in row has its own source, so it
  can never replace or change a recorded row (and `InsertSiteObservation`
  never replaces a value anyway); `Link` never makes it primary; day
  summaries list it after the recorded sources. A failed fetch writes
  nothing (no gap row under a `backfill:` source).
- **A fill never costs a live reading.** Live recording is irreplaceable
  evidence; a fill only adds rows labelled backfilled. A fill has its **own
  pause per upstream** (`fill:nws`, `fill:open-meteo`, `Job.fillPaused`): a
  429 to a fill pauses only further fill requests to that upstream (for what
  Retry-After asked, at most `MaxPause`), never the live recorder. The other
  way round, a fill **never starts while the live recorder has a source
  paused** (`ErrSourcePaused`; staff get a 503 saying so, the fill after boot
  tries again after the next pass) and stops asking an upstream the live
  recorder pauses mid-fill. Fills run at **lower priority**: at most **one
  request in flight per upstream** whatever number of fills run
  (`fillCall`), none started while a live pass runs (`Tick` brackets itself
  with `beginPass`/`endPass`), and one in flight when a pass starts is
  cancelled and asked again after the pass.
- **Days.** After fetching, every closed local day (location timezone
  known, at least 02:00 of the next day) of each location from the fill's
  earliest window on that has a row stored after its `computed_at`, or no
  summary (`ChangedDays`), is summarised again and offered to `WriteDay`,
  which never makes a stored day poorer: the filled-in source is a row of
  its own. This runs **apart from the caller's context** (its own
  `FillFinishTimeout`, 2 minutes), and every fetched row is stored whatever
  happened to the caller, so a staff request that went away or a deploy
  does not leave rows written and their day stale; and since it looks at
  every such day of any age, a later fill of the same range finishes the
  days an interrupted fill left (the recorder's own re-close only looks back
  7 days).
- **When.** After the recorder's first pass (`bootFill`, its own
  goroutine, 10-minute cap, every recorded location), and again after every
  later pass until one has finished: a fill cut off by its cap or a pause
  logs how many requests remain (`weather gap fill: not finished`) and the
  next one picks up from what is still missing. With several servers only
  one fills: the fill after boot holds a Postgres advisory lock
  (`TryWeatherGapFillLock`, `pg_try_advisory_xact_lock` in a transaction
  held open for the fill); the other answers `ErrFillRunning` and tries
  again after its next pass. And when staff ask: `backfill-location-weather`, `POST
  /api/v1/staff/locations/{location_id}/weather/backfill` `{from, to}`
  (admin, sign-in only) → `{location_id, rows_written, requests,
  days_recomputed, sources: [{source, missing, rows_written, note?}]}`. 422
  when `to` is not after `from`, `from` is more than 92 days ago or `to` is
  in the future; 404 unknown location; 409 not recorded now; 429 past 10 an
  hour (server-wide); 503 while a fill of the **same location** runs (a fill
  of another location, or the fill after boot on another location, does not
  block it), while the live recorder has a source paused, or with no
  recorder. A staff fill is capped at 75 s, inside the server's 90 s
  write timeout. One `weather gap fill` info line per fill (`trigger`,
  `sites`, `missing`, `written`, `requests`, `failed`, `days`, `remaining`,
  `done`, `ms`).
- **Known limits.** A station that reports more than 500 times in a day
  (every 3 minutes) loses its oldest observations of that day (`note`
  says so). Open-Meteo call units for a fill are not counted in the staff
  view. The 92-day request is the model's own record; older is the
  Historical API (ERA5, Professional plan), not built.
- **Tests**: `internal/siteweather/fill_test.go` (fake clock, fake store,
  fake fetchers: only gaps asked and written, the 7/92-day bounds, stays and
  the first row, no key means no request, a paused source refused, nothing
  written on failure, never primary, days worked out again, the second run
  writes nothing, the recorded-location rule; `fill_review_test.go`: a
  fill's 429 never pauses the live recorder and pauses only the fill, no
  fill while the live recorder is paused, fill requests give way to a live
  pass, one in flight per upstream, all-null steps never stored, rows and
  days finished when the caller goes away, a later fill closes an
  interrupted fill's days, one request per station and batched model
  requests, a cut-short boot fill goes on after the next pass, two servers
  fill once, a staff fill refused only for the same location, answers
  outside what was asked discarded, the owner of the time; the two clients
  on hand-written payloads in `testdata/` from the documented shapes),
  `apiv1/weather_backfill_test.go` (validation, 404/409/429/503, staff only,
  no error text in a 500), `cmd/server/weather_test.go` (no key, no
  Open-Meteo), `sql/gapfill_test.go` (`TEST_DATABASE_URL`).
### Still source (cameras on an outside stream)

A camera that is not on our streaming server (an outside HLS stream, such as a
state DOT's) has no still beside its stream, so it had no poster, no
`snapshot.jpg` and no archive or timelapse. `videos.still_src` (`TEXT NOT NULL
DEFAULT ''`, added idempotently in "Column additions") is the https address of
a JPEG its publisher keeps current.

- **One place**: `StillFor` in `handler/snapshot.go` is what every still goes
  through (`snapshot.jpg`, `/hls/{id}/poster.jpg`, the private still, the
  archive job's `Capture`). A camera on the streaming server uses its
  `memfs/{id}.jpg` exactly as before and ignores `still_src`; otherwise
  `still_src` (a JPEG or PNG) is fetched, dewarped if the camera has a projection,
  watermarked and resized like any still; with neither it is
  `archive.ErrSkip` (404 / skipped), as before. `HasStill(src, stillSrc)` is
  the matching "is there one" check, and `v1PosterURL` uses it, so
  `poster_url`/`still_url` appear on the catalogue rows of such a camera and
  on its location.
- **Fetching** uses `webhooks.SafeClient()` (public addresses only, no
  redirects), since the address points at someone else's server. Stills are
  cached 60 s per camera, and the archive reads at the camera's capture
  interval, so the publisher sees about one request a minute at most.
- **Set by staff only**: `still_source` on `POST /v1/staff/cameras` and
  `PATCH /v1/staff/cameras/{id}` (`""` clears it; leaving it out leaves it
  alone), validated by `webhooks.ValidateURL` (https, public host; 422
  otherwise) and returned on staff camera rows. It is written by its own
  statement (`SetVideoStillSrc`), so the unversioned `PUT /videos/{id}`
  cannot clear it. Admin: "Still image URL" in Add/Edit Camera.
- **Watermark**: the 500px mark is scaled down when it would be wider than
  28% of the frame (`watermarkFor`), because a publisher's still can be a few
  hundred pixels wide. Frames 1786px and wider get the mark unchanged.
- **Frontend**: `toCamera` carries the catalogue's `poster_url`, and
  `streamPoster(src, isLive, posterUrl)` prefers it; a `src` alone cannot say
  whether an outside stream has a still.
- **Tests**: `handler/stillsrc_test.go`, `TestV1PosterURL`, and the staff
  camera cases in `apiv1/staff_test.go`.

### Billing state

DAN-627: an account has a billing state, one function says what that state
entitles it to, and an account that stops paying is **frozen**: its private
cameras cannot be watched and are not photographed, and nothing is deleted.
Staff move an account by hand and an hourly job moves invoice accounts by
date; card accounts are moved by the payment provider's events ("Card
payments" below), through the same guarded paths.

- **Columns** on `accounts` (last section of `schema.sql`, all
  `ADD COLUMN IF NOT EXISTS`, every one nullable or defaulted):
  `billing_status` (`exempt` default | `unpaid` | `active` | `past_due` |
  `frozen` | `ended`), `billing_source` (`stripe` | `invoice`, NULL),
  `camera_seats` (1–500: the cameras the account pays for; see "Seats"
  below),
  `paid_through`, `grace_ends_at`, `frozen_at`, `hold_ends_at`,
  `cancel_at_period_end`, `service_override` (`active` | `frozen`, NULL) with
  `service_override_until` and `service_override_note`, `stripe_customer_id`,
  `stripe_subscription_id` (both unused until the Stripe step). On `videos`:
  `billing_stopped_at` (nullable; set while a freeze holds that camera's
  stream stopped, see Streams). CHECKs: a status other than `exempt`/`unpaid` needs a
  source, `past_due` needs `grace_ends_at`, `frozen` needs `hold_ends_at`.
  **Every account that existed before is `exempt` and behaves exactly as
  before**; no backfill.
- **`billing_events`** is the ledger: one row per state change, staff edit and
  notice (`provider` `staff` | `job` | `stripe`, `kind`, `from_status`,
  `to_status`, `detail` JSONB, `actor`). A unique index on
  `(provider, provider_event_id)` makes a provider event, and a once-only
  notice, land once. Rows outlive their account (`ON DELETE SET NULL`).
- **The one function**: `plans.Resolve(plans.Account, now)` in
  `api/internal/plans/service.go` returns `{Spec, State, PrivateOn, Warn}`.
  It is the only place the state table lives; `billing.Columns{...}.Resolve`
  only converts database columns into its argument. Grace (14 days), hold
  (90 days) and the two notice windows are constants there.

  | In effect | Plan, capture, paid settings | Photos | Private cameras |
  | --- | --- | --- | --- |
  | no account, `exempt`, `active`, `past_due` within grace | the plan's (`plans.For`) | the plan's rule | on |
  | `frozen`, `past_due` at or past `grace_ends_at`, staff override `frozen` | standard, 15 min, nothing paid | `hold`: every photo kept | off |
  | `ended`, `unpaid` | standard | `standard` | off |
  | staff override `active` (until `service_override_until`, if set) | the plan's | the plan's rule | on |
  | a status this build does not know | the plan's | nothing deleted (`unknown`) | on |

  `past_due` past its grace freezes **lazily**, by the clock, before the job
  has touched the row. A frozen account's rule is `hold` (`archive.RuleHold`,
  keep everything); only `ended`, which the job alone writes, falls to
  `standard`. A billing read that fails deletes nothing (the retention job
  already skips an area whose policy it cannot read).
- **The rule that must hold**: photos are never deleted under a shorter rule
  than the customer was promised; `ended` is reached only after a full 90-day
  hold that actually ran with the account out of service, and only by the
  job (`BillingToEnded` is the one statement that writes it). Everything in
  "Time held active" and "No single staff call" below exists for this rule; a
  change that touches dates, overrides or the staff edit is checked against
  it.
- **Time held active does not count** against the grace or the hold. When an
  `active` override ends, the clock of the state the account is in restarts
  in full from that moment: `grace_ends_at` = end + 14 days for `past_due`,
  `hold_ends_at` = end + 90 days for `frozen`, never earlier than the date
  already there (`billing.OverrideEnded`, the one place). Three ways it ends:
  its `service_override_until` passes (the job's first step each pass,
  `ListBillingOverridesEnded` + `BillingEndOverride`, clears it and writes an
  `override.ended` ledger row); staff clear it; staff replace it with a
  `frozen` override (both in `planBillingEdit`, from now, or from the
  override's own end if it had already run out). A `frozen` override held
  nothing active and restarts nothing. **An account with an `active` override
  on its row is never moved by the job, expired or not** (`ListBillingDue`
  and the three moves all require `service_override IS DISTINCT FROM
  'active'`), so no account is moved before its dates were put right; and
  `plans.Resolve` gives a `past_due` account the restarted grace from the
  moment the override runs out, so it is not frozen for the hour until the
  job writes the date.
- **Readers**, each calling `Resolve` and nothing else: the retention policies
  and the capture list (`cmd/server/retention.go`: a private camera of an
  account whose private service is off is not captured; its interval is the
  standard one), the paid-setting gate and capture interval
  (`apiv1/entitlement.go`), `Camera.service` (`on` | `frozen`),
  `Account.billing`, `StaffAccount` (`billing_state`, `photo_retention` may
  read `hold`), every route that serves a private camera's media (below),
  and the stream sync.
- **What freeze does to viewing.** For a **private** camera (its own
  visibility or its location's) of an account whose private service is off,
  an account member gets **403** with the reason from:
  `GET /videos/{id}/stream-token`; `/private/videos/{id}/snapshot.jpg`,
  `/frames`, `/frames/days`, `/frames/{day}/{file}`; and v1
  `get-camera-still`, `get-camera-frame`, `list-camera-frames`,
  `list-camera-frame-days`, `get-camera-frame-conditions` (so the same tools
  through `POST /v1/mcp`).
  `/hls/{id}/index.m3u8` and `/hls/{id}/{segment}` answer **404** to a
  private-scope token or signed URL, within the proxy's 10 s source memo, so a
  player that was already running stops. **NationCam admins still see
  everything**: `stream-token` gives them a token and signed URL in a third
  signing scope, `staff/`, which the proxy accepts for a private camera
  whatever its account's state and which is never issued to anyone else.
  **Public cameras of a frozen account are untouched** on every route, and so
  is a camera with no account.
- **A frozen camera's address is withheld** from members and tokens: v1
  `Camera.playback.url` is `""` and `/me/videos` (list and the single-camera
  responses) returns `src: ""` and `stream_id: null`, both with
  `service: "frozen"` (`/me` rows now carry `service`, `on` | `frozen`). A
  private camera whose `src` is not on Restreamer plays from that address
  with no stream token, so refusing the token alone would leave it
  watchable. Staff read the source on the v1 staff camera shape (`source`)
  and unredacted under `/me`. Public cameras keep their address.
- **What freeze does to writes.** Adding a location or a camera, and resuming
  a private camera, answer 403 (`/me` and v1; an API token is refused like a
  member, NationCam staff are not). Reading, editing, pausing, deleting and
  member management keep working.
- **Streams** (`billing.Syncer`, `api/internal/billing/streams.go`, the one
  place a freeze stops a stream or starts one again). Per camera: a private,
  `active` camera of an account whose private service is off has its
  Restreamer process stopped (the camera's `status` is never changed) and
  `videos.billing_stopped_at` is set; a marked camera that is no longer in
  that position (account back in service, camera moved to an account that
  is, camera or its location made public) is started and unmarked. A public
  camera is never stopped and an unmarked camera is never started; a marked
  camera that was paused or rejected meanwhile is unmarked without a start.
  - **It never acts on a listed row.** For each camera it takes
    `LockAccount` on the camera's account (the lock the staff edit takes),
    re-reads the camera and its account's billing state (`GetCameraStream`)
    and sends the command before releasing the lock, one short transaction
    per camera. A job pass that listed an account as frozen therefore cannot
    stop streams staff reactivated in between.
  - **Who calls it**: the job each pass (`Account` for every account whose
    service is off, then `Stopped` for every marked camera wherever it is
    now); the staff billing PATCH (`Account`); and after a move or a
    visibility change, `Stopped`: v1 `move-camera`, `move-location`,
    `set-camera-visibility`, `set-location-visibility` (`d.streamsFollow`)
    and the four unversioned routes (`thenStreamsFollow` in
    `handler/billing_streams.go`).
  - **Failures are per camera.** A failed `start` keeps that camera's mark
    for the next pass; a **404** on `start` (the process no longer exists)
    clears the mark and logs one WARN, so it is not retried forever. With
    Restreamer not configured nothing is attempted and nothing is marked.
  - `StaffBilling.streams_stopped_at` is the earliest mark among the
    account's cameras.
- **The job** (`api/internal/billing/job.go`, started from `main.go`, first
  pass a minute after boot and then hourly, stops with the root context,
  clock injected): an **invoice** account whose `paid_through` has passed
  becomes `past_due` with grace = now + 14 days; a `past_due` account past
  its grace becomes `frozen` with `hold_ends_at` = `frozen_at` + 90 days; a
  `frozen` account past its hold becomes `ended`. Each move is one conditional
  `UPDATE` plus one `billing_events` row in one transaction, so a move that
  lost a race (staff recorded the payment meanwhile) writes nothing, and a
  second pass is a no-op. One step per account per pass. Before any of that
  it ends `active` overrides that ran out (see "Time held active"); an
  account with an `active` override on its row is left alone. The job also sends the
  "grace ending" (3 days before) and "hold ending" (14 days before) notices,
  once each, and fires the `account.billing_changed` webhook event.
- **Staff operations** (v1, tag Billing, sign-in only, see
  `docs/api-v1-conventions.md`): `GET /accounts/{account_id}/billing` (any
  member: state, plan, a plain message and the two dates; account admins and
  staff also get the source, seats, paid period and override), `GET` and `PATCH
  /staff/accounts/{account_id}/billing`, and `GET
  /staff/accounts/{account_id}/billing/events`. **Who sees what** is one
  rule in every shape (`memberDates`): every member, and a token through
  `Account.billing`, sees the state and the two dates while they apply (they
  need to know when their cameras stop); only account admins and staff see
  source, seats, paid-through, the stored status and the override; only staff
  the note and ids. The PATCH sets source, status,
  seats, `paid_through`, grace and hold dates and the override; moving
  `paid_through` into the future on a lapsed account restores service at
  once. Every change writes a ledger row with the staff user as actor. A
  `stripe` account's source and status are not staff's to change (409); the
  override always is.
- **No single staff call brings deletion nearer** (`planBillingEdit`, all
  422 naming the field): a `grace_ends_at` or `hold_ends_at` that is given
  must be in the future; `status: ended` cannot be set ("ended is reached
  only when the hold runs out; shorten hold_ends_at with confirm_end_hold to
  end it sooner"); a new freeze cannot start with less than 90 days of hold;
  `unpaid` is refused for an account that has a plan or owns any camera or
  location. To end a hold sooner, the account must already be `frozen` and
  the call must carry `confirm_end_hold: true` with an earlier `hold_ends_at`
  (never less than now + 24 hours) or `status: ended` (now + 24 hours): the
  account stays `frozen`, the job ends it when the date comes, and a later
  `hold_ends_at` undoes it. Every such edit writes its ledger row (a
  shortened hold with `confirm_end_hold: true` in the detail).
- **Notices** go through `billing.Notifier`. Today that is `LogNotifier`: a
  ledger row and a log line, no mail.
- **Rollback fails open and deletes nothing extra.** The previous image reads
  only `plan`, so while rolled back a frozen account is viewable and captured
  again, and a frozen or ended account's photos follow its plan's rule (never
  shorter than before the lapse). The columns stay; redeploying this image
  picks the states up where they were. Deploy order: api, then web-next.
- **Sales-led setup** (step 2): staff `create-account` (`POST
  /staff/accounts`, `apiv1/staff_accounts.go`) takes optional `plan`,
  `billing: {source: "invoice", camera_seats?, paid_through?}` and
  `invite: {role, all_cameras?}`. One transaction makes the account, puts it
  on the plan, makes it `active` by invoice (through `planBillingEdit`, the
  same code as the staff PATCH, so the columns and the `exempt → active`
  ledger row match) and creates the invitation. With `invite` the account
  starts with **no member** and the answer carries `invite_token` once
  (hashed in the table, 7 days, single use); whoever accepts it is the first
  member. `admin_user_id` with `invite`, picked cameras on the invite and a
  `paid_through` that is not in the future are 422 naming the field. Without
  the three new fields the operation is unchanged
  (`TestCreateAccountUnchangedWithoutTheNewFields`). The screens are in
  "Owner dashboard and admin console", "Billing screens".
- **Seats** (review finding 3). Two rules, both in `plans`:
  - *Adding* (unchanged): a billed account with `camera_seats` may hold that
    many cameras of **any** visibility and status (`Creation.OverLimit`).
  - *Over its seats* (`plans/seats.go`): `camera_seats` is the number of
    **private cameras in service** the account pays for: private by its own
    setting or its location's, status `active` or `paused` (the SQL function
    `account_seat_cameras`). **Public cameras never count**: they are the
    free, reviewed product. It is enforced (`plans.SeatsOf`) only on a
    company account with seats recorded whose stored status is `active` or
    `past_due`; exempt, unpaid, frozen, ended and personal accounts are not
    counted. Staff lowering the seats, a card subscription's quantity going
    down, or a public camera being made private can all put an account over.
  - While over: **no camera can be added** (429, by anyone, staff included)
    and **no private camera resumed** (403; a public camera still resumes),
    with the one sentence `Seats.Message()`: "You are paying for N cameras
    and have M. Remove cameras or add seats." `get-account-billing` and the
    staff billing carry `over_seats: {seats, cameras, message, since?,
    stops_at?}`, `Account.billing.over_seats` carries the first three (both
    for the account's admins and staff only), `list-all-accounts` rows carry
    `over_seats`, `seat_cameras`, `over_seats_since` and take
    `?over_seats=true`.
  - **Grace, then stop.** The hourly job stamps `accounts.over_seats_since`
    the first time it sees an account over (`MarkAccountsOverSeats`, ledger
    `seats.over`, notice `over_seats`) and clears it when it is back within
    (`ClearAccountsWithinSeats`, ledger `seats.within`; a freeze clears it
    too, so the grace starts again after reactivation). 14 days after the
    stamp (`plans.SeatGraceDays`) the **newest** private cameras beyond the
    seat count are stopped, by the same per-camera `Syncer` as a freeze:
    `plans.OverSeats(paid, cameras)` is the pure function (oldest `paid`
    covered, ties by id), `videos.billing_stopped_at` marks them, and the
    job's `stopped` pass starts them again once seats cover them. A camera's
    status never changes and **no camera or photo is ever deleted**.
- **Card payments** (checkout, portal, webhook, sync) are "Card payments"
  below; company sign-up and the review rule are "Self-serve accounts and the
  review rule".
- **Tests**: `apiv1/staff_customer_test.go` (one call makes account, plan,
  active invoice billing, ledger row and invite; accepting it makes the first
  admin; refusals name the field and write nothing; unchanged without the new
  fields), `plans/service_test.go` (the whole state table),
  `billing/job_test.go` (day 13/14/15 and 89/90/91, lost race, idempotence,
  streams with Restreamer down and absent), `billing/review_test.go`,
  `apiv1/billing_review_test.go` and `handler/billing_review_test.go` (the
  review findings: overrides expiring, cleared and repeated; no deleting in
  one call; the stream race, moves, visibility and a stream that is gone;
  withheld addresses; the same dates in every shape), `archive/retention_test.go`
  (frozen kept whole, ended thinned, failed read deletes nothing),
  `cmd/server/billing_test.go`, `handler/billing_freeze_test.go` and
  `apiv1/billing_test.go` (each media route: member refused, allowed after
  reactivation, staff allowed, public cameras unaffected; exempt accounts
  unchanged), `sql/billing_test.go` (`TEST_DATABASE_URL`). Seats:
  `plans/seats_test.go` (which cameras are over), `billing/job_test.go`
  (`TestJobSeats`, `TestJobSeatsAndAFreeze` on the fake clock),
  `apiv1/review_findings_test.go` (`TestOverSeats`),
  `handler/selfserve_test.go` (`TestMeSeatsReviewSwitchAndBlocks`),
  `sql/review_findings_test.go` (`TEST_DATABASE_URL`).

### Self-serve accounts and the review rule

DAN-627, step 3: a customer makes a company account themselves, and on an
account that pays, private cameras skip review.

- **One rule, one place.** `plans.Creating(account, personal, seats, base,
  now)` in `api/internal/plans/creation.go` returns a `Creation`: `Refusal`
  (why nothing may be added), `Paid`, `Limits` and `BySeats`. Its methods
  give the row to store: `Location(requested)`, `Camera(locVisibility,
  locStatus)`, and `OverLimit(total, lastDay)`. `billing.CreationOf` builds
  it from `GetAccountPlan`. `/v1` (`Deps.creating`) and the unversioned `/me`
  create paths (`accountCreating` in `handler/access.go`) both ask it; neither
  reads a billing column or decides a status itself. Change the rule there.
- **The review rule.** `Paid` is `plans.Resolve` saying `Spec.Paid &&
  PrivateOn`, on an account that is not personal and not refused. On such an
  account a location is private unless `visibility: "public"` is sent, and a
  private one is stored `approved` + `private` + `auto_approved`; a camera
  added to a location that is private **and approved** is stored `active` +
  `private` + `auto_approved`, its stream started at once. Anything public is
  `pending`, on every account. `visibility: "private"` on an account that is
  not paying is 403 (`plans.RefusePrivate`). An account staff put on a plan
  without billing it (exempt, with a plan) is paying too: the rule is
  Resolve's answer, not who made the account. A personal account is never
  paying, whatever is recorded on it.
- **The camera is private on its own setting**, not only through its
  location: a camera's location is `ON DELETE SET NULL`, so one that leaned on
  the location would turn public when the location is deleted.
- **Nothing unreviewed reaches a public surface.** Every public query already
  needs `visibility = 'public'` on the camera and its location (see "Private
  cameras"). On top of that `ListLicensedHostURLs` skips `auto_approved`
  locations: a `host_url` nobody reviewed licenses no embed host.
  `sql/selfserve_test.go` inserts such rows through the API's own queries and
  runs every public query against them.
- **Customers never change visibility.** Only staff do
  (`set-camera-visibility`, `set-location-visibility`). Making an
  `auto_approved` row public is the review, so it needs
  `confirm_unreviewed: true`; without it the answer is 422 on
  `body.confirm_unreviewed` and nothing changes. The guard is in the SQL
  (`SetVideoVisibility`, `SetSublocationVisibility`), which also clears the
  flag, so the unversioned switch has it too. A location and each of its
  cameras are confirmed one by one. Staff find them with
  `GET /staff/cameras?unreviewed=true`; rows carry `unreviewed`.
- **Company accounts.** `POST /v1/accounts` (`create-company-account`,
  sign-in only, a token gets 403) makes a company account with the caller as
  its admin. `Deps.selfServe()` (card payment configured **and** its prices
  verified, see "Card payments"; false as shipped) is the one switch: off,
  the account is `exempt` with no plan, the same as one staff make (public,
  reviewed cameras only); on, it starts `unpaid`.
- **An unpaid account is a shell.** It holds members and invitations (at most
  20 waiting) and nothing else: adding a location or a camera is 403
  (`plans.RefuseUnpaid`), for staff too, and **no stream is started**: the
  refusal comes before anything is created on the streaming server. A frozen
  or ended account is refused the same way (`plans.RefuseFrozen`; staff may
  still add to it, as before).
- **Limits.** One person may have 3 company accounts they made that are not
  on a plan (unpaid, or exempt with no plan) and may make 3 in 24 hours; 429
  with the reason. Staff are not bound. A billed account with `camera_seats`
  set may hold that many cameras and add `max(5, seats)` a day; exempt and
  personal accounts keep 10 and 5. `limits` on an account says which
  (`from_plan`). Both are checked before the stream is created.
- **A limit is counted under a lock** (review finding 4). Counting and then
  inserting in separate statements let parallel calls all pass. Company
  accounts: `create-company-account` takes `LockUser` (a Postgres advisory
  transaction lock on the person's id) first in its transaction, then
  counts, then inserts. Cameras (the same race, in `create-account-camera`
  and `POST /me/videos`): the row is written by `billing.AddCamera`
  (`billing/create.go`) inside a transaction that takes `LockAccount`, reads
  the rule again, counts again and only then inserts; a caller that lost the
  race gets the same 429 and its stream is deleted again. Write a new
  counted limit the same way: lock, count, insert, in one transaction.
  `sql/review_findings_test.go` fires parallel transactions at real Postgres
  (and shows the unlocked count failing);
  `apiv1/review_findings_test.go` does it on the fake store.
- **A rejection of something unreviewed sticks** (review finding 5).
  - Staff rejecting a camera that is `auto_approved` (`reject-camera`, or
    the unversioned reject) also writes a row in **`account_review_blocks`**
    (`account_id`, `kind` `camera` | `location`, `match_key`, `note`,
    `created_by`, `created_at`; unique per account, kind and key; goes with
    its account). The key is `plans.SourceKey(address)` for a camera (host,
    port unless 554, path and query, lower-cased host, **never the
    credentials**; stored on the camera as `videos.source_key`) and
    `plans.LocationKey(name)` for a location.
  - `reject-location` now also takes a location that is `approved` and
    `auto_approved`: it and the cameras in it that are pending or
    `auto_approved` are rejected (`RejectUnreviewedVideosInSublocation`),
    their streams stopped, and a block written for the location's name and
    each such camera's address. Reviewed cameras are left alone. A reviewed,
    approved location is still 409.
  - Creation asks `billing.Reviewed(ctx, q, account, kind, key, row)`: a row
    that would have gone live with a block on its key is stored `pending`
    instead (`Row.Held`), with `review_reason` saying why ("a camera at this
    address was turned down on this account on …"), shown to staff only (`review_reason` on
    the staff camera and location shapes and in the review queue).
    Approving it from the queue is the review; the block stays.
  - **`accounts.always_review`** (default false): staff set it with
    `update-account-billing` `{always_review: true}` (ledger
    `billing.updated`). Everything the account adds is then stored `pending`
    with `review_reason`, whatever it pays for. What it already has is not
    changed.
- **Paying** is by card when card payment is on ("Card payments" below),
  and otherwise by invoice: staff put the account on a plan and mark it
  active (`PATCH /staff/accounts/{id}` and `.../billing`).
- **Web.** `/dashboard` has "Create a company account"; `/dashboard/start`
  (`routes/dashboard_.start.tsx`, `ssr:false`) is the checklist: company
  name, plan (plan cards and checkout when card payment is on and the
  account can pay, else "Talk to us" linking `/contact`), a private
  location, a camera, a teammate. It keeps no state: `startSteps` in
  `lib/onboarding.ts` (unit tested) works every step out from the API's
  answers, so it resumes anywhere; `?account=` only picks the account and
  `?fresh=true` starts another. `?plan=` from a marketing page is parked in
  `sessionStorage` (`nc_start_plan`) and taken out of the address; after
  sign-in `afterSignInPath` returns here, unless an invite is parked, which
  wins. The invite step ticks when someone has joined (there is no operation
  that lists waiting invitations). The location form asks "Who can see it"
  only on a paying account. An unpaid account's section shows a "Finish
  setting up" link in place of its empty panels. Admin: Cameras has a "New
  private cameras" filter and a "Never reviewed" tag, and switching such a
  row to public opens a confirm dialog, the only thing that sends
  `confirm_unreviewed`. A row that was never reviewed and is still in
  service (`canRejectUnreviewed` in `lib/review.ts`) also has a **Reject**
  action on the Cameras and Locations lists (`RejectUnreviewedDialog`); the
  review queue shows "Held for review: …" from `review_reason`; the Billing
  dialog has the **Review every camera** switch; the Accounts list has an
  **Over seats** filter and state; and the customer's banner and billing
  page say the over-seats sentence (`overSeatsText` in `lib/billing.ts`).
- **No player from an empty address.** A frozen camera comes with
  `playback.url: ""`; `toOwnerVideo` forces `src: ''` for it and `canPlay` in
  `lib/types.ts` is what the wall and the camera page ask before building a
  player.
- **Tests** for the two findings above: `plans/seats_test.go`
  (`TestHeldAndKeys`, `TestAlwaysReviewHoldsWhatWouldGoLive`),
  `apiv1/review_findings_test.go` (parallel limits, a rejected camera coming
  back pending, rejecting an unreviewed location, the switch),
  `handler/selfserve_test.go` (`TestMeSeatsReviewSwitchAndBlocks`),
  `sql/review_findings_test.go` (`TEST_DATABASE_URL`).
- **Tests**: `plans/creation_test.go`, `apiv1/selfserve_test.go` (both
  switch positions, the shell with zero stream calls, limits, the paid path
  by invoice, member plays / non-member 404, confirm, unchanged old
  accounts), `handler/selfserve_test.go` (the `/me` paths and the
  unversioned switch), `sql/selfserve_test.go` (`TEST_DATABASE_URL`).

### Card payments

DAN-627, step 4: a company account pays by card through Stripe Checkout,
manages itself in Stripe's Customer Portal, and Stripe's webhook moves its
billing state. **It ships switched off, and no Stripe account existed when it
was written**: everything below is verified against `httptest` servers,
recorded-shape events and a fake provider, never the real API. What can only
be checked against real Stripe is listed at the end.

- **The seam.** `billing.Provider` (`api/internal/billing/provider.go`):
  `Customer`, `Checkout`, `Portal`, `Subscription`, `ParseEvent`,
  `VerifyPrices`. `stripe.go` is the only file that knows Stripe: a
  hand-written `net/http` client (no SDK), its own `http.Client` (10 s
  timeout, no redirects followed), talking only to `https://api.stripe.com`
  (the base is an unexported field a test in the package may point at an
  `httptest` server; no setting reaches it). It is not the webhook sender's
  client. `fake.go` is the in-memory provider the tests use. Nothing outside
  `stripe.go` may import a Stripe type or build a Stripe URL.
- **Off is the shipped state.** With any of `STRIPE_SECRET_KEY`,
  `STRIPE_WEBHOOK_SECRET`, `STRIPE_PRICES` unset `newPayments`
  (`cmd/server/billing.go`) returns nil after one info line naming what is
  unset (never a value). Then `self_serve` is false, `start-account-checkout`,
  `open-account-billing-portal`, `sync-account-billing` and the webhook answer
  503 `card payment is not set up; contact NationCam`, a new company account
  is `exempt`, and sales-led billing, the hourly job and the freeze work as
  they did. `billing.Payments` is nil-safe: `Configured()` (a provider
  exists: webhook, portal and sync work) and `Ready()` (its prices were
  verified too: checkout works and `self_serve` is true).
- **The boot price check** (`startPayments`). Each price in `STRIPE_PRICES`
  must be active, recurring monthly (`interval_count` 1), licensed, per unit,
  in USD and equal to the plan table's `MonthlyCents`
  (`plans.go`: 7900 / 22900 / 34900), and all three plans must have one.
  Match: self-serve on. Mismatch: one ERROR line and self-serve stays off
  until the settings are fixed and the server restarted (events, portal and
  sync still work, so existing customers are followed). Stripe unreachable:
  one WARN, retried every 5 minutes. The same pass re-reads every account
  that has a Stripe customer once (`Reconciler.All`), which catches events
  missed while the server was down.
- **Three copies of a price** are held together: `plans.MonthlyCents` is
  served as `monthly_cents` by `list-plans`; `web-next/src/lib/checkout.test.ts`
  reads `plans.go` and fails unless `constructionPricing.ts` shows the same
  dollars; the boot check holds Stripe to the table.
- **Fetch, then apply.** An event is never trusted for what it says, only for
  which customer it is about. `Reconciler` (`billing/sync.go`) finds the
  account **only** by `stripe_customer_id`, locks it (`LockAccount`), asks
  the provider for the customer's subscriptions **inside the lock**, picks
  the one the account follows (`billing.Follow`, below), runs
  `billing.Apply`, writes the ledger row and the columns
  (`ApplyAccountSubscription`) in that transaction, and after commit settles
  the streams through the same `Syncer` every other path uses, queues
  `account.billing_changed` and sends the notice. So a late, repeated or
  out-of-order event does what any other would. `sync-account-billing` and
  the boot pass are the same code with no event.
- **Only our own checkout binds a customer to an account** (review finding
  2). `start-account-checkout` creates the customer and stores its id before
  anything else; nothing an event says ever sets or changes
  `stripe_customer_id`. A signed event about a customer no account has is
  recorded with no account and changes nothing, whatever account its
  metadata names. A `checkout.session.completed` whose account reference is
  not the account its customer belongs to is recorded on that account
  flagged `account_reference_mismatch` and changes nothing.
- **One subscription per account** (review finding 1). `billing.Follow`
  (pure, `provider.go`): the stored `stripe_subscription_id` while it is not
  over; otherwise the newest live one (`active`, `trialing`, `past_due`,
  `unpaid`) on a price in the map; otherwise none. A subscription whose
  first payment never went through (`incomplete`, `incomplete_expired`) is
  never picked and never stands in front of a live or a cancelled one.
  `Subscription(ctx, customer, stored)` reads the stored one by id and lists
  the customer's others.
- **Idempotency** is the ledger: `billing_events` is unique on
  `(provider, provider_event_id)`. A repeat is answered 200 without asking
  Stripe; two deliveries racing are settled by the insert. An event that
  cannot be applied (Stripe or the database down) is **not** recorded and
  answers 500, so Stripe sends it again. An event about a customer no account
  has is recorded with no account and answers 200.
- **`billing.Apply`** (`apply.go`, pure, the one place; `apply_test.go` runs
  every subscription status against every account status):
  it takes the customer's `Standing` (what `Follow` picked), not one
  subscription. `active`/`trialing` → `active` (clocks cleared,
  `paid_through`, seats, plan, subscription id); `past_due`/`unpaid` →
  `past_due` with a 14-day grace **only from `active`** (a repeat never
  moves it); **no live subscription** (cancelled, paused, never completed,
  on a price not in the map, or none at all) → an account that is `active`
  or `past_due` by card is `frozen` with the 90-day hold, at once; anything
  else changes nothing. Guards, repeated in the SQL so no caller can break
  them: **never `ended`** (only the hourly job writes it), a running hold is
  never moved, an account billed by invoice, an **exempt** account and a
  personal account are not moved at all by any event (`not_billed_by_card`;
  `TestEventsNeverMoveAStaffArrangedAccount`), a plan is never taken away. Reactivation from `past_due`,
  `frozen` or `ended` clears the clocks and the `Syncer` starts the streams a
  freeze stopped.
- **Under a staff `active` override** the status and its clock are recorded
  as Stripe has them, but `plans.Resolve` keeps the account in full service
  while the override applies, the hourly job leaves it alone, and
  `billing.OverrideEnded` restarts the grace or hold in full when it ends. A
  webhook cannot take service from an account staff are holding active.
- **Downgrade never shortens retention by itself.** When the new plan keeps
  photos for less time than the old one and no rule is pinned, Apply pins the
  old rule in `photo_retention` (`plans.Shorter`), flagged `retention_kept`.
  Staff shorten it deliberately with the existing confirm. A subscription on
  a price not in `STRIPE_PRICES` **never puts an account in service** and
  counts as no live subscription (`price_not_in_map`); the flags show in the
  staff ledger view. **So a wrong or missing `STRIPE_PRICES` entry freezes
  the card accounts on that price** at their next event or the boot pass
  (nothing is deleted, and they return when the entry is fixed): change the
  map with care.
- **Operations** (`apiv1/payments.go`, tag Billing):
  - `GET /v1/billing/config` (`get-billing-config`, any credential, also
    tagged Catalogue so the website credential may read it): `{ self_serve,
    provider?, currency, grace_days, hold_days }`.
  - `POST /v1/accounts/{id}/billing/checkout` (`start-account-checkout`,
    sign-in only, account admin): `{ plan, cameras 1..100 }` → `{ url }`.
    Creates the Stripe customer first and stores it, so sync works before
    any event arrives. 409 for a personal account, one billed by invoice, an
    exempt one (arranged with NationCam), and **while a checkout page is
    still open** (they last 30 minutes) **or the customer has any
    subscription that is not over** (`incomplete`, `trialing`, `active`,
    `past_due`, `unpaid`, `paused`; Stripe is asked, on the first call too),
    so two pages can never make two subscriptions;
    429 past 10 a day per account (counted from `checkout.started` ledger
    rows); 502 when Stripe fails (the cause is logged, never returned).
  - `POST .../billing/portal` (`open-account-billing-portal`, account admin
    or staff) → `{ url }`; 409 with no customer.
  - `POST .../billing/sync` (`sync-account-billing`) → the account's billing
    after a re-read; 6 a minute per account.
  - `POST /v1/billing/stripe/webhook` (`receive-stripe-webhook`): **the only
    operation with no credential** (the one entry in `openOperations`). The
    raw body (1 MB cap, not schema-validated) and `Stripe-Signature` are
    checked first: HMAC-SHA256 of `t.body`, any `v1` may match, 5 minutes'
    tolerance. Before that passes there is no database read, and no answer
    or log line ever carries a word of the body. 400 bad signature or not an
    event, 413 too big, 429 past 600 signed events a minute (unsigned calls
    are not counted, so a flood cannot use up Stripe's allowance), 500 not
    applied, 503 not set up. It is never an AI-connector tool (`mcp.go` skips
    operations with no security) and never forwarded by `/_site`.
  - `list-plans` rows carry `monthly_cents`; `get-account-billing` fills
    `can_checkout` and `can_manage` (account admins only).
- **Return addresses** are built by the server from `BILLING_RETURN_ORIGIN`
  (`{origin}/dashboard/billing/{id}?checkout=done|cancelled`), never from the
  request; anything that is not an https origin (http for localhost) is
  refused with a WARN and the default used. The checkout body has no URL
  field.
- **Secrets and the ledger.** The key, the webhook secret, a signature and a
  payload are never logged; `StripeError` carries Stripe's status, type, code,
  param and request id, never its message. A ledger `detail` holds ids, the
  plan, the quantity, cents, the subscription's status word, the dates set
  and the flags. Nothing else.
- **The web proxy** passes the webhook through untouched: `routes/api.$.ts`
  copies every request header except `host`, `content-length` and
  `accept-encoding` and streams `request.body` as it arrived
  (`duplex: 'half'`), so the bytes Stripe signed and `Stripe-Signature` reach
  the API unchanged. There is no test harness for that route; this is from
  reading it, and the first real event proves it (a re-encoded body would
  fail the signature with 400).
- **Web.** `fetchBillingConfig` / `fetchSelfServe` treat any failure as off.
  `/dashboard/start`'s plan step shows plan cards, a camera count and the
  monthly total and goes to checkout when `self_serve` and `can_checkout`
  are both true, else "Talk to us". `/dashboard/billing/$accountId` has
  "Choose a plan" and "Manage payment, invoices and plan" on the same two
  flags; with `?checkout=done` it calls sync once and then reads the billing
  every 2 s (30 tries) until `active`, with `?checkout=cancelled` it says
  nothing was charged; the marker is taken out of the address. `/construction`
  and `/free-camera` render `components/billing/StartNow.tsx`, which renders
  nothing on the server and nothing unless the API says `self_serve: true`,
  so with card payment off both pages are exactly as before. Rules in
  `lib/checkout.ts` (unit tested).
- **Owner's Stripe checklist** (do it in test mode first, with `rk_test_`):
  1. Products: three recurring prices, **monthly, per unit, USD**: Essential
     $79, Pro $229, Premium $349. Put their ids in `STRIPE_PRICES`.
  2. A **restricted key** with: Customers write, Checkout Sessions write,
     Customer portal sessions write, Subscriptions read, Prices read.
     Nothing else. → `STRIPE_SECRET_KEY`.
  3. Webhook endpoint `https://nationcam.com/api/v1/billing/stripe/webhook`
     with `checkout.session.completed`, `customer.subscription.created`,
     `customer.subscription.updated`, `customer.subscription.deleted`,
     `invoice.paid`, `invoice.payment_failed`. Its signing secret →
     `STRIPE_WEBHOOK_SECRET`.
  4. Billing → Subscriptions and emails: when all retries fail, **mark the
     subscription unpaid** (not cancel). NationCam's own 14-day grace and
     90-day hold then run; a cancel would freeze a paid-up-until-now account
     with no grace.
  5. Customer portal: allow updating the payment method, viewing invoices,
     changing quantity, switching between the three prices, and cancelling
     **at period end**.
  6. Optional: Stripe Tax, then `STRIPE_AUTOMATIC_TAX=true`.
  7. Set the three variables (and `BILLING_RETURN_ORIGIN` if not
     `https://nationcam.com`) in Coolify on the `api` service, redeploy, and
     read the log: `card payment is on: ...` or the ERROR naming the price
     that differs.
- **Only real Stripe can show**: that the restricted key's permissions are
  enough; that the field names read here (`current_period_end` on the
  subscription or its item, `cancel_at`, the price fields) are what the
  account's API version sends; that events arrive through Coolify's proxy
  with the body intact; the portal's behaviour on plan and quantity changes
  (proration); Stripe Tax; and the emails Stripe sends itself.
- **Tests**: `billing/stripe_test.go` (request method, path, form, auth
  header, idempotency key, error mapping, timeout, no redirects, price check,
  signatures: good, tampered, stale, wrong secret, two `v1`),
  `billing/apply_test.go`, `billing/sync_test.go` (the whole lifecycle with
  the hourly job on a clock, duplicate, out of order, unknown customer, price
  not in the map, override; a cancelled subscription behind a newer failed
  one, a checkout event naming another account, events against exempt and
  invoice accounts; `TestApplyOverTwoSubscriptions` in `apply_test.go` is
  the table over pairs of subscriptions), `apiv1/payments_test.go` (not set up; unsigned
  calls change nothing and read nothing; return addresses; limits; the spec),
  `cmd/server/payments_test.go` (boot: unset, mismatch, retry; no secret in a
  log), `handler/legacy_test.go` (`TestRouterBootsWithCardPaymentNotSetUp`),
  `sql/payments_test.go` (`TEST_DATABASE_URL`).

### Camera projection (dewarp)

DAN-567: the AXIS P3807-PVE in its 25/30 fps "client dewarp" capture mode sends
its four portrait sensor images side by side in one 9:4 frame — un-stitched,
overlapping, each with its own lens distortion — and expects the viewer to
correct it. `api/internal/dewarp` holds the per-camera setting, the mapping
maths and a pure-Go still remap.

- **Column**: `videos.projection JSONB`, nullable, added idempotently in the
  "Column additions" section of `schema.sql`. NULL (every existing camera) =
  no dewarp, and such a camera goes through exactly the old code paths. A
  value is a profile name plus optional per-installation tuning, e.g.
  `{"profile":"axis-p3807-pve","tilt":-45}`. Keys: `profile` (required; only
  `axis-p3807-pve` today), `tilt`, `roll`, `hfov`, `vfov`, `vshift` (degrees;
  how the head is mounted and which window is shown) and the per-unit lens
  corrections `focal`, `k1`, `k2`, `spacing`, `sensor_pitch`, `center_y`,
  `blend` (leave unset to use the profile's), and `sensor_cal` (below).
  Postgres does not check the
  shape; `dewarp.Parse` does (unknown profile, unknown key and out-of-range
  value are errors; empty/`null` means none).
- **Per-sensor calibration** (`sensor_cal`): the sensors of one head are
  not mounted quite alike, so a profile that treats them as identical leaves
  one side of the picture slightly off (seen on our unit: the two left
  sensors sit about half a degree out, the right two are spot on). A profile
  carries one correction per sensor, left to right in the source frame:
  `yaw`, `pitch`, `roll` (degrees, each ±10), `cx`, `cy` (optical-centre
  shift in panel widths, ±0.2) and `scale` (focal offset, focal × (1 +
  scale), ±0.2); all default to 0. The P3807 profile's values were fitted to
  the one unit we have. A camera overrides them for its own unit with
  `"sensor_cal":[{...},{...},{...},{...}]` in its projection: exactly one
  entry per sensor, replacing the profile's list entirely (`[{},{},{},{}]` =
  ideal sensors). The admin dialog has it under "Per-sensor calibration
  (advanced)". `Params.Cal` is a fixed array of `MaxSensors` (8), matching
  the shader's uniform arrays (`MAX_SENSORS`), so a profile cannot have more
  sensors than that.
- **Colour matching** (`match_color`): each sensor runs its own exposure and
  white balance, so the panorama reads as stripes. Where neighbours overlap
  they see the same thing, so the ratio of their colours there is the
  correction. It is measured from every frame, never stored (exposure follows
  the scene): each seam in `GainBands` (4) bands top to bottom, the median
  log ratio of the usable sample pairs (dark, clipped and mismatched pairs
  are dropped, tint is held within ±6% of the brightness change, gains stay
  in 0.6–1.6), each side takes half, and the gain ramps across a sensor from
  what its left seam needs to what its right seam needs. `colour.go`
  (`SeamPairs`, `GainMapFromPairs`, `GainMap.At`) does it for stills inside
  `Remap`; `web-next/src/lib/dewarp/colour.ts` does the same sums for the
  player every 400 ms on a 480-wide copy of the video frame, eased 30% per
  step, and hands the shader a 16x4 gain texture. On by default for the
  P3807 profile; `"match_color": false` in a camera's projection turns it
  off (admin: "Match colours between sensors"). `testdata/colour.json` pins
  the two implementations together like `vectors.json` does for the mapping.
  If the browser cannot read the frame back, the player silently shows the
  colours as sent.
- **Read**: every camera row a player or a stills fetch reads carries
  `"projection": null` or the stored object — the public lists
  (`GET /videos`, all filters and sorts), the camera page (`camera`, not
  `related`), `GET /videos/paginated`, the `POST`/`PUT /videos` responses,
  `/me/videos` (list and single) and `/review`. sqlc maps the nullable column
  to `json.RawMessage` (the `nullable: true` jsonb override in `sqlc.yaml`;
  without it the field is `[]byte` and marshals as base64).
- **Write**: `PUT /videos/{id}/projection` (NationCam admin),
  `{ "projection": {...} | null }`. The object is validated by `dewarp.Parse`
  and stored as `Canonical()` (known keys, stable order); explicit `null`
  clears it; a body without the `projection` key is a 400. Flushes
  `videos:*`, `sublocations:*`, `states:*`, which also drops every cached
  still of the camera. `POST /videos` and `PUT /videos/{id}` neither read nor
  change it, so a client that does not know the field cannot clear it.
- **Stills** are dewarped in one place, `SnapshotForSource` /
  `brandedSnapshot` in `handler/snapshot.go`: fetch, decode, `dewarp.Remap`
  when the camera has a projection, then the watermark (so the watermark is
  never warped), then any `?w=` resize. Its callers pass the camera's raw
  projection: `snapshot.jpg`, `/hls/{id}/poster.jpg`
  (`GetPublicVideoSource`), `/private/videos/{id}/snapshot.jpg`
  (`GetPlayableVideoSource`) and the snapshot archive (`ListArchiveSources` →
  `archive.Source.Projection` → the job's `Capture`). The output keeps the
  source width (capped at 4320) and takes its height from the projection
  (`Params.OutputSize`; the default 180° x 90° window is 2:1, both axes linear in angle, the tallest window every sensor fills with no empty corners at tilt 0). A stored projection this
  build cannot parse is logged once per fetch (WARN) and the still is served
  as the camera sent it. Frames archived before a projection was set stay as
  captured; archive thumbnails are resized copies of stored frames. One remap
  costs about 25 ms for a 2016x896 frame and 110 ms for 4320x1920 on 12
  cores (130 ms / 610 ms on one), on top of the JPEG decode and encode;
  stills are cached for 60 s and the archive captures four at a time.
- **`first_src`** on locations and states is still the raw Restreamer URL of
  the first camera; a poster derived from it in the browser is the camera's
  raw frame, not a dewarped one.
- **`testdata/vectors.json`** is the contract between the Go maths
  (`Params.Map`) and its TypeScript/GLSL mirror in `web-next/src/lib/dewarp`:
  `{"cases":[{name, projection, resolved, aspect, points:[{u,v,ax,ay,aok,bx,by,bok,wb}]}]}`,
  numbers rounded to 9 decimals, coordinates 0 when the matching `aok`/`bok`
  is false. `go test ./internal/dewarp` checks the file against the code;
  `go test ./internal/dewarp -update` rewrites it and the golden PNGs beside
  it. Change the mapping and the web-next test suite fails until the mirror
  follows.
- **Tool**: `go run ./cmd/dewarp -in frame.jpg -out flat.jpg -projection
  '{"profile":"axis-p3807-pve","tilt":12}'` applies a projection to a still on
  disk, so a profile or a camera's tuning can be checked without a deploy.
  With `-fit` it searches the lens numbers (`focal`, `k1`, `k2`, `spacing`,
  `sensor_pitch`) that make neighbouring sensors agree where they overlap and
  prints them — use a frame of a distant, detailed scene. Add `-fit-sensors`
  to also fit each sensor's `yaw`, `pitch`, `roll` and `scale`; it prints a
  `sensor_cal` list to paste into the profile or a camera's projection.
- **Deploy order**: api first, then web-next (see "Home"). The column and the
  field are additive: an old frontend ignores `projection`, and the dewarped
  stills need no frontend change.
- **Tests**: `internal/dewarp/dewarp_test.go` (Parse, Map, Remap, goldens,
  vectors, `BenchmarkRemap`), `handler/projection_test.go` (the endpoint,
  the field in responses and through the Redis response cache, poster /
  private still / archive dewarped, NULL-projection stills byte-identical to
  the old pipeline) and `sql/projection_test.go` (`TEST_DATABASE_URL`).

- **Player** (`web-next/src/lib/dewarp/`, used by `StreamPlayer`): a camera
  object's `projection` is passed as `StreamPlayer`'s `projection` prop at
  every call site (`CameraPlayer`, the embed route, `WallTile`, the home
  hero, the review queue, `/dashboard/cameras/$videoId`, and the admin
  preview). When it resolves to a known profile (`resolveProjection`; an
  unknown profile is null), the `<video>` stays in the box as the decoder at
  opacity 0 and a canvas above it shows each frame through a raw WebGL 1
  fragment shader (`shader.ts`, one quad, one texture, no library). Frames
  are drawn from `requestVideoFrameCallback`, falling back to
  `requestAnimationFrame`. Zoom, pan and the cover/contain fit are a
  uniform (`viewTransform` in `mapping.ts`), so a zoomed view samples the
  full-resolution frame; the pointer handlers move from the video to the
  canvas host. A `fluid` player's box takes the panorama's own aspect (2:1)
  instead of 16:9 while the dewarp is on. If WebGL is missing, the context is lost, or the frame cannot
  be read (a cross-origin MP4 without CORS), the player drops back to the
  plain video with no error. `renderer.destroy()` releases the context
  (`WEBGL_lose_context`) so wall tiles do not pile up contexts.
  `mapping.ts` is the same maths in plain TypeScript for `vitest`
  (`npm test` in `web-next/`), which reads `vectors.json` from the API tree.
  `PROFILES` in `projection.ts` is a copy of the Go profile table: add a
  camera model in both, regenerate the vectors, and both suites must pass.
- **Admin**: Edit Camera has a Dewarp section
  (`components/admin/ProjectionEditor.tsx`): on/off, a profile dropdown,
  tilt/roll/window fields and a live preview of the draft, saved on its own
  with `PUT /videos/{id}/projection`.
- **Trying a profile locally**: in a dev build only, a projection JSON in
  localStorage `nationcam.dewarp.preview` overrides the prop, e.g.
  `{"profile":"axis-p3807-pve"}`, so the shader can be
  checked against the production stream before the API has the setting.

### Caching

- GET responses cached in Redis with 5-min TTL
- POST operations invalidate related cache keys (e.g., creating a video invalidates `videos:*` and `states:*`)

## Code Style

### Frontend (Prettier + ESLint)

- No semicolons, single quotes, trailing commas everywhere
- `import type { X }` for type-only imports
- Generic array syntax: `Array<string>` not `string[]`
- Functional components only, default exports for components
- Named exports for route definitions (`export const Route = ...`)
- Tailwind CSS v4 for all styling
- Lucide React for icons

### Go API

- Standard Go formatting (`gofmt`)
- Structured logging via `slog` (JSON output)
- Handler functions return `http.HandlerFunc` closures
- sqlc for type-safe database queries (no hand-written SQL in Go code)

## Dependencies of Note

### Frontend

| Package                  | Purpose                              |
| ------------------------ | ------------------------------------ |
| `@tanstack/react-router` | File-based routing with type safety  |
| `oidc-client-ts`         | OIDC sign-in client (`web-next`; `web/` still uses `@logto/react`) |
| `tailwindcss` v4         | Styling                              |
| `lucide-react`           | Icons                                |
| `hls.js`                 | HLS streaming                        |

### Go API

| Package                  | Purpose                              |
| ------------------------ | ------------------------------------ |
| `go-chi/chi/v5`          | HTTP router                          |
| `jackc/pgx/v5`           | PostgreSQL driver (via sqlc)         |
| `redis/go-redis/v9`      | Redis client                         |
| `go-jose/go-jose/v4`     | JWT/JWKS validation                  |
| `batchatco/go-native-netcdf` | Pure-Go NetCDF4/HDF5 reader for GOES GLM files (no CGO) |

## Home

Rules learned while running Home sessions on this repo; every worker reads them.

- **New API work goes in `api/internal/apiv1` (DAN-584).** `/v1` (public: `/api/v1`) is
  the versioned, documented API, built on Huma: an operation is one `huma.Register`
  call with its input and output structs, and the OpenAPI 3.1 document at
  `/api/v1/openapi.json`, request checking and the error envelope come from that
  call. Every operation declares `Security: requires(scopes...)`; a test fails if
  one is open without being named in `openOperations`, or if a `/v1` route is not
  in the spec. Do not add routes to the unversioned router. Conventions:
  `docs/api-v1-conventions.md`. The API's Go version is 1.26 (Huma needs it).
- **Account API tokens (DAN-584).** `api_tokens` holds only the SHA-256 of each
  token; `accounts.api_access` is the paid switch. `apiv1.authorize` turns a
  `Bearer nc_live_…` header into a `Principal{Kind: "token"}` and a sign-in into
  `Kind: "session"`; operations read the principal with `caller(ctx)` and return
  errors with `fail(ctx, status, msg)`. A token must hold every scope an operation
  declares and never passes `admin`. Do not embed a struct to share path
  parameters in a Huma input: Huma does not read them from an embedded struct.
- **Webhooks, the AI connector and the developers page come from the spec (DAN-584,
  DAN-600).** A v1 write that changes a camera, location or member calls
  `d.emit(ctx, accountID, "thing.verb", data)` after it succeeds; a new event is
  added to `WebhookEvents` in `apiv1/webhooks.go`. `POST /v1/mcp` (`apiv1/mcp.go`)
  and `/developers` (`web-next/src/lib/openapi.ts`) are both generated from the
  OpenAPI document, so a new operation appears in both with no extra work: give it
  a tag that is in `cfg.Tags`, and `Metadata: {"session_only": true}` if a token
  must not call it. The webhook sender (`internal/webhooks`) only dials public
  addresses; do not give it another HTTP client.
- **Staff operations live in v1 too (DAN-584).** `apiv1/staff*.go`, tag "Staff":
  review, visibility, dewarp, moves, accounts, every camera/location/state, and
  the sign-in provider's users. Register one with `staffOp(...)`, which sets the
  `admin` scope and `session_only`; `staff_test.go` fails if a Staff operation is
  missing either. They answer with `StaffCamera`/`StaffLocation`, the only v1
  shapes that carry a camera's raw source; a webhook payload must stay the plain
  `Camera`/`Location` (`d.cameraChanged`/`d.locationChanged` do this). Rules both
  surfaces apply have one home in `apiv1`, which `handler` reads: the status
  tables (`CameraTransitions`, `LocationTransitions`) and `ValidBrandURL`. The
  Logto lookups are `loadAdminUsers`/`loadAdminUserStats`/`loadAdminRoles` in
  `handler/admin_users.go`, shared by `/admin/*` and v1 through
  `apiv1.Directory` (`v1Directory` in `handler/v1streams.go`), with the same
  cache entries. v1 `Deps` are wired in `handler/router.go`, not `main.go`.
  A v1 operation that answers one image for the web app's thumbnails sets
  `Metadata: {metaSessionUncounted: true}` (`apiv1/ratelimit.go`): a sign-in
  session's calls to it are not counted against its 600 a minute, a token's
  are. Today: `get-camera-still` and `get-camera-frame`.
  A location that still holds a camera is never deleted in v1, by staff
  either (`deleteEmptyLocation` in `apiv1/locations.go`: lock the row, count,
  delete, one transaction; 409 otherwise). `videos.sublocation_id` is
  `ON DELETE SET NULL` and a camera with no location is public on its own, so
  deleting a hidden location from under an active camera would publish it.
  The admin console's Locations panel shows the API's 409 message.
- **The public catalogue and the website credential live in v1 (DAN-584).**
  `apiv1/catalogue.go` and `catalogue_content.go`, tag "Catalogue", paths
  `/v1/catalogue/...`: the public reads (states, places, cameras, frames,
  weather/conditions/lightning/alerts, posts, events, audio stations, ads) and
  the two public writes (ad impression, submission). Register one with
  `catalogueOp(...)`: any credential, no scope. Slugs are path keys here and
  nowhere else in v1. Database reads go through the public sqlc queries (the
  visibility rule stays in SQL; `v1_catalogue.sql` holds the two v1-only lists
  and `sql/v1_catalogue_test.go` holds them to the old ones) and are cached
  with `cached(...)` under `states:v1:`/`sublocations:v1:`/`videos:v1:`/
  `posts:v1:`/`events:v1:` keys, so the existing flushes cover them. Readings
  computed in `handler` (weather, conditions, lightning, alerts, audio, ads,
  the submission check) reach v1 through `Deps` hooks wired by `v1Catalogue`
  in `handler/v1catalogue.go`, which runs the unversioned handler in-process,
  so both surfaces answer from one piece of logic. `SITE_API_KEY` makes
  `Bearer nc_site_<key>` a `Principal{Kind: "site"}`: Catalogue operations
  only (`mayCall`), limited per `X-Site-Visitor` value (1800/min, `SITE_RATE_LIMIT`; requests
  with no value share ten times that),
  never an account. web-next reads every public page with it (see "How the web
  app calls the API").
- **Content admin lives in v1 too (DAN-584).** `apiv1/content.go` and
  `content_streams.go`, tag "Content", paths `/v1/staff/{ads,posts,events,
  audio-stations,submissions,streams}`. Register one with `contentOp(...)`
  (`admin` scope, `session_only`); `content_test.go` fails if a Content
  operation is missing either or is not in its list. The writes use the
  unversioned routes' own sqlc queries and their own checks: `v1ContentRules`
  in `handler/v1content.go` wraps `adRequest.validate`, `postRequest.validate`
  (plus `publishedAtFor`), `eventRequest.validate` and
  `audioStationRequest.validate` as `apiv1.ContentRules`, and `ruleProblem`
  turns their messages into a 422 in v1's names. Change a rule in the request
  type and both surfaces follow; `handler/v1content_test.go` holds the
  adapters to it. `Deps.ContentChanged(ctx, family)` is the `ads:*`/`posts:*`/
  `events:*`/`audio:*` flush. Streams are the `/streams` handlers run
  in-process (`v1StreamAdmin`, `callLegacyWith`); v1 mounts them whenever
  Restreamer is configured and never reads `STREAMER_API_KEY`.
- **The web app runs on v1 alone (DAN-584).** Do not add a call to an
  unversioned JSON route in `web-next`; add the v1 operation first. The
  unversioned JSON routes still answer (the legacy `web/` SPA rollback target
  and outside tools with a key use them) but are deprecated and switchable
  with `LEGACY_ROUTES`; see the top of "API Endpoints".
  `docs/api-v1-web-mapping.md` maps every function in `web-next/src/lib/api.ts`
  and every direct fetch to its v1 operation (or "media, stays") with the
  shape differences; keep it current when either side changes. The gaps it
  found are closed in `apiv1`: `POST /v1/accounts/personal`
  (`ensure-personal-account`, sign-in only; `Deps.PersonalAccount` is
  `ensurePersonalAccount` from `handler/me.go`, wired in `router.go`),
  `limits` on each account of `GET /v1/accounts` (from `Deps.Limits`), and
  `location_status` and `projection` on every v1 `Camera` (they were
  staff-only). Tests: `apiv1/webgaps_test.go`.
- **Card payments (DAN-627).** Stripe is behind `billing.Provider`; only
  `billing/stripe.go` knows it, and nothing reads a webhook payload for
  anything but which customer it names. What a subscription does to an
  account is `billing.Apply` and nowhere else; it never writes `ended` and
  never shortens a grace, a hold or a retention rule. The webhook is the one
  open v1 operation: do not add another. See "Card payments".
- **Request ids and 500s (DAN-584).** `mw.RequestID` is the first middleware: every
  response carries `X-Request-Id` and the request log line has the same `request_id`.
  A handler that fails for a reason the caller did not cause calls
  `writeInternalError(w, r, err)`, which logs the error with the id and answers
  `{"error":"internal error","request_id":"…"}`. Never put `err.Error()` in a 500
  body: it can carry SQL, table names or upstream addresses. Messages for 4xx stay
  specific. The audit behind this is `docs/api-audit.md`.

- **Trace public API field changes to the frontend before opening a PR.** The local
  preview reads *production* (its `/_site` and `/api`) unless `API_URL` and
  `SITE_API_KEY` point it at a local API, so a new API behaviour is invisible there. When
  a PR changes a field the browser consumes (`src`, poster URLs, image URLs), grep its
  consumers (`StreamPlayer.tsx`, `lib/seo.ts`, `PosterTile.tsx`, `CameraPlayer.tsx`,
  the embed route) and update them in the same PR. DAN-241 shipped a relative
  `/api/hls/...` `src` that `StreamPlayer` wrapped in `/api/stream-proxy?url=`, which
  400s on a relative URL; DAN-242 had to fix it.
- **Docker on the dev machine is Colima, without Compose.** `colima start`
  (binaries in `~/.local/bin`), then plain `docker run` for throwaway
  `postgres:17-alpine` and `redis:7-alpine`, the API binary run natively
  (`DATABASE_URL`, `REDIS_URL`, `PORT`, `SITE_API_KEY`; set `UPLOADS_DIR` and
  `SNAPSHOTS_DIR` outside the repo; the schema applies itself on boot) and
  `API_URL=… SITE_API_KEY=… npx vite dev` in `web-next/`. Public pages can be
  checked end to end that way; signed-in screens cannot (no sign-in provider), so they
  are covered by `lib/api.test.ts`. Stop it all afterwards (`docker rm -f`,
  `colima stop`). Say in the PR body what was run and what was not.
- **Deploy order for API-plus-frontend changes is api first, then web-next.** A
  frontend that asks for an endpoint the API does not have yet 404s every tile.
- **New env vars** go in `api/internal/config`, `docker-compose.yml`, `.env.example`
  and the env list at the top of this file, and are called out in the PR body so they
  are set in Coolify before the deploy (`HLS_SIGNING_KEY`, 2026-10-07).
- **Stop every dev server you started before you return.** A `vite dev` left running
  from a worktree locks its folder on Windows, so the merged worktree cannot be
  removed (DAN-207, 2026-10-21: two `vite dev --port 3111` processes).
- **Screenshots stay local.** Uploading them to a GitHub branch is refused by the
  permission check. Save them to the session scratchpad named in the brief and list
  the paths in your report; Home reviews them and sends them on.
