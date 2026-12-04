# NationCam HTTP API audit

Date: 2026-12-03. Branch `daniel/dan-584-api-audit`, cut from `origin/main`. No code was changed; this file is the only output.

Paths are relative to the repository root. Line numbers refer to the files as they are on this branch.

## What was read and what was not

Read in full: `AGENTS.md` (sections on auth, Logto management, stream management, Home), `api/internal/handler/router.go`, `api/cmd/server/main.go`, everything in `api/internal/middleware/` (non-test), `api/internal/handler/{json,cached,access,health,state,video,stream,admin_users,status}.go`, `api/go.mod`, `api/sqlc.yaml`, `web-next/src/routes/api.$.ts`, `web-next/src/lib/wall.ts`, `web-next/src/components/LogtoProvider.tsx`.

Read in part (handler signatures, doc comments, request/response types, auth checks, error writes): the remaining non-test files in `api/internal/handler/`, `api/sql/queries/accounts.sql`, `api/internal/db/models.go`, `web-next/src/lib/api.ts` (every exported function and its path), and the `web-next` routes and components named in the text below.

Not read: handler test files, `api/internal/{restreamer,logtoadmin,lightning,archive,dewarp,cache}` beyond single lines cited, `api/sql/schema.sql` beyond two lines, most `web-next` components line by line, the legacy `web/` app (out of scope), `docker-compose.yml`, the Coolify deployment, and the Logto console configuration. Nothing was run: no server, no tests, no calls to any host.

Claims marked **(inferred)** follow from what was read but were not confirmed directly.

---

## 1. Short version

- The API has **104 operations** (route registrations), all unversioned, served at `/api/...` through the web app's proxy. 8 of them exist only when optional services are configured.
- The web app is already close to a wrapper for data: it has no database access of its own, and every page loads through the same API a third party would call. 100 of the 104 operations are used by the interface.
- What is missing is everything that makes an API a product: no version in the path, no OpenAPI description, no per-account tokens or scopes (only "signed in", "admin", and two shared secrets), no request ids, no uniform error format, three different paging styles, no content-type checks, no webhooks, no MCP endpoint.
- Sign-in is tied to Logto in the token check, the user list, the web app, and the user ids stored in the database. Moving to Authentik touches all four.
- One thing to fix regardless of this project: the stream-management and user-list endpoints accept **any signed-in user**, not only admins (section 5.4).
- Rough size (estimate): 6 to 9 weeks of focused work for versioning, generated spec, tokens with scopes, uniform errors/paging, and a generated docs page. Webhooks and the MCP endpoint are a further 2 to 3 weeks.

---

## 2. Inventory

### 2.1 Count and cross-check

- Route registrations in `api/internal/handler/router.go`: **100** (counted by matching `.Get("`, `.Post("`, `.Put("`, `.Patch("`, `.Delete("`: 50 GET, 23 POST, 15 PUT, 1 PATCH, 11 DELETE).
- Route registrations in `mountPrivateRoutes`, `api/internal/handler/private.go:74-77`: **4**.
- No other file registers routes (searched `api/internal` and `api/cmd`).
- Total registrations: **104**. Rows in the tables below: **104**.

Conditional mounts: the 5 `/streams` routes exist only when `RESTREAMER_URL` and `STREAMER_API_KEY` are set (`router.go:94`); the 3 `/admin` routes only when the Logto machine-to-machine app is configured (`router.go:179`).

All paths below are as the Go router sees them. The public URL is the same path with `/api` in front; `web-next/src/routes/api.$.ts:23` strips `/api` and forwards.

### 2.2 Who may call: the labels used

| Label | Meaning in code |
| --- | --- |
| public | no middleware beyond the global ones; no token needed |
| user | `mw.RequireUser`: any valid Logto token with a `sub` (`middleware/auth.go:99-107`) |
| member | user, plus `CanViewCamera` in the handler (`handler/access.go:38`) |
| account admin | user, plus `requireAccountAdmin` / `loadManagedAccount` in the handler (`access.go:87`, `accounts.go:162`); a NationCam admin also passes `loadManagedAccount` (`accounts.go:176`) |
| NC admin | `mw.RequireAdmin`: token `scope` claim contains `admin` (`auth.go:79-90`) |
| key or user | `mw.RequireAPIKeyOrAdmin`: shared secret in `X-API-Key` or `?apikey=`, **or any signed-in user** (`middleware/apikey.go:43-67`); see 5.4 |
| signed URL | HMAC signature or player token checked in the handler (`handler/hls.go:332-359`) |

"Web caller" cites `web-next/src/lib/api.ts` as `api.ts:line` unless another file is named.

### 2.3 Health (1)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/health` | `Health` health.go:11 | public | Pings Postgres and Redis | none | none |

### 2.4 Locations: states (6)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/states` | `ListStates` state.go:17 | public | All states with camera counts (cached) | none | `fetchStates` api.ts:286 |
| GET | `/states/{slug}` | `GetState` state.go:29 | public | One state | none | `fetchStateBySlug` api.ts:290 |
| POST | `/states` | `CreateState` state.go:179 | NC admin | Create state | `{name, description, upcoming, hero_url, hero_kind, logo_url, sponsor_url, sponsor_link, title_url, tourism_name, tourism_url, about}` (state.go:170, branding.go:8, about.go:17) | `createState` api.ts:294 |
| PUT | `/states/{id}` | `UpdateState` state.go:110 | NC admin | Replace state | same as create (state.go:100) | `updateState` api.ts:311 |
| DELETE | `/states/{slug}` | `DeleteState` state.go:46 | NC admin | Delete state, cascades | none | `deleteState` api.ts:329 |
| GET | `/states/paginated` | `ListStatesPaginated` state.go:73 | NC admin | Paged list | none (`?page&per_page`) | `fetchStatesPaginated` api.ts:336 exists but nothing calls it |

### 2.5 Locations: sublocations (10)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/states/{slug}/sublocations` | `ListSublocationsByState` sublocation.go:15 | public | Locations in a state | none | `fetchSublocationsByState` api.ts:349 |
| GET | `/sublocations/{slug}` | `GetSublocation` sublocation.go:39 | public | One location | none | `fetchSublocationBySlug` api.ts:355 |
| POST | `/sublocations` | `CreateSublocation` sublocation.go:209 | NC admin | Create location | `{name, description, state_id}` + branding + `about` + host fields `{lat, lng, host_name, host_url, host_since, address}` (host.go:14) + `{noaa_station_id, usgs_site_id}` (conditions_override.go:17); struct at sublocation.go:198 | `createSublocation` api.ts:476 |
| PUT | `/sublocations/{id}` | `UpdateSublocation` sublocation.go:122 | NC admin | Replace location | same (sublocation.go:111) | `updateSublocation` api.ts:495 |
| DELETE | `/sublocations/{id}` | `DeleteSublocation` sublocation.go:56 | NC admin | Delete location | none | `deleteSublocation` api.ts:515 |
| GET | `/sublocations/paginated` | `ListSublocationsPaginated` sublocation.go:84 | NC admin | Paged list, every status and visibility | none | `fetchSublocationsPaginated` api.ts:522 via `fetchAllSublocationsAdmin` api.ts:682 |
| PUT | `/sublocations/{id}/visibility` | `SetSublocationVisibility` private.go:325 | NC admin | Public or private | `{visibility}` (private.go:277) | `setSublocationVisibility` api.ts:639 |
| PUT | `/sublocations/{id}/account` | `AssignSublocationAccount` accounts.go:683 | NC admin | Move location and its cameras to an account | `{account_id}` (accounts.go:619) | `moveSublocationToAccount` api.ts:1374 |
| POST | `/sublocations/{id}/approve` | `ApproveSublocation` review.go:188 | NC admin | pending to approved | none | `approveSublocation` api.ts:1409 |
| POST | `/sublocations/{id}/reject` | `RejectSublocation` review.go:222 | NC admin | pending to rejected, with its pending cameras | `{note}` (review.go:49) | `rejectSublocation` api.ts:1421 |

### 2.6 Weather, lightning, alerts (4)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/sublocations/{slug}/weather` | `GetWeather` weather.go:608 | public | Current conditions (Open-Meteo, server-side) | none | `fetchWeather` api.ts:365 |
| GET | `/sublocations/{slug}/conditions` | `GetConditions` conditions.go:656 | public | 3-day forecast, tides, river stage | none | `fetchConditions` api.ts:374 |
| GET | `/sublocations/{slug}/lightning` | `GetLightning` lightning.go:55 | public | Lightning status from NOAA GLM | none | `fetchLightning` api.ts:449 |
| GET | `/sublocations/{slug}/alerts` | `GetAlerts` alerts.go:228 | public | Active NWS alerts | none | `fetchAlerts` api.ts:470 |

### 2.7 Cameras / videos and review (14)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/videos` | `ListVideos` video.go:17 | public | Active public cameras; `?state_id`, `?sublocation_id`, `?sort=views\|newest` | none | `fetchVideos` api.ts:540, `fetchVideosByState` :547, `fetchVideosBySublocation` :553 |
| GET | `/videos/{stateSlug}/{sublocationSlug}/{slug}` | `GetVideo` video.go:135 | public | Camera page payload plus related cameras; counts a view | none | `fetchCamera` api.ts:1014 |
| GET | `/videos/{stateSlug}/{sublocationSlug}/{slug}/snapshot.jpg` | `CameraSnapshot` snapshot.go:53 | public | Latest watermarked still (JPEG) | none | `web-next/src/lib/stills.ts:16`, `components/admin/CamerasPanel.tsx:674`, embed route :279 |
| GET | `/videos/{stateSlug}/{sublocationSlug}/{slug}/stream.m3u8` | `CameraStream` snapshot.go:115 | public | 302 to a signed manifest URL | none | not fetched; shown as a link to copy at `CamerasPanel.tsx:678` |
| POST | `/videos` | `CreateVideo` video.go:364 | NC admin | Create camera | `{title, src, type, state_id, sublocation_id, status, about}` (video.go:353) | `createVideo` api.ts:566 |
| PUT | `/videos/{id}` | `UpdateVideo` video.go:282 | NC admin | Replace camera | same (video.go:271) | `updateVideo` api.ts:585 |
| DELETE | `/videos/{id}` | `DeleteVideo` video.go:216 | NC admin | Delete camera row | none | `deleteVideo` api.ts:559 |
| GET | `/videos/paginated` | `ListVideosPaginated` video.go:244 | NC admin | Paged list, every status and visibility | none | `fetchVideosPaginated` api.ts:690 via `fetchAllVideosAdmin` :673 |
| PUT | `/videos/{id}/visibility` | `SetVideoVisibility` private.go:303 | NC admin | Public or private | `{visibility}` | `setVideoVisibility` api.ts:606 |
| PUT | `/videos/{id}/projection` | `SetVideoProjection` private.go:364 | NC admin | Set or clear dewarp projection | `{projection: {profile, ...} \| null}` (private.go:355) | `setVideoProjection` api.ts:624 |
| PUT | `/videos/{id}/account` | `AssignVideoAccount` accounts.go:645 | NC admin | Move camera to an account | `{account_id}` | `moveVideoToAccount` api.ts:1360 |
| GET | `/review` | `ReviewQueue` review.go:29 | NC admin | Pending locations and cameras | none | `fetchReviewQueue` api.ts:1390 |
| POST | `/videos/{id}/approve` | `ApproveVideo` review.go:100 | NC admin | pending to active | none | `approveVideo` api.ts:1394 |
| POST | `/videos/{id}/reject` | `RejectVideo` review.go:147 | NC admin | to rejected, stops the stream | `{note}` | `rejectVideo` api.ts:1401 |

### 2.8 HLS, stream tokens, proxy (5)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/videos/{id}/stream-token` | `HLSStreamToken` hlssign.go:254 | public for a public camera; member for a private one (hlssign.go:292-307) | Short-lived player token and signed manifest URL | none | `fetchStreamToken` api.ts:433 |
| GET | `/hls/{video_id}/index.m3u8` | `manifest` closure hls.go:402 (built by `HLS` hls.go:236) | signed URL, or player token plus allowed Referer | Proxied manifest | none | the player, via `watchSrc` api.ts:422 |
| GET | `/hls/{video_id}/{segment}` | `segment` closure hls.go:410 | same | Proxied segments and playlists | none | the player (hls.js) |
| GET | `/hls/{video_id}/poster.jpg` | `poster` closure hls.go:429 | public | Poster image | none | `web-next/src/lib/seo.ts:31` |
| GET | `/stream-proxy?url=` | `StreamProxy` proxy.go:96 | public; host must be a known camera source (proxy.go:126) | CORS proxy for external HLS | none | `components/StreamPlayer.tsx:112` |

### 2.9 Archive / snapshots (7)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/videos/{stateSlug}/{sublocationSlug}/{slug}/frames` | `ListFrames` frames.go:34 | public | Archived stills for one day (`?day=YYYY-MM-DD`) | none | `fetchFrames` api.ts:1031 |
| GET | `/videos/{stateSlug}/{sublocationSlug}/{slug}/frames/days` | `ListFrameDays` frames.go:67 | public | Days that have stills | none | `fetchFrameDays` api.ts:1044 |
| GET | `/snapshots/*` | `ServeSnapshots` frames.go:106 | public; private cameras 404 | Archived JPEG files | none | URLs returned by the frames listing; `stills.ts:20` |
| GET | `/private/videos/{id}/snapshot.jpg` | `privateSnapshot` private.go:107 | member | Latest still of a camera the caller can view | none | `components/wall/WallTile.tsx:136`, `routes/dashboard_.cameras.$videoId.tsx:263` through `fetchPrivateImage` api.ts:1069 |
| GET | `/private/videos/{id}/frames` | `privateFrames` private.go:189 | member | Frames listing | none | `fetchPrivateFrames` api.ts:1094 |
| GET | `/private/videos/{id}/frames/days` | `privateFrameDays` private.go:217 | member | Days listing | none | `fetchPrivateFrameDays` api.ts:1081 |
| GET | `/private/videos/{id}/frames/{day}/{file}` | `privateFrameFile` private.go:240 | member | One archived JPEG | none | `fetchPrivateImage` api.ts:1069 with URLs from the listing |

### 2.10 Uploads (2)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/uploads/*` | `ServeUploads` upload.go:115 | public | Uploaded branding files | none | by URL stored in branding fields **(inferred)**; no fetch call |
| POST | `/uploads` | `UploadAsset` upload.go:52 | NC admin | Store one image or webm, returns `{url}` | `multipart/form-data`, field `file` (upload.go:56), 20 MB cap | `uploadAsset` api.ts:261 |

### 2.11 Audio (5)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/audio/stations` | `AudioStations` audio.go:53 | public | Stations for the player (`?video_id`) | none | `components/StreamPlayer.tsx:702` (direct fetch, not in api.ts) |
| GET | `/audio/stations/all` | `ListAudioStations` audio.go:194 | NC admin | All stored stations | none | `fetchAudioStations` api.ts:982 |
| POST | `/audio/stations` | `CreateAudioStation` audio.go:246 | NC admin | Create | `{name, stream_url, enabled, sort_order, state_id, sublocation_id}` (audio.go:205) | `createAudioStation` api.ts:988 |
| PUT | `/audio/stations/{id}` | `UpdateAudioStation` audio.go:277 | NC admin | Replace | same | `updateAudioStation` api.ts:995 |
| DELETE | `/audio/stations/{id}` | `DeleteAudioStation` audio.go:315 | NC admin | Delete | none | `deleteAudioStation` api.ts:1003 |

### 2.12 Streams: Restreamer ingest (5, conditional)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/streams/` | `ListStreams` stream.go:100 | key or user | All ingest processes with state | none | `fetchStreams` api.ts:703 |
| POST | `/streams/` | `CreateStream` stream.go:27 | key or user; 10/min global | Create RTSP-to-HLS ingest | `{name, rtspUrl}` (stream.go:17) | `createStream` api.ts:709 |
| GET | `/streams/{id}` | `GetStream` stream.go:140 | key or user | One process state | none | none |
| DELETE | `/streams/{id}` | `DeleteStream` stream.go:165 | key or user | Delete process | none | `deleteStream` api.ts:720 |
| POST | `/streams/{id}/restart` | `RestartStream` stream.go:184 | key or user | Stop then start | none | `restartStream` api.ts:727 |

### 2.13 Ads (8)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/ads/next` | `AdsNext` ad.go:39 | public | Pre-roll ad for a camera, or 204 | none | `fetchNextAd` api.ts:786 |
| GET | `/ads/banner` | `AdsBanner` ad.go:57 | public | Banner for a page slot, or 204 | none | `fetchBannerAd` api.ts:790 |
| POST | `/ads/{id}/impression` | `RecordAdImpression` ad.go:197 | public | Record an impression (`?video_id`) | none | `recordAdImpression` api.ts:808 |
| GET | `/ads/{id}/click` | `RecordAdClick` ad.go:213 | public | Record a click, 302 to advertiser | none | `adClickUrl` api.ts:820 (used as a link) |
| GET | `/ads` | `ListAds` ad.go:294 | NC admin | All ads with counts | none | `fetchAds` api.ts:736 |
| POST | `/ads` | `CreateAd` ad.go:399 | NC admin | Create | `{name, type, video_url, html_code, placement, click_url, weight, starts_at, ends_at, enabled, is_override, state_id, sublocation_id, video_id}` (ad.go:305) | `createAd` api.ts:740 |
| PUT | `/ads/{id}` | `UpdateAd` ad.go:439 | NC admin | Replace | same | `updateAd` api.ts:747 |
| DELETE | `/ads/{id}` | `DeleteAd` ad.go:487 | NC admin | Delete | none | `deleteAd` api.ts:755 |

### 2.14 Submissions (3)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| POST | `/submissions` | `CreateSubmission` submission.go:197 | public; 30/min global (router.go:123) | Contact and quote forms; answers `{ok:true}` | `{name, email, message, kind, company, phone, site_city, site_state, details}` (submission.go:50) | `submitContact` api.ts:832 |
| GET | `/submissions` | `ListSubmissions` submission.go:238 | NC admin | Latest 200, `?kind=a,b` | none | `fetchSubmissions` api.ts:839 |
| PATCH | `/submissions/{id}` | `UpdateSubmission` submission.go:267 | NC admin | Set handled flag | `{handled}` (submission.go:262) | `markSubmissionHandled` api.ts:848 |

### 2.15 Field notes / posts (6)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/posts` | `ListPosts` post.go:124 | public | Published posts (`?limit&offset`), or scoped top 3 | none | `fetchPosts` api.ts:859, `fetchRelatedPosts` :881 |
| GET | `/posts/{slug}` | `GetPostBySlug` post.go:221 | public | One published post | none | `fetchPostBySlug` api.ts:871 |
| GET | `/posts/all` | `ListAllPosts` post.go:244 | NC admin | Every post, any status | none | `fetchAllPosts` api.ts:896 |
| POST | `/posts` | `CreatePost` post.go:267 | NC admin | Create | `{title, body_md, excerpt, cover_url, status, state_id, sublocation_id, video_id}` (post.go:40) | `createPost` api.ts:902 |
| PUT | `/posts/{id}` | `UpdatePost` post.go:304 | NC admin | Replace | same | `updatePost` api.ts:909 |
| DELETE | `/posts/{id}` | `DeletePost` post.go:352 | NC admin | Delete | none | `deletePost` api.ts:917 |

### 2.16 Events (5)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/events` | `ListEvents` event.go:112 | public | Upcoming events, sitewide or scoped | none | `fetchUpcomingEvents` api.ts:929, `fetchUpcomingEventsFor` :938 |
| GET | `/events/all` | `ListAllEvents` event.go:175 | NC admin | Every event | none | `fetchAllEvents` api.ts:951 |
| POST | `/events` | `CreateEvent` event.go:187 | NC admin | Create | `{title, description_md, starts_at, ends_at, url, sublocation_id, video_id}` (event.go:32) | `createEvent` api.ts:957 |
| PUT | `/events/{id}` | `UpdateEvent` event.go:226 | NC admin | Replace | same | `updateEvent` api.ts:964 |
| DELETE | `/events/{id}` | `DeleteEvent` event.go:271 | NC admin | Delete | none | `deleteEvent` api.ts:972 |

### 2.17 Admin: Logto users and roles (3, conditional)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/admin/users` | `AdminListUsers` admin_users.go:161 | key or user | Page of Logto users with emails and roles | none (`?page&page_size`) | `fetchAdminUsers` api.ts:1455 |
| GET | `/admin/users/stats` | `AdminUserStats` admin_users.go:204 | key or user | Totals, new in 7 and 30 days, admin count | none | `fetchAdminUserStats` api.ts:1467 |
| GET | `/admin/roles` | `AdminListRoles` admin_users.go:318 | key or user | Logto roles with scopes and user counts | none | `fetchAdminRoles` api.ts:1474 |

### 2.18 Auth / me: owner self-service (13)

All under `r.Route("/me")` with `RequireUser` (`router.go:222-237`). Writes to a row additionally require the caller to be an admin of the row's account (`me.go:20-26`).

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/me/` | `GetMe` me.go:61 | user | User id, admin flag, limits, accounts | none | `fetchMe` api.ts:1161 |
| GET | `/me/sublocations` | `ListMySublocations` me.go:128 | user | Locations visible through the caller's accounts | none | `fetchMySublocations` api.ts:1166 |
| POST | `/me/sublocations` | `CreateMySublocation` me.go:142 | account admin | Create location, status pending | `{name, description, state_id, account_id?, lat, lng, host_name, host_url, host_since, address}` (me.go:93) | `createMySublocation` api.ts:1172 |
| PUT | `/me/sublocations/{id}` | `UpdateMySublocation` me.go:201 | account admin | Edit location | same, `account_id` ignored | `updateMySublocation` api.ts:1179 |
| DELETE | `/me/sublocations/{id}` | `DeleteMySublocation` me.go:251 | account admin | Delete if it has no cameras | none | `deleteMySublocation` api.ts:1194 |
| GET | `/me/videos` | `ListMyVideos` me.go:297 | user | Cameras the caller can view | none | `fetchMyVideos` api.ts:1202 |
| GET | `/me/videos/status` | `ListMyVideoStatus` mestatus.go:94 | user | Live state per camera | none | `fetchMyVideoStatuses` api.ts:1211 |
| POST | `/me/videos` | `CreateMyVideo` me.go:313 | account admin; 10/min global (router.go:231) | Create ingest and camera, status pending | `{title, rtsp_url, sublocation_id, about}` (me.go:279) | `createMyVideo` api.ts:1219 |
| PUT | `/me/videos/{id}` | `UpdateMyVideo` me.go:438 | account admin | Title and about | `{title, about}` (me.go:286) | `updateMyVideo` api.ts:1226 |
| POST | `/me/videos/{id}/pause` | `PauseMyVideo` me.go:483 | account admin | active to paused | none | `pauseMyVideo` api.ts:1235 |
| POST | `/me/videos/{id}/resume` | `ResumeMyVideo` me.go:489 | account admin | paused to active | none | `resumeMyVideo` api.ts:1243 |
| DELETE | `/me/videos/{id}` | `DeleteMyVideo` me.go:540 | account admin | Delete camera and ingest | none | `deleteMyVideo` api.ts:1250 |
| GET | `/me/accounts` | `ListMyAccounts` accounts.go:147 | user | Accounts the caller belongs to | none | `fetchMyAccounts` api.ts:1260 |

### 2.19 Accounts, members, invites (7)

| Method | Path | Handler | Who | What | Body | Web caller |
| --- | --- | --- | --- | --- | --- | --- |
| GET | `/accounts/{id}/members` | `ListAccountMembers` accounts.go:195 | account admin or NC admin | Members with roles and camera picks | none | `fetchAccountMembers` api.ts:1266 |
| PUT | `/accounts/{id}/members/{user_id}` | `UpdateAccountMember` accounts.go:230 | account admin or NC admin | Change role or camera selection | `{role, all_cameras?, video_ids?}` (accounts.go:94) | `updateAccountMember` api.ts:1274 |
| DELETE | `/accounts/{id}/members/{user_id}` | `DeleteAccountMember` accounts.go:300 | account admin, NC admin, or the member themselves (accounts.go:305) | Remove or leave | none | `removeAccountMember` api.ts:1290 |
| POST | `/accounts/{id}/invites` | `CreateInvite` accounts.go:399 | account admin or NC admin | Create single-use invite; token shown once | `{role, all_cameras?, video_ids?}` | `createAccountInvite` api.ts:1304 |
| POST | `/invites/accept` | `AcceptInvite` accounts.go:449 | user; 30/min global (router.go:246) | Join an account | `{token}` (accounts.go:455) | `acceptInvite` api.ts:1328 |
| GET | `/accounts` | `ListAllAccounts` accounts.go:537 | NC admin | Every account with counts | none | `fetchAllAccounts` api.ts:1347 |
| POST | `/accounts` | `CreateAccount` accounts.go:570 | NC admin | Create account with one admin | `{name, admin_user_id?}` (accounts.go:572) | `createAccount` api.ts:1353 |

### 2.20 Areas the brief asked about that have no routes

- **Dewarp**: one route, `PUT /videos/{id}/projection` (in 2.7). The list of known profiles (`dewarp.Profiles()`, `api/internal/dewarp/projection.go:152`) is not exposed by any route.
- **Embed**: no API routes. The embed page is a `web-next` route that uses the public camera, weather and lightning endpoints.
- **Webhooks, token management, OpenAPI, MCP**: none exist.

---

## 3. Interface-only behaviour

The web app has no database or cache client (`web-next/package.json` lists none), and its server loaders call the same functions in `api.ts` against the internal API address (`api.ts:72-87`). So there is no hidden data path. What follows is behaviour that an API consumer cannot get from the API today.

### 3.1 Rules enforced or computed only in the browser or the web server

| Behaviour | Where | Why it matters for API-first |
| --- | --- | --- |
| Admin console access for streams and the user list is decided by the browser | `routes/admin.tsx:121-123` redirects non-admins; the server accepts any signed-in user for these (5.4) | The only admin check for 8 endpoints is in the interface |
| Embed licence rule: a location with a `host_url` may only be framed by that host | `routes/embed.$slug.$sublocationSlug.$cameraSlug.tsx:47-60` (server function at :31) | The page-level rule lives in the web server. The stream itself is separately gated by Referer and signature in the API (`hls.go:332-359`) |
| "Featured camera" for a hub page | `web-next/src/lib/featured.ts:11-19` | Lowest-id active camera, picked client-side from the list |
| Construction quote pricing | `web-next/src/lib/constructionPricing.ts`, packed into the submission at `components/construction/QuoteForm.tsx:57-113` | Prices and estimate are computed in the browser and stored as submitted text and `details`; the API validates nothing about them |
| Pre-roll frequency cap (one ad per camera per 30 minutes) | `components/PrerollGate.tsx:7,69,164` | Kept in localStorage; the API serves an ad on every call |
| Dewarp of live video | `web-next/src/lib/dewarp/` (fragment shader); profile numbers are a copy of the Go table (`lib/dewarp/projection.ts:12-14`) | Stills are dewarped by the API; live video is dewarped only by the web player. An API consumer gets the raw stream plus the projection JSON |
| Sitemap contents | `routes/sitemap[.]xml.tsx:44-60` | Assembled by the web server from four list calls |
| Required-field checks on owner forms | `components/owner/MyCamerasPanel.tsx:104`, `MyLocationsPanel.tsx:146` | Duplicates of server rules (`me.go:111-124`, `me.go:330`), not extra rules. Listed for completeness |

### 3.2 Data assembled from several calls

| Behaviour | Where | Missing endpoint |
| --- | --- | --- |
| Opening one camera in the dashboard fetches every camera and searches the list | `routes/dashboard_.cameras.$videoId.tsx:148-157` (`/me/videos`, then all pages of `/videos/paginated`) | No `GET` for one camera by id for a member or admin |
| Admin console loads every camera and every location by walking 500-row pages | `api.ts:659-688` | No filtering or search on the admin lists |
| Command center wall: cameras filtered by account, grouped by location, paged, with at most 4 live players | `routes/dashboard_.command-center.tsx:142-230`, `lib/wall.ts:9-23` | Reproducible from `/me/accounts`, `/me/videos`, `/me/videos/status`; the grouping and limits are presentation, but there is no per-account camera list |
| Member lists show raw user ids | `components/owner/MembersPanel.tsx:274` | The API returns `user_id` only (`accounts.go:71-79`); no name or email for a member |

### 3.3 State kept only in the browser

| Key | Where | What |
| --- | --- | --- |
| `nationcam.wall.layout`, `nationcam.wall.account` | `lib/wall.ts:36-37` | Wall layout size and chosen account |
| `nationcam:recent-cameras` | `hooks/useRecentCameras.ts:4` | Recently viewed cameras |
| `nationcam.submissions.tab`, `nationcam.submissions.showHandled` | `components/SubmissionsInbox.tsx:52,72` | Admin inbox view choices |
| pre-roll cap keys | `components/PrerollGate.tsx:16` | Last ad time per camera |
| `theme` | `components/ThemeProvider.tsx:39,48` | Light or dark |
| `nc_signed_in` | `lib/authHint.ts:6` | Hint that a session exists |
| `nc_invite_token` (sessionStorage) | `lib/inviteToken.ts:6` | Invite token parked across sign-in |
| Logto session and tokens | `@logto/react` | Stored by the SDK in the browser **(inferred from the SDK being used client-side; storage location not read)** |

None of these have a server-side equivalent. If wall layouts or preferences should follow a user across devices or be settable by API, they need endpoints.

### 3.4 Direct calls from the browser to third parties

| Target | Where | Purpose |
| --- | --- | --- |
| Logto (`auth.nationcam.com`) | `components/LogtoProvider.tsx:4-11`, `components/auth/LogtoAuthSync.tsx:83,103`, `components/UserMenu.tsx:14` | Sign-in, tokens, and the user's name, email and picture, which come from the ID token and never from the API |
| PostHog (`us.i.posthog.com`) | `lib/posthog.tsx:29-30` | Analytics |
| Google AdSense | `routes/__root.tsx:130` | Ad script |
| Google Fonts | `routes/__root.tsx:44,52` | Fonts |
| Windy | `components/NowPanel.tsx:769` | Embedded wind map iframe |
| Google Maps | `components/SublocationPage.tsx:713` | Outbound link only |
| External HLS hosts | `components/StreamPlayer.tsx:112` goes through `/api/stream-proxy`; cameras whose source is not on Restreamer may also be played directly **(inferred from `hls.go:388-391`: "External sources are played directly")** | Video |

Weather, tides, river, lightning, NWS alerts and AzuraCast are all fetched server-side by the API, not by the browser.

### 3.5 Server-side loaders

Route loaders (`routes/index.tsx:30`, `routes/locations/*.tsx`, `routes/events.tsx:76`, `routes/notes.*.tsx`, `routes/cameras.*.tsx`, the embed route :112) call `api.ts` functions. On the server those resolve to `API_URL`, the internal API address (`api.ts:72-84`), which is the same router without the public proxy hop. No loader touches the database or another internal service. The only server function is `getFrameContext` (embed route :31), which reads two request headers.

---

## 4. Endpoints the interface does not use

| Endpoint | Status | Notes |
| --- | --- | --- |
| `GET /health` | machine | Health check; no web caller. Used by the container platform **(inferred, deployment config not read)** |
| `GET /streams/{id}` | no caller | The console lists, creates, deletes and restarts but never reads one stream |
| `GET /states/paginated` | dead in the interface | `fetchStatesPaginated` (api.ts:336) has no caller |
| `GET /videos/.../stream.m3u8` | external | For third-party directories; the console only displays the URL (`CamerasPanel.tsx:678`) |
| `GET /videos/.../snapshot.jpg` | both | Used by the interface and intended for directories such as Windy (`snapshot.go:49-52`) |
| `/streams/*` with `X-API-Key` | machine path | `STREAMER_API_KEY`, "external tools" (`router.go:93`) |
| `/admin/*` with `X-API-Key` | machine path | `OPS_API_KEY`, used by "Home" (`AGENTS.md:857-859`) |

Everything else has a caller in `web-next`. I did not search outside this repository for other consumers (for example the camera-provisioning tool in the `ncstreamer` project); the owner should confirm what else calls these.

---

## 5. Authentication today

### 5.1 How a request is authenticated

1. `auth.Authenticate` runs on every request (`router.go:32`). It reads `Authorization: Bearer <token>` (`auth.go:259-265`). No cookies are read anywhere in the API.
2. The token is a Logto-issued JWT. It is verified against keys fetched from `{LOGTO_ENDPOINT}/oidc/jwks`, cached for one hour (`auth.go:47-49`, `auth.go:226-256`). Accepted algorithms: RS256, ES256, ES384 (`auth.go:172`). Checks: `exp` required, `nbf`, `iss` equal to `{LOGTO_ENDPOINT}/oidc`, and `aud` containing `LOGTO_API_RESOURCE` (`auth.go:194-222`). The `aud` check is skipped when `LOGTO_API_RESOURCE` is empty (`auth.go:210`).
3. On success the `sub` and the raw `scope` string go into the request context (`auth.go:71-72`).
4. **A missing or invalid token is not rejected here.** The request continues as anonymous (`auth.go:59-69`). Rejection happens only if a later guard requires a user. Consequence: a public endpoint called with an expired or malformed token answers 200, not 401.

### 5.2 How a request is authorised

| Check | Where | Rule |
| --- | --- | --- |
| Signed-in user | `RequireUser` auth.go:99 | context has a `sub`; else 401 |
| NationCam admin | `RequireAdmin` auth.go:79, `IsAdmin` auth.go:118 | `scope` claim contains the word `admin`; else 403 |
| Account role | `accountRole` access.go:69, `requireAccountAdmin` access.go:87, `loadManagedAccount` accounts.go:162 | row in `account_members` for `(account_id, sub)`; done inside handlers, not middleware |
| Camera view | `CanViewCamera` access.go:38 | NC admin, account admin, viewer with all cameras, or viewer with that camera picked |
| Shared secret | `RequireAPIKeyOrAdmin` apikey.go:43 | `X-API-Key` header or `?apikey=` query equals `STREAMER_API_KEY` (streams) or `OPS_API_KEY` (admin), constant-time compare |
| Stream access | `hlsGuard` hls.go:332 | HMAC-SHA256 over (video id, file, expiry) with `HLS_SIGNING_KEY`, as `?exp=&sig=` or as `X-HLS-Token` plus an allowed Referer/Origin (`hlssign.go:22-48`) |
| Invite | `AcceptInvite` accounts.go:449 | random 32-byte token, only its SHA-256 stored (`accounts.go:380-393`), single use, 7 days |

Roles in effect: anonymous, signed-in user, account viewer, account admin, NationCam admin, holder of a shared secret. There is exactly one permission scope: `admin` (`auth.go:30`).

### 5.3 Machine tokens and API keys

- There is no per-account or per-user API token. No table, no issuing endpoint, no hashing, no revocation.
- The two shared secrets (`STREAMER_API_KEY`, `OPS_API_KEY`, `config` lines 81 and 87) are environment variables, one value each for the whole deployment, with no identity, no scope, no rotation mechanism and no audit trail.
- The closest existing pattern to "token shown once" is the invite token (`accounts.go:395-398`): random value, hash stored, plain value returned once. Per-account API tokens can reuse that pattern.
- `RequireAPIKey` (key only, `apikey.go:12`) is defined but not used by the router.

### 5.4 Under-protected today

`RequireAPIKeyOrAdmin` does not check for admin. Its fallback passes any request with a user id in context (`apikey.go:57-61`). `RequireAdmin` is not applied to these groups (`router.go:97`, `router.go:181`), and the handlers do no further check (`stream.go:27-200`, `admin_users.go:161-375`; `IsAdmin` is called only at `accounts.go:176`, `me.go:73`, `hlssign.go:298`, `private.go:90`, `auth.go:81`).

Effect: any signed-in account can list, create, delete and restart every Restreamer ingest (`/streams/*`), and can read every user's name, email, roles and sign-in time (`/admin/users`). Owner self-service means people outside NationCam hold accounts (`me.go:20-26`); whether sign-up is open to the public was not confirmed (Logto console not read). `AGENTS.md:874-877` documents this behaviour as intended ("either a signed-in Logto user or the `X-API-Key`"), so it is a design decision rather than a slip, but the interface hides these panels from non-admins (`admin.tsx:121-123`), which suggests admin-only was the intent. Fix is small: require the admin scope when no key is presented.

Also: the shared secret is accepted in the query string (`apikey.go:19-21`, `:51-53`), where it can end up in proxy logs and browser history. The API's own request log records only the path (`logger.go:19`).

### 5.5 What is tied to Logto

| Part | Where | Tied how |
| --- | --- | --- |
| JWKS and issuer URLs | `auth.go:47-49` | Hard-coded Logto paths `/oidc/jwks` and `/oidc` |
| Permission model | `auth.go:30`, `auth.go:118-121` | Reads a space-delimited `scope` claim, which is how Logto conveys API-resource permissions. Authentik would more naturally send groups or a custom claim |
| Audience | `auth.go:210-222`, `LogtoProvider.tsx:7-9` | Logto "API resource" indicator |
| User list and roles | `api/internal/logtoadmin/`, `admin_users.go`, `router.go:179-186`, `main.go:108` | Logto Management API through a machine-to-machine app; response shapes mirror Logto (`admin_users.go:40-74`) |
| Web sign-in | `web-next` dependency `@logto/react` (`package.json:17`), `LogtoProvider.tsx`, `components/auth/LogtoAuthSync.tsx`, `routes/callback.tsx` | SDK, callback flow, ID-token claims for the profile |
| Stored user ids | `owner_id`, `created_by`, `account_members.user_id`, `personal_owner_id`, invite `created_by`/`accepted_by` (`api/sql/schema.sql:181`, `accounts.go:566-569`) | These hold Logto `sub` values. After a move to Authentik the same person has a different `sub`, so every membership and ownership row needs a mapping or a migration |
| Config names | `LOGTO_ENDPOINT`, `LOGTO_API_RESOURCE`, `LOGTO_M2M_APP_ID`, `LOGTO_M2M_APP_SECRET` (`config` lines 74-86) | Naming only |

Not tied to Logto: account membership and roles (own tables), `CanViewCamera`, HLS signing, invites, the shared secrets. If per-account API tokens are built as the API's own mechanism (not as identity-provider tokens), they survive the provider change untouched. That is a reason to build tokens before or independently of the Authentik move.

---

## 6. Consistency

### 6.1 Paths and versioning

- No version anywhere. Routes are mounted at the root of the Go server (`router.go:35-258`); `/api` is added by the web proxy (`web-next/src/routes/api.$.ts:23`).
- The Go API nevertheless emits public URLs with `/api` hard-coded: `hls.go:46`, `private.go:44`, `proxy.go:201`, `upload.go:109`, `archive/store.go:34`, and validates stored URLs against `/api/uploads/` (`branding.go:60`). Introducing `/api/v1` has to keep these working or change them together with stored data.
- Two naming schemes for the same resources: admin routes use numeric ids (`PUT /videos/{id}`), public reads use slugs (`GET /videos/{stateSlug}/{sublocationSlug}/{slug}`), and the two share a prefix. States mix both within one resource: `PUT /states/{id}` but `DELETE /states/{slug}` (`router.go:41-42`).
- List variants are separate paths rather than parameters: `/states` vs `/states/paginated`, `/posts` vs `/posts/all`, `/events` vs `/events/all`, `/audio/stations` vs `/audio/stations/all` (`router.go:43,135,168,87`).
- The resource is called "video" in the API and "camera" in the interface and in error messages (`video.go:144` "camera not found" vs `video.go:316` "video not found").
- Owner and admin versions of the same action live at different paths with different bodies: `POST /videos` (`{src, ...}`) vs `POST /me/videos` (`{rtsp_url, ...}`); `/me/videos/{id}/pause` has no admin equivalent.
- Field casing: snake_case everywhere except `POST /streams`, which takes `rtspUrl` (`stream.go:19`), and the stream responses from `restreamer.StreamResponse` **(casing of those response fields not read)**.
- Actions as sub-paths with POST (`/approve`, `/reject`, `/pause`, `/resume`, `/restart`) are consistent with each other.

### 6.2 Error response shape

Mostly `{"error": "<message>"}` via `writeJSON` (`json.go:9`). Exceptions:

| Shape | Where |
| --- | --- |
| `{"error":"forbidden","detail":"..."}` (error is a code, detail is the message) | `auth.go:85`, `auth.go:102`, `hls.go:324`, `hls.go:355`, `hlssign.go:295` |
| `{"error": "<sentence>"}` (error is the message, no code) | everywhere else, for example `state.go:37` |
| `{"status":"unhealthy","error":"..."}` | `health.go:16-19` |
| `{"error":"...","updated_at":...}` | `lightning.go:43-46,79` |
| Plain text body, not JSON | `frames.go:122`, `frames.go:139`, `frames.go:164` |
| JSON written with `http.Error`, so the header says `text/plain` | `auth.go:85,102`, `proxy.go:116-160` |
| Empty list instead of an error on upstream failure | `alerts.go:223-227`, `audio.go:47-52` |

There is no machine-readable error code, no field-level validation detail, and no request id in the body.

**Internal errors are returned to the caller.** 96 places answer 500 with `err.Error()` (for example `state.go:21`, `video.go:32`, `accounts.go:172`), which exposes database error text. `health.go:18` does the same.

### 6.3 Status codes

In use: 200, 201, 204, 302, 400, 401, 403, 404, 405, 409, 410, 413, 429, 500, 502, 503. Generally sensible. Inconsistencies:

- Unknown id on an admin update: `UpdateState` answers 500 if the row is missing (`state.go:157-160`, re-fetch fails) while `UpdateAd` answers 404 (`ad.go:475`). `DeleteState` answers 204 whether or not the row existed (`state.go:54-68`).
- Bad numeric id: 400 on admin routes (`video.go:221`), 404 on private and HLS routes (`private.go:86`, `hlssign.go:278`) by design, to avoid revealing existence.
- 429 is used both for rate limiting (`ratelimit.go:58`) and for account quota (`me.go:376`, `me.go:390`); no `Retry-After` header on either.
- 422 is never used; all validation failures are 400.
- `GET /ads/{id}/click` changes state on a GET (`ad.go:210-213`); deliberate, documented in the code.
- Public create returns `{ok:true}` with 201 rather than the resource (`submission.go:232`), deliberately.

### 6.4 Pagination

Three styles plus unpaged lists:

| Style | Where | Shape |
| --- | --- | --- |
| `page` / `per_page` (default 100, max 500) | `json.go:29-51`; `/states/paginated`, `/sublocations/paginated`, `/videos/paginated` | `{data, total, page, per_page}` (`json.go:21`) |
| `page` / `page_size` (default 50, max 200) | `admin_users.go:163-167` | `{total, page, page_size, users}` (`admin_users.go:49`) |
| `limit` / `offset` (default 20, max 100) | `post.go:93-110` | `{data, has_more}` (`post.go:115`) |
| Fixed cap, no paging | `/submissions` latest 200 (`submission.go:236`), `/events` limit 50 (`event.go:110`) | bare array |
| Unpaged bare array | `/states`, `/videos`, `/ads`, `/accounts`, `/me/*`, `/streams`, members, etc. | bare array |

No cursor paging, no `Link` headers.

### 6.5 Time formats

- Database timestamps are `time.Time` (sqlc override, `sqlc.yaml`) or `pgtype.Timestamptz` (`db/models.go:33,58`), both of which marshal as RFC 3339. `time.Time` keeps the offset it was scanned with, so UTC is likely but not guaranteed by the code **(inferred; depends on the connection's time zone)**.
- Hand-formatted times are explicit UTC RFC 3339: `hlssign.go:317`, `weather.go:514`, `lightning.go:107`, `admin_users.go:80`.
- Not UTC, not ISO date-times: archive frames use local America/Chicago days and `"HH:MM"` strings (`archive/store.go:50,61-63`, `frames.go:30-33`); weather `sunrise`/`sunset` and forecast `date`/`hour` are strings in the location's time zone **(inferred from field types at `weather.go:80-83`, `conditions.go:43-51,86-92`; formatting code not read)**; `host_since` is a date (`host.go:19`).
- Durations are integer seconds (`hlssign.go:262,269`).

### 6.6 Id formats

- Database rows: 32-bit integers (`video_id`, `account_id`, `invite_id`, ...).
- Users: opaque Logto `sub` strings.
- Streams: UUID strings (`stream.go:72`).
- Public addressing: slugs.
- Primary key names differ per resource (`video_id`, `state_id`, `account_id`) rather than a common `id`; Logto-backed objects use `id` (`admin_users.go:41`).

### 6.7 Content-type enforcement

None. `readJSON` decodes the body without looking at `Content-Type` (`json.go:15-18`); no handler or middleware returns 415. Unknown JSON fields are silently ignored (no `DisallowUnknownFields` outside `dewarp/projection.go:168`). Body size is capped only on `/submissions` (`submission.go:199`) and `/uploads` (`upload.go:54`); every other JSON endpoint reads an unbounded body. `POST /uploads` is multipart, the one legitimate non-JSON request.

### 6.8 Request ids

None. No `X-Request-Id` is read, generated, logged or returned (no match for "request id" in `api/internal` or `api/cmd`). The request log has method, path, status, duration, remote address (`logger.go:17-23`). The chi version in use ships a `RequestID` middleware with header name `X-Request-Id` (confirmed in the module cache: `chi/v5@v5.2.5/middleware/request_id.go:25,67`); it is not wired in.

### 6.9 CORS

One global middleware (`cors.go:10-35`). Allowed origins come from `CORS_ORIGINS`; if that is empty every origin is echoed back (`cors.go:22-24`). No `Allow-Credentials`, which is correct for bearer tokens. `Allow-Methods` omits `PATCH` (`cors.go:26`) although `PATCH /submissions/{id}` exists, and `Allow-Headers` omits `X-HLS-Token` (`cors.go:27`); both work today only because the browser calls same-origin through the proxy. Any `OPTIONS` request gets 204, including for paths that do not exist (`cors.go:30-33`). The stream proxy sets its own permissive headers (`proxy.go:85-87`).

### 6.10 Rate limiting

A hand-written sliding window (`ratelimit.go:9-47`) applied to four routes: `POST /streams` 10/min (`router.go:95,99`), `POST /submissions` 30/min (`router.go:123-124`), `POST /me/videos` 10/min (`router.go:231`), `POST /invites/accept` 30/min (`router.go:246`). Each limiter is one counter for all callers (`ratelimit.go:10-11`; acknowledged at `router.go:120-122`), so one caller can use up the budget for everyone. It is in process memory, so it resets on restart and would not work across replicas. No `Retry-After` or `X-RateLimit-*` headers. Everything else is unlimited. Separate from this, accounts have quotas of 10 cameras and 5 new cameras per 24 hours (`status.go:11-18`).

### 6.11 Caching headers

Redis-cached responses add `X-Cache: HIT` (`cached.go:27`); no `ETag` or `Cache-Control` on JSON except `no-store` on the stream token (`hlssign.go:273`).

---

## 7. How routes are defined, and what that means for OpenAPI

### 7.1 Today

- Router: `github.com/go-chi/chi/v5 v5.2.5` (`api/go.mod`). Other direct dependencies: go-jose, pgx, go-redis, a NetCDF reader. No OpenAPI, validation or schema library.
- Each handler is a constructor returning `http.HandlerFunc` with dependencies closed over (`state.go:17`). Path parameters are read with `chi.URLParam` and parsed by hand (`state.go:112-117`); query parameters with `r.URL.Query()` (`video.go:19-21`).
- Request bodies are unexported structs next to the handler (`state.go:100`, `video.go:353`), some composed by embedding (`sublocation.go:111-119`), a few anonymous inside the handler (`accounts.go:455`, `accounts.go:572`, `accounts.go:619`). Validation is hand-written `normalize()` methods returning a message string (`me.go:111`).
- Responses are whatever is passed to `writeJSON(w, status, any)`. Many are sqlc-generated row types straight from the database layer (`state.go:24` returns `[]db.ListStatesRow`; `me.go:54` embeds `db.ListMyAccountsRow`; `review.go:22-25`). Some of those carry `pgtype.Text`, `pgtype.Float8`, `pgtype.Date`, `pgtype.Timestamptz` fields (14 such fields in `db/models.go`), which serialise through custom `MarshalJSON` methods (confirmed present in `pgx/v5@v5.8.0/pgtype/{text,float8,date,timestamptz}.go`). A reflection-based schema generator would describe these as objects unless told otherwise.
- Authorisation is partly in router middleware (`RequireAdmin`, `RequireUser`) and partly inside handlers (`requireAccountAdmin`, `CanViewCamera`), so the required role is not readable from the route table alone.
- Nothing ties a route to its request type, response type, status codes or required role except the handler body. The human-readable endpoint list in `AGENTS.md:343-445` is maintained by hand.

Conclusion: no spec can be generated from the code as it is. Something has to declare, per operation, the input type, output type, errors and scope. The options differ in where that declaration lives.

### 7.2 Options

I could confirm only chi's features from the local module cache (`chi.Walk` at `chi/v5@v5.2.5/tree.go:833`, `middleware.RequestID`, `middleware.AllowContentType` at `middleware/content_type.go:20`). No OpenAPI library is in the module cache or vendored, so the statements about third-party libraries below are from memory and **not confirmed**; verify each before committing.

**Option A: a typed-operation layer that emits the spec (framework or in-house).**
Each operation is registered as a value: method, path, summary, scope, input struct (path, query, body), output struct, error list. The layer does the decoding, validation, content-type check and error formatting, mounts the handler on chi, and builds the OpenAPI 3.1 document from the same values at startup. `GET /api/v1/openapi.json` serves that document.
- Candidate framework: Huma v2 (`github.com/danielgtaylor/huma/v2`), which as I recall has a chi adapter and emits OpenAPI 3.1. Unconfirmed here.
- In-house alternative: a small `Operation` struct and a generic `Register[In, Out]` helper, with JSON Schema produced by reflection over the structs. Perhaps 500 to 800 lines plus tests. Full control over the error envelope, scopes and MCP export; the cost is owning a schema reflector.
- For: the spec cannot drift, because it is the registration. Uniform errors, 415, request-body limits and scope checks come from one place. The same operation values can be exported as MCP tools later, which is what the owner wants.
- Against: every handler is rewritten from `func(w, r)` to `func(ctx, *In) (*Out, error)`. About 85 JSON operations. Response types must become explicit structs instead of sqlc rows (a good change, but real work). Binary, redirect and streaming endpoints (HLS, JPEGs, uploads, `stream.m3u8`, ad click) need an escape hatch and hand-written spec entries.

**Option B: annotate handlers and generate.**
Keep handlers as they are; add structured comments above each one and run a generator (for example swaggo/swag) in CI.
- For: least code change, fast first result.
- Against: comments are not what the server runs, so drift is possible by construction, which is exactly what the owner wants to rule out. Request types that are anonymous or unexported, and responses that are `any`, must be restated in comments. As I recall this tool family targets Swagger 2.0 / OpenAPI 3.0, with 3.1 support uncertain (unconfirmed). Does nothing for uniform errors, scopes or MCP.

**Option C: hand-written spec with a CI check against the router.**
Write `openapi.yaml` by hand, embed and serve it, and add a Go test that walks the router with `chi.Walk` and fails if a route is missing from the spec or the reverse.
- For: no handler changes; the check is about 50 lines; works for binary and streaming routes equally.
- Against: the check catches missing or extra paths and methods only. Field names, types, status codes and scopes can still drift silently. 104 operations is a lot of YAML to keep right by hand.

### 7.3 Recommendation

Option A, applied only to the new `/api/v1` surface, with Option C's router walk kept as a safety net.

- Build `/api/v1` as a second route tree beside the existing one. Old paths keep their current handlers untouched; v1 handlers are the typed versions and share the same store and helper functions.
- Decide framework vs in-house with a one-day spike on three representative operations: a public list (`GET /videos`), an account-scoped write (`POST /me/videos`), and a member-gated read. The spike must answer: does it emit 3.1; can the error envelope be fully replaced; can a per-operation scope be attached and enforced; how does it treat `pgtype` and `json.RawMessage` fields; can it coexist with raw chi handlers for HLS and images. If the framework fails any of these, write the in-house layer.
- Keep a `chi.Walk` test that asserts every `/api/v1` route has an operation entry and that the unversioned routes are a known frozen list, so nothing new is added to the legacy surface by accident.

---

## 8. Gap list against the target

Sizes are estimates for one developer who knows the codebase. They assume Option A.

| Target property | Today | What closing it takes | Size (estimate) |
| --- | --- | --- | --- |
| Versioned base path `/api/v1` | no. No version; `/api` exists only in the web proxy (`api.$.ts:23`) and in hard-coded strings (6.1) | Mount a v1 tree beside the current one; decide URL prefix handling for emitted URLs | days |
| `GET /api/v1/openapi.json`, no token | no | Follows from the typed-operation layer (7.3) | weeks (the layer and migrating about 85 JSON operations); hours once it exists |
| Per-account tokens with scopes | no. One `admin` scope, two deployment-wide secrets (5.3) | Token table (hash, account, scopes, created by, last used, expiry, revoked); issue/list/revoke endpoints and a settings page; middleware that accepts a token next to a session JWT and resolves it to account + scopes; scope on every operation | 1 to 2 weeks |
| Uniform errors | partly. Mostly `{error}`, with six variants and raw internal errors (6.2) | One envelope (code, message, request id, field errors); stop returning `err.Error()` on 500 | days, as part of the layer |
| Paging | partly. Three styles (6.4) | One style for v1 (cursor or page), applied to every list; add filters the console currently does client-side | days |
| ISO 8601 UTC times | partly. Timestamps are RFC 3339; archive and weather use local strings (6.5) | Force UTC on output; add UTC instants next to local-time fields in archive and weather | days |
| `X-Request-Id` on every answer | no (6.8) | Add chi's `RequestID` middleware, echo the header, log it, include in errors | hours |
| 415 on non-JSON | no (6.7) | Middleware on v1 JSON operations; exempt uploads; add body size limits | hours |
| Rate limits, documented | partly. Four routes, global counters, in memory (6.10) | Per-token and per-IP limits in Redis, standard headers, documented numbers | days |
| Streaming section | partly. Mechanism exists and is well documented in code (`hlssign.go:22-48`) but depends on Referer for the header form | Document it; decide how a token holder gets a playable URL for a private camera without a browser Referer (the signed-URL form already supports this) | days |
| Webhooks with signed deliveries | no | Event list, subscription table and endpoints, delivery worker with retries, HMAC signature (the HLS signer is a usable pattern), delivery log | 1 to 2 weeks |
| MCP endpoint | no | Export the operation registry as tools; auth with the same tokens | about 1 week after the layer exists |
| Every UI action has an endpoint | partly. See the list below | Add the missing endpoints | 1 to 2 weeks |
| Docs page generated from the spec | no. `AGENTS.md:343-445` is hand-written | A `/developers` page in `web-next` that renders the served spec plus hand-written guide sections | days |
| Admin-only endpoints actually admin-only | no (5.4) | Require the admin scope on `/streams` and `/admin` when no key is sent | hours; do first |

Endpoints missing for "the interface is only a wrapper":

1. One camera by id for a member or admin (3.2).
2. The signed-in user's profile (name, email) and member names; today these come from the Logto ID token or are not shown (3.4, 3.2).
3. Token management (create, list, revoke).
4. Invites: list pending and revoke. Only create and accept exist (`api/sql/queries/accounts.sql:101-116`). The interface does not offer these either.
5. Accounts: read one, rename, delete. Only list and create exist (`router.go:249-250`).
6. Per-account lists of cameras and locations (today everything is under `/me` for the caller's whole membership set).
7. Dewarp profile list (`dewarp.Profiles()` has no route).
8. User preferences if wall layout and similar should be server-side (3.3).
9. Admin equivalents of owner actions (pause/resume a camera as NC admin) and one camera-creation path instead of two.
10. Filters and search on admin lists (3.2).
11. Role management, if admins should be assignable through the API; today it is done in the Logto console (`AGENTS.md` "Admin RBAC").

---

## 9. Proposed scopes (first draft)

Derived from the inventory areas. "Today" is the role that currently gates the same operations.

| Scope | Covers | Today |
| --- | --- | --- |
| (none, public) | Public catalog reads: states, locations, cameras, posts, events, weather, conditions, lightning, alerts, public stills and frames, ads serving, audio stations | public |
| `read:cameras` | The account's cameras including private ones, status, stream token for private cameras | account viewer or admin (`CanViewCamera`) |
| `write:cameras` | Create, edit, pause, resume, delete the account's cameras | account admin |
| `read:locations` | The account's locations in any status | account member |
| `write:locations` | Create, edit, delete the account's locations | account admin |
| `read:archive` | Private stills and archived frames | account viewer or admin |
| `read:members` | Members and pending invites | account admin |
| `write:members` | Invite, change role or camera selection, remove | account admin |
| `read:tokens` / `write:tokens` | List, create, revoke API tokens for the account | new; account admin |
| `write:webhooks` (and `read:webhooks`) | Manage webhook subscriptions | new; account admin |
| `admin:catalog` | States, any location or camera, visibility, projection, uploads, audio stations | NC admin |
| `admin:review` | Review queue, approve, reject | NC admin |
| `admin:accounts` | All accounts, create account, move cameras and locations between accounts | NC admin |
| `admin:content` | Posts and events | NC admin |
| `admin:ads` | Ads and their counts | NC admin |
| `admin:submissions` | Contact inbox | NC admin |
| `admin:streams` | Raw Restreamer ingest control | shared secret or any signed-in user (5.4) |
| `admin:users` | User and role listing | shared secret or any signed-in user (5.4) |
| `admin` | Everything; kept so existing admin sessions keep working | NC admin |

Notes:
- Account-level scopes are always bound to the token's account. A viewer's camera restriction (`all_cameras` or picked cameras) should carry over to tokens that viewer creates.
- A token's scopes should never exceed what its creator could do at creation time, and should be re-checked against the creator's current role at use.
- If the owner prefers fewer names, `admin:*` can collapse into the single `admin` scope for now; the split matters once NationCam staff get limited roles.

---

## 10. Recommended order of work, and open questions

### 10.1 Order

Each step leaves the live web app working. The unversioned paths stay served by their current handlers until the last step.

1. **Close the admin gap** (5.4): require the admin scope on `/streams` and `/admin` when no key is presented; stop accepting the key in the query string after confirming no tool relies on it. Hours. Independent of everything else.
2. **Cross-cutting middleware on the existing router**: request ids, logging of the id, stop returning raw internal errors. Additive; no client depends on the text of a 500.
3. **Decide the conventions for v1** on paper: resource names (camera vs video), id vs slug addressing, error envelope, paging style, time rules, scope names. One short document, agreed by the owner, before any v1 code.
4. **Spike and build the typed-operation layer** (7.3) with `GET /api/v1/openapi.json`, 415, body limits and the error envelope built in. Start with three operations.
5. **Tokens and scopes**: token table, middleware that accepts either a session JWT or an API token and yields the same "principal" (user, account, scopes), token endpoints, settings page. Build this as the API's own mechanism so it is unaffected by the Authentik move.
6. **Migrate areas into v1 one at a time**, public reads first (lowest risk, immediately useful to third parties), then account-scoped operations, then admin. For each area: typed v1 operations sharing the existing store functions; add the missing endpoints from section 8 as they come up.
7. **Move `web-next` to v1 area by area**, deploying API first and web second (`AGENTS.md` Home rules). The proxy needs no change, since it forwards any `/api/*` path. Handle the hard-coded `/api/...` prefixes (6.1) here: either keep media URLs unversioned (simplest; HLS, snapshots and uploads are not JSON operations) or emit both.
8. **Generated docs page** at `/developers`, rendering the served spec plus hand-written sections (auth, errors, paging, streaming).
9. **Webhooks**, then the **MCP endpoint** from the operation registry.
10. **Freeze, then retire, the unversioned JSON routes**: mark deprecated, log remaining callers by request id and user agent, remove only after the external tools (stream provisioning, Home, Windy-style directories) are confirmed moved. Public media URLs that third parties have stored (`snapshot.jpg`, `stream.m3u8`, embed pages) should keep working indefinitely.
11. **Authentik** can happen any time after step 5. It needs: configurable issuer and JWKS URLs and a configurable admin claim (`auth.go:47-49`, `:118-121`); a replacement or removal of `logtoadmin` and the Users panel; a user-id mapping for the stored `sub` values (5.5); the web SDK swap.

### 10.2 Open questions for the owner

1. Is public sign-up open on Logto today? This decides how urgent 5.4 is.
2. Which tools outside this repository call the API now (camera provisioning, Home, anything using `STREAMER_API_KEY` or `OPS_API_KEY`), and can they change when paths change?
3. Should v1 call the resource "camera" or keep "video"? And should v1 address cameras by numeric id, by slug path, or both?
4. Are tokens per account, per user within an account, or both? Can a NationCam-admin token exist, or are admin actions session-only?
5. Should public reads need no token at all (as now), or a free token so usage can be measured and limited?
6. Do the public media URLs (`snapshot.jpg`, `stream.m3u8`, `/hls`, `/snapshots`, `/uploads`) move under `/api/v1`, or stay where they are as stable, unversioned media addresses?
7. How should a token holder watch a private camera outside a browser? The signed-URL form works without a Referer (`hlssign.go:30-37`), but private signatures are capped at about one hour (`hlssign.go:69-71`).
8. Which events should webhooks carry first (camera online/offline, review decision, member joined, lightning status, NWS alert)? Camera online/offline has no event source today; status is probed on request (`mestatus.go:94`).
9. Should wall layout and similar preferences become server-side, or stay per-browser?
10. Should construction pricing move to the server so a quote can be requested and validated by API, or is it marketing content that stays in the web app?
11. Is the owner comfortable adding a framework dependency to the API (currently five direct dependencies), or is a small in-house operation layer preferred?
12. After the move to Authentik, is the user list (`/admin/users`) still wanted in the NationCam console, or does Authentik's own admin replace it?
