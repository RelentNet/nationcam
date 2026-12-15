import type { StaffAnalyticsReport } from '@/lib/analytics'
import type { Projection } from '@/lib/dewarp/projection'
import type { AccountPlanChange } from '@/lib/plans'
import type { BillingChange } from '@/lib/billing'
import type {
  AccountBilling,
  AccountMember,
  AccountStorage,
  Ad,
  AdInput,
  AdminAccount,
  AdminPost,
  AdminRolesResponse,
  AdminUserStats,
  AdminUsersResponse,
  Alert,
  AlertHistoryPage,
  AudioStation,
  AudioStationInput,
  BillingConfig,
  BillingEvent,
  CameraDetail,
  CaptureHealth,
  CaptureInterval,
  Conditions,
  CreateOwnerVideoInput,
  CreateStateInput,
  CreateStreamInput,
  CreateSublocationInput,
  CreateVideoInput,
  CreatedCustomer,
  CreatedInvite,
  EventInput,
  EventItem,
  FramesResponse,
  LightningResult,
  LightningStrike,
  Me,
  MemberSelectionInput,
  MyAccount,
  NewCustomerInput,
  OwnerSublocation,
  OwnerSublocationInput,
  OwnerVideo,
  Plan,
  Post,
  PostInput,
  PostsListResponse,
  RelatedPost,
  ReviewQueue,
  ServedAd,
  SiteConditionsLine,
  StaffBilling,
  State,
  StreamDetail,
  StreamResponse,
  Sublocation,
  Submission,
  SubmitContactInput,
  UpdateOwnerVideoInput,
  UpdateStateInput,
  UpdateSublocationInput,
  UpdateVideoInput,
  Video,
  VideoStatus,
  Visibility,
  Weather,
  WeatherDayRules,
  WeatherDayRulesAnswer,
  WeatherDays,
} from '@/lib/types'
import type {
  V1Account,
  V1AccountBilling,
  V1AccountStorage,
  V1AlertHistory,
  V1ArchiveStats,
  V1BillingConfig,
  V1BillingEvent,
  V1Camera,
  V1CameraStatus,
  V1CaptureInterval,
  V1CreatedInvite,
  V1CreatedStaffAccount,
  V1Credential,
  V1Event,
  V1FrameDayList,
  V1FrameList,
  V1Location,
  V1Member,
  V1Page,
  V1Plan,
  V1Post,
  V1PublicCamera,
  V1PublicCameraWithRelated,
  V1PublicLocation,
  V1PublicState,
  V1Redirect,
  V1ReviewQueue,
  V1ServedAd,
  V1SiteConditions,
  V1StaffAccount,
  V1StaffAd,
  V1StaffAudioStation,
  V1StaffBilling,
  V1StaffCamera,
  V1StaffLocation,
  V1StaffPost,
  V1StaffRole,
  V1StaffState,
  V1StaffSubmission,
  V1StaffUser,
  V1Stream,
  V1WeatherDayRulesAnswer,
  V1WeatherDays,
} from '@/lib/v1/shapes'
import { trackEvent } from '@/lib/analytics'
import {
  API_BASE,
  ApiV1Error,
  catalogue,
  catalogueAll,
  catalogueFetch,
  cataloguePost,
  followCursor,
  pagePath,
  v1,
  v1All,
} from '@/lib/v1/http'
import {
  adBody,
  audioStationBody,
  brandingBody,
  eventBody,
  memberSelectionBody,
  newCustomerBody,
  ownerLocationBody,
  postBody,
  staffCameraBody,
  staffLocationBody,
  staffToSublocation,
  staffToVideo,
  toAccountBilling,
  toAccountMember,
  toAccountStorage,
  toAd,
  toAdminAccount,
  toAdminPost,
  toAdminRole,
  toAdminUser,
  toAlert,
  toAlertHistoryPage,
  toAudioStation,
  toBillingConfig,
  toBillingEvent,
  toCamera,
  toCaptureHealth,
  toCaptureInterval,
  toConditions,
  toCreatedCustomer,
  toCreatedInvite,
  toEvent,
  toFrames,
  toLightning,
  toMyAccount,
  toOwnerSublocation,
  toOwnerVideo,
  toPlan,
  toPost,
  toRelatedPost,
  toServedAd,
  toSiteConditionsLine,
  toStaffBilling,
  toState,
  toStreamDetail,
  toSublocation,
  toSubmission,
  toWeather,
  toWeatherDayRulesAnswer,
  toWeatherDays,
} from '@/lib/v1/mappers'

/* ════════════════════════════════════════════════
   The web app's API client (DAN-584). Every JSON call
   is an `/api/v1` operation; the mapping from each
   function here to its operation is
   docs/api-v1-web-mapping.md.

   - Public reads are Catalogue operations, made as the
     website itself (see lib/v1/http.ts): straight to
     the API from a server render, through the web
     server's `/_site/...` route from a browser.
   - Signed-in calls go to `/api/v1/...` with the
     session's bearer token.
   - Media keeps its unversioned address: playback
     (`/api/hls`, the stream token, `/api/stream-proxy`),
     stills and frames, uploads, the ad click redirect.

   The screens keep their own types (lib/types.ts);
   lib/v1/mappers.ts turns v1's shapes into them.
   Failures throw `ApiV1Error`, whose message is the
   API's own.
   ════════════════════════════════════════════════ */

export { API_BASE }

/** A `{ data }` list that is not paged. */
type V1List<T> = { data: Array<T> | null }

function enc(segment: string): string {
  return encodeURIComponent(segment)
}

/* ──── Uploads (media: stays unversioned) ──── */

/**
 * Upload one image to the API's local object storage and return its public URL
 * (`/api/uploads/<file>`). Browser-only — hits the same-origin `/api` proxy with
 * the admin bearer token. The browser sets the multipart boundary, so no
 * Content-Type header is set here.
 */
export async function uploadAsset(
  file: File,
  token?: string | null,
): Promise<{ url: string }> {
  const body = new FormData()
  body.append('file', file)
  const headers: Record<string, string> = {}
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}/uploads`, {
    method: 'POST',
    headers,
    body,
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(`Upload failed: ${res.status} ${text}`)
  }
  return res.json() as Promise<{ url: string }>
}

/* ──── States ──── */

/** `GET /catalogue/states` — every state with its public camera count. */
export async function fetchStates(): Promise<Array<State>> {
  const res = await catalogue<V1List<V1PublicState>>('/catalogue/states')
  return (res.data ?? []).map(toState)
}

export async function fetchStateBySlug(slug: string): Promise<State> {
  return toState(
    await catalogue<V1PublicState>(`/catalogue/states/${enc(slug)}`),
  )
}

/** `GET /staff/states` — the console's list (NationCam staff). */
export async function fetchStatesAdmin(
  token?: string | null,
): Promise<Array<State>> {
  const res = await v1<V1List<V1StaffState>>('GET', '/staff/states', token)
  return (res.data ?? []).map(toState)
}

function stateBody(input: CreateStateInput | UpdateStateInput) {
  return {
    name: input.name,
    description: input.description ?? '',
    about: input.about ?? '',
    upcoming: input.upcoming ?? false,
    branding: brandingBody(input),
  }
}

export async function createState(
  input: CreateStateInput,
  token?: string | null,
): Promise<State> {
  return toState(
    await v1<V1StaffState>('POST', '/staff/states', token, stateBody(input)),
  )
}

export async function updateState(
  id: number,
  input: UpdateStateInput,
  token?: string | null,
): Promise<State> {
  return toState(
    await v1<V1StaffState>(
      'PATCH',
      `/staff/states/${id}`,
      token,
      stateBody(input),
    ),
  )
}

/** Removes the state with every location and camera in it. */
export async function deleteState(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/states/${id}`, token)
}

/* ──── Sublocations ──── */

export async function fetchSublocationsByState(
  stateSlug: string,
): Promise<Array<Sublocation>> {
  const res = await catalogue<V1List<V1PublicLocation>>(
    `/catalogue/states/${enc(stateSlug)}/locations`,
  )
  return (res.data ?? []).map(toSublocation)
}

export async function fetchSublocationBySlug(
  slug: string,
): Promise<Sublocation> {
  return toSublocation(
    await catalogue<V1PublicLocation>(`/catalogue/locations/${enc(slug)}`),
  )
}

/**
 * Current conditions for the sublocation's coordinates. Null on 404 (no
 * lat/lng set) or any failure — the page simply renders no weather panel.
 */
export async function fetchWeather(slug: string): Promise<Weather | null> {
  return catalogue<Parameters<typeof toWeather>[0]>(
    `/catalogue/locations/${enc(slug)}/weather`,
  )
    .then(toWeather)
    .catch(() => null)
}

/**
 * Forecast plus tides/river stage for the sublocation's coordinates. Null on
 * 404 (no lat/lng set) or any failure — the page simply renders no
 * conditions section.
 */
export async function fetchConditions(
  slug: string,
): Promise<Conditions | null> {
  return catalogue<Parameters<typeof toConditions>[0]>(
    `/catalogue/locations/${enc(slug)}/conditions`,
  )
    .then(toConditions)
    .catch(() => null)
}

/** `GET /videos/{id}/stream-token` (DAN-242). */
export interface StreamToken {
  video_id: number
  /** Sent in `header` on every manifest/segment request through `/api/hls`. */
  token: string
  header: string
  expires_at: string
  ttl_seconds: number
  manifest_url: string
  /** For players that cannot set a header (native HLS): a signed URL. */
  signed_manifest_url: string
  native_ttl_seconds: number
}

/** `/api/hls/{id}/index.m3u8` — the playback address v1 gives for every
 *  camera on our streaming server, public or private. */
const HLS_PROXY_SRC = /^\/api\/hls\/(\d+)\/index\.m3u8$/

/** The camera id of a proxied HLS src, or null for any other src. */
export function hlsProxyVideoId(src: string): number | null {
  const m = src.match(HLS_PROXY_SRC)
  return m ? Number(m[1]) : null
}

/**
 * A short-lived playback token for a proxied camera. Browser-only and never
 * cached: the player calls it at mount and again before the token expires.
 * Media, so it keeps its unversioned route. Throws on failure.
 */
export async function fetchStreamToken(
  videoId: number,
  bearer?: string | null,
): Promise<StreamToken> {
  // A private camera (DAN-205) needs the caller's bearer token; a public one
  // sends no Authorization header at all, exactly as before.
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (bearer) headers['Authorization'] = `Bearer ${bearer}`
  const res = await fetch(`/api/videos/${videoId}/stream-token`, {
    headers,
    cache: 'no-store',
  })
  if (!res.ok) throw new Error(`stream token: ${res.status}`)
  return (await res.json()) as StreamToken
}

/**
 * Satellite lightning status for the sublocation's coordinates. Unlike the
 * other fetchers this keeps the two failure modes apart, because the panel
 * renders them differently: `null` on 404 (no lat/lng — no card at all),
 * `'unavailable'` on 503 or any other failure (the feed is stale — a muted
 * "Lightning data unavailable" card). Used by the route loaders for the
 * server render and by the card's 60-second poll, which runs in the browser
 * and so goes through `/_site`.
 */
export async function fetchLightning(slug: string): Promise<LightningResult> {
  try {
    const res = await catalogueFetch(
      `/catalogue/locations/${enc(slug)}/lightning`,
    )
    if (res.status === 404) return null
    if (!res.ok) return 'unavailable'
    return toLightning(await res.json())
  } catch {
    return 'unavailable'
  }
}

/**
 * Active NWS watches/warnings/advisories for the sublocation's coordinates,
 * most severe first. Resolves to `[]` on 404 (no lat/lng), any upstream
 * failure, or a timeout, so the banner renders nothing rather than an error.
 * Used by the route loaders for the server render and by the banner's
 * 5-minute client-side poll.
 */
export async function fetchAlerts(slug: string): Promise<Array<Alert>> {
  return catalogue<V1List<Parameters<typeof toAlert>[0]>>(
    `/catalogue/locations/${enc(slug)}/alerts`,
  )
    .then((r) => (r.data ?? []).map(toAlert))
    .catch(() => [])
}

/* ──── Site conditions for members, by location id (DAN-588) ────
   The same readings as the four functions above, for a location the signed-in
   caller may see through an account, private ones included. They go to
   `/v1/locations/{id}/…` with the caller's bearer token, never through the
   public catalogue and never by slug. */

/** Current conditions at one of the caller's locations. Null when it has no
 *  coordinates, the caller may not see it, or on any failure: no panel. */
export async function fetchSiteWeather(
  locationId: number,
  token?: string | null,
): Promise<Weather | null> {
  return v1<Parameters<typeof toWeather>[0]>(
    'GET',
    `/locations/${locationId}/weather`,
    token,
  )
    .then(toWeather)
    .catch(() => null)
}

/** Forecast, tides and river stage at one of the caller's locations. */
export async function fetchSiteConditions(
  locationId: number,
  token?: string | null,
): Promise<Conditions | null> {
  return v1<Parameters<typeof toConditions>[0]>(
    'GET',
    `/locations/${locationId}/conditions`,
    token,
  )
    .then(toConditions)
    .catch(() => null)
}

/**
 * Satellite lightning status at one of the caller's locations, with the same
 * three outcomes as `fetchLightning`: the status; `null` when there is
 * nothing to show (404: no coordinates or not theirs; 403: the account is
 * not in service); `'unavailable'` for a stale feed (503) or any other
 * failure, which must never read as "clear".
 */
export async function fetchSiteLightning(
  locationId: number,
  token?: string | null,
): Promise<LightningResult> {
  try {
    return toLightning(
      await v1<Parameters<typeof toLightning>[0]>(
        'GET',
        `/locations/${locationId}/lightning`,
        token,
      ),
    )
  } catch (err) {
    if (err instanceof ApiV1Error && (err.status === 404 || err.status === 403))
      return null
    return 'unavailable'
  }
}

/** Each strike seen within 30 miles in the last hour, newest first. Throws
 *  when the feed is stale (503): an empty list means none were seen. */
export async function fetchSiteLightningStrikes(
  locationId: number,
  token?: string | null,
): Promise<Array<LightningStrike>> {
  const res = await v1<V1List<LightningStrike>>(
    'GET',
    `/locations/${locationId}/lightning/strikes`,
    token,
  )
  return res.data ?? []
}

/** NWS alerts in force at one of the caller's locations; `[]` on any failure. */
export async function fetchSiteAlerts(
  locationId: number,
  token?: string | null,
): Promise<Array<Alert>> {
  return v1<V1List<Parameters<typeof toAlert>[0]>>(
    'GET',
    `/locations/${locationId}/alerts`,
    token,
  )
    .then((r) => (r.data ?? []).map(toAlert))
    .catch(() => [])
}

/**
 * The latest stored conditions of each location of an account the caller
 * may see: one call for a whole wall, answered from what the recorder
 * stored. Throws on failure; the caller keeps what it had.
 */
export async function fetchAccountSiteConditions(
  accountId: number,
  token?: string | null,
): Promise<Array<SiteConditionsLine>> {
  const res = await v1<V1List<V1SiteConditions>>(
    'GET',
    `/accounts/${accountId}/site-conditions`,
    token,
  )
  return (res.data ?? []).map(toSiteConditionsLine)
}

/* ──── Site history and weather days (DAN-577 step 4) ────
   What the recorder stored for a location, read back by id with the bearer.
   No weather service is asked; a location never recorded answers empty
   lists with a note. These throw on failure: the page says it could not
   load rather than showing an empty record. */

/** One location the caller may see, by id (`get-location`); null on 404. */
export async function fetchSiteLocation(
  locationId: number,
  token?: string | null,
): Promise<OwnerSublocation | null> {
  try {
    return toOwnerSublocation(
      await v1<V1Location>('GET', `/locations/${locationId}`, token),
    )
  } catch (err) {
    if (err instanceof ApiV1Error && err.status === 404) return null
    throw err
  }
}

/** Day by day at a location, newest first, judged by its account's rules.
 *  `from`/`to` are local days, `YYYY-MM-DD`; left out, the last 14. */
export async function fetchSiteWeatherDays(
  locationId: number,
  token?: string | null,
  span?: { from?: string; to?: string },
): Promise<WeatherDays> {
  const q = new URLSearchParams()
  if (span?.from) q.set('from', span.from)
  if (span?.to) q.set('to', span.to)
  const qs = q.toString()
  return toWeatherDays(
    await v1<V1WeatherDays>(
      'GET',
      `/locations/${locationId}/weather-days${qs ? `?${qs}` : ''}`,
      token,
    ),
  )
}

/** One page of the NWS alerts the recorder saw in force at a location,
 *  newest first; the last 30 days unless `from` says otherwise. */
export async function fetchSiteAlertHistory(
  locationId: number,
  token?: string | null,
  options?: { from?: string; cursor?: string | null },
): Promise<AlertHistoryPage> {
  const q = new URLSearchParams()
  if (options?.from) q.set('from', options.from)
  if (options?.cursor) q.set('cursor', options.cursor)
  const qs = q.toString()
  return toAlertHistoryPage(
    await v1<V1AlertHistory>(
      'GET',
      `/locations/${locationId}/alerts/history${qs ? `?${qs}` : ''}`,
      token,
    ),
  )
}

/** An account's weather-day rules, or the defaults when it has set none. */
export async function fetchWeatherDayRules(
  accountId: number,
  token?: string | null,
): Promise<WeatherDayRulesAnswer> {
  return toWeatherDayRulesAnswer(
    await v1<V1WeatherDayRulesAnswer>(
      'GET',
      `/accounts/${accountId}/weather-day-rules`,
      token,
    ),
  )
}

/** Replace an account's rules (an account admin); `null` = the defaults.
 *  A refused set throws the API's own reason. */
export async function setWeatherDayRules(
  accountId: number,
  rules: WeatherDayRules | null,
  token?: string | null,
): Promise<WeatherDayRulesAnswer> {
  return toWeatherDayRulesAnswer(
    await v1<V1WeatherDayRulesAnswer>(
      'PUT',
      `/accounts/${accountId}/weather-day-rules`,
      token,
      { rules },
    ),
  )
}

/** `GET /staff/locations` — every location, any status and visibility. */
export async function fetchAllSublocationsAdmin(
  token?: string | null,
): Promise<Array<Sublocation>> {
  const rows = await v1All<V1StaffLocation>('/staff/locations', token)
  return rows.map(staffToSublocation)
}

export async function createSublocation(
  input: CreateSublocationInput,
  token?: string | null,
): Promise<Sublocation> {
  return staffToSublocation(
    await v1<V1StaffLocation>(
      'POST',
      '/staff/locations',
      token,
      staffLocationBody(input, false),
    ),
  )
}

export async function updateSublocation(
  id: number,
  input: UpdateSublocationInput,
  token?: string | null,
): Promise<Sublocation> {
  return staffToSublocation(
    await v1<V1StaffLocation>(
      'PATCH',
      `/staff/locations/${id}`,
      token,
      staffLocationBody(input, true),
    ),
  )
}

/** Removes the location even with cameras in it; they stay, with no
 *  location. */
export async function deleteSublocation(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/locations/${id}`, token)
}

/** A private location hides itself and every camera in it. Staff only. */
export function setSublocationVisibility(
  id: number,
  visibility: Visibility,
  token?: string | null,
  confirmUnreviewed = false,
): Promise<unknown> {
  return v1<unknown>(
    'PUT',
    `/locations/${id}/visibility`,
    token,
    visibilityBody(visibility, confirmUnreviewed),
  )
}

/**
 * Making public a camera or location that went live with no review (a
 * paying account's private one, DAN-627) is the review: the API answers 422
 * unless `confirm_unreviewed` is sent. It is sent only when the person
 * confirmed, never by default.
 */
function visibilityBody(visibility: Visibility, confirmUnreviewed: boolean) {
  return confirmUnreviewed
    ? { visibility, confirm_unreviewed: true }
    : { visibility }
}

/* ──── Videos ──── */

function camerasPath(params: Record<string, string | number | undefined>) {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined) q.set(k, String(v))
  }
  const qs = q.toString()
  return `/catalogue/cameras${qs ? `?${qs}` : ''}`
}

async function publicCameras(
  params: Record<string, string | number | undefined>,
): Promise<Array<Video>> {
  const rows = await catalogueAll<V1PublicCamera>(camerasPath(params))
  return rows.map(toCamera)
}

/**
 * Every public camera. `'views'` backs /cameras/popular (and the home "Most
 * watched" row), `'newest'` backs /cameras/new (and the home "Newest" row);
 * omit for the default name order. The list is paged in v1, so this follows
 * the cursor to the end: the sitemap and the search index need all of it.
 */
export async function fetchVideos(options?: {
  sort?: 'views' | 'newest'
}): Promise<Array<Video>> {
  const sort =
    options?.sort === 'views' ? 'popular' : (options?.sort ?? undefined)
  return publicCameras({ sort })
}

export async function fetchVideosByState(
  stateId: number,
): Promise<Array<Video>> {
  return publicCameras({ state_id: stateId })
}

export async function fetchVideosBySublocation(
  sublocationId: number,
): Promise<Array<Video>> {
  return publicCameras({ location_id: sublocationId })
}

/**
 * Single camera plus its related cameras. Reading this is what counts one
 * view of the camera: the API does that server-side.
 */
export async function fetchCamera(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
): Promise<CameraDetail> {
  const res = await catalogue<V1PublicCameraWithRelated>(
    `/catalogue/cameras/${enc(stateSlug)}/${enc(sublocationSlug)}/${enc(cameraSlug)}`,
  )
  return {
    camera: toCamera(res.camera),
    related: (res.related ?? []).map(toCamera),
  }
}

/** `GET /staff/cameras` — every camera, any status and visibility, with its
 *  stored source. */
export async function fetchAllVideosAdmin(
  token?: string | null,
): Promise<Array<Video>> {
  const rows = await v1All<V1StaffCamera>('/staff/cameras', token)
  return rows.map(staffToVideo)
}

export async function createVideo(
  input: CreateVideoInput,
  token?: string | null,
): Promise<Video> {
  return staffToVideo(
    await v1<V1StaffCamera>(
      'POST',
      '/staff/cameras',
      token,
      staffCameraBody(input, false),
    ),
  )
}

export async function updateVideo(
  id: number,
  input: UpdateVideoInput,
  token?: string | null,
): Promise<Video> {
  return staffToVideo(
    await v1<V1StaffCamera>(
      'PATCH',
      `/staff/cameras/${id}`,
      token,
      staffCameraBody(input, true),
    ),
  )
}

export async function deleteVideo(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/cameras/${id}`, token)
}

/** Make a camera public or private. Staff only (DAN-205). */
export function setVideoVisibility(
  id: number,
  visibility: Visibility,
  token?: string | null,
  confirmUnreviewed = false,
): Promise<unknown> {
  return v1<unknown>(
    'PUT',
    `/cameras/${id}/visibility`,
    token,
    visibilityBody(visibility, confirmUnreviewed),
  )
}

/**
 * Set or clear (null) a camera's dewarp setting. Staff only (DAN-567). Throws
 * the API's own message, e.g. an out-of-range tilt.
 */
export function setVideoProjection(
  id: number,
  projection: Projection | null,
  token?: string | null,
): Promise<unknown> {
  return v1<unknown>('PUT', `/cameras/${id}/projection`, token, { projection })
}

/**
 * Set how often a camera is photographed for the archive: every 15, 5 or 1
 * minute. Staff only (DAN-208). Anything faster than 15 answers 403 with the
 * reason when the camera's account plan does not allow it; the message is
 * the API's own.
 */
export async function setVideoCaptureInterval(
  id: number,
  minutes: number,
  token?: string | null,
): Promise<CaptureInterval> {
  return toCaptureInterval(
    await v1<V1CaptureInterval>(
      'PUT',
      `/cameras/${id}/capture-interval`,
      token,
      { minutes },
    ),
  )
}

/**
 * `GET /staff/archive/stats` — what the capture job measured for each camera
 * since the API last started (DAN-208). `null` when this server has no
 * capture job to ask (503 `unavailable`); any other failure throws.
 */
export async function fetchCaptureHealth(
  token?: string | null,
): Promise<CaptureHealth | null> {
  const res = await staffGetOrNotConfigured<V1ArchiveStats>(
    '/staff/archive/stats',
    token,
  )
  return res ? toCaptureHealth(res) : null
}

/**
 * `GET /staff/accounts/{account_id}/storage` — how much disk an account's
 * archived photos take, in total and per camera (DAN-585). `null` until the
 * archive has been measured (503 `unavailable`); any other failure throws.
 */
export async function fetchAccountStorage(
  accountId: number,
  token?: string | null,
): Promise<AccountStorage | null> {
  const res = await staffGetOrNotConfigured<V1AccountStorage>(
    `/staff/accounts/${accountId}/storage`,
    token,
  )
  return res ? toAccountStorage(res) : null
}

/* ──── Streams (Restreamer) ──── */

export async function fetchStreams(
  token?: string | null,
): Promise<Array<StreamDetail>> {
  const res = await v1<V1List<V1Stream>>('GET', '/staff/streams', token)
  return (res.data ?? []).map(toStreamDetail)
}

export async function createStream(
  input: CreateStreamInput,
  token?: string | null,
): Promise<StreamResponse> {
  return toStreamDetail(
    await v1<V1Stream>('POST', '/staff/streams', token, {
      name: input.name,
      rtsp_url: input.rtspUrl,
    }),
  )
}

export async function deleteStream(
  id: string,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/streams/${enc(id)}`, token)
}

export async function restartStream(
  id: string,
  token?: string | null,
): Promise<StreamResponse> {
  return toStreamDetail(
    await v1<V1Stream>('POST', `/staff/streams/${enc(id)}/restart`, token),
  )
}

/* ──── Ads ──── */

export async function fetchAds(token?: string | null): Promise<Array<Ad>> {
  const rows = await v1All<V1StaffAd>('/staff/ads', token)
  return rows.map(toAd)
}

export async function createAd(
  input: AdInput,
  token?: string | null,
): Promise<Ad> {
  return toAd(
    await v1<V1StaffAd>('POST', '/staff/ads', token, adBody(input, false)),
  )
}

export async function updateAd(
  id: number,
  input: AdInput,
  token?: string | null,
): Promise<Ad> {
  return toAd(
    await v1<V1StaffAd>(
      'PATCH',
      `/staff/ads/${id}`,
      token,
      adBody(input, true),
    ),
  )
}

/** 409 for an ad that has been shown: switch it off instead. */
export async function deleteAd(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/ads/${id}`, token)
}

/* ──── Ads — viewer delivery ──── */

/**
 * Ask the resolver for an ad. "Nothing sold" (200 with no `ad`) and *any*
 * failure both return null: an ad must never block or break the page it sits
 * on, so the callers treat null as "just show the content". Browser-only, so
 * it goes through `/_site`.
 */
async function fetchServedAd(path: string): Promise<ServedAd | null> {
  try {
    const res = await catalogue<{ ad?: V1ServedAd }>(path)
    return res.ad ? toServedAd(res.ad) : null
  } catch {
    return null
  }
}

export function fetchNextAd(videoId: number): Promise<ServedAd | null> {
  return fetchServedAd(`/catalogue/ads/next?camera_id=${videoId}`)
}

export function fetchBannerAd(scope: {
  placement: 'left' | 'right' | 'mobile'
  videoId?: number
  sublocationId?: number
  stateId?: number
}): Promise<ServedAd | null> {
  const q = new URLSearchParams({ placement: scope.placement })
  if (scope.videoId) q.set('camera_id', String(scope.videoId))
  if (scope.sublocationId) q.set('location_id', String(scope.sublocationId))
  if (scope.stateId) q.set('state_id', String(scope.stateId))
  return fetchServedAd(`/catalogue/ads/banner?${q.toString()}`)
}

/**
 * Record one impression. Fire-and-forget: these are billing rows, but a failed
 * beacon must never surface to the viewer. The camera is optional (banners
 * may be viewed off a camera page).
 */
export function recordAdImpression(adId: number, videoId?: number): void {
  const q = videoId ? `?camera_id=${videoId}` : ''
  void catalogueFetch(`/catalogue/ads/${adId}/impression${q}`, {
    method: 'POST',
  }).catch(() => {})
}

/**
 * URL of the click tracker, which records the click then 302-redirects to the
 * ad's click_url. Use as an anchor href / `window.open` target so the redirect
 * lands in a new tab and never navigates the player away. A redirect, not a
 * JSON operation, so it keeps its unversioned address (it is the
 * `tracked_click_url` v1 gives for the ad).
 */
export function adClickUrl(adId: number, videoId?: number): string {
  const q = videoId ? `?video_id=${videoId}` : ''
  return `/api/ads/${adId}/click${q}`
}

/* ──── Submissions (contact / "Add Your Camera" form) ──── */

/**
 * Submit a public form. No sign-in: the browser posts to `/_site`, which
 * passes it to the rate-limited `POST /catalogue/submissions` along with the
 * visitor's address. Returns `{ ok: true }`; throws the API's message
 * otherwise so the form can show it.
 */
export async function submitContact(
  input: SubmitContactInput,
): Promise<{ ok: boolean }> {
  const res = await cataloguePost<{ ok: boolean }>(
    '/catalogue/submissions',
    input,
  )
  trackEvent('lead_submitted', { kind: input.kind || 'contact' })
  return res
}

/** Combined staff analytics report (Postgres ad/business + Umami traffic). Staff. */
export async function fetchStaffAnalytics(
  token?: string | null,
  days: 7 | 30 | 90 = 30,
): Promise<StaffAnalyticsReport> {
  return v1<StaffAnalyticsReport>('GET', `/staff/analytics?days=${days}`, token)
}

/** The newest 200 submissions (of the given kinds), newest first. Staff. */
export async function fetchSubmissions(
  token?: string | null,
  kinds?: Array<string>,
): Promise<Array<Submission>> {
  const q = kinds?.length ? `?kind=${encodeURIComponent(kinds.join(','))}` : ''
  const res = await v1<V1List<V1StaffSubmission>>(
    'GET',
    `/staff/submissions${q}`,
    token,
  )
  return (res.data ?? []).map(toSubmission)
}

/** Mark a submission handled/unhandled. Returns the updated row. Staff. */
export async function markSubmissionHandled(
  id: number,
  handled: boolean,
  token?: string | null,
): Promise<Submission> {
  return toSubmission(
    await v1<V1StaffSubmission>('PATCH', `/staff/submissions/${id}`, token, {
      handled,
    }),
  )
}

/* ──── Field notes (posts) ──── */

/** The most posts the catalogue gives in one page (other lists give 200). */
const POSTS_PAGE = 100

/**
 * How far into the published posts a numbered page may reach. A numbered
 * page is read by walking the cursor from the newest post, so without a
 * bound `/notes?page=100000` would cost a request per hundred posts; with
 * it, at most 11 requests, and usually one.
 */
export const POSTS_REACHABLE = 1000

/** The most requests one numbered page costs: the bound, plus the one row
 *  past it that says whether another page follows. */
const POSTS_WALK_MAX_PAGES = POSTS_REACHABLE / POSTS_PAGE + 1

/** The most requests `fetchAllPublishedPosts` makes (5000 posts). */
const ALL_POSTS_MAX_PAGES = 50

function postsPage(cursor: string | undefined): Promise<V1Page<V1Post>> {
  return catalogue<V1Page<V1Post>>(
    pagePath('/catalogue/posts', POSTS_PAGE, cursor),
  )
}

/**
 * A page of published posts, newest first (default limit 20). v1 pages by
 * cursor, and the notes index is addressed by page number, so this reads
 * from the start as far as the page asked for (100 posts a request) and
 * returns that slice. `has_more` says whether another page follows. Nothing
 * past `POSTS_REACHABLE` is read: such a page is empty, with no API call.
 */
export async function fetchPosts(
  params: { limit?: number; offset?: number } = {},
): Promise<PostsListResponse> {
  const limit = params.limit ?? 20
  const offset = Math.max(0, params.offset ?? 0)
  if (offset >= POSTS_REACHABLE) return { data: [], has_more: false }
  const end = Math.min(offset + limit, POSTS_REACHABLE)
  const { rows, more } = await followCursor<V1Post>(postsPage, {
    stop: (all) => all.length > end,
    maxPages: POSTS_WALK_MAX_PAGES,
  })
  return {
    data: rows.slice(offset, end).map(toPost),
    has_more: end < POSTS_REACHABLE && (more || rows.length > end),
  }
}

/**
 * Every published post, newest first, read once by following the cursor
 * (100 a request, at most 50 requests). For callers that need the whole
 * list, like the sitemap: calling `fetchPosts` page by page would start
 * from the first post again for every page.
 */
export async function fetchAllPublishedPosts(): Promise<Array<Post>> {
  const { rows } = await followCursor<V1Post>(postsPage, {
    maxPages: ALL_POSTS_MAX_PAGES,
  })
  return rows.map(toPost)
}

/** A single published post by slug. Throws on 404 — callers that render a
 *  page from this (the /notes/$slug route) catch and 404 the route. */
export async function fetchPostBySlug(slug: string): Promise<Post> {
  return toPost(await catalogue<V1Post>(`/catalogue/posts/${enc(slug)}`))
}

/**
 * Up to 3 published posts for a camera, sublocation or state — backs the
 * "Field notes" block. Pass exactly one of the three; any failure (or no
 * scope given) resolves to `[]` so the block simply doesn't render rather
 * than breaking the page it sits on.
 */
export async function fetchRelatedPosts(scope: {
  videoId?: number
  sublocationId?: number
  stateId?: number
}): Promise<Array<RelatedPost>> {
  const q = new URLSearchParams()
  if (scope.videoId) q.set('camera_id', String(scope.videoId))
  else if (scope.sublocationId)
    q.set('location_id', String(scope.sublocationId))
  else if (scope.stateId) q.set('state_id', String(scope.stateId))
  else return []
  return catalogue<V1Page<V1Post>>(`/catalogue/posts?${q.toString()}`)
    .then((r) => (r.data ?? []).map(toRelatedPost))
    .catch(() => [])
}

/** Every post, any status, newest first. Staff. */
export async function fetchAllPosts(
  token?: string | null,
): Promise<Array<AdminPost>> {
  const rows = await v1All<V1StaffPost>('/staff/posts', token)
  return rows.map(toAdminPost)
}

export async function createPost(
  input: PostInput,
  token?: string | null,
): Promise<AdminPost> {
  return toAdminPost(
    await v1<V1StaffPost>(
      'POST',
      '/staff/posts',
      token,
      postBody(input, false),
    ),
  )
}

export async function updatePost(
  id: number,
  input: PostInput,
  token?: string | null,
): Promise<AdminPost> {
  return toAdminPost(
    await v1<V1StaffPost>(
      'PATCH',
      `/staff/posts/${id}`,
      token,
      postBody(input, true),
    ),
  )
}

export async function deletePost(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/posts/${id}`, token)
}

/* ──── Events ──── */

/** Every upcoming event sitewide, soonest first (limit 50) — backs /events.
 *  It is that page's primary data, so a failure throws (`pageData` in the
 *  loader turns it into the right status) instead of reading as "no events". */
export async function fetchUpcomingEvents(): Promise<Array<EventItem>> {
  const res = await catalogue<V1List<V1Event>>('/catalogue/events')
  return (res.data ?? []).map(toEvent)
}

/**
 * Up to 3 upcoming events for a sublocation or camera — backs the "Upcoming"
 * block. Pass exactly one of the two; any failure (or neither given)
 * resolves to `[]` so the block simply doesn't render.
 */
export async function fetchUpcomingEventsFor(scope: {
  videoId?: number
  sublocationId?: number
}): Promise<Array<EventItem>> {
  const q = new URLSearchParams()
  if (scope.videoId) q.set('camera_id', String(scope.videoId))
  else if (scope.sublocationId)
    q.set('location_id', String(scope.sublocationId))
  else return []
  return catalogue<V1List<V1Event>>(`/catalogue/events?${q.toString()}`)
    .then((r) => (r.data ?? []).map(toEvent))
    .catch(() => [])
}

/** Every event, upcoming or past, newest starts_at first. Staff. */
export async function fetchAllEvents(
  token?: string | null,
): Promise<Array<EventItem>> {
  const rows = await v1All<V1Event>('/staff/events', token)
  return rows.map(toEvent)
}

export async function createEvent(
  input: EventInput,
  token?: string | null,
): Promise<EventItem> {
  return toEvent(
    await v1<V1Event>('POST', '/staff/events', token, eventBody(input, false)),
  )
}

export async function updateEvent(
  id: number,
  input: EventInput,
  token?: string | null,
): Promise<EventItem> {
  return toEvent(
    await v1<V1Event>(
      'PATCH',
      `/staff/events/${id}`,
      token,
      eventBody(input, true),
    ),
  )
}

export async function deleteEvent(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/events/${id}`, token)
}

/* ──── Audio stations (DAN-47) ──── */

/** A station as the player's picker lists it. */
export interface PlayerAudioStation {
  name: string
  shortcode: string
  stream_url: string
}

/**
 * The stations offered beside a camera's own audio. Browser-only (through
 * `/_site`); an empty list on any failure, since the picker is optional.
 */
export async function fetchPlayerAudioStations(
  videoId?: number,
): Promise<Array<PlayerAudioStation>> {
  const q = videoId ? `?camera_id=${videoId}` : ''
  return catalogue<V1List<PlayerAudioStation>>(`/catalogue/audio-stations${q}`)
    .then((r) => r.data ?? [])
    .catch(() => [])
}

/** Every DB-backed station, any scope. Staff. AzuraCast stations don't live here. */
export async function fetchAudioStations(
  token?: string | null,
): Promise<Array<AudioStation>> {
  const rows = await v1All<V1StaffAudioStation>('/staff/audio-stations', token)
  return rows.map(toAudioStation)
}

export async function createAudioStation(
  input: AudioStationInput,
  token?: string | null,
): Promise<AudioStation> {
  return toAudioStation(
    await v1<V1StaffAudioStation>(
      'POST',
      '/staff/audio-stations',
      token,
      audioStationBody(input, false),
    ),
  )
}

export async function updateAudioStation(
  id: number,
  input: AudioStationInput,
  token?: string | null,
): Promise<AudioStation> {
  return toAudioStation(
    await v1<V1StaffAudioStation>(
      'PATCH',
      `/staff/audio-stations/${id}`,
      token,
      audioStationBody(input, true),
    ),
  )
}

export async function deleteAudioStation(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/audio-stations/${id}`, token)
}

/* ──── Snapshot archive ──── */

/**
 * One local day's archived stills for a camera — today's by default. Throws
 * on failure: for the archive page, where the stills are what the page is.
 * Each frame's `url` is the public `/api/snapshots/...` address.
 */
export async function loadFrames(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
  day?: string,
): Promise<FramesResponse> {
  const q = day ? `?day=${encodeURIComponent(day)}` : ''
  return toFrames(
    await catalogue<V1FrameList>(
      `/catalogue/cameras/${enc(stateSlug)}/${enc(sublocationSlug)}/${enc(cameraSlug)}/frames${q}`,
    ),
  )
}

/**
 * `loadFrames` for callers that show stills beside something else (the
 * camera page's strip, a day change in the browser): a failure resolves to
 * an empty list, so they render nothing instead of erroring.
 */
export async function fetchFrames(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
  day?: string,
): Promise<FramesResponse> {
  return loadFrames(stateSlug, sublocationSlug, cameraSlug, day).catch(() => ({
    day: day ?? '',
    frames: [],
  }))
}

/** Local days with at least one archived still, newest first. Throws on
 *  failure (the archive page's primary data). */
export async function loadFrameDays(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
): Promise<Array<string>> {
  const res = await catalogue<V1FrameDayList>(
    `/catalogue/cameras/${enc(stateSlug)}/${enc(sublocationSlug)}/${enc(cameraSlug)}/frames/days`,
  )
  return res.data ?? []
}

/* ──── Private cameras (DAN-205/DAN-383) ──── */

/**
 * Browser-facing path of a camera's bearer-authenticated still, e.g.
 * `snapshot.jpg?w=640`. An image, so it keeps its unversioned route.
 */
export function privateVideoPath(videoId: number, rest: string): string {
  return `/api/private/videos/${videoId}/${rest}`
}

/**
 * Fetches a bearer-authenticated image (a private still or archive frame) and
 * returns a blob. An `<img>` cannot send headers, so the caller turns this
 * into an object URL and revokes it when done. `url` is a browser-facing
 * path: `privateVideoPath(...)`, or the `url` a member frame list gives.
 */
export async function fetchPrivateImage(
  url: string,
  token?: string | null,
): Promise<Blob> {
  const headers: Record<string, string> = {}
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(url, { headers })
  if (!res.ok) throw new Error(`image: ${res.status}`)
  return res.blob()
}

/** Days with archived stills of a camera the caller can view, newest first;
 *  [] on failure. */
export async function fetchPrivateFrameDays(
  videoId: number,
  token?: string | null,
): Promise<Array<string>> {
  return v1<V1FrameDayList>('GET', `/cameras/${videoId}/frames/days`, token)
    .then((r) => r.data ?? [])
    .catch(() => [])
}

/**
 * One day's archived stills of a camera the caller can view; an empty day on
 * failure. Each frame's `url` is a `/api/v1/cameras/{id}/frames/...jpg` path
 * that needs the bearer (load it with `fetchPrivateImage`); `?w=320|640`
 * gives a smaller copy. With `withConditions` each frame also carries what
 * the weather recorder stored for its place and time (`conditions`, null
 * with `conditions_note` when nothing was); an API that does not know the
 * parameter yet answers plain frames.
 */
export async function fetchPrivateFrames(
  videoId: number,
  day: string,
  token?: string | null,
  withConditions = false,
): Promise<FramesResponse> {
  return v1<V1FrameList>(
    'GET',
    `/cameras/${videoId}/frames?day=${encodeURIComponent(day)}${withConditions ? '&include=conditions' : ''}`,
    token,
  )
    .then(toFrames)
    .catch(() => ({ day, frames: [] }))
}

/* ──── Owner accounts (DAN-39/DAN-41) ──── */

/** `GET /accounts` — every account the caller belongs to. */
export async function fetchMyAccounts(
  token?: string | null,
): Promise<Array<MyAccount>> {
  const res = await v1<V1List<V1Account>>('GET', '/accounts', token)
  return (res.data ?? []).map(toMyAccount)
}

/**
 * A company account of the caller's own (`POST /accounts`, DAN-627): they
 * become its admin. 429 with the reason past 3 accounts that are not on a
 * plan, or 3 made in 24 hours. Until it is on a plan it holds people and
 * invitations only.
 */
export async function createCompanyAccount(
  name: string,
  token?: string | null,
): Promise<MyAccount> {
  return toMyAccount(await v1<V1Account>('POST', '/accounts', token, { name }))
}

/**
 * Who the caller is (`GET /credential`) and the accounts they belong to
 * (`GET /accounts`). `limits` are the personal account's (every account has
 * the same ones today), null for someone with no account yet.
 */
export async function fetchMe(token?: string | null): Promise<Me> {
  const [credential, accounts] = await Promise.all([
    v1<V1Credential>('GET', '/credential', token),
    fetchMyAccounts(token),
  ])
  const personal = accounts.find((a) => a.personal)
  return {
    user_id: credential.user_id ?? '',
    is_admin: credential.admin,
    limits: (personal ?? accounts.at(0))?.limits ?? null,
    personal_account_id: personal?.account_id ?? null,
    accounts,
  }
}

/** One list per account, joined. `accounts` saves the lookup when the caller
 *  already has them. */
async function acrossAccounts<T>(
  token: string | null | undefined,
  accounts: Array<MyAccount> | undefined,
  list: (accountId: number) => Promise<Array<T>>,
): Promise<Array<T>> {
  const mine = accounts ?? (await fetchMyAccounts(token))
  const lists = await Promise.all(mine.map((a) => list(a.account_id)))
  return lists.flat()
}

/**
 * The locations of the caller's accounts, any status (a restricted viewer:
 * only those holding a camera picked for them).
 */
export function fetchMySublocations(
  token?: string | null,
  accounts?: Array<MyAccount>,
): Promise<Array<OwnerSublocation>> {
  return acrossAccounts(token, accounts, async (id) =>
    (await v1All<V1Location>(`/accounts/${id}/locations`, token)).map(
      toOwnerSublocation,
    ),
  )
}

/**
 * A location in `input.account_id`, or in the caller's own account, which
 * `POST /accounts/personal` returns (creating it the first time).
 */
export async function createMySublocation(
  input: OwnerSublocationInput,
  token?: string | null,
): Promise<OwnerSublocation> {
  const accountId =
    input.account_id ??
    (await v1<V1Account>('POST', '/accounts/personal', token)).id
  return toOwnerSublocation(
    await v1<V1Location>(
      'POST',
      `/accounts/${accountId}/locations`,
      token,
      ownerLocationBody(input, false),
    ),
  )
}

export async function updateMySublocation(
  id: number,
  input: OwnerSublocationInput,
  token?: string | null,
): Promise<OwnerSublocation> {
  return toOwnerSublocation(
    await v1<V1Location>(
      'PATCH',
      `/locations/${id}`,
      token,
      ownerLocationBody(input, true),
    ),
  )
}

/** 409 (the API's own message) when it still has cameras — the caller shows
 *  that message inline rather than deleting. */
export function deleteMySublocation(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/locations/${id}`, token)
}

/** The cameras the caller can view through their accounts, any status. */
export function fetchMyVideos(
  token?: string | null,
  accounts?: Array<MyAccount>,
): Promise<Array<OwnerVideo>> {
  return acrossAccounts(token, accounts, async (id) =>
    (await v1All<V1Camera>(`/accounts/${id}/cameras`, token)).map(toOwnerVideo),
  )
}

/**
 * One camera the caller may see: a member's, or any camera for NationCam
 * staff. Null when there is no such camera for them (the API answers 404
 * either way, so a camera's existence is never revealed).
 */
export async function fetchMyVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo | null> {
  try {
    return toOwnerVideo(await v1<V1Camera>('GET', `/cameras/${id}`, token))
  } catch (err) {
    if (err instanceof ApiV1Error && err.status === 404) return null
    throw err
  }
}

/**
 * live/offline/paused/pending/unknown for every camera of one account the
 * caller can view (DAN-207). Never fails per camera: an unreachable
 * streaming server just reads `unknown`.
 */
export async function fetchMyVideoStatuses(
  accountId: number,
  token?: string | null,
): Promise<Array<VideoStatus>> {
  const rows = await v1All<V1CameraStatus>(
    `/accounts/${accountId}/cameras/status`,
    token,
  )
  return rows.map((r) => ({ video_id: r.camera_id, state: r.state }))
}

/** 429 past the account's camera limit or its daily limit; 503 when stream
 *  management is not configured — both carry the API's own message. */
export async function createMyVideo(
  accountId: number,
  input: CreateOwnerVideoInput,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(
    await v1<V1Camera>('POST', `/accounts/${accountId}/cameras`, token, {
      name: input.title,
      rtsp_url: input.rtsp_url,
      location_id: input.sublocation_id,
      about: input.about ?? '',
    }),
  )
}

export async function updateMyVideo(
  id: number,
  input: UpdateOwnerVideoInput,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(
    await v1<V1Camera>('PATCH', `/cameras/${id}`, token, {
      name: input.title,
      about: input.about ?? '',
    }),
  )
}

/** 409 when the camera isn't `active`; 502 when the streaming server
 *  refuses. */
export async function pauseMyVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(await v1<V1Camera>('POST', `/cameras/${id}/pause`, token))
}

/** 409 when the camera isn't `paused`. */
export async function resumeMyVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(
    await v1<V1Camera>('POST', `/cameras/${id}/resume`, token),
  )
}

export function deleteMyVideo(
  id: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/cameras/${id}`, token)
}

/* ──── Accounts, members and invites (DAN-381/DAN-382) ──── */

export async function fetchAccountMembers(
  accountId: number,
  token?: string | null,
): Promise<Array<AccountMember>> {
  const res = await v1<V1List<V1Member>>(
    'GET',
    `/accounts/${accountId}/members`,
    token,
  )
  return (res.data ?? []).map((m) => toAccountMember(accountId, m))
}

/** 409 when it would demote the account's last admin. */
export async function updateAccountMember(
  accountId: number,
  userId: string,
  input: MemberSelectionInput,
  token?: string | null,
): Promise<AccountMember> {
  return toAccountMember(
    accountId,
    await v1<V1Member>(
      'PUT',
      `/accounts/${accountId}/members/${enc(userId)}`,
      token,
      memberSelectionBody(input),
    ),
  )
}

/** Removes a member; a member removing themselves is "leave". 409 for the
 *  last admin. */
export function removeAccountMember(
  accountId: number,
  userId: string,
  token?: string | null,
): Promise<void> {
  return v1<void>(
    'DELETE',
    `/accounts/${accountId}/members/${enc(userId)}`,
    token,
  )
}

/** The response carries the invite token, once — never stored by the API. */
export async function createAccountInvite(
  accountId: number,
  input: MemberSelectionInput,
  token?: string | null,
): Promise<CreatedInvite> {
  return toCreatedInvite(
    accountId,
    await v1<V1CreatedInvite>(
      'POST',
      `/accounts/${accountId}/invites`,
      token,
      memberSelectionBody(input),
    ),
  )
}

/** Thrown by `acceptInvite` so the page can tell a dead invite (404 unknown,
 *  409 used or already a member, 410 expired) from a transient failure. */
export class InviteError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

/** `POST /invites/accept` — the token travels in the body, never the URL. */
export async function acceptInvite(
  inviteToken: string,
  token?: string | null,
): Promise<AccountMember> {
  try {
    const res = await v1<V1Member & { account_id: number }>(
      'POST',
      '/invites/accept',
      token,
      { token: inviteToken },
    )
    return toAccountMember(res.account_id, res)
  } catch (err) {
    if (err instanceof ApiV1Error)
      throw new InviteError(err.message, err.status)
    throw err
  }
}

/** `GET /staff/accounts` — every account with counts (NationCam staff). */
export async function fetchAllAccounts(
  token?: string | null,
): Promise<Array<AdminAccount>> {
  const rows = await v1All<V1StaffAccount>('/staff/accounts', token)
  return rows.map(toAdminAccount)
}

export async function createAccount(
  input: { name: string; admin_user_id?: string },
  token?: string | null,
): Promise<AdminAccount> {
  return toAdminAccount(
    await v1<V1StaffAccount>('POST', '/staff/accounts', token, input),
  )
}

/**
 * A customer NationCam sold to, set up in one call (DAN-627): the account,
 * its plan, invoice billing, and the invitation for its first person. The
 * account starts with no member; `invite_token` is returned this once.
 */
export async function createCustomer(
  input: NewCustomerInput,
  token?: string | null,
): Promise<CreatedCustomer> {
  return toCreatedCustomer(
    await v1<V1CreatedStaffAccount>(
      'POST',
      '/staff/accounts',
      token,
      newCustomerBody(input),
    ),
  )
}

/* ──── Billing (DAN-627) ──── */

/** Where one of the caller's accounts stands with its payments. A viewer
 *  gets the state, plan and message only (`full` is false). */
export async function fetchAccountBilling(
  accountId: number,
  token?: string | null,
): Promise<AccountBilling> {
  return toAccountBilling(
    await v1<V1AccountBilling>('GET', `/accounts/${accountId}/billing`, token),
  )
}

/* ──── Card payments (DAN-627) ──── */

/** Whether card payment is on (`GET /billing/config`), for a signed-in
 *  page. Any failure reads as off: the page then offers "Talk to us". */
export async function fetchBillingConfig(
  token?: string | null,
): Promise<BillingConfig> {
  try {
    return toBillingConfig(
      await v1<V1BillingConfig>('GET', '/billing/config', token),
    )
  } catch {
    return toBillingConfig(null)
  }
}

/**
 * The same question from a public page, asked as the website itself (the
 * visitor may be signed out). False on any failure, so a marketing page
 * stays exactly as it is unless the API plainly says card payment is on.
 */
export async function fetchSelfServe(): Promise<boolean> {
  try {
    const res = await catalogueFetch('/billing/config')
    if (!res.ok) return false
    return toBillingConfig((await res.json()) as V1BillingConfig).self_serve
  } catch {
    return false
  }
}

/**
 * Starts a card payment for a plan and a number of cameras and answers the
 * payment provider's page to send the browser to. The API builds the
 * addresses the customer comes back to; nothing here names one.
 */
export async function startAccountCheckout(
  accountId: number,
  plan: string,
  cameras: number,
  token?: string | null,
): Promise<string> {
  const res = await v1<V1Redirect>(
    'POST',
    `/accounts/${accountId}/billing/checkout`,
    token,
    { plan, cameras },
  )
  return res.url
}

/** The payment provider's own page for the account: card, invoices, plan
 *  and camera count, cancelling. */
export async function openBillingPortal(
  accountId: number,
  token?: string | null,
): Promise<string> {
  const res = await v1<V1Redirect>(
    'POST',
    `/accounts/${accountId}/billing/portal`,
    token,
  )
  return res.url
}

/** Asks the payment provider where the account stands now and answers its
 *  billing: what the page calls when a customer comes back from paying. */
export async function syncAccountBilling(
  accountId: number,
  token?: string | null,
): Promise<AccountBilling> {
  return toAccountBilling(
    await v1<V1AccountBilling>(
      'POST',
      `/accounts/${accountId}/billing/sync`,
      token,
    ),
  )
}

/** Everything about an account's billing (NationCam staff). */
export async function fetchStaffBilling(
  accountId: number,
  token?: string | null,
): Promise<StaffBilling> {
  return toStaffBilling(
    await v1<V1StaffBilling>(
      'GET',
      `/staff/accounts/${accountId}/billing`,
      token,
    ),
  )
}

/**
 * Changes an account's billing (staff): only the fields in `change` are
 * sent, `null` clears one. See `lib/billing.ts` for the changes the dialog
 * makes. The API refuses what does not fit (409, 422) with the reason.
 */
export async function updateStaffBilling(
  accountId: number,
  change: BillingChange,
  token?: string | null,
): Promise<StaffBilling> {
  return toStaffBilling(
    await v1<V1StaffBilling>(
      'PATCH',
      `/staff/accounts/${accountId}/billing`,
      token,
      change,
    ),
  )
}

/** The newest 50 rows of an account's billing ledger (staff). */
export async function fetchBillingEvents(
  accountId: number,
  token?: string | null,
): Promise<Array<BillingEvent>> {
  const res = await v1<V1Page<V1BillingEvent>>(
    'GET',
    `/staff/accounts/${accountId}/billing/events?limit=50`,
    token,
  )
  return (res.data ?? []).map(toBillingEvent)
}

/** 409 for a personal account. */
export async function renameAccount(
  accountId: number,
  name: string,
  token?: string | null,
): Promise<AdminAccount> {
  return toAdminAccount(
    await v1<V1StaffAccount>('PATCH', `/staff/accounts/${accountId}`, token, {
      name,
    }),
  )
}

/** `GET /plans` — the plans an account can be on, and what each gives. */
export async function fetchPlans(token?: string | null): Promise<Array<Plan>> {
  const res = await v1<V1List<V1Plan>>('GET', '/plans', token)
  return (res.data ?? []).map(toPlan)
}

/**
 * Sets an account's plan, photo retention override and project end date
 * (staff). Only the fields in `change` are sent; `null` clears one. A change
 * that would keep photos for less time is refused with 422 (see
 * `needsRetentionConfirm` in lib/plans.ts) until `confirmShorter` is true.
 */
export async function updateAccountPlan(
  accountId: number,
  change: AccountPlanChange,
  confirmShorter: boolean,
  token?: string | null,
): Promise<AdminAccount> {
  return toAdminAccount(
    await v1<V1StaffAccount>('PATCH', `/staff/accounts/${accountId}`, token, {
      ...change,
      ...(confirmShorter ? { confirm_shorter_retention: true } : {}),
    }),
  )
}

/**
 * Removes the account with its members and invite links. 409 (the message
 * says why) while it still owns a location or camera, and for a personal
 * account. The counts are on the list row, not in the 409.
 */
export function deleteAccount(
  accountId: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/staff/accounts/${accountId}`, token)
}

export function moveVideoToAccount(
  videoId: number,
  accountId: number,
  token?: string | null,
): Promise<unknown> {
  return v1<unknown>('PUT', `/cameras/${videoId}/account`, token, {
    account_id: accountId,
  })
}

/** Moves the location and every camera in it. */
export function moveSublocationToAccount(
  sublocationId: number,
  accountId: number,
  token?: string | null,
): Promise<unknown> {
  return v1<unknown>('PUT', `/locations/${sublocationId}/account`, token, {
    account_id: accountId,
  })
}

/* ──── Admin review queue (DAN-39/DAN-41) ──── */

/** `GET /review-queue` — pending locations and cameras, oldest first (at
 *  most 200 of each). */
export async function fetchReviewQueue(
  token?: string | null,
): Promise<ReviewQueue> {
  const res = await v1<V1ReviewQueue>('GET', '/review-queue', token)
  return {
    sublocations: (res.locations ?? []).map(toOwnerSublocation),
    videos: (res.cameras ?? []).map(toOwnerVideo),
  }
}

export async function approveVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(
    await v1<V1StaffCamera>('POST', `/cameras/${id}/approve`, token),
  )
}

export async function rejectVideo(
  id: number,
  note: string,
  token?: string | null,
): Promise<OwnerVideo> {
  return toOwnerVideo(
    await v1<V1StaffCamera>('POST', `/cameras/${id}/reject`, token, { note }),
  )
}

export async function approveSublocation(
  id: number,
  token?: string | null,
): Promise<OwnerSublocation> {
  return toOwnerSublocation(
    await v1<V1StaffLocation>('POST', `/locations/${id}/approve`, token),
  )
}

export async function rejectSublocation(
  id: number,
  note: string,
  token?: string | null,
): Promise<OwnerSublocation> {
  return toOwnerSublocation(
    await v1<V1StaffLocation>('POST', `/locations/${id}/reject`, token, {
      note,
    }),
  )
}

/* ──── Sign-in provider's users (admin Users panel, DAN-37/DAN-41) ────
   The connection to the sign-in provider is optional server-side. When it is
   not set up these three answer 503 `unavailable`, and the panel renders
   "Not configured": so they resolve to `null` for that one case. Any other
   failure (401/403, 502 when the provider is down) still throws, so the
   panel shows a real error instead of silently looking unconfigured. */

async function staffGetOrNotConfigured<T>(
  path: string,
  token?: string | null,
): Promise<T | null> {
  try {
    return await v1<T>('GET', path, token)
  } catch (err) {
    if (
      err instanceof ApiV1Error &&
      err.status === 503 &&
      err.code === 'unavailable'
    )
      return null
    throw err
  }
}

/**
 * `GET /staff/users` — one page. `cursor` is the `next_cursor` of the page
 * before (leave out for the first); keep `limit` the same from page to page.
 * `null` when not configured.
 */
export async function fetchAdminUsers(
  limit: number,
  cursor: string | undefined,
  token?: string | null,
): Promise<AdminUsersResponse | null> {
  const res = await staffGetOrNotConfigured<
    V1Page<V1StaffUser> & { total: number }
  >(pagePath('/staff/users', limit, cursor), token)
  if (!res) return null
  return {
    total: res.total,
    users: (res.data ?? []).map(toAdminUser),
    next_cursor: res.next_cursor,
  }
}

/** `GET /staff/users/stats` — `null` when not configured. */
export function fetchAdminUserStats(
  token?: string | null,
): Promise<AdminUserStats | null> {
  return staffGetOrNotConfigured<AdminUserStats>('/staff/users/stats', token)
}

/** `GET /staff/roles` — `null` when not configured. */
export async function fetchAdminRoles(
  token?: string | null,
): Promise<AdminRolesResponse | null> {
  const res = await staffGetOrNotConfigured<V1List<V1StaffRole>>(
    '/staff/roles',
    token,
  )
  return res ? { roles: (res.data ?? []).map(toAdminRole) } : null
}
