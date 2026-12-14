# NationCam API v1: conventions

Status: agreed 2026-12-03/04 unless a line says **proposed**. Proposed lines are
defaults chosen by the implementer and can still change before the first customer
token is issued. After that, anything here is a promise.

Background: `docs/api-audit.md`. Tracking: DAN-575, DAN-584.

## Decisions made by the owner

| Topic | Decision |
| --- | --- |
| Principle | Everything the interface does is done through the API. The interface is a wrapper. The whole API is documented, and the documentation is generated from the code. |
| Spec layer | Huma v2 (`github.com/danielgtaylor/huma/v2`) on the existing chi router. Operations are registered as typed values; the OpenAPI 3.1 document, request checking and errors come from those values. |
| Resource name | **camera**, not video. `/api/v1/cameras`. The database keeps its `videos` table. |
| Tokens | **Per account.** API access is a premium feature: only an account on a plan that includes it can create tokens. |
| Anonymous access | **None in v1.** Every `/api/v1` operation needs a credential. The only exception is the spec itself. |

## What "no anonymous access" means in practice

- A caller presents either an **API token** (integrations) or a **sign-in session**
  (the web app acting for a signed-in person).
- The public website still shows public cameras to visitors who are not signed in.
  It does that through the web server, which calls the API with a first-party
  credential (the **website credential**, see Catalogue) and is rate-limited per
  visitor. Visitors' browsers never hold a token.
- This stops anonymous use of the documented API. It does not stop someone reading
  what the public website shows; rate limits are what bound that.
- **One operation takes no credential**: `POST /billing/stripe/webhook`,
  where the payment provider sends its events. The provider's signature on
  the exact body is the check, made before anything is read (see "Card
  payments"). It is the only entry in the code's `openOperations` list, and a
  test fails if another operation is open.
- The web app has moved to v1. The older unversioned JSON routes still answer
  but are deprecated and can be switched off; media keeps its unversioned
  addresses (see "The older unversioned routes").

## The groups of operations

Each is a tag in the spec and a section below.

| Group | What it is | Who calls it |
| --- | --- | --- |
| Credential | What the presented credential is | Anyone with a credential |
| Cameras, Locations, Archive | An account's own cameras, places and stills | Tokens of the account by scope; signed-in members by membership |
| Accounts, Members | The accounts a credential reaches, their members and invitations | The same; a few are sign-in only |
| Tokens | An account's API tokens | Signed-in account admins (a token can only list) |
| Webhooks | Addresses told when something changes | Tokens by scope; account admins |
| Catalogue | What the public website shows everyone | Any credential; the website uses its own |
| Staff | Review, visibility, accounts, every camera and place, who can sign in | NationCam staff, signed in |
| Content | Ads, field notes, events, audio stations, the forms inbox, streams | NationCam staff, signed in |

Around them: the AI connector (the same operations as tools), the developers
page (the same spec, rendered), and the older unversioned routes (media, which
stays, and JSON, which is deprecated).

## Shape of the API

| Topic | Rule |
| --- | --- |
| Base path | `/api/v1` (the API process serves `/v1`; the web proxy adds `/api`). |
| Spec | `GET /api/v1/openapi.json`, OpenAPI 3.1, no credential needed. |
| Bodies | JSON only. A request with a body and another content type gets 415. Bodies are size-limited. |
| Times | ISO 8601 in UTC (`2026-12-04T15:04:05Z`). Where a local time matters (archive days, weather), the UTC instant is given next to it. |
| Request id | Every response carries `X-Request-Id`. Errors repeat it in the body. |
| Ids | **proposed:** numeric ids, as today. Slugs are returned as fields and accepted as filters, not as path keys. **One exception:** the Catalogue operations take slugs in the path, because the public pages they feed are addressed by slug. |
| Names | **proposed:** `cameras` (was videos), `locations` (was sublocations), `states`, `accounts`, `members`, `invites`, `tokens`, `webhooks`. Fields are `snake_case`. |
| Media | Streams, stills, uploads and embed pages keep their current unversioned addresses. They are not JSON operations, and third parties have stored those links. |

## Errors

One envelope for every error (**proposed** shape):

```json
{
  "error": {
    "code": "not_found",
    "message": "camera 42 not found",
    "request_id": "req_5f2c…",
    "fields": [{ "field": "body.name", "message": "is required" }]
  }
}
```

- `code` is a stable machine name: `bad_request`, `unauthorized`, `forbidden`,
  `not_found`, `conflict`, `unsupported_media_type`, `validation_failed`,
  `rate_limited`, `gone`, `upstream_failed`, `unavailable`, `internal`.
- `fields` appears only for `validation_failed`.
- A 500 never carries the internal error text.
- 401 means no valid credential; 403 means a valid credential without the scope
  or the membership.

## Lists

Cursor paging on every list that can grow. Short fixed lists (states, members,
an account's tokens, capped at 25, events, alerts) answer `{ "data" }` with no
cursor.

- Request: `?limit=` (default 50, maximum 200) and `?cursor=`.
- Response: `{ "data": [...], "next_cursor": "…" }`; `next_cursor` is absent on the last page.
- A cursor is opaque. One this API did not issue answers 400.
- Order is by id, oldest first, so a page never shifts when a row is renamed.
  Catalogue and Content lists have their own orders (popular, newest first);
  there the cursor is a position in that order.

## Cameras

| Operation | Path |
| --- | --- |
| List an account's cameras | `GET /accounts/{account_id}/cameras` |
| Whether they are live | `GET /accounts/{account_id}/cameras/status` |
| One camera | `GET /cameras/{camera_id}` |
| Whether it is live | `GET /cameras/{camera_id}/status` |

- All need `read:cameras`. A token sees its whole account. A signed-in member
  sees what the membership allows (a restricted viewer only the picked cameras).
- An account or camera the caller may not see answers 404, never 403, so its
  existence is not revealed.
- A camera's `name` is the database's `title`. The streaming server's address
  and process id are never in a response; `playback.url` is the address a
  player uses.
- `location_status` (absent without a location) is where the camera's
  location is in review: an active camera is public only once its location is
  approved. `projection` is the camera's dewarp setting for a player, or
  `null`; only staff set it.
- `capture_interval_minutes` is how often the camera is photographed for the
  archive: 15, or 1 or 5 when staff set it faster on a plan that allows it. It
  is the interval the camera really gets, not the stored setting (see "Plans
  and photo retention"). The Catalogue's public camera does not carry it.
- `status` is where the camera is in its life (pending, active, paused,
  rejected, inactive). Whether it is sending video right now is the status
  operation's `state` (live, offline, paused, pending, unknown).

Changing cameras needs `write:cameras`:

| Operation | Path |
| --- | --- |
| Add a camera | `POST /accounts/{account_id}/cameras` |
| Edit name or description | `PATCH /cameras/{camera_id}` |
| Pause, resume | `POST /cameras/{camera_id}/pause`, `/resume` |
| Delete | `DELETE /cameras/{camera_id}` |

- Who may: a token of the account, an admin of it, NationCam staff. A viewer
  gets 403.
- A new camera is `pending` until NationCam reviews it. One added with a token
  is recorded against `api-token:<id>`.
- The `rtsp_url` is write-only: it goes to the streaming server and is never
  returned.
- Edits are partial (`PATCH`): a field left out is left alone. The slug does
  not change when the name does, so links keep working.
- The streaming server acts first. If it fails the answer is 502
  (`upstream_failed`) with a fixed message and nothing is changed; with none
  configured, 503.
- The per-account limits (10 cameras, 5 added in 24 hours) answer 429.
- Review, visibility, the dewarp setting and moving a camera are staff
  operations (below).
- An account's list has no filters: it is at most 10 cameras today.

## Locations

| Operation | Path | Scope |
| --- | --- | --- |
| List an account's locations | `GET /accounts/{account_id}/locations` | `read:locations` |
| One location | `GET /locations/{location_id}` | `read:locations` |
| Add a location | `POST /accounts/{account_id}/locations` | `write:locations` |
| Edit | `PATCH /locations/{location_id}` | `write:locations` |
| Delete | `DELETE /locations/{location_id}` | `write:locations` |
| The US states | `GET /states` | any credential |

- Who sees and who may write follow the camera rules. A restricted viewer sees
  only locations that hold a camera picked for them.
- A new location is `pending` until NationCam reviews it.
- `coordinates` (`lat`, `lng`) and `host` (`name`, `url`, `since`) are objects,
  absent when not set. In an edit each is replaced whole, and `null` clears it.
  This is the rule for any optional object in v1: left out means leave alone,
  `null` means clear.
- A location with cameras cannot be deleted (409).
- Review, visibility, branding, the weather-station ids and moving a location
  to another account are staff operations (below).
- `project_end_date` (`YYYY-MM-DD`, absent when not set) is the day the project
  at the location ends. An account reads it; only staff set it (see "Plans and
  photo retention").

## Catalogue

What the public website shows a visitor who is not signed in: public, approved
places and live public cameras, and the content around them. Paths start with
`/catalogue`. They answer what the unversioned public routes answer, from the
same queries, caches and visibility rule, with v1 names.

- **Any credential may call them and no scope is needed.** A token, a sign-in
  and the website credential all work. No credential is still 401.
- **Never private data.** A private or unapproved camera or place is 404 here
  and missing from every list, whoever asks. An account reads its own private
  cameras through Cameras, not here.
- **Slugs are the path keys** (the one exception to "ids, not slugs"): the
  pages these feed are addressed by slug. Ids are in every response and are
  what the filters take.
- A camera here is `PublicCamera`: the `Camera` fields a visitor may see plus
  `playback` (the `/api/hls/...` address, or the stored address for a camera
  not on our streaming server), `poster_url`, `still_url`, `view_count` and
  `projection`. No streaming-server address or process id. A place carries
  `poster_url` (the first live camera's poster) instead of the old `first_src`.

| Operation | Method and path | Notes |
| --- | --- | --- |
| `list-catalogue-states` | `GET /catalogue/states` | Every state with its camera count |
| `get-catalogue-state` | `GET /catalogue/states/{state_slug}` | |
| `list-catalogue-state-locations` | `GET /catalogue/states/{state_slug}/locations` | Public places of the state |
| `get-catalogue-location` | `GET /catalogue/locations/{location_slug}` | |
| `get-catalogue-location-weather` | `GET /catalogue/locations/{location_slug}/weather` | 404 for a place without coordinates (all four readings) |
| `get-catalogue-location-conditions` | `GET .../conditions` | Forecast, tides, river stage |
| `get-catalogue-location-lightning` | `GET .../lightning` | Never cached; 503 `unavailable` while the satellite feed is stale |
| `list-catalogue-location-alerts` | `GET .../alerts` | `{data}`; empty when the weather service does not answer |
| `list-catalogue-cameras` | `GET /catalogue/cameras` | `?state_id`, `?location_id`, `?sort=name\|popular\|newest`, paged |
| `get-catalogue-camera` | `GET /catalogue/cameras/{state_slug}/{location_slug}/{camera_slug}` | `{camera, related}`; counts one view |
| `list-catalogue-camera-frame-days` | `GET .../frames/days` | Days that have archived stills |
| `list-catalogue-camera-frames` | `GET .../frames?day=YYYY-MM-DD` | One day's stills, default today |
| `list-catalogue-posts` | `GET /catalogue/posts` | Paged; with `camera_id`, `location_id` or `state_id` the newest 3 for it |
| `get-catalogue-post` | `GET /catalogue/posts/{slug}` | Published only |
| `list-catalogue-events` | `GET /catalogue/events` | Upcoming; with `camera_id` or `location_id` the next 3 for it |
| `list-catalogue-audio-stations` | `GET /catalogue/audio-stations?camera_id=` | |
| `get-catalogue-next-ad` | `GET /catalogue/ads/next?camera_id=` | `{ad}`, or `{}` when there is none (was 204) |
| `get-catalogue-banner-ad` | `GET /catalogue/ads/banner` | Same, for a banner placement |
| `record-catalogue-ad-impression` | `POST /catalogue/ads/{ad_id}/impression` | 204; unknown ad 404 |
| `create-catalogue-submission` | `POST /catalogue/submissions` | Contact and quote forms; 16 KB, 201 |

- Lists of cameras and posts page with `limit` and `cursor` like every list;
  here the cursor is a position in the sorted list, since `popular` has no
  stable key. Treat it as opaque.
- An ad's `tracked_click_url` is the unversioned click redirect
  (`/api/ads/{id}/click`): it records the click and sends the visitor on, so
  it stays a link, not a JSON operation.
- Responses are cached for 5 minutes (today's frames 60 s) under the same key
  families the unversioned routes use, so one write flushes both.
- Left where they are, as media: stream, still, poster and frame addresses,
  the `stream-token` call, uploads and the ad click redirect.

### The website credential

- How the web app uses it: a server render calls
  `${API_URL}/v1/catalogue/...` directly; a browser that is not signed in
  calls the web server's `/_site/catalogue/...`, which forwards an explicit
  list of Catalogue operations (the GETs, `POST
  /catalogue/ads/{id}/impression` and `POST /catalogue/submissions`; anything
  else is 404) with the credential and the visitor's address, and passes back
  the status, body, `RateLimit-*`, `Retry-After` and `X-Request-Id`. The key
  is read at runtime on the web server and is never in the browser bundle.
  A new Catalogue operation the browser needs must be added to that list
  (`web-next/src/lib/v1/siteRoutes.ts`).
- One secret, `SITE_API_KEY`, set on the API and on the web server. The web
  server sends `Authorization: Bearer nc_site_<key>`. Unset, the credential
  does not exist and such a request is 401.
- It is not an account and not a person: `GET /credential` answers
  `kind: "site"` with no account, user or scopes.
- It may call **only** Catalogue operations (and `GET /credential`). Anything
  else is 403, including operations that need no scope.
- It is rate-limited **per visitor**: the web server names the visitor in
  `X-Site-Visitor` (an opaque string up to 64 characters; today the visitor's
  address) and each value has its own allowance, 1800 requests a minute
  unless `SITE_RATE_LIMIT` on the API says otherwise. Requests without the
  header share one allowance of **ten times** that (18000 a minute by
  default): they are every such render at once, so a proxy that passes no
  address header cannot throttle the whole site at one visitor's number. The header is read only with this credential;
  with a token or a sign-in it is ignored.
- **Why 1800.** One server-rendered page makes 6 to 15 catalogue calls and a
  search crawler reads about 30 pages a minute from one address. The first
  number, 300, would have served crawlers error pages.
- **Which address is the visitor.** The API reads no forwarded header itself;
  it believes `X-Site-Visitor` because only the web server holds the
  credential. So the web server must not pass on anything a visitor can make
  up, or each made-up value would get a fresh allowance. It uses `X-Real-IP`
  when the proxy in front of it set one, else the **last** hop of
  `X-Forwarded-For` (the one that proxy added), never the first
  (`visitorFromHeaders` in `web-next/src/lib/v1/siteServer.ts`). If a CDN is
  put in front of that proxy, this must read the CDN's client-address header
  instead, or everyone behind one CDN edge shares an allowance.
  With more than one of our proxies in front (production has two), set
  `SITE_PROXY_HOPS` on web-next to that number: the visitor is then the hop
  that many places from the end of `X-Forwarded-For`. Set too low, every
  visitor looks like the outer proxy and shares one allowance.
- It never reaches a browser.
- **When a catalogue call fails, the page says so.** A page's primary data
  (the camera, the location, the list the page shows) is read through
  `pageData` (`web-next/src/lib/v1/pageData.ts`): a 404 from the API is the
  not-found page; a 429 makes the page answer 429 with the API's
  `Retry-After`; a 5xx, a refused credential or an unreachable API makes it
  answer 503. Never a 404 for a page that exists, never an empty 200. The
  status is set in `web-next/src/server.ts`; the sitemap answers the same
  way. Optional data on a page (weather, conditions, lightning, alerts, ads,
  related notes and events, the popular row, the camera page's stills strip)
  is simply left out when it cannot be read.

## Staff

What only NationCam staff do. Every operation here needs the `admin` scope, which
no token can hold, so all of them are sign-in only (marked `x-session-only` in the
spec). No credential answers 401; a signed-in person who is not staff, and any
token, answers 403.

| Operation | Path |
| --- | --- |
| What is waiting for review | `GET /review-queue` |
| Approve, turn down a camera | `POST /cameras/{camera_id}/approve`, `/reject` |
| Approve, turn down a location | `POST /locations/{location_id}/approve`, `/reject` |
| Make a camera or location public or private | `PUT /cameras/{camera_id}/visibility`, `PUT /locations/{location_id}/visibility` |
| Set or clear a camera's dewarp | `PUT /cameras/{camera_id}/projection` |
| Set how often a camera is photographed | `PUT /cameras/{camera_id}/capture-interval` |
| What photographing the cameras costs, the public area's size, storage nothing points at | `GET /staff/archive/stats` |
| How much disk an account's photos take | `GET /staff/accounts/{account_id}/storage` |
| Whether the weather is being recorded, per source, and where it is failing | `GET /staff/weather/recorder` |
| Move a camera, or a location with its cameras, to an account | `PUT /cameras/{camera_id}/account`, `PUT /locations/{location_id}/account` |
| Every account | `GET /staff/accounts` |
| Create, delete an account | `POST /staff/accounts`, `DELETE /staff/accounts/{account_id}` |
| Rename an account, set its plan, photo retention and project end date | `PATCH /staff/accounts/{account_id}` |
| Turn an account's API access on or off | `PUT /accounts/{account_id}/api-access` |
| Every camera, every location | `GET /staff/cameras`, `GET /staff/locations` (`?status=`) |
| Add, edit, delete a camera | `POST /staff/cameras`, `PATCH`/`DELETE /staff/cameras/{camera_id}` |
| Add, edit, delete a location | `POST /staff/locations`, `PATCH`/`DELETE /staff/locations/{location_id}` |
| The states with what staff edit | `GET /staff/states` |
| Add, edit, delete a state | `POST /staff/states`, `PATCH`/`DELETE /staff/states/{state_id}` |
| Who can sign in | `GET /staff/users`, `GET /staff/users/stats`, `GET /staff/roles` |

- **Staff shapes.** These operations answer with the camera or location plus what
  only staff see. A camera adds `source` (where the video is read from),
  `stream_id`, `camera_visibility` and `location_visibility` (`visibility` stays
  the effective one), `capture_interval_set_minutes` (the setting;
  `capture_interval_minutes` stays the effective one) and `owner_id`. A location
  adds `about`, `branding`, `noaa_station_id`, `usgs_site_id` and `owner_id`.
  These are the only v1 responses that carry a camera's source.
- **Review.** `pending → active` on approve; `pending`, `active` or `paused →
  rejected` on reject; a location goes `pending → approved` or `rejected`,
  and one that is `approved` and `unreviewed` can be rejected too (see
  "Self-serve accounts and the review rule").
  Anything else answers 409. Approving a camera approves its still-pending
  location in the same step; a camera at a turned-down location cannot be
  approved. Turning a location down turns down its still-pending cameras with
  the same note. A reject takes an optional `{ "note" }` and stops the stream
  without removing it; if the streaming server is down the decision still stands.
  The review queue returns at most 200 of each; the staff lists with
  `status=pending` page through all of them.
- **Visibility.** A camera is private when it or its location is.
- **Dewarp.** `{ "projection": {…} }` is checked (422 with the reason) and stored
  in a fixed form; `{ "projection": null }` clears it.
- **Capture interval.** `{ "minutes": 1 | 5 | 15 }` (anything else 422) answers
  `{ camera_id, capture_interval_minutes, effective_minutes }`. Faster than 15
  is a paid setting and goes through the gate: 403 when the camera is not
  entitled to it. See "Plans and photo retention".
- **Archive stats.** `{ since, data: [{ camera_id, interval_minutes, frames,
  bytes, avg_bytes, max_bytes, avg_ms, max_ms, failed, late, unchanged,
  last_capture_at }] }`: what the capture job measured per camera since the
  server last started (in memory; a restart starts again). `late` counts
  photos skipped because they could not start within 30 seconds of their
  minute; `unchanged` counts photos identical to the camera's previous one.
  503 on a server with no capture job.
- **Moves.** The target must be an account (422). Viewers of the old account lose
  their picks of the moved cameras.
- **Accounts.** Delete answers 409 while the account still owns a location or a
  camera, and for a personal account; a personal account cannot be renamed
  either (409 only when `name` is sent; its plan can be set). A new account's
  first admin is `admin_user_id`, or the caller. The staff account shape adds
  `plan`, `photo_retention` (the effective rule), `photo_retention_override`,
  `project_end_date` and `fastest_capture_minutes`; see "Plans and photo
  retention".
- **Staff edits** reach what an account cannot change: a camera's source, media
  type, state, location and status (set directly; the stream is not started or
  stopped), and a location's editorial copy, branding, weather stations and
  `project_end_date`.
  `branding` follows the optional-object rule: replaced whole, `null` clears it.
  A branding address must be http(s) or a local `/api/uploads`, `/videos`,
  `/logos` or `/buttons` path.
- **Staff deletes go further than an account's.** A camera is removed even when
  the streaming server cannot be reached (the stream is then left behind and
  logged). Deleting a state removes every location and camera in it.
- **A location with cameras is never deleted, by staff either.**
  `DELETE /staff/locations/{location_id}` answers 409 `conflict` ("this
  location still has N camera(s); delete them or move them to another location
  first") while the location holds any camera, in any status: the same rule as
  the account's `DELETE /locations/{location_id}`. A camera whose location is
  deleted is left with none, and a camera with no location is public on its
  own status and visibility, so deleting a private, pending or turned-down
  location from under an active camera would publish it. Both deletes lock
  the location, count and delete in one transaction, so no camera can be
  added in between. The older unversioned `DELETE /sublocations/{id}` is
  unchanged.
- **Webhooks.** A staff change to something an account owns sends that account
  the existing events: `camera.updated` (review, visibility, dewarp, edit, move),
  `camera.deleted`, `location.updated`, `location.deleted`. After a move the new
  account is the one told. The event carries the ordinary camera or location,
  never the source. Deleting a state sends nothing.
- **Who can sign in** is read from the sign-in provider. 503 `unavailable` when
  that connection is not set up, 502 `upstream_failed` when the provider cannot
  be reached. The user list pages with `limit` and `cursor` like every other
  list (keep `limit` the same from page to page) and adds `total`.

## Content

What NationCam staff publish around the cameras, and the two back-office lists
that go with it. Tag "Content". Like Staff, every operation needs the `admin`
scope and is sign-in only: 401 with no credential, 403 for a signed-in person who
is not staff and for any token. The public side of the same rows is the Catalogue.

| Operation | Path |
| --- | --- |
| Every ad, with what it billed | `GET /staff/ads` |
| Create, edit, delete an ad | `POST /staff/ads`, `PATCH`/`DELETE /staff/ads/{ad_id}` |
| Every field note, drafts included | `GET /staff/posts` |
| Write, edit, delete a field note | `POST /staff/posts`, `PATCH`/`DELETE /staff/posts/{post_id}` |
| Every event, past ones included | `GET /staff/events` |
| Add, edit, delete an event | `POST /staff/events`, `PATCH`/`DELETE /staff/events/{event_id}` |
| Every audio station | `GET /staff/audio-stations` |
| Add, edit, delete an audio station | `POST /staff/audio-stations`, `PATCH`/`DELETE /staff/audio-stations/{station_id}` |
| The inbox of public forms | `GET /staff/submissions` (`?kind=a,b`) |
| Mark a submission handled | `PATCH /staff/submissions/{submission_id}` |
| The streams on the streaming server | `GET /staff/streams`, `GET /staff/streams/{stream_id}` |
| Start, remove, restart a stream | `POST /staff/streams`, `DELETE /staff/streams/{stream_id}`, `POST /staff/streams/{stream_id}/restart` |

- **Same rules as the old admin routes.** Each write is checked by the
  unversioned route's own check, so both accept and refuse the same things; a
  refusal is 422 with the old message in v1's names (`location_id`, `camera_id`).
  The same caches are dropped: `ads:*`, `posts:*`, `events:*`, `audio:*`.
- **Edits are partial** (`PATCH`). A field left out is left alone; `null` clears
  a date or a scope id. The row is checked as it will be after the change, so
  adding a second scope to an ad is refused until the first is cleared in the
  same request.
- **At most one scope.** An ad or a field note is for one state, one location
  or one camera, or none; an audio station for one state or one location, or
  none. An id that does not exist is 422.
- **Ads.** A pre-roll needs `video_url`, a banner `html_code` and a `placement`;
  fields of the other type are dropped. The list carries `impressions` and
  `clicks` and is never cached. An ad that has been shown cannot be deleted
  (409): switch it off.
- **Field notes.** New ones are drafts unless `status` is `published`.
  `published_at` is set the first time a note is published and never moved.
- **Events** belong to one location. `camera_id` is optional and must be a
  camera at that location (422 otherwise), also after an edit moves the event.
- **Lists** of ads, notes, events and stations page with `limit` and `cursor`
  in their own order (newest first; stations in picker order); the cursor is a
  position. The inbox is the newest 200 (of the given kinds) and is not paged.
- **Streams** are staff working on the streaming server by hand; adding a
  camera through Cameras makes its stream for it. 503 `unavailable` when no
  streaming server is set up, 502 `upstream_failed` when it does not answer,
  404 for an unknown stream. Starting one is limited to 10 a minute. These
  responses carry the streaming server's address (`hls_url`), which is what a
  staff-made camera's `source` is set to.
- The unversioned `/streams` still answers and still takes its `X-API-Key`
  (outside provisioning tools use it); like every unversioned JSON route it
  is now marked deprecated. The v1 stream operations take a staff sign-in
  only, so a tool with a key has no v1 replacement yet (see "Still open").

## Members and invites

| Operation | Path | Scope |
| --- | --- | --- |
| The accounts this credential reaches | `GET /accounts` | any credential |
| The plans an account can be on | `GET /plans` | any credential |
| Your own account, made if needed | `POST /accounts/personal` | sign-in only |
| A company account of your own | `POST /accounts` | sign-in only |
| List members | `GET /accounts/{account_id}/members` | `read:members` |
| Set a member's role and cameras | `PUT /accounts/{account_id}/members/{user_id}` | `write:members` |
| Remove a member | `DELETE /accounts/{account_id}/members/{user_id}` | `write:members` |
| Make an invitation | `POST /accounts/{account_id}/invites` | `write:members` |
| Accept an invitation | `POST /invites/accept` | sign-in only |

- Members are for account admins and tokens of the account; a viewer gets 403.
  Any signed-in member may remove themselves.
- An account keeps at least one admin: removing or demoting the last answers 409.
  The check and the change run in one transaction with the account locked.
- An invitation is single-use, lasts 7 days, and its token is shown once.
- Each account carries `limits` (`max_cameras`, `cameras_per_day`,
  `from_plan`): the bounds that make adding a camera answer 429. With
  `from_plan` they are the cameras the account pays for; otherwise the fixed
  10 and 5. See "Self-serve accounts and the review rule".
- Each account carries `plan` when it is on one: `{ id, name, photo_retention,
  project_end_date, fastest_capture_minutes }`, absent with no plan. It is
  read-only here; see "Plans and photo retention".
- A person's own account does not exist until they need it.
  `POST /accounts/personal` returns it, creating it the first time, with the
  caller as its admin; repeating the call changes nothing. A token gets 403
  (a token already belongs to an account). Someone who left their personal
  account gets 409, not a new one.
- Not in v1: sending the invitation by mail (planned, phase 5), and member
  names (a member is shown by user id; names live with the sign-in provider).

## Plans and photo retention

What a plan gives is one table in the API (`api/internal/plans`), served by
`GET /plans`. Nothing else decides it: the retention job, the capture job, the
account shapes and the gate below all ask the same function.

| Plan | `photo_retention` | `fastest_capture_minutes` | `weather_recording` |
| --- | --- | --- | --- |
| none, and every camera with no account | `standard` | 15 | no |
| `essential` | `project_plus_1y` | 15 | yes |
| `pro` | `3y` | 1 | yes |
| `premium` | `permanent` | 1 | yes |

| Rule | What is kept |
| --- | --- |
| `standard` | Every photo for 14 days, then the one nearest noon each day until the day is 365 days old. What every camera had before plans. |
| `project_plus_1y` | Every photo until one year after the project's end date. A photo taken after the end date is kept one year from its own day. With no end date the project is running and everything is kept. |
| `3y` | Every photo for three years. No thinning. |
| `permanent` | Every photo. |

- **Who sets it.** Staff only, with `PATCH /staff/accounts/{account_id}`. Every
  field is optional and a field left out is left alone: `name`, `plan` (`null`:
  no plan), `photo_retention` (an override in place of the plan's rule; `null`:
  follow the plan), `project_end_date` (`YYYY-MM-DD`; `null`: still running).
  At least one must be sent (422). The operation id is still `rename-account`:
  the AI connector's tool name comes from it.
- **The effective rule** is the override if set, else the plan's, else
  `standard`. The staff account shape shows it as `photo_retention` and the
  override as `photo_retention_override`.
- **The project end date** of a camera is its location's `project_end_date`
  (`PATCH /staff/locations/{location_id}`), else its account's. Only
  `project_plus_1y` reads it.
- **A shorter rule needs a yes.** A change that could delete photos the current
  rule keeps (plan removed, a downgrade, a shorter override, a first or earlier
  end date on `project_plus_1y`, on the account or on a location) answers 422
  with field `body.confirm_shorter_retention` unless the body carries
  `"confirm_shorter_retention": true`. Retention runs hourly and deletes for
  good; there is no grace period. The check errs towards asking.
- **What a customer sees.** `plan` on each account in `GET /accounts`, and
  `project_end_date` on a location. Both read-only.
- **Not here.** `GET /credential` names a token's account only by `account_id`;
  it has no account object, so the plan is read from `GET /accounts`. A plan
  does not switch `api_access` on. Changing a plan sends no webhook.

### Weather recording

`weather_recording` on a plan (DAN-587) says the weather at the plan's
locations is recorded: every 15 minutes, a weather model's value for the site
(only on a server with a commercial Open-Meteo key), a measurement from the
nearest National Weather Service station, satellite-detected lightning, and
the NWS alerts in force, each stored with its source and kept for good. It is
part of every plan and of nothing else: a camera with no account, an account
with no plan, and an account whose service is off (frozen, ended, never paid)
are not recorded. Like every other answer about a plan it comes from
`plans.Resolve`.

`list-account-site-conditions` (see "Site conditions") returns the latest
stored reading of each location; conditions on a frame, a location's
observations and weather days are under "Site conditions".
Two operations here are for staff. The first is `get-weather-recorder`, `GET
/staff/weather/recorder` (admin, sign-in only). It answers `enabled`,
`sources`, `open_meteo_commercial_key`, `last_tick_at`, `sites_recorded`,
`cameras_recorded`, `per_source` (`ok`, `failed`, `last_ok_at`, `paused_until`,
counted since `started_at`), `open_meteo_call_units_today`, `gaps` (locations
with failed samples in the last 24 hours) and `locations_without_coordinates`.
503 `unavailable` on a server with no recorder; 200 with `enabled: false` when
it is switched off. A sample that could not be taken is stored as a gap with a
fixed reason, never an upstream's text.

The second is `backfill-location-weather`, `POST
/staff/locations/{location_id}/weather/backfill` `{from, to}` (admin,
sign-in only): fetch after the fact what the recorder missed at a recorded
location, from a National Weather Service station's history (the last 7
days, `backfill:nws:{station}`) and the weather model's past 15-minute steps
(the last 92 days, `backfill:open-meteo`, only with a commercial Open-Meteo
key). Only steps with no good sample are asked for and written, only for
times the location was recorded, never before its first. It answers
`{location_id, rows_written, requests, days_recomputed, sources: [{source,
missing, rows_written, note?}]}`; a second call for the same span writes
nothing. Filled-in rows carry `backfilled: true` and a `backfill:` source,
never replace a recorded row and are never a frame's `primary`. 422 when
`to` is not after `from`, `from` is more than 92 days ago or `to` is in the
future; 404 unknown location; 409 the location is not recorded now; 429
past 10 fills an hour; 503 while a fill of the same location runs (a fill
of another location does not block it), while the live recorder has a source
paused after a rate limit, or on a server that cannot fill. The same fill
runs for every recorded location after the server starts, and again after
each recorder pass until it has finished; with several servers one of them
does it. A fill never costs a live reading: it has its own pause per upstream
(a 429 to a fill pauses only further fill requests), at most one request in
flight per upstream, and none while a live pass runs. A filled-in row takes
the account of the recorded row nearest it at the location (the owner then),
else today's owner. Lightning is never filled.

### The gate for paid settings

One check stands in front of every setting a plan pays for. It asks what the
**camera** is entitled to, not who is calling, so staff are refused like anyone
else: they are the ones who would otherwise switch a paid feature on for a
free camera by mistake.

- It answers **403 `forbidden`**, with the reason in `message`:
  - the camera has no account (a camera NationCam runs itself, public or
    private): `camera 42 is not on a paid plan: it has no account`;
  - its account has no plan: `camera 42 is not on a paid plan: its account
    has no plan`;
  - the plan does not go that far: `the Essential plan captures every 15
    minutes at most`.
- It runs after the caller was allowed to see the camera (a camera the caller
  may not see is still 404), so the refusal reveals nothing.
- Today one operation goes through it: the capture interval, for anything
  faster than 15 minutes. Later paid operations use the same check and the
  same 403. Reading frames is not gated: an account with no plan reads its
  archive as before.

### Capture interval

- Every camera is photographed every 15 minutes. Staff can set a camera to 5
  or 1 with `PUT /cameras/{camera_id}/capture-interval`; the plan's
  `fastest_capture_minutes` says how fast it may go, and the gate refuses the
  rest. Setting 15 is always allowed.
- **The setting and what the camera gets are two things.** The camera is
  photographed at the slower of its setting and its plan's fastest. If an
  account loses its plan, or the camera moves to an account without one, the
  setting is kept as it is and the camera goes back to every 15 minutes; when
  a plan that allows it returns, so does the setting. The operation's answer
  shows both (`capture_interval_minutes` is the setting there,
  `effective_minutes` what the camera gets); everywhere else
  `capture_interval_minutes` on a camera is what it gets.
- Photos are filed by the minute (`HHMM.jpg`): a 5-minute camera's are on
  :00, :05, …. A day's frame list is one array, up to 1,440 entries; it is not
  paged.
- A photo that cannot be started within 30 seconds of its minute is skipped,
  not taken late (`late` in the archive stats). Cameras at 15 minutes are
  never skipped this way.
- The change sends `camera.updated` to the account's webhooks.

### Storage area and disk use

- Every camera that belongs to an account has its archived photos in that
  account's own storage area on the archive volume; a camera with no account
  keeps its photos in the public area. Which one is not visible in the API:
  **frame addresses name the camera only** and do not change when the photos
  change area. `/api/snapshots/{camera_id}/…`,
  `/cameras/{camera_id}/frames/…` and the catalogue frame lists answer the
  same for the same frames either way.
- The area follows the **account, not the plan**. Setting or clearing a plan
  moves nothing; it only changes how long that area's photos are kept. The
  public area always gets `standard`.
- `PUT /cameras/{camera_id}/account` and `PUT /locations/{location_id}/account`
  move the cameras' photos to the new account's area in the same step, from
  the old account's area or the public area. From then on the new account's
  rule applies to them. A photo is never deleted or replaced by a move: where
  the new area already has a photo for the same minute, that one is served
  and the old one stays where it was.
- When an account or a camera is deleted, its photos stay on disk in the
  account's area and are no longer served. They are listed as `orphans` in
  `GET /staff/archive/stats` and are removed by hand, never automatically.
  While the account exists its rule still applies to them; a deleted
  account's area is kept whole.
- `GET /staff/accounts/{account_id}/storage` (staff, sign-in only): `{
  measured_at, bytes, frames, thumb_bytes, cameras: [{ camera_id, bytes,
  frames, oldest_day, newest_day }] }`. `bytes` is the photos themselves;
  `thumb_bytes` the smaller copies made of them, on top. The archive is
  measured once a day at 03:00 on its clock and a few minutes after the
  server starts, so the figures are up to a day old. An account with no
  photos answers zeros; **404** for an unknown account; **503 `unavailable`**
  until the first measurement exists.
- `GET /staff/archive/stats` carries, from the same measurement,
  `usage_measured_at`, `public_area: { bytes, frames, thumb_bytes }` (both
  absent before the first measurement) and `orphans: [{ path, account_id,
  camera_id?, reason, bytes, frames, thumb_bytes }]` with `reason`
  `account_deleted` or `camera_not_in_account`.
- Customers do not see their storage figure yet.

## Billing state

An account has a billing state, and one function in the API
(`plans.Resolve`, `api/internal/plans/service.go`) says what that state gives.
Every operation that depends on it asks that function; none reads the columns
itself.

| `state` | Meaning | Private cameras |
| --- | --- | --- |
| `exempt` | Not billed here. Every account that existed before billing. | on |
| `active` | Paid up. | on |
| `past_due` | A payment is overdue; everything works until `grace_ends_at` (14 days). | on |
| `frozen` | Unpaid past the grace, or frozen by staff. Every photo is kept until `hold_ends_at` (90 days). | off |
| `ended` | The hold ran out. Photos follow the standard rule from here. | off |
| `unpaid` | Signed up, never paid. | off |

The state shown is the one **in effect**: a `past_due` account reads `frozen`
from the moment its grace runs out, and a staff override reads as `active` or
`frozen` while it lasts. The stored value is `status` on the full shapes.

- **What "off" means.** For a private camera of the account (its own
  visibility or its location's), `get-camera-still`, `get-camera-frame`,
  `list-camera-frames` and `list-camera-frame-days` answer **403** to a member
  and to the account's tokens, with a message that says why. The camera itself
  still reads, with `"service": "frozen"` and an **empty `playback.url`**:
  the address is withheld while the camera is frozen, because a private
  camera whose source is outside NationCam's streaming server plays from that
  address with no token. `service` is `on` otherwise. A public camera of the
  same account is not affected anywhere. Staff are never refused, and read the
  address as `source` on the staff camera shape.
- **Writes while off.** `create-account-location`, `create-account-camera`
  and `resume-camera` on a private camera answer 403. Reading, editing,
  pausing, deleting and member management keep working. Staff are not refused,
  except on an `unpaid` account, where nobody adds a location or camera (see
  "Self-serve accounts and the review rule").
- **Paid settings.** An account whose state is not `exempt`, `active` or
  `past_due` in grace has no plan in effect: the gate for paid settings
  refuses, and `capture_interval_minutes` reads 15. The staff account shape
  shows `photo_retention` as `hold` while frozen.
- **Who sees what, in every shape.** Every member of an account, and a token
  of it, sees the **state and the two dates**: `grace_ends_at` (when a
  past-due account's private cameras stop) and `hold_ends_at` (until when a
  frozen account's photos are all kept). They need to know when their cameras
  stop. Each date is present only while it applies: `grace_ends_at` while the
  state is `past_due`, `hold_ends_at` while the account is frozen by its own
  status; neither under a staff override. Only the account's **admins and
  NationCam staff** see who bills it, the seats, the paid period, the stored
  status, the freeze date and the override; only staff see the override's
  note and any provider id. `Account.billing`, `get-account-billing` and its
  `message` all follow this one rule (`memberDates` in `apiv1/billing.go`).
- **`Account.billing`** on every account in `GET /accounts`:
  `{ state, grace_ends_at?, hold_ends_at? }`. Always present; an exempt
  account's is `{"state":"exempt"}`.
- **`GET /accounts/{account_id}/billing`** (`get-account-billing`, sign-in
  only; a token reads the same state and dates from `Account.billing`). Any
  member gets `state`, `plan`, `message`, `grace_ends_at` and `hold_ends_at`
  (as above), `can_checkout` and `can_manage` (false for a viewer and whenever
  card payment is off; see "Card payments"). An admin of the account and staff also get `status`, `source`,
  `camera_seats`, `cameras_used`, `paid_through`, `frozen_at`,
  `cancel_at_period_end` and `override` (`{ mode, until? }`, never the note),
  and the two dates as stored (an ended account keeps the dates of its
  freeze). No provider id is in this shape.
- **Staff** (all `staffOp`, tag Billing):
  - `GET /staff/accounts/{account_id}/billing` (`get-staff-account-billing`):
    the full shape plus `account_id`, the override's `note`, the provider ids
    and `streams_stopped_at`.
  - `PATCH /staff/accounts/{account_id}/billing` (`update-account-billing`).
    Every field is optional and a field left out is left alone; at least one
    must be sent (422). `source` (`invoice` or `null`), `status`,
    `camera_seats` (1–500 or `null`), `paid_through`, `grace_ends_at`,
    `hold_ends_at` (RFC 3339 or `null`), `confirm_end_hold` (boolean),
    `override` (`{ mode: active|frozen|null, until?, note? }`),
    `always_review` (boolean; see "Self-serve accounts and the review
    rule"). The answer carries `always_review` and, while it applies,
    `over_seats`.
    - Moving to `past_due` without a date sets grace to now + 14 days; to
      `frozen`, hold to now + 90 days and `frozen_at` to now.
    - **No single call brings deletion nearer.** A `grace_ends_at` or
      `hold_ends_at` that is given must be in the future. `status: "ended"`
      cannot be set (422 on `body.status`): an account ends only when its
      hold runs out, and only the hourly job writes it. A new freeze cannot
      start with less than 90 days of hold. `status: "unpaid"` is refused
      (422) for an account that has a plan, a camera or a location.
    - **Ending a hold sooner** takes two calls and a day: on an account that
      is already `frozen`, `confirm_end_hold: true` with an earlier
      `hold_ends_at` (never less than 24 hours from now), or with
      `status: "ended"` (24 hours from now). The account stays `frozen`; the
      job ends it when the date comes. Sending a later `hold_ends_at`, with
      no key, undoes it. Moving a hold later never needs the key.
    - **Time held active does not count.** When an `active` override ends,
      by `mode: null`, by a `frozen` override replacing it, or by its `until`
      passing (the hourly job then clears it and writes `override.ended`),
      a `past_due` account's grace restarts in full (14 days from that
      moment) and a `frozen` account's hold restarts in full (90 days), never
      to an earlier date than it had. The job does not move an account while
      an `active` override is on it. A `frozen` override restarts nothing.
    - **Recording a payment**: a `paid_through` in the future on a
      `past_due`, `frozen` or `ended` invoice account makes it `active` at
      once and clears the grace and hold dates.
    - What the table would refuse is a 422 naming the field: a billed status
      with no source (`body.source`), `past_due` with grace cleared
      (`body.grace_ends_at`), `frozen` with hold cleared
      (`body.hold_ends_at`), a grace or hold date on a state that has none, an
      `active` status with a `paid_through` already past (`body.paid_through`),
      an override `until` that is not in the future, `until` or `note` with no
      override, and the refusals above (`body.status`, `body.grace_ends_at`,
      `body.hold_ends_at`, `body.confirm_end_hold`).
    - An account billed by card (`source` `stripe`) has its source and status
      set by the payment provider: changing either is 409. Its override can
      always be set.
    - Each change writes one row to the ledger with the staff user as `actor`:
      `state.changed` (with `from_status` and `to_status`), `override.set`,
      or `billing.updated` for an edit that changes neither (a shortened hold
      carries `"confirm_end_hold": true` in its detail).
    - After the change: the account's private streams are stopped, or the
      ones a freeze had stopped are started, to match (best effort; never
      fails the request), the
      `account.billing_changed` event is sent, and the catalogue caches are
      flushed when private service went on or off.
  - `GET /staff/accounts/{account_id}/billing/events`
    (`list-account-billing-events`): the ledger, newest first, cursor paged.
  - `list-all-accounts` takes `billing_state=` (the state in effect) and
    `over_seats=true`, and each row carries `billing_state`,
    `billing_source`, `camera_seats`, `paid_through`, `grace_ends_at`,
    `hold_ends_at`, `over_seats`, `seat_cameras`, `over_seats_since` and
    `always_review`.
- **Seats.** `camera_seats` is the number of **private cameras in service**
  an account pays for: private itself or through its location, `active` or
  `paused`. Public cameras never count. (The limit on *adding*,
  `limits.max_cameras`, counts every camera, as before.) It applies to a
  company account with seats recorded whose stored status is `active` or
  `past_due`. An account with more is **over its seats**:
  - `create-account-camera` answers 429 and `resume-camera` of a private
    camera 403, both with `"You are paying for N cameras and have M. Remove
    cameras or add seats."` Staff are refused the same. Pausing, editing and
    deleting still work, and a public camera still resumes.
  - `get-account-billing` (account admins) and the staff billing carry
    `over_seats: { seats, cameras, message, since?, stops_at? }` and the
    sentence is added to `message`; `Account.billing.over_seats` on
    `GET /accounts` carries `{ seats, cameras, message }` for the account's
    admins. Absent when within its seats and for a viewer.
  - `since` is when the hourly job first saw the account over; `stops_at` is
    14 days later. After that the newest private cameras beyond the seat
    count are stopped (their streams go offline; no status changes and
    `service` stays `on`, since the account is in service) and start again
    by themselves when seats cover them. Nothing is ever
    deleted. The ledger gets `seats.over` (`camera_seats`, `cameras`,
    `stops_at`), `seats.within` and `notice.over_seats` rows.
- **Streams.** `StaffBilling.streams_stopped_at` is the earliest time a
  freeze stopped one of the account's cameras that is still held stopped
  (absent when none is). The mark is kept per camera: `move-camera`,
  `move-location`, `set-camera-visibility` and `set-location-visibility`
  start a camera a freeze had stopped when it is now in service.
  - **`create-account`** (`POST /staff/accounts`, tag Staff) sets up a
    customer NationCam sold to in one call. Besides `name` and
    `admin_user_id` it takes three optional parts, each on its own or
    together:
    - `plan` (`essential` | `pro` | `premium`): the account starts on it.
    - `billing: { source: "invoice", camera_seats?, paid_through? }`: the
      account starts `active`, billed by invoice. It is written by the same
      code as `update-account-billing` applied to a new (`exempt`) account,
      so the columns and the one ledger row (`state.changed`,
      `exempt` → `active`, the staff user as `actor`) are the same. No
      `paid_through` means open-ended.
    - `invite: { role, all_cameras? }`: an invitation is made for the
      customer's first person and the account starts with **no member** (the
      caller is not added; staff do not appear in a customer's member list).
      The answer then carries `invite_token` and `invite_expires_at`; the
      token is in that response only (stored hashed, 7 days, single use, as
      `create-account-invite`). Accepting it (`accept-invite`) makes the
      first member with the invite's role.
    - Everything is one transaction. 422 naming the field:
      `body.admin_user_id` together with `invite`; `body.invite.camera_ids`
      (a new account has no cameras) and `body.invite.all_cameras` false for
      an admin; `body.billing.paid_through` not in the future;
      `body.billing.source` other than `invoice`; `body.plan` unknown.
    - With none of the three the operation does exactly what it did before:
      one admin member (`admin_user_id` or the caller), no plan, `exempt`,
      no ledger row, and an answer without the two invite fields.
- **The webhook event** `account.billing_changed` carries
  `{ state, plan?, camera_seats? }`, the state being the one in effect. It is
  sent by the staff operation when the state or the stored status changed,
  and by the hourly job that moves invoice accounts by date.
- Card payments, checkout and the customer portal are "Card payments"
  below. `GET /credential` still names a token's account only by `account_id`.

## Card payments

Card payment is optional server configuration and **ships switched off**.
`GET /billing/config` says which: build a client so that everything about
paying is hidden unless `self_serve` is true.

- **`GET /billing/config`** (`get-billing-config`, tags Billing and
  Catalogue, any credential including the website's): `{ self_serve,
  provider?, currency, grace_days, hold_days }`. `self_serve` is true only
  when a payment provider is configured **and** its prices were checked
  against the plan table at boot. `provider` (`stripe`) is present whenever
  one is configured.
- **`monthly_cents`** on each `list-plans` row: US cents for one camera for
  one month. A subscription is plan × cameras.
- **`POST /accounts/{account_id}/billing/checkout`**
  (`start-account-checkout`, sign-in only, an admin of the account).
  `{ plan: essential|pro|premium, cameras: 1..100 }` → `{ url }`, the payment
  provider's page; send the browser there. The body takes no address: the
  customer comes back to `{BILLING_RETURN_ORIGIN}/dashboard/billing/{id}`
  with `?checkout=done` or `?checkout=cancelled`, built by the server. 409
  when the account does not pay by card here (personal; billed by invoice;
  exempt, arranged with NationCam), **while a checkout page started in the
  last 30 minutes is still open**, and **while the customer has any
  subscription that is not over** (`incomplete`, `trialing`, `active`,
  `past_due`, `unpaid`, `paused`), on the first call as on any other. Only a
  `canceled` or `incomplete_expired` one leaves the way open. 422 for an unknown
  plan or a camera count out of range. 429 past 10 checkouts a day for one
  account. 502 when the provider fails. 503 when `self_serve` is false.
- **`POST /accounts/{account_id}/billing/portal`**
  (`open-account-billing-portal`, sign-in only, an account admin or staff) →
  `{ url }`: the provider's own page for the card, invoices, plan, camera
  count and cancelling. 409 when the account has no customer at the provider.
- **`POST /accounts/{account_id}/billing/sync`** (`sync-account-billing`,
  sign-in only, an account admin or staff) → the same body as
  `get-account-billing`, after asking the provider where the subscription
  stands now. Call it once when the customer returns from checkout, then
  read `get-account-billing` until `state` is `active`. 429 past 6 a minute
  for one account.
- **`can_checkout` / `can_manage`** on `get-account-billing` say which of the
  two a caller may do right now; show a button only for a true one.
- **`POST /billing/stripe/webhook`** (`receive-stripe-webhook`). For the
  payment provider only, and the one operation with no credential. The
  request must carry the provider's signature of its exact body
  (`Stripe-Signature`: `t=<unix>,v1=<hex HMAC-SHA256 of "t.body">`, any `v1`
  may match, at most 5 minutes old). 200 `{ "received": true }`: dealt with,
  including a repeat and an event about a customer no account has. 400: no
  signature, a wrong or stale one, or a body that is not an event; the answer
  never repeats anything that was sent. 413: over 1 MB. 429: over 600 signed
  events a minute. 500: could not be applied (not recorded, so the provider
  sends it again). 503: not set up. The spec marks it `x-session-only`, the
  AI connector never offers it, and the website's `/_site` forwarder never
  passes it.
- **What an event does.** It only names a customer. The account is the one
  whose customer that is, and a customer is put on an account **only** by
  `start-account-checkout`: nothing in an event ever binds or moves one. An
  event about a customer no account has is recorded and changes nothing,
  whatever account it names; a completed checkout naming another account
  than its customer's is recorded on that account with the flag
  `account_reference_mismatch` and changes nothing. The server then reads
  that customer's subscriptions from the provider and applies where the one
  the account **follows** stands now, so a late, repeated or out-of-order
  event has the same effect as any other. Each event id is recorded and
  acted on once.

  The account follows the subscription it is recorded on until that one is
  over; then the newest live one (`active`, `trialing`, `past_due`,
  `unpaid`) on a price that is one of the three plans'; then none. One whose
  first payment never went through (`incomplete`, `incomplete_expired`) is
  never followed and never hides another.

  | Followed subscription | Account before | Account after |
  | --- | --- | --- |
  | `active`, `trialing` | `unpaid`, or billed by card | `active`; plan, `camera_seats`, `paid_through` follow |
  | `past_due`, `unpaid` | `active` | `past_due`, `grace_ends_at` = now + 14 days |
  | `past_due`, `unpaid` | anything else | unchanged (a running grace is never moved) |
  | none live (`canceled`, `paused`, never completed, on a price that is not a plan's, or no subscription) | `active` or `past_due`, by card | `frozen`, `hold_ends_at` = now + 90 days |
  | none live | anything else | unchanged |
  | a status the server does not know | any | unchanged, flagged |

  A subscription on a price that is not one of the plans' never puts an
  account in service (flag `price_not_in_map`).

  An event never puts an account into `ended` (only the hourly job does,
  when a hold runs out), never moves an account billed by invoice, an
  `exempt` one or a
  personal account, and never takes service from an account staff are
  holding `active`. Going back to `active` from `past_due`, `frozen` or
  `ended` restarts the private streams a freeze stopped.
- **A downgrade keeps the photos.** Moving to a plan with a shorter photo
  rule pins the old rule on the account (`photo_retention`); only staff
  shorten it, with `confirm_shorter_retention`.
- **The ledger** (`list-account-billing-events`) gains provider `stripe`
  rows: `kind` is the provider's event type, or `checkout.started` and
  `subscription.synced` for the two things the API does itself. `detail`
  holds `customer`, `subscription`, `subscription_status`, `price`, `plan`,
  `quantity`, `monthly_cents`, `cancel_at_period_end`, the dates set and
  `flags` (`price_not_in_map`, `retention_kept`, `plan_not_applied`,
  `quantity_capped`, `not_billed_by_card`, `customer_mismatch`,
  `account_reference_mismatch`, `overdue_before_first_payment`,
  `unknown_subscription_status`). Never a
  card, an address, an email or a payload.
- **`account.billing_changed`** is sent for these moves as for any other.

## Self-serve accounts and the review rule

- **`POST /accounts`** (`create-company-account`, tag Accounts, sign-in only:
  a token gets 403). `{ name }` (1 to 120 characters after trimming) → 201
  with the account as `GET /accounts` lists it, the caller its `admin`.
  429 when the caller already has 3 company accounts they made that are not
  on a plan, or has made 3 in the last 24 hours; staff are not bound. The
  count and the insert happen under a lock on the person, so calls made at
  the same moment cannot pass the limit together.
  One switch in the server (card payment configured and its prices
  verified, `self_serve` in `get-billing-config`; off as shipped) decides how
  it starts: off, `exempt` with no plan, exactly like an account staff make;
  on, `unpaid`.
- **An unpaid account holds people and invitations only.**
  `create-account-location` and `create-account-camera` answer 403 with
  "choose a plan first: ..." for everyone, staff included, and nothing is
  started on the streaming server. `create-account-invite` answers 429 past
  20 invitations waiting on an unpaid account. A frozen or ended account is
  refused additions with its own message (staff may still add).
- **`visibility` on `create-account-location`** (`public` | `private`,
  optional). Left out, the account's default applies: `private` on a paying
  account, `public` anywhere else. `private` on an account that is not paying
  is 403. No other member operation takes or changes `visibility`.
- **The review rule.** On a paying account (on a plan, and in service) a
  private location is `approved` at once, and a camera added to a private,
  approved location is `active` at once and private itself: no review, and
  only the account's people can see it. Anything public is `pending` until
  staff approve it, on every account. A personal account is never paying.
- **`confirm_unreviewed`** on `set-camera-visibility` and
  `set-location-visibility` (staff). A row that went live without review
  carries `unreviewed: true` in the staff shapes; making it public is the
  review, and is refused with 422 (`fields: [{field:
  "body.confirm_unreviewed"}]`) unless `confirm_unreviewed: true` is sent.
  The confirmed call clears `unreviewed`. A location and its cameras are
  confirmed one by one. `GET /staff/cameras?unreviewed=true` lists them.
- **Limits.** `limits` on an account is `{ max_cameras, cameras_per_day,
  from_plan }`. With `from_plan` true, `max_cameras` is the number of cameras
  the account pays for and `cameras_per_day` is `max(5, max_cameras)`;
  otherwise they are the fixed 10 and 5. Past either,
  `create-account-camera` answers 429 before a stream is created. The row is
  written under a lock on the account after counting again, so parallel
  calls cannot pass a limit together: the one that lost gets the 429 and its
  stream is removed.
- **Rejecting something unreviewed sticks.**
  - `reject-camera` on a camera that is `unreviewed` also records, on its
    account, that this camera address was turned down (the address without
    its credentials). `reject-location` accepts a location that is
    `approved` and `unreviewed`: it is rejected with the cameras in it that
    are pending or `unreviewed` (their streams stopped, reviewed cameras
    left alone), and the location's name and those cameras' addresses are
    recorded the same way. A reviewed, approved location still answers 409.
  - When the account adds a camera at a recorded address, or a location
    with a recorded name, that would have gone live with no review, it is
    stored `pending` instead. The member sees an ordinary pending row; the
    staff shapes (`list-all-cameras`, `list-all-locations`, the review
    queue) carry `review_reason`, for example "a camera at this address was
    turned down on this account on 3 March 2027: not a job site". Approving
    it is the review.
  - `always_review` on an account (staff, `update-account-billing`): while
    true, everything the account adds is stored `pending` with a
    `review_reason`, whatever it pays for. What it already has is unchanged.
- **Where the rule lives.** `plans.Creating` in
  `api/internal/plans/creation.go`; the seat rule in `plans/seats.go`; the
  locked camera insert and the block lookup in `billing/create.go` and
  `billing/account.go` (`AddCamera`, `Reviewed`). The unversioned `/me` create routes ask
  the same function, so they refuse and store exactly as `/v1` does.

## Archive

| Operation | Path | Scope |
| --- | --- | --- |
| Days that have frames | `GET /cameras/{camera_id}/frames/days` | `read:archive` |
| Frames of one day | `GET /cameras/{camera_id}/frames?day=[&include=conditions]` | `read:archive` |
| One frame (JPEG) | `GET /cameras/{camera_id}/frames/{day}/{file}` | `read:archive` |
| One frame's conditions | `GET /cameras/{camera_id}/frames/{day}/{file}/conditions` | `read:archive` |
| The latest still (JPEG) | `GET /cameras/{camera_id}/still.jpg` | `read:archive` |

- The two JPEG operations are the only v1 operations that do not answer in JSON.
  Use the `url` a frame carries; do not build the address.

### Conditions on frames

What the weather recorder stored for the place and the time a photo was
taken (DAN-577 step 3; see "Weather recording" for what is stored and what
each source may be called). Nothing is stored with a photo: the link is made
by time when the frame is read.

- **Two ways to ask.** `list-camera-frames` with `include=conditions` adds
  two fields to every frame and one table to the list (below);
  `get-camera-frame-conditions` answers one frame (`taken_at`, `local_time`,
  `url` and the two fields, written out in full; 404 `frame not found` for a
  frame the archive does not hold). Without `include` the frame list is byte
  for byte what it was before the fields existed: none of them is present.
  The catalogue's frame lists never carry them.
- **Who may read** is who may read the frame: the same checks, in the same
  order, as the JPEG. Not allowed to see the camera: 404 `camera not found`.
  A private camera of an account that is not in service: 403, staff excepted.
- **The fields.**

  ```
  conditions: {
    location_id,                       // where the camera stood then
    primary: Reading | null,           // the reading to show
    readings: [Reading],               // every source's, best first
    lightning: { status, nearest_mi?, strikes_10mi, strikes_30mi,
                 observed_at, offset_seconds, source } | null,
    alerts: [{ event, severity }],     // NWS alerts in force, most severe first
    unavailable: [{ source, observed_at, offset_seconds, reason }]
  } | null
  conditions_note: string              // absent when there is nothing to say

  Reading = { source, kind, observed_at, offset_seconds, backfilled,
              distance_mi?, temp_f?, feels_f?, humidity_pct?, wind_mph?,
              gust_mph?, wind_dir_deg?, precip_in?, precip_rate_in_hr?,
              visibility_mi?, weather_code?, condition? }
  ```

  Imperial units. A value the source did not give is absent, never zero.
- **The list sends each stored value once.** A day of a 1-minute camera has
  1,440 frames and about a hundred distinct samples, so written out on every
  frame the same readings made the list about 2 MB. With
  `include=conditions` the list has a top-level `conditions` table, and each
  frame's `conditions` refers into it by index, keeping its own offsets:

  ```
  { day, timezone,
    data: [{ taken_at, local_time, url,
             conditions: { location_id,
                           primary: { reading, offset_seconds } | null,
                           readings: [{ reading, offset_seconds }],
                           lightning: { lightning, offset_seconds } | null,
                           alerts: [index],
                           unavailable: [{ unavailable, offset_seconds }] } | null,
             conditions_note? }],
    conditions: { readings: [Reading without offset_seconds],
                  lightning: [{ status, nearest_mi?, strikes_10mi, strikes_30mi,
                                observed_at, source }],
                  unavailable: [{ source, observed_at, reason }],
                  alerts: [{ event, severity }] } }
  ```

  `primary.reading` and `readings[].reading` index `conditions.readings`, and
  so on; putting each referenced entry back with the frame's
  `offset_seconds` gives exactly what `get-camera-frame-conditions` answers
  for that frame. A 1,440-frame day with two weather sources, lightning and
  an alert is under 600 KB (`TestFrameConditionsDayOfMinutes`).
- **"At the time of the photo"** means, per source, the latest sample at or
  before the photo and no more than 20 minutes before it (75 minutes for an
  NWS station). `observed_at` is the sample's own time and `offset_seconds`
  how long before the photo that was; it is never negative. Nothing is
  interpolated, and a sample from after the photo is never used.
- **Honest labels.** `kind: model` (`open-meteo`) is a weather model's value
  for the location's coordinates, not a measurement. `kind: observed` from
  `nws:{station}` was measured at a station `distance_mi` away. `lightning`
  is satellite detection (NOAA GOES), informational only, not a safety
  system; `null` means unknown, never clear. A client that shows these keeps
  the labels, and shows "Weather data by Open-Meteo.com" with an Open-Meteo
  reading.
- **`primary`** is the reading of the best source that had one recorded at
  the time: a station on the site, then the model for the site, then the
  nearest NWS station. A reading with `backfilled: true` was fetched after
  the fact; it is in `readings`, last, and is never `primary`.
- **`unavailable`** lists sources that were asked at the time and did not
  answer, with a fixed `reason` (`timeout`, `upstream 5xx`, `rate limited`,
  `feed stale`, `station silent`, `upstream error`, `bad response`). Such a
  source has no value anywhere in the response. This field is an addition to
  the phase design, which had no place for a gap row.
- **`conditions: null`** always comes with `conditions_note`, one of:
  `weather was not being recorded yet`, `weather was not being recorded at
  this time`, `weather is not recorded for this camera's account`, `location
  has no coordinates`, `camera has no location`. Conditions in which every
  source was unavailable are an object with `primary: null` and the note
  `weather service unavailable at this time`. Weather is only recorded for
  cameras of an account on a plan, and only from when it was; a camera that
  was never recorded has no conditions whatever is stored for its location.
- **A moved camera** keeps the conditions of where it stood: `location_id`
  is the location at the time of the photo, which may not be the camera's
  location now. A photo older than the camera's first recorded stay has
  `conditions: null` and `weather was not being recorded yet`; it is never
  given the weather of where the camera stands now.
- **Clock changes.** Frame names are wall-clock times in America/Chicago. In
  the hour the clock is set back each name happens twice and the file can
  hold either pass's photo (the capture replaces the first with the second).
  `taken_at` is the moment the file's modification time is nearer to (the
  later one when it is not known), and the conditions are linked to that
  same moment, so the two always agree. Every other frame's `taken_at` is
  what it always was.
- **Cost.** A whole day is linked from three reads however many frames it
  has; `get-camera-frame-conditions` is `Cache-Control: private, no-store`.

## Site conditions

What the weather is doing at a location the caller may see through an
account, a private location included (DAN-588). The catalogue has the same
readings for public locations by slug; these are by numeric id, for members
and tokens.

| Operation | Path | Scope |
| --- | --- | --- |
| `get-location-weather` | `GET /locations/{location_id}/weather` | `read:weather` |
| `get-location-conditions` | `GET /locations/{location_id}/conditions` | `read:weather` |
| `get-location-lightning` | `GET /locations/{location_id}/lightning` | `read:weather` |
| `list-location-lightning-strikes` | `GET /locations/{location_id}/lightning/strikes` | `read:weather` |
| `list-location-alerts` | `GET /locations/{location_id}/alerts` | `read:weather` |
| `list-account-site-conditions` | `GET /accounts/{account_id}/site-conditions` | `read:weather` |
| `list-location-observations` | `GET /locations/{location_id}/observations?from=&to=&source=&limit=&cursor=` | `read:weather` |
| `list-location-alert-history` | `GET /locations/{location_id}/alerts/history?from=&to=&limit=&cursor=` | `read:weather` |
| `list-location-weather-days` | `GET /locations/{location_id}/weather-days?from=&to=` | `read:weather` |
| `get-account-weather-day-rules` | `GET /accounts/{account_id}/weather-day-rules` | `read:weather` |
| `set-account-weather-day-rules` | `PUT /accounts/{account_id}/weather-day-rules` | `read:weather` + `write:locations`, account admin |

- **Who may read.** The same rule as every other location operation: members
  of the location's account (a restricted viewer only where one of their
  picked cameras stands), a token of that account, and staff. Anyone else, and
  an id that does not exist, gets the one 404 `location not found`. The
  account list answers 404 `account not found` the same way (for staff too,
  when there is no such account) and lists only the locations the caller may
  see.
- **A camera at someone else's location.** A camera can stand at a location
  that belongs to another account or to none. A caller who may view such a
  camera (a token of the camera's account, or a member of it who may view
  that camera) reads the five location operations for that location while it
  is **public and approved**: the same readings the catalogue serves by slug.
  A private location is never read this way; it takes membership of the
  location's own account. The location does not appear in the caller's
  account list.
- **An account that is not in service.** A private location of an account
  whose private viewing is off (frozen, ended, never paid) answers 403 with
  the text the camera media operations use. Staff pass. In the account list
  such a location is a row with `service: "frozen"` and no readings; staff
  see `service: "frozen"` too, with its readings.
- **No coordinates.** 404 `this location has no coordinates; set them on the
  location to turn its site conditions on`. It is checked after the two rules
  above, so only a caller already allowed to see the location learns it.
- **The bodies** of the first three and of alerts are the catalogue's
  (`Weather`, `Conditions`, `Lightning`, `{data: [Alert]}`), built by the same
  code. Lightning and strikes answer 503 `unavailable` when the satellite feed
  is more than five minutes old: never read that as "clear". Strikes are each
  flash within 30 miles in the last 60 minutes, newest first: `at`,
  `distance_mi`, `bearing_deg` (from the location to the strike, clockwise
  from north), with `source` and `updated_at`. Lightning is satellite
  detection, informational only, not a safety system.
- **`list-account-site-conditions`** is one call for a whole wall, answered
  from what the recorder stored (see "Weather recording"); it calls no weather
  service. Each row: `location_id`, `name`, `service` (`on` | `frozen`),
  `has_coordinates`, and three parts that are each **absent when not known**:
  `reading` (among the good samples of the last 30 minutes, the one from the
  source `siteweather.Precedence` prefers; when none is that new, the newest
  of the last 90 minutes; with its `source`, `kind`, `observed_at` and
  `distance_mi` for a station), `lightning` (the last stored status, if
  under 20 minutes old) and `alerts_in_force` (present, possibly 0, only when
  the recorder fetched the location's alerts from the NWS in the last 35
  minutes; a failed or skipped fetch leaves it absent). Absent means unknown, never "clear" and
  never zero. A location that is not recorded (no plan, no coordinates) has
  none of the three. At most 500 locations.
- **Caching.** Every response, success or error (a 403, 404 or 503
  included), is `Cache-Control: private, no-store`, or `no-store` for
  lightning and strikes. Server-side, a location read this way
  is cached under its id (`conditions:loc:{id}`, `alerts:loc:{id}`), never its
  slug, and a slug cannot contain `:`, so no public route can read those keys.
  Current weather is cached by coordinates rounded to two decimals, as on the
  public route (`weather:v2:{lat}:{lng}`); that key names no location.
- **Credit.** A screen that shows a weather or conditions reading, or a
  stored reading whose `source` is `open-meteo`, shows "Weather data by
  Open-Meteo.com".
- **The conditions of a single photo** are under "Archive", "Conditions on
  frames".

### History and weather days

What the weather recorder stored for a location, read back (DAN-577 step 4).
The three location operations start with the same check as the live
readings above (the same 404 for a location the caller may not see as for
one that does not exist, the same 403 for a frozen private location, staff
pass) but **do not need coordinates**: the record of a location whose
coordinates were later removed is still its record. They call no weather
service and are **not gated by plan**: an account that was never recorded,
or no longer is, gets what was stored, which may be nothing. Every response
is `Cache-Control: private, no-store`.

- **`list-location-observations`**: every stored sample in `(from, to]`
  (a sample belongs to the time it ends at), oldest first, one row per
  source per time, at most **31 days** a call (422 past that; default the
  last 24 hours), `limit` 1 to 1000 (default 200), cursor paged on
  `(observed_at, source)`. Each row: `source`, `kind`, `observed_at`,
  `recorded_at`, `status` (`ok` | `failed`), `reason` (on a **gap row**: the
  source was asked and did not answer; the row has no values), `backfilled`,
  `distance_mi` for a station, the readings, `weather_code` with its
  `condition` in words, and `lightning` on a `goes-glm` row. `source=` keeps
  one exact source id. No row at all for a time means the recorder was not
  running or the location was not recorded then. An empty first page has a
  `note` saying so.
- **`list-location-alert-history`**: the NWS products the recorder saw in
  force at the location, begun (onset or first seen) by `to` and still seen
  at `from` or later, newest first by `first_seen_at`, at most **366 days**
  (default 30), `limit` 1 to 200 (default 50), cursor paged. Each: `id`,
  `source`, `event`, `severity`, `headline`, `onset`, `ends`,
  `first_seen_at`, `last_seen_at`. The recorder looks every 15 minutes while
  a location is recorded; an alert from a time it was not is not here, and
  the empty answer's `note` says so.
- **`list-location-weather-days`**: one line per **local day** of the
  location, newest first, `from`/`to` as `YYYY-MM-DD` (default the last 14
  days; `to` in the future is today; at most **366 days**, 422 past that).
  The answer carries `timezone` (IANA), `timezone_known` (false: the
  recorder has not found the zone yet and the days are **UTC days**, said in
  `note`), `rules` (the rules every flag was judged by), `rules_account_id`
  (whose: the caller's own account that gives them access, see below; null
  = the defaults, no account), `rules_default`,
  `coverage_threshold` (0.75) and `data`. A day: `day`, `from`/`to` (the
  span judged: the whole day, midnight to midnight on the location's clock,
  23 or 25 hours on the days the clocks change, or the rules' working hours
  on it), `complete` (false for today: figures so far), `closed` (true:
  read from the summary the recorder stored after 02:00 local the next day;
  false: worked out now by the same function from the samples),
  `primary_source` (the best-ranked source with at least 75% of its
  samples; `null` when none has), `sources` (per source `rain_in`,
  `rain_hours`, `max_wind_mph`, `max_gust_mph`, `min_temp_f`, `max_temp_f`,
  `samples`, `expected_samples`, `coverage`, `rain_samples`,
  `rain_expected`, `rain_coverage` (rain's own coverage: a sample with no
  precipitation value is not a rain sample; for an NWS station each clock
  hour is one report, the one nearest the top of the hour within 10
  minutes, so a station reporting a rolling hour every 20 minutes is never
  counted twice), `backfilled` (true for a source fetched after the fact,
  `backfill:…`: listed after the recorded ones, primary only on a day no
  recorded source has 75% of its samples); a figure the source did not
  give is absent, never 0), `lightning_alert_minutes`, `lightning_caution_minutes`
  (absent when no lightning status was stored), `lightning_samples`,
  `lightning_expected_samples`, `lightning_coverage`, `alerts`
  (`{event, severity, from, to}`, most severe first; an alert counts from
  its onset only on a day the recorder was recording there, otherwise from
  when it was first seen) and `weather_day`. Nothing recorded in the whole
  span: `data: []` and a `note`. The span's samples are read once; a span
  holding more than one read takes is a 422 asking for fewer days, never a
  short answer.
- **`weather_day`** is `{flag, reasons}`, worked out for each answer and
  **never stored**. Every source is judged on its own. `weather_day` when
  any source met a rule, however little it recorded: each met rule is a
  reason `{rule, source, kind, coverage, detail}`, e.g. `0.40 in of rain
  (rule: 0.10 in or more) from nws:KMSY (measured; rain for 22 of 24 hours,
  92%)`. `none` only when no rule was met by any source, at least one source
  (or the satellite) has 75% of its samples, and each rule was judged on a
  source with 75% of what it reads (rain: `rain_coverage`). Otherwise
  `unknown`, with the reasons (`coverage`: nothing or too little recorded,
  **whatever the rules**, an NWS-only rule set included, or no source gave
  the figure; `in_progress`: the day is not over). A thinly recorded day is
  never `none`. The lightning rule reads the satellite samples; the NWS rule
  reads the alerts seen, and an alert missed in an outage cannot be told
  from none. A closed day is closed again whenever a sample or alert is
  stored for it later (up to 7 days back), so stored and worked-out
  figures agree.
- **Whose rules.** The caller's own account that gives them access: a
  token's own account; a member of the location's account, and staff, the
  location's account; a caller who reaches another account's public
  location through a camera of their own account standing there, that
  camera's account. Another account's rules are never applied to, or
  returned to, someone who is not its member.
- **Rules.** `accounts.weather_day_rules` (JSONB; NULL = the defaults):
  `rain_in` (0.01 to 20), `gust_mph` (5 to 200), `min_temp_f` (-80 to 130,
  below `max_temp_f`), `max_temp_f` (-80 to 150), `lightning_alert_minutes`
  (1 to 1440), `nws_severity` (`Minor`, `Moderate`, `Severe`, `Extreme`: that
  or worse), `hours` (`{from, to}`, `HH:MM` on the location's clock, `to`
  after `from`, `24:00` for midnight). **Defaults**: 0.10 in rain, 30 mph
  gust, 30 minutes of lightning within 10 miles, NWS `Severe` or worse, no
  temperature rule, the whole day. With `hours` set every figure is worked
  out from the samples of those hours only (closed day summaries are for
  whole days and are then not used). `get-account-weather-day-rules` answers
  `{rules, is_default, defaults}` to any member or token of the account and
  to staff; anyone else gets the same 404 as for an account that does not
  exist. `set-account-weather-day-rules` takes `{rules: {...} | null}`: the
  object is the **whole set** (a rule left out is off, at least one weather
  rule must be set), `null` goes back to the defaults, a body without
  `rules` and anything out of range are 422 naming the field. An account
  admin, a token holding both scopes, or staff; a viewer gets 403. New rules
  apply to every past day at once, since nothing judged is stored. Stored
  rules this build cannot read are answered as the defaults, said to be the
  defaults.

## Webhooks

| Operation | Path | Scope |
| --- | --- | --- |
| The event types | `GET /webhook-events` | any credential |
| List | `GET /accounts/{account_id}/webhooks` | `read:webhooks` |
| Add | `POST /accounts/{account_id}/webhooks` | `write:webhooks` |
| Delete | `DELETE /accounts/{account_id}/webhooks/{webhook_id}` | `write:webhooks` |
| Send a test event | `POST /accounts/{account_id}/webhooks/{webhook_id}/test` | `write:webhooks` |
| Recent deliveries | `GET /accounts/{account_id}/webhooks/{webhook_id}/deliveries` | `read:webhooks` |

- For account admins and tokens of the account. 10 webhooks per account.
- The address must be https and public. The signing secret (`whsec_…`) is shown
  once, at creation.
- **proposed** first events: `camera.created|updated|paused|resumed|deleted`,
  `location.created|updated|deleted`, `member.joined|updated|removed`, and
  `account.billing_changed` (see "Billing state"). They are also listed in the
  spec's `webhooks` section.
- An event is sent when the change is made through `/api/v1`, which is how
  the web app makes every change. The deprecated unversioned routes never
  send one.
- A delivery is a POST of `{id, type, created_at, account_id, data}` with
  `NationCam-Event`, `NationCam-Delivery` and
  `NationCam-Signature: t=<unix seconds>,v1=<hex>`, the hex being HMAC-SHA256 of
  `<t>.<body>` keyed with the secret.
- 2xx within 10 seconds accepts it. Otherwise it is retried after 1 minute,
  5 minutes, 30 minutes, 2 hours and 6 hours, then given up on. Finished
  deliveries are kept a week.
- Deliveries are a queue in Postgres (`webhook_deliveries`), sent by a loop in the
  API process. The sender connects only to public addresses and follows no
  redirects.

## AI connector

- `POST /api/v1/mcp` speaks the Model Context Protocol (streamable HTTP, one JSON
  answer per request).
- Its tools are generated from the spec: one per operation that answers in JSON,
  named after the operation id with underscores (`pause-camera` is `pause_camera`).
  Path and query values are top-level arguments; a JSON body goes in `body`.
- A tool call is served by the v1 router in-process with the caller's credential,
  so scopes, account rules, the rate limit and the error envelope are the same.
  `tools/list` shows only what the credential could call. Catalogue
  operations are tools for every credential; the website credential sees only
  those.
- Bearer credential only. Clients that require OAuth cannot attach until the
  sign-in provider can issue it (after the move to Authentik, DAN-609).

## Developers page

`/developers` in the web app. The reference half is drawn from
`/api/v1/openapi.json` when the page renders: operations, fields, scopes, events
and the tag order and descriptions (`cfg.Tags` in `api/internal/apiv1/api.go`).
Only the prose about conventions is written by hand
(`web-next/src/routes/developers.tsx`); keep it in step with this file.

## Tokens and scopes

| Operation | Path | Who |
| --- | --- | --- |
| What this credential is | `GET /credential` | any credential |
| List an account's tokens | `GET /accounts/{account_id}/tokens` | `read:tokens`, account admins |
| Create a token | `POST /accounts/{account_id}/tokens` | signed-in account admin |
| Revoke a token | `DELETE /accounts/{account_id}/tokens/{token_id}` | signed-in account admin |
| Whether the account has API access | `GET /accounts/{account_id}/api-access` | `read:tokens`, account admins |
| Turn it on or off | `PUT /accounts/{account_id}/api-access` | staff (see Staff) |

- Created by an account admin in the interface, shown once, stored hashed.
  Listed and revoked there too. Each records who made it and when it was last used.
- Bound to one account. A token never reaches another account's data.
- Sent as `Authorization: Bearer <token>`. Never in a URL. A token is a server-side
  secret, not something for a browser.
- **proposed:** NationCam staff actions stay sign-in only at first; no admin tokens.
- Creating and revoking tokens needs a signed-in admin of the account. A token
  cannot create or revoke tokens, so a leaked token cannot mint more. There is
  therefore no `write:tokens` scope.
- An account holds at most 25 working tokens.
- **API access is a per-account switch** (`accounts.api_access`), set by NationCam
  staff with `PUT /api/v1/accounts/{id}/api-access` (listed under Staff). While it is off the account
  cannot create tokens and its existing tokens do not work; turning it back on
  restores the ones that were not revoked. Plans will set this switch once they
  exist (DAN-586).
- Tokens start with `nc_live_`. They work only on `/api/v1`; the unversioned
  routes ignore them.
- Built as the API's own mechanism, independent of the sign-in provider, so the
  move from Logto to Authentik does not touch it.

**proposed** first scopes (audit, section 9, with the admin split collapsed):

| Scope | Covers |
| --- | --- |
| `read:cameras` | The account's cameras, including private ones; status; playback address |
| `write:cameras` | Create, edit, pause, resume, delete the account's cameras |
| `read:locations` / `write:locations` | The account's locations |
| `read:archive` | Stills and archived frames |
| `read:weather` | Weather, forecast, lightning and alerts at the account's locations, and what was recorded there: observations, alert history, weather days and the account's weather-day rules. Needs no plan (setting the rules also needs `write:locations`) |
| `read:members` / `write:members` | Members and invites |
| `read:tokens` | See the account's API tokens (never the secrets) |
| `read:webhooks` / `write:webhooks` | Webhook subscriptions |
| `admin` | NationCam staff; sign-in only |

A token's scopes can never exceed what its creator could do.

## Rate limits

- Per credential, in fixed one-minute windows, counted in Redis so the count
  holds across restarts and instances.
- **proposed** numbers: 120 requests a minute for a token, 600 for a sign-in
  session, 1800 for each visitor behind the website credential (env
  `SITE_RATE_LIMIT`). The owner has not confirmed these.
- Every response carries `RateLimit-Limit`, `RateLimit-Remaining` and
  `RateLimit-Reset` (seconds). Over the limit: 429 with `Retry-After`.
- If Redis cannot be reached the request is let through and a warning is logged.
- **Two image operations are not counted for a sign-in session:**
  `GET /cameras/{camera_id}/still.jpg` and
  `GET /cameras/{camera_id}/frames/{day}/{file}`. The web app asks for one per
  thumbnail (the member still viewer, the Overwatch wall), which would spend
  the 600 on pictures. They still need the credential and the camera check,
  and such a response carries no `RateLimit-*` headers. An account token is
  counted on them like on any other operation. The spec marks them
  `x-session-uncounted: true`. In the code this is the operation's
  `Metadata` (`session_uncounted`, read by the rate-limit step), not a path
  match; a new image operation opts in the same way.
- The payment provider's webhook has no credential to count by: it allows 600
  signed events a minute in all, and a request whose signature fails is
  refused before it is counted. `start-account-checkout` (10 a day) and
  `sync-account-billing` (6 a minute) are also limited per account.
- The website credential is counted per visitor, not per credential (see
  Catalogue); its requests that name no visitor share one allowance of ten
  times the per-visitor number. Public form submissions also share the unversioned route's
  limit of 30 a minute across the whole site.

## The older unversioned routes

Everything under `/api` that is not `/api/v1`. Two kinds:

- **Media stays for good**, at the addresses third parties have stored:
  `/hls/...`, `/videos/{id}/stream-token`, `stream.m3u8`, `snapshot.jpg`,
  `/snapshots/...`, a member's images under `/private/videos/{id}/...`
  (`snapshot.jpg` and one frame), `/uploads`, the ad click redirect
  (`/ads/{id}/click`), `/stream-proxy` and `/health`.
- **The JSON routes are deprecated.** Each has a v1 operation
  (`docs/api-v1-web-mapping.md`) and the web app no longer calls any of them.
  They still answer exactly what they always did. The two JSON frame lists
  under `/private/videos/{id}/frames` count as JSON, not media.

What a deprecated route does now (`api/internal/handler/legacy.go`):

- The response carries `Deprecation: true` and
  `Link: </api/v1/openapi.json>; rel="successor-version"`.
- The API logs one INFO line, `deprecated route called`, with `method`,
  `route` (the pattern, such as `/videos/{id}/approve`, never the ids),
  `request_id`, `user_agent`, and two yes/no fields: `api_key` (an `X-API-Key`
  was sent) and `bearer` (a sign-in token was sent). The values of keys and
  tokens are never logged.
- A request that matches no route, a media route and anything under `/v1` get
  neither the headers nor the log line.

`LEGACY_ROUTES` on the API is the switch. `on` (the default) is the above.
`off` makes every deprecated route answer 410 with
`{ "error": "gone", "detail": "…", "successor": "/api/v1/openapi.json" }`
instead of running; the log line is still written, with `served: false`. Media
and `/api/v1` work either way.

How the owner retires them:

1. Deploy this version with `LEGACY_ROUTES` unset. Nothing changes for callers.
2. Watch the API log for `deprecated route called` over a period that covers
   every tool's schedule (a few weeks). The lines show who is left: the
   `route` and `user_agent`, and `api_key: true` marks outside tools such as
   the stream provisioning scripts that call `/streams` with `X-API-Key`.
   The legacy `web/` SPA, if it is ever switched back in, shows up here too.
3. Move each caller that shows up. `/streams` with a key has no v1
   replacement yet (v1's stream operations take a staff sign-in only), so
   that needs deciding before the switch.
4. When the log is quiet, set `LEGACY_ROUTES=off` and redeploy the API. A
   missed caller now gets a 410 that says where to go, and still shows in the
   log. Setting it back to `on` undoes this at once.
5. Only later, delete the handlers and routes from the code. The legacy
   `web/` rollback target stops working at step 4, so drop it first or accept
   that.

## Working rule for new features

Endpoint first, then its documentation (which is the registration itself), then
the screen. The screen calls only that endpoint.

## Still open

Questions for the owner. Everything else in this file is built.

- Whether the first webhook events and the rate-limit numbers (120 a minute
  for a token, 600 for a sign-in, 1800 for each website visitor) are right.
- How a token holder watches a private camera outside a browser (signed playback
  addresses exist but last about an hour).
- Which plan or plans include API access.
- When to set `LEGACY_ROUTES=off`, and what outside tools that call `/streams`
  with `X-API-Key` move to: v1's stream operations are sign-in only and no
  token can hold `admin`. Either those tools keep a small keyed route, or
  staff tokens are allowed after all.
- When the legacy `web/` SPA rollback target is dropped: it calls the
  deprecated routes, so it stops working when they are switched off.
- Whether a CDN will sit in front of the site. The per-visitor allowance
  reads the address the proxy saw; behind a CDN that needs the CDN's own
  client-address header.
