# Moving the web app onto API v1: the mapping

Every call `web-next` makes to the API today, and the v1 operation that
replaces it. **The move is done (DAN-584):** every row below is marked, and
`web-next/src/lib/api.ts` calls only the v1 operations named here (through
`lib/v1/`: `http.ts` the transport, `mappers.ts` the shape changes). v1's rules are in `api-v1-conventions.md`; the
exact shapes are in `/api/v1/openapi.json`.

Paths in the "old route" column are under `/api`; paths in the "v1" column are
under `/api/v1`. "Media, stays" means the call keeps its unversioned route and
needs no change.

## Differences that apply to every call

The adapter has to handle these once, not per function.

1. **A credential on every call.** v1 has no anonymous access.
   - Signed-in calls go from the browser to `/api/v1/...` with the Logto
     access token, as `lib/apiV1.ts` already does for tokens.
   - Server loaders call `${API_URL}/v1/catalogue/...` with
     `Authorization: Bearer nc_site_<SITE_API_KEY>` and the visitor in
     `X-Site-Visitor`.
   - Anonymous browser calls (weather and lightning re-polls, audio stations,
     ads, the contact form) need a web-server route, planned as `/_site/*`,
     that forwards to `/v1/catalogue/*` with the site credential. It does not
     exist yet. The site credential must never reach the browser.
2. **Errors** are `{ "error": { code, message, request_id, fields? } }`. The
   old routes answer `{ error, detail }`. `apiErrorMessage` must read
   `error.message`; `lib/apiV1.ts`'s `v1Error` already does. Validation is 422
   (`validation_failed`, with `fields`), where the old routes answer 400.
3. **Names.** `video` → `camera`, `sublocation` → `location`. Ids are `id`
   (not `video_id`, `sublocation_id`, `state_id`, `ad_id`, `post_id`,
   `event_id`, `account_id`); a camera's `title` is `name`; `video_ids` is
   `camera_ids`; `sublocation_id`/`video_id` in request bodies are
   `location_id`/`camera_id`.
4. **Nested objects instead of flat columns.**
   - Camera: `state {id,name,slug}`, `location {id,name,slug}` (absent
     without one), `playback {url,type}` instead of `src`/`type`.
   - Location: `state`, `coordinates {lat,lng}` instead of `lat`/`lng`,
     `host {name,url,since}` instead of `host_name`/`host_url`/`host_since`,
     `branding {hero_url, hero_kind, logo_url, sponsor_url, sponsor_link,
     title_url, tourism_name, tourism_url}` instead of the flat branding
     columns.
   - In an edit an optional object left out is left alone and `null` clears it.
5. **Lists** are `{ data, next_cursor? }` with `?limit=` (default 50, most
   200) and `?cursor=`. The old routes answer a bare array, or
   `page`/`per_page`, or `limit`/`offset` with `has_more`. A caller that wants
   everything follows `next_cursor` until it is absent. Short fixed lists
   (states, a state's locations, events, alerts, members, accounts) are
   `{ data }` with no cursor.
6. **Edits are `PATCH`** with only the fields that change. The old `PUT`s take
   the whole row.
7. **Times** are ISO 8601 UTC everywhere.
8. **`visibility` on a camera is the effective one** (private when the camera
   or its location is). Staff shapes add `camera_visibility` and
   `location_visibility`, which replace `visibility` and
   `sublocation_visibility`; `isPrivateCamera` becomes
   `visibility === 'private'`.
9. **No streaming-server details outside staff operations.** `playback.url` is
   the `/api/hls/{id}/index.m3u8` form for every camera on our streaming
   server, public or private, so `watchSrc` and `hlsProxyVideoId`'s rewrite of
   a raw `memfs` address are no longer needed for member calls. Staff shapes
   carry `source` (the old raw `src`) and `stream_id`.

## Public pages (Catalogue)

Any credential; the website uses the site credential. All under
`/catalogue`.

| Web function | Old route | v1 operation | Shape differences | Status |
| --- | --- | --- | --- | --- |
| `fetchStates` | `GET /states` | `GET /catalogue/states` | `{data}`; `video_count` → `camera_count`; branding nested | done |
| `fetchStateBySlug` | `GET /states/{slug}` | `GET /catalogue/states/{state_slug}` | Same | done |
| `fetchSublocationsByState` | `GET /states/{slug}/sublocations` | `GET /catalogue/states/{state_slug}/locations` | `{data}`; `first_src` is gone: use `poster_url` (already a poster address, no `streamPoster` step); `video_count` → `camera_count` | done |
| `fetchSublocationBySlug` | `GET /sublocations/{slug}` | `GET /catalogue/locations/{location_slug}` | Nested `state`, `coordinates`, `host`, `branding`; the state's tourism link is `state_tourism {name,url}`. No `noaa_station_id`, `usgs_site_id`, `status`, `owner_id` (no public page reads them) | done |
| `fetchWeather` | `GET /sublocations/{slug}/weather` | `GET /catalogue/locations/{location_slug}/weather` | Same fields; 404 without coordinates | done |
| `fetchConditions` | `GET /sublocations/{slug}/conditions` | `GET /catalogue/locations/{location_slug}/conditions` | Same fields | done |
| `fetchLightning` | `GET /sublocations/{slug}/lightning` | `GET /catalogue/locations/{location_slug}/lightning` | Same fields; still 404 → no card, 503 → "unavailable". The client re-poll runs in the browser, so it goes through `/_site` | done |
| `fetchAlerts` | `GET /sublocations/{slug}/alerts` | `GET /catalogue/locations/{location_slug}/alerts` | `{data}` instead of `{alerts}` | done |
| `fetchVideos` | `GET /videos[?sort=views\|newest]` | `GET /catalogue/cameras[?sort=popular\|newest]` | Paged (follow the cursor for the full list: sitemap, search index); `sort=views` is `sort=popular`; `PublicCamera` shape: `name`, `playback.url`, nested `state`/`location`, `poster_url`, `still_url`, `view_count`, `projection` | done |
| `fetchVideosByState` | `GET /videos?state_id=` | `GET /catalogue/cameras?state_id=` | Same | done |
| `fetchVideosBySublocation` | `GET /videos?sublocation_id=` | `GET /catalogue/cameras?location_id=` | Same | done |
| `fetchCamera` | `GET /videos/{state}/{sub}/{slug}` | `GET /catalogue/cameras/{state_slug}/{location_slug}/{camera_slug}` | `{camera, related}` as before, in the `PublicCamera` shape; counts one view as before. `related` carries `projection` too | done |
| `fetchFrames` | `GET /videos/{state}/{sub}/{slug}/frames?day=` | `GET /catalogue/cameras/{…}/frames?day=` | `{day, timezone, data:[{taken_at, local_time, url}]}`; `url` is still the public `/api/snapshots/...` address | done |
| `fetchFrameDays` | `GET /videos/{state}/{sub}/{slug}/frames/days` | `GET /catalogue/cameras/{…}/frames/days` | `{timezone, data}` | done |
| `fetchPosts` | `GET /posts?limit=&offset=` | `GET /catalogue/posts?limit=&cursor=` | `{data, next_cursor}` instead of `{posts, has_more}` and an offset; "has more" is `next_cursor` present | done |
| `fetchAllPublishedPosts` | (looped `GET /posts?limit=&offset=`) | `GET /catalogue/posts?limit=100&cursor=` | The sitemap's posts: one cursor walk to the end (at most 50 requests), not one walk per page | done |
| `fetchPostBySlug` | `GET /posts/{slug}` | `GET /catalogue/posts/{slug}` | Attachment ids are `state_id`/`location_id`/`camera_id`, with `state`/`location`/`camera` `{name,slug}` objects | done |
| `fetchRelatedPosts` | `GET /posts?video_id=\|sublocation_id=\|state_id=` | `GET /catalogue/posts?camera_id=\|location_id=\|state_id=` | `{data}`, newest 3 | done |
| `fetchUpcomingEvents` | `GET /events?upcoming=1` | `GET /catalogue/events` | `{data}`; no `upcoming` flag (the list is always the upcoming ones); `location`, `state`, `camera` objects | done |
| `fetchUpcomingEventsFor` | `GET /events?sublocation_id=\|video_id=` | `GET /catalogue/events?location_id=\|camera_id=` | Same | done |
| `StreamPlayer` (direct fetch) | `GET /audio/stations?video_id=` | `GET /catalogue/audio-stations?camera_id=` | `{data}`; browser call, through `/_site` | done |
| `fetchNextAd` | `GET /ads/next?video_id=` | `GET /catalogue/ads/next?camera_id=` | 200 `{ad}` or `{}` instead of 204; `id` not `ad_id`; `tracked_click_url` is given | done |
| `fetchBannerAd` | `GET /ads/banner?placement=&…` | `GET /catalogue/ads/banner?placement=&camera_id=\|location_id=\|state_id=` | Same | done |
| `recordAdImpression` | `POST /ads/{id}/impression?video_id=` | `POST /catalogue/ads/{ad_id}/impression?camera_id=` | 204; browser call, through `/_site` | done |
| `adClickUrl` | `GET /ads/{id}/click` | Media, stays | The ad's `tracked_click_url` is this address | done |
| `submitContact` | `POST /submissions` | `POST /catalogue/submissions` | Same body; 201 `{ok}`; browser call, through `/_site` (which must pass the visitor on so the form's own limiter works per visitor) | done |

## Signed-in members

Sent with the person's access token. Scopes in the conventions file apply to
tokens; a signed-in member is checked by membership.

| Web function | Old route | v1 operation | Shape differences | Status |
| --- | --- | --- | --- | --- |
| `fetchMe` | `GET /me` | `GET /credential` and `GET /accounts` | `user_id`, `admin` (was `is_admin`) from `/credential`. `limits` is now on each account: `limits {max_cameras, cameras_per_day}` (`per_day` renamed). `personal_account_id` is the account with `personal: true`. `counts` is unused | done |
| `fetchMyAccounts` | `GET /me/accounts` | `GET /accounts` | `{data}`; `id`, `location_count`, `camera_count`; `limits` `{max_cameras, cameras_per_day, from_plan?}` → `{max_cameras, per_day, from_plan}` (absent → `false`; true = the cameras the account pays for, and the section reads "2 of 3 cameras on your plan"). Since DAN-627 `billing` `{state, grace_ends_at?, hold_ends_at?}` → `MyAccount.billing` (`toBillingSummary`: absent → `exempt`, a state the page does not know → `unknown`, dates → `null`); the billing banner and the account section's Billing link read it. `billing.over_seats` `{seats, cameras, message}` → `OverSeats` (`toOverSeats`; absent → `null`, dates `null`): the banner's over-seats line (`overSeatsText`) | done |
| (first location of a new user) | `POST /me/sublocations` creates the personal account silently | `POST /accounts/personal` | New in this step. Returns the caller's personal account, creating it the first time. Call it when `GET /accounts` has no `personal` account, then create the location under its `id`. Sign-in only | done |
| `fetchMySublocations` | `GET /me/sublocations` | `GET /accounts/{account_id}/locations`, once per account | One list per account instead of one across all; the dashboard already groups by account. Paged | done |
| `createMySublocation` | `POST /me/sublocations` | `POST /accounts/{account_id}/locations` | `account_id` moves from the body to the path and is required; `coordinates`, `host` objects | done |
| `createCompanyAccount` | (new, DAN-627) | `POST /accounts` | `{name}` → `MyAccount` (`toMyAccount`), the caller its admin. 429 shows the API's message (3 not on a plan, or 3 in 24 hours). Called by `/dashboard/start`, step 1 | done |
| (location visibility) | (new, DAN-627) | `POST /accounts/{account_id}/locations` | `visibility` (`public` \| `private`) is sent by `ownerLocationBody` only on a create and only when the form chose it, which it does only on a paying account (`isPayingAccount`); the answer's `visibility` → `OwnerSublocation.visibility` (read-only pill). A created location with `status: approved` gets the "private, ready now" message instead of "submitted for review" | done |
| `updateMySublocation` | `PUT /me/sublocations/{id}` | `PATCH /locations/{location_id}` | Partial | done |
| `deleteMySublocation` | `DELETE /me/sublocations/{id}` | `DELETE /locations/{location_id}` | 409 with cameras, as before | done |
| `fetchMyVideos` | `GET /me/videos` | `GET /accounts/{account_id}/cameras`, once per account | Paged. `sublocation_status` → `location_status`; `sublocation_visibility` folded into `visibility`; `projection` is present; no `src`/`stream_id` (use `playback.url`). Since DAN-627 `service` (`on` \| `frozen`; absent → `on`) → `OwnerVideo.service`: a frozen camera gets a placeholder and no stream or still is asked for; its `playback.url` is `""`, `toOwnerVideo` forces `src: ''` for it, and `canPlay` (`lib/types.ts`) is asked before any player is built, so nothing is ever built from an empty address (also on `fetchMyVideo`, `GET /cameras/{camera_id}`) | done |
| (camera page lookup) | `GET /me/videos`, then the admin list | `GET /cameras/{camera_id}` | One call; 404 when the caller may not see it, staff included in "may" | done |
| `fetchMyVideoStatuses` | `GET /me/videos/status` | `GET /accounts/{account_id}/cameras/status` | `[{camera_id, state}]` in `{data, next_cursor}`; one call per account (Overwatch shows one account at a time) | done |
| `createMyVideo` | `POST /me/videos` | `POST /accounts/{account_id}/cameras` | Body `{name, rtsp_url, location_id, about?}`; 429 past the account's `limits` | done |
| `updateMyVideo` | `PUT /me/videos/{id}` | `PATCH /cameras/{camera_id}` | `{name?, about?}` | done |
| `pauseMyVideo` / `resumeMyVideo` | `POST /me/videos/{id}/pause`, `/resume` | `POST /cameras/{camera_id}/pause`, `/resume` | 502 `upstream_failed` when the streaming server refuses | done |
| `deleteMyVideo` | `DELETE /me/videos/{id}` | `DELETE /cameras/{camera_id}` | | done |
| `fetchAccountMembers` | `GET /accounts/{id}/members` | `GET /accounts/{account_id}/members` | `{data}`; `camera_ids`; no `account_id` on each row | done |
| `updateAccountMember` | `PUT /accounts/{id}/members/{user_id}` | `PUT /accounts/{account_id}/members/{user_id}` | Body `{role, all_cameras?, camera_ids?}` | done |
| `removeAccountMember` | `DELETE /accounts/{id}/members/{user_id}` | `DELETE /accounts/{account_id}/members/{user_id}` | | done |
| `createAccountInvite` | `POST /accounts/{id}/invites` | `POST /accounts/{account_id}/invites` | Answer has `id` (was `invite_id`), `camera_ids`, `token`, `expires_at`; no `account_id` | done |
| `acceptInvite` | `POST /invites/accept` | `POST /invites/accept` | Answer is the member plus `account_id` | done |
| `fetchPrivateFrameDays` | `GET /private/videos/{id}/frames/days` | `GET /cameras/{camera_id}/frames/days` | `{timezone, data}` | done |
| `fetchPrivateFrames` | `GET /private/videos/{id}/frames?day=` | `GET /cameras/{camera_id}/frames?day=[&include=conditions]` | `{day, timezone, data}`; each `url` is a v1 path (`/api/v1/cameras/{id}/frames/{day}/{HHMM}.jpg`) that needs the bearer; `?w=320\|640` as before. With the fourth argument true (the member viewer on `/dashboard/cameras/$videoId`, DAN-577) it adds `include=conditions` and each frame gains `conditions` and `conditions_note`; the API sends each stored reading once in the list's top-level `conditions` table and each frame refers to it by index, and `toFrames` (`toFrameConditionsFromRefs`) writes each frame's `FrameConditions` back out (an index the table lacks is left out) and adds them only when the API sent them, so every other caller still gets `{time, url}`. `lib/frameConditions.ts` turns a frame into the line under the picture | done |
| (none) | (new, DAN-577) | `GET /cameras/{camera_id}/frames/{day}/{file}/conditions` | One frame's conditions. No screen calls it: the viewer reads a whole day with the list. For tokens and the AI connector | not wired |
| `fetchPrivateImage`, `privateVideoPath` | `GET /private/videos/{id}/snapshot.jpg`, `/frames/{day}/{HHMM}.jpg` | Media, stays. v1 also serves the same images at `GET /cameras/{camera_id}/still.jpg` and `/frames/{day}/{file}` | Either works with the bearer; using the `url` v1's frame list returns avoids building paths | done |
| `fetchApiAccess`, `setApiAccess`, `fetchApiTokens`, `createApiToken`, `revokeApiToken` (`lib/apiV1.ts`) | already v1 | `/accounts/{account_id}/api-access`, `/tokens` | None | done |
| `developers.tsx` loader | `GET /v1/openapi.json` | Same | None; needs no credential | done |

## Staff console

`admin` scope, sign-in only. A signed-in person who is not staff gets 403.

| Web function | Old route | v1 operation | Shape differences | Status |
| --- | --- | --- | --- | --- |
| `fetchVideosPaginated`, `fetchAllVideosAdmin` | `GET /videos/paginated?page=&per_page=` | `GET /staff/cameras?limit=&cursor=[&status=]` | Cursor instead of pages (`fetchAllPages` becomes "follow `next_cursor`", 200 a page). `StaffCamera`: the member camera plus `source` (was `src`), `stream_id`, `camera_visibility`, `location_visibility`, `owner_id`; `location_status` and `projection` are on every camera | done |
| `createVideo` | `POST /videos` | `POST /staff/cameras` | `{name, source, type, state_id, location_id?, status?, about?}` | done |
| `updateVideo` | `PUT /videos/{id}` | `PATCH /staff/cameras/{camera_id}` | Partial; `source` left out keeps the stored address, so the old "a proxy-form `src` means unchanged" rule is not needed | done |
| `deleteVideo` | `DELETE /videos/{id}` | `DELETE /staff/cameras/{camera_id}` | | done |
| `setVideoVisibility` | `PUT /videos/{id}/visibility` | `PUT /cameras/{camera_id}/visibility` | `{visibility}`. Since DAN-627 the staff row carries `unreviewed` → `Video.unreviewed`; switching such a camera to public opens `ConfirmUnreviewedDialog`, and only its confirm sends `confirm_unreviewed: true` (422 otherwise). The Cameras panel's "New private cameras" filter is `unreviewed` over the loaded list (`?unreviewed=true` is the same filter for API callers). A never-reviewed row still in service (`canRejectUnreviewed`, `lib/review.ts`) also has a Reject action here, see `rejectVideo` | done |
| `setVideoProjection` | `PUT /videos/{id}/projection` | `PUT /cameras/{camera_id}/projection` | `{projection: {…}\|null}`; a bad projection is 422 with the reason | done |
| `setVideoCaptureInterval` | (new, DAN-208) | `PUT /cameras/{camera_id}/capture-interval` | `{minutes: 1\|5\|15}` → `{camera_id, capture_interval_minutes (the setting), effective_minutes}`, mapped to `CaptureInterval`. Under 15 is 403 with the reason when the camera's account plan does not allow it; the message is shown as sent | done |
| `fetchCaptureHealth` | (new, DAN-208) | `GET /staff/archive/stats` | `{since, data: [...]}` → `CaptureHealth` (`camera_id` → `video_id`, `data` → `cameras`); 503 `unavailable` (no capture job) resolves to `null`, shown as "Not available" | done |
| `fetchAccountStorage` | (new, DAN-585) | `GET /staff/accounts/{account_id}/storage` | → `AccountStorage` (`camera_id` → `video_id`, `total_bytes` = `bytes` + `thumb_bytes`, cameras largest first); 503 `unavailable` (not measured yet) resolves to `null`, shown as "Not measured yet" | done |
| (none yet) | (new, DAN-577 step 5) | `POST /staff/locations/{location_id}/weather/backfill` | Staff gap fill of one location's weather record (`{from, to}` → `{rows_written, sources}`). No screen calls it: staff run it with a sign-in from `/developers` after an outage (session only, so no token or AI connector can). The member screens show what it writes as "Filled in later from …": the photo viewer (`lib/frameConditions.ts`) and the site page's weather days (`sourceLabel`, `backfilled` on each day source, mapped by `toWeatherDay`) | not wired |
| (none yet) | (new, DAN-587) | `GET /staff/weather/recorder` | The weather recorder's health for staff. No screen calls it in this step: it is read with a staff sign-in (or from `/developers`) to check the recorder after a deploy. `list-plans` rows also gained `weather_recording`, which no screen reads yet | not wired |
| `fetchSiteWeather`, `fetchSiteConditions`, `fetchSiteLightning`, `fetchSiteLightningStrikes`, `fetchSiteAlerts` | (new, DAN-588) | `GET /locations/{location_id}/weather`, `/conditions`, `/lightning`, `/lightning/strikes`, `/alerts` | By location id with the bearer, never through `/_site` and never by slug. `/dashboard/cameras/$videoId` feeds `NowPanel` (member mode), `LightningCard` and `AlertsBanner` from weather, lightning and alerts. Lightning keeps its three outcomes: 404 and 403 → no card, 503 and anything else → "unavailable". `fetchSiteConditions` and `fetchSiteLightningStrikes` feed the site page's forecast and lightning range plot (DAN-577 step 4) | done |
| `fetchSiteLocation` | (new, DAN-577) | `GET /locations/{location_id}` | The site page's name and account; null on 404 (the page still works from the weather days and the cameras) | done |
| `fetchSiteWeatherDays` | (new, DAN-577) | `GET /locations/{location_id}/weather-days[?from=&to=]` | The site page's weather-days table, its rules summary and its timezone; a 404 is "Site not found", a 403 shows the API's reason. Throws on failure: an error is never an empty record | done |
| `fetchSiteAlertHistory` | (new, DAN-577) | `GET /locations/{location_id}/alerts/history[?from=&cursor=]` | The site page's alert history, "Load older alerts" follows the cursor | done |
| `fetchWeatherDayRules`, `setWeatherDayRules` | (new, DAN-577) | `GET`/`PUT /accounts/{account_id}/weather-day-rules` | The site page's rules dialog (account admins and staff); `null` is sent as `{"rules": null}` for the defaults. `list-location-observations` has no screen (API and AI connector only) | done |
| `fetchAccountSiteConditions` | (new, DAN-588) | `GET /accounts/{account_id}/site-conditions` | One call per shown account on Overwatch, every 5 minutes while the tab is visible; `lib/siteBadge.ts` turns a row into the badge on a location heading. A part the API left out is null and is not drawn | done |
| `moveVideoToAccount` | `PUT /videos/{id}/account` | `PUT /cameras/{camera_id}/account` | `{account_id}` | done |
| `fetchSublocationsPaginated`, `fetchAllSublocationsAdmin` | `GET /sublocations/paginated` | `GET /staff/locations?limit=&cursor=[&status=]` | `StaffLocation`: the location plus `about`, `branding`, `noaa_station_id`, `usgs_site_id`, `owner_id` | done |
| `createSublocation` | `POST /sublocations` | `POST /staff/locations` | Nested `coordinates`, `host`, `branding` | done |
| `updateSublocation` | `PUT /sublocations/{id}` | `PATCH /staff/locations/{location_id}` | Partial; `null` clears an object | done |
| `deleteSublocation` | `DELETE /sublocations/{id}` | `DELETE /staff/locations/{location_id}` | | done |
| `setSublocationVisibility` | `PUT /sublocations/{id}/visibility` | `PUT /locations/{location_id}/visibility` |. Since DAN-627 `unreviewed` → `Sublocation.unreviewed` and the same confirm dialog as a camera | done |
| `moveSublocationToAccount` | `PUT /sublocations/{id}/account` | `PUT /locations/{location_id}/account` | | done |
| (console's states list) `fetchStates` | `GET /states` | `GET /staff/states` | `{data}`; adds `location_count`; `branding` nested | done |
| `fetchStatesPaginated` | `GET /states/paginated` | `GET /staff/states` | Unused in `web-next` today; the v1 list is not paged (about 50 rows) | done |
| `createState` | `POST /states` | `POST /staff/states` | `{name, description?, about?, upcoming?, branding?}` | done |
| `updateState` | `PUT /states/{id}` | `PATCH /staff/states/{state_id}` | Partial | done |
| `deleteState` | `DELETE /states/{slug}` | `DELETE /staff/states/{state_id}` | By id, not slug | done |
| `fetchReviewQueue` | `GET /review` | `GET /review-queue` | `{locations, cameras}` (was `sublocations`, `videos`) in the staff shapes; a camera's location is its `location` object and `location_status` | done |
| `approveVideo` / `rejectVideo` | `POST /videos/{id}/approve`, `/reject` | `POST /cameras/{camera_id}/approve`, `/reject` | `{note?}` on reject; 409 for a transition that is not allowed. Also called from the Cameras list for a never-reviewed camera (`RejectUnreviewedDialog`): the API stops its stream and remembers the address for that account. The review queue reads `review_reason` → `OwnerVideo.review_reason` (staff rows only, else `''`) and shows "Held for review: …" | done |
| `approveSublocation` / `rejectSublocation` | `POST /sublocations/{id}/approve`, `/reject` | `POST /locations/{location_id}/approve`, `/reject` | Same. Reject is also on the Locations list for a never-reviewed location (API: `approved` + `unreviewed` is accepted, its unreviewed cameras are rejected with it); `review_reason` → `OwnerSublocation.review_reason` | done |
| `fetchAllAccounts` | `GET /accounts` | `GET /staff/accounts` | Paged; `id`, `location_count`, `camera_count`, `api_access`, `personal_owner_id`. Note `GET /accounts` in v1 is "the accounts I belong to", a different list. Since DAN-627 each row also carries `billing_state` (absent from an older API → `exempt`), `billing_source`, `camera_seats`, `paid_through`, `grace_ends_at`, `hold_ends_at` (absent → `null`). The Accounts panel filters the loaded list itself (`matchesBillingFilter`); the `billing_state=` query is not used, because "Hold ending" is a date, not a state. Rows also carry `over_seats` (absent → `false`), `seat_cameras` (→ `0`), `over_seats_since` (→ `null`), `always_review` (→ `false`); the "Over seats" filter and the "Over seats: 3 of 2" line (`overSeatsColumn`) read them from the loaded list (`?over_seats=true` is the same filter for API callers) | done |
| `createAccount` | `POST /accounts` | `POST /staff/accounts` | `{name, admin_user_id?}` | done |
| `createCustomer` | (new, DAN-627) | `POST /staff/accounts` | The same operation with `{name, plan?, billing?: {source: "invoice", camera_seats?, paid_through?}, invite: {role}}` (`newCustomerBody`; what the dialog did not set is left out, the invite is always asked for). → `CreatedCustomer` `{account, invite_token, invite_expires_at}` (`toCreatedCustomer`, which throws if no token came back). The token is shown once as `${origin}/invite#t=<token>` and never stored | done |
| `fetchAccountBilling` | (new, DAN-627) | `GET /accounts/{account_id}/billing` | → `AccountBilling`; `full` is false for a viewer (the answer has no `status`), and every field but `state`, `plan`, `message` and the two dates every member gets (`grace_ends_at`, `hold_ends_at`) is then null. `BillingPanel` shows those two dates to a viewer too. `can_checkout`, `can_manage` and `cancel_at_period_end` (absent → `false`) decide the panel's two buttons. `over_seats` `{seats, cameras, message, since?, stops_at?}` → `AccountBilling.over_seats` (`null` when within its seats or for a viewer); `BillingPanel` shows `overSeatsText` (the API's sentence plus the day the newest cameras stop) | done |
| `fetchBillingConfig` | (new, DAN-627) | `GET /billing/config` | → `BillingConfig` (`toBillingConfig`); anything but a plain `self_serve: true`, and any failure, reads as off | done |
| `fetchSelfServe` | (new, DAN-627) | `GET /billing/config` through `/_site` (the website credential) | For signed-out marketing pages (`StartNow`); `false` on any failure. `/billing/config` is the one non-catalogue path in `siteRoutes.ts` | done |
| `startAccountCheckout` | (new, DAN-627) | `POST /accounts/{account_id}/billing/checkout` | Sends `{plan, cameras}` only; returns `url`, and the page does `window.location.assign(url)`. No return address is sent | done |
| `openBillingPortal` | (new, DAN-627) | `POST /accounts/{account_id}/billing/portal` | Returns `url` | done |
| `syncAccountBilling` | (new, DAN-627) | `POST /accounts/{account_id}/billing/sync` | → `AccountBilling`; called once on `?checkout=done`, then `fetchAccountBilling` every 2 s until `active` (30 tries) | done |
| `fetchStaffBilling` | (new, DAN-627) | `GET /staff/accounts/{account_id}/billing` | → `StaffBilling`: the above plus `account_id`, the override's `note`, the provider ids, `streams_stopped_at`, `always_review` (absent → `false`) and `over_seats` | done |
| `updateStaffBilling` | (new, DAN-627) | `PATCH /staff/accounts/{account_id}/billing` | Sends a `BillingChange` from `lib/billing.ts`: `startInvoiceChange` (`{source: "invoice", status: "active", camera_seats?, paid_through}`), `recordPaymentChange` (`{paid_through}`), `stopBillingChange` (`{status: "exempt", source: null, paid_through: null}`), `overrideChange` (`{override: {mode, until, note}}`, or `{override: {mode: null}}` to clear). A date input's day is sent as the end of that day in the viewer's time. 409 and 422 show the API's message. `alwaysReviewChange(on)` (`{always_review}`) is the Billing dialog's "Review every camera" switch | done |
| `fetchBillingEvents` | (new, DAN-627) | `GET /staff/accounts/{account_id}/billing/events?limit=50` | The newest 50 ledger rows, not walked further; `id` → `event_id`, `detail: null` → `{}` | done |
| `renameAccount` | `PUT /accounts/{id}` | `PATCH /staff/accounts/{account_id}` | `{name}` | done |
| `deleteAccount` | `DELETE /accounts/{id}` | `DELETE /staff/accounts/{account_id}` | 409 while it owns anything; the counts are no longer in the 409 body (the message says why; read the counts from the list) | done |
| `fetchAdminUsers` | `GET /admin/users?page=&page_size=` | `GET /staff/users?limit=&cursor=` | `{data, next_cursor, total}` instead of page numbers. Not configured is **503** (was 404): `adminGetOrNotConfigured` must treat 503 `unavailable` as "Not configured"; 502 means the sign-in provider is down | done |
| `fetchAdminUserStats` | `GET /admin/users/stats` | `GET /staff/users/stats` | Same fields; 503 as above | done |
| `fetchAdminRoles` | `GET /admin/roles` | `GET /staff/roles` | `{data}`; 503 as above | done |
| `fetchAds` | `GET /ads` | `GET /staff/ads` | Paged; `id`; scope ids `state_id`/`location_id`/`camera_id` with `state_name`/`location_name`/`camera_name`; `impressions`, `clicks` | done |
| `createAd` / `updateAd` / `deleteAd` | `POST /ads`, `PUT`/`DELETE /ads/{id}` | `POST /staff/ads`, `PATCH`/`DELETE /staff/ads/{ad_id}` | Partial edit; in an edit `null` clears `starts_at`, `ends_at` or a scope id. Delete of an ad that has billed is still 409; an unknown id is 404 (was 204) | done |
| `fetchAllPosts` | `GET /posts/all` | `GET /staff/posts` | Paged | done |
| `createPost` / `updatePost` / `deletePost` | `POST /posts`, `PUT`/`DELETE /posts/{id}` | `POST /staff/posts`, `PATCH`/`DELETE /staff/posts/{post_id}` | Same notes as ads | done |
| `fetchAllEvents` | `GET /events/all` | `GET /staff/events` | Paged; the public event shape plus `created_by` | done |
| `createEvent` / `updateEvent` / `deleteEvent` | `POST /events`, `PUT`/`DELETE /events/{id}` | `POST /staff/events`, `PATCH`/`DELETE /staff/events/{event_id}` | `location_id` required, `camera_id` optional | done |
| `fetchAudioStations` | `GET /audio/stations/all` | `GET /staff/audio-stations` | Paged | done |
| `createAudioStation` / `updateAudioStation` / `deleteAudioStation` | `POST /audio/stations`, `PUT`/`DELETE /audio/stations/{id}` | `POST /staff/audio-stations`, `PATCH`/`DELETE /staff/audio-stations/{station_id}` | | done |
| `fetchSubmissions` | `GET /submissions?kind=a,b` | `GET /staff/submissions?kind=a,b` | `{data}`, newest 200; `kind` comma-separated as before, most 10 | done |
| `markSubmissionHandled` | `PATCH /submissions/{id}` | `PATCH /staff/submissions/{submission_id}` | `{handled}` | done |
| `fetchStreams` | `GET /streams` | `GET /staff/streams` | `{data}`; snake_case: `id` (was `streamId`), `hls_url`, `runtime_seconds`, `bitrate_kbit`, `memory_mb`, `cpu_usage` | done |
| `createStream` | `POST /streams` | `POST /staff/streams` | `{name, rtsp_url}` (was `rtspUrl`); 409 for a name in use | done |
| `deleteStream` | `DELETE /streams/{id}` | `DELETE /staff/streams/{stream_id}` | | done |
| `restartStream` | `POST /streams/{id}/restart` | `POST /staff/streams/{stream_id}/restart` | | done |

## Media, stays

These keep their unversioned routes. They are files, redirects and playback,
not JSON operations, and third parties hold their addresses.

| Web function or place | Route | Why | Status |
| --- | --- | --- | --- |
| `fetchStreamToken` (`StreamPlayer`) | `GET /api/videos/{id}/stream-token` | Playback; sends the bearer for a private camera as now | stays |
| `StreamPlayer` manifests and segments | `/api/hls/{id}/...` | Playback | stays |
| `StreamPlayer` `proxied()` | `/api/stream-proxy?url=` | Playback of an outside or raw source (web-server route) | stays |
| `lib/seo.ts`, posters | `/api/hls/{id}/poster.jpg` | Image; v1's `poster_url` is this address | stays |
| `lib/stills.ts`, embed route, `CamerasPanel` | `/api/videos/{state}/{sub}/{slug}/snapshot.jpg` | Image; the stable address Windy and Ventusky use. v1's `still_url` is this address | stays |
| `CamerasPanel` directory link | `/api/videos/{state}/{sub}/{slug}/stream.m3u8` | Redirect for outside players | stays |
| Archive frames on public pages | `/api/snapshots/{id}/{day}/{HHMM}.jpg` | Image | stays |
| `fetchPrivateImage`, `privateVideoPath` | `/api/private/videos/{id}/snapshot.jpg`, `/frames/{day}/{HHMM}.jpg` | Image with the bearer | stays |
| `uploadAsset` | `POST /api/uploads`, files at `/api/uploads/<file>` | Multipart upload | stays |
| `adClickUrl` | `GET /api/ads/{id}/click` | Redirect that records the click | stays |
| `routes/api.$.ts` | the `/api/*` proxy itself | Already forwards `/api/v1/*` | stays |

## What v1 gained in this step

Only what the mapping showed missing:

- `POST /accounts/personal` (`ensure-personal-account`).
- `limits` on each account in `GET /accounts`.
- `location_status` and `projection` on every `Camera` (they were on the staff
  shape only).

## How the web step settled the open points

- `/_site/*` is built (`web-next/src/routes/[_]site.$.ts`, allow-list in
  `lib/v1/siteRoutes.ts`). `SITE_API_KEY` must be set on **both** services
  before this version is deployed: `web-next` answers 500 without it in
  production, and the API answers 401 to the website without it.
- Lists the web app reads whole (all cameras for the sitemap and search, the
  staff lists) follow the cursor, 200 rows a request (catalogue posts: 100).
  Catalogue responses are cached for 5 minutes, so the cost is on the first
  read.
- `/notes?page=N` keeps page numbers: the client reads from the first cursor
  page up to the one asked for. Fine for a small blog; a deep archive would
  want the cursor in the address instead.
- The owner dashboard and Overwatch read cameras and locations per account,
  one pair of calls for each account the person is in. Camera status is asked
  for the account on the wall only.
- The staff users table pages by cursor (Next / Previous keeps the cursors it
  has seen); there are no page numbers.
- `/dashboard/cameras/{id}` asks `GET /cameras/{id}` once instead of searching
  the member list and then the staff list.
- A member editing a location sends `host.since` back unchanged (the form has
  no field for it; the old route cleared it silently).
- The website's allowance is 1800 requests a minute for each visitor
  (`SITE_RATE_LIMIT` on the API; it was 300 at first). One server-rendered
  page makes about 6 to 15 catalogue calls, so that is 120 pages a minute or
  more from one address, above what a search crawler reads.
- The visitor is the address the proxy in front of `web-next` saw:
  `X-Real-IP`, else the last hop of `X-Forwarded-For`. The first hop was read
  at first, which a client can forge when the proxy appends.
- No further API change was needed in the move.
- Deploy order stays api first, then web-next.
