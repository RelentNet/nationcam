import type { DewarpProfile, Projection } from '@/lib/dewarp/projection'
import type { ListedProfile } from '@/lib/dewarp/profiles'
import type {
  AccountMember,
  Ad,
  AdInput,
  AdminAccount,
  AdminPost,
  AdminRolesResponse,
  AdminUserStats,
  AdminUsersResponse,
  Alert,
  AudioStation,
  AudioStationInput,
  Branding,
  CameraDetail,
  Conditions,
  ConditionsOverride,
  CreateOwnerVideoInput,
  CreateStateInput,
  CreateStreamInput,
  CreateSublocationInput,
  CreateVideoInput,
  CreatedInvite,
  EventInput,
  EventItem,
  FramesResponse,
  Host,
  Lightning,
  LightningResult,
  Me,
  MemberSelectionInput,
  MyAccount,
  OwnerSublocation,
  OwnerSublocationInput,
  OwnerVideo,
  PaginatedResponse,
  Post,
  PostInput,
  PostsListResponse,
  RelatedPost,
  ReviewQueue,
  ServedAd,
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
} from '@/lib/types'

/**
 * The browser reaches the Go API through a same-origin `/api` proxy (see
 * `routes/api.$.ts`), so a relative path is correct there. Server loaders have
 * no origin to resolve a relative path against, so they need an absolute base:
 *
 *   - production: `API_URL` must be the internal address of the Go API
 *     (e.g. `http://api:8080`) so SSR skips the public round trip
 *   - dev: the Go API does not run locally, so fall back to production's
 *     public read-only API — the same source the dev `/api` proxy uses
 *
 * `import.meta.env.SSR` is replaced at build time, so the client bundle keeps
 * only the relative branch and never references `process`.
 */
function serverApiBase(): string {
  const url = process.env.API_URL
  if (url) return url
  // A production server that silently fell back to the public URL would keep
  // working while round-tripping every render out to the internet, so refuse
  // to start instead.
  if (import.meta.env.PROD) {
    throw new Error(
      'API_URL is not set. The SSR server needs the internal Go API address ' +
        '(e.g. http://api:8080); refusing to fall back to the public URL in production.',
    )
  }
  return 'https://nationcam.com/api'
}

export const API_BASE = import.meta.env.SSR ? serverApiBase() : '/api'

/* ──── Helpers ──── */

async function get<T>(path: string): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    headers: { Accept: 'application/json' },
  })
  if (!res.ok) {
    throw new Error(`GET ${path} failed: ${res.status} ${res.statusText}`)
  }
  return res.json() as Promise<T>
}

async function post<T>(
  path: string,
  body: unknown,
  token?: string | null,
): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Accept: 'application/json',
  }
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}${path}`, {
    method: 'POST',
    headers,
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(`POST ${path} failed: ${res.status} ${text}`)
  }
  return res.json() as Promise<T>
}

async function put<T>(
  path: string,
  body: unknown,
  token?: string | null,
): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Accept: 'application/json',
  }
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}${path}`, {
    method: 'PUT',
    headers,
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(`PUT ${path} failed: ${res.status} ${text}`)
  }
  return res.json() as Promise<T>
}

async function patch<T>(
  path: string,
  body: unknown,
  token?: string | null,
): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Accept: 'application/json',
  }
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}${path}`, {
    method: 'PATCH',
    headers,
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(`PATCH ${path} failed: ${res.status} ${text}`)
  }
  return res.json() as Promise<T>
}

async function del(path: string, token?: string | null): Promise<void> {
  const headers: Record<string, string> = {}
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}${path}`, {
    method: 'DELETE',
    headers,
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(`DELETE ${path} failed: ${res.status} ${text}`)
  }
}

async function authedGet<T>(path: string, token?: string | null): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
  }
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(`${API_BASE}${path}`, { headers })
  if (!res.ok) {
    throw new Error(`GET ${path} failed: ${res.status} ${res.statusText}`)
  }
  return res.json() as Promise<T>
}

/**
 * Fills the five branding fields with their defaults so create/update always
 * send a complete, valid payload (the API validates hero_kind and the URLs).
 */
function brandingBody(input: Partial<Branding>): Branding {
  return {
    hero_url: input.hero_url ?? '',
    hero_kind: input.hero_kind ?? 'video',
    logo_url: input.logo_url ?? '',
    sponsor_url: input.sponsor_url ?? '',
    sponsor_link: input.sponsor_link ?? '',
    title_url: input.title_url ?? '',
    tourism_name: input.tourism_name ?? '',
    tourism_url: input.tourism_url ?? '',
  }
}

/**
 * Same idea for the host block: every field present, nulls for the optional
 * coordinates and date, so the API's validator sees one consistent shape.
 */
function hostBody(input: Partial<Host>): Host {
  return {
    lat: input.lat ?? null,
    lng: input.lng ?? null,
    host_name: input.host_name ?? '',
    host_url: input.host_url ?? '',
    host_since: input.host_since || null,
    address: input.address ?? '',
  }
}

/**
 * Same idea for the tide-station / river-gauge overrides: every field
 * present, empty string when unset so the API's write path sees "no
 * override" (NULL) rather than omitting the key.
 */
function conditionsOverrideBody(
  input: Partial<ConditionsOverride>,
): ConditionsOverride {
  return {
    noaa_station_id: input.noaa_station_id || '',
    usgs_site_id: input.usgs_site_id || '',
  }
}

/* ──── Uploads ──── */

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

export async function fetchStates(): Promise<Array<State>> {
  return get<Array<State>>('/states')
}

export async function fetchStateBySlug(slug: string): Promise<State> {
  return get<State>(`/states/${slug}`)
}

export async function createState(
  input: CreateStateInput,
  token?: string | null,
): Promise<State> {
  return post<State>(
    '/states',
    {
      name: input.name,
      description: input.description ?? '',
      about: input.about ?? '',
      upcoming: input.upcoming ?? false,
      ...brandingBody(input),
    },
    token,
  )
}

export async function updateState(
  id: number,
  input: UpdateStateInput,
  token?: string | null,
): Promise<State> {
  return put<State>(
    `/states/${id}`,
    {
      name: input.name,
      description: input.description ?? '',
      about: input.about ?? '',
      upcoming: input.upcoming ?? false,
      ...brandingBody(input),
    },
    token,
  )
}

export async function deleteState(
  slug: string,
  token?: string | null,
): Promise<void> {
  return del(`/states/${slug}`, token)
}

export async function fetchStatesPaginated(
  page: number,
  perPage: number,
  token?: string | null,
): Promise<PaginatedResponse<State>> {
  return authedGet<PaginatedResponse<State>>(
    `/states/paginated?page=${page}&per_page=${perPage}`,
    token,
  )
}

/* ──── Sublocations ──── */

export async function fetchSublocationsByState(
  stateSlug: string,
): Promise<Array<Sublocation>> {
  return get<Array<Sublocation>>(`/states/${stateSlug}/sublocations`)
}

export async function fetchSublocationBySlug(
  slug: string,
): Promise<Sublocation> {
  return get<Sublocation>(`/sublocations/${slug}`)
}

/**
 * Current conditions for the sublocation's coordinates. Null on 404 (no
 * lat/lng set) or any failure — the page simply renders no weather panel.
 */
export async function fetchWeather(slug: string): Promise<Weather | null> {
  return get<Weather>(`/sublocations/${slug}/weather`).catch(() => null)
}

/**
 * Forecast plus tides/river stage for the sublocation's coordinates. Null on
 * 404 (no lat/lng set) or any failure — the page simply renders no
 * conditions section.
 */
export async function fetchConditions(
  slug: string,
): Promise<Conditions | null> {
  return get<Conditions>(`/sublocations/${slug}/conditions`).catch(() => null)
}

/**
 * Satellite lightning status for the sublocation's coordinates. Unlike the
 * other fetchers this keeps the two failure modes apart, because the panel
 * renders them differently: `null` on 404 (no lat/lng — no card at all),
 * `'unavailable'` on 503 or any other failure (the feed is stale — a muted
 * "Lightning data unavailable" card). Used by the route loaders for the
 * server render and by the card's 60-second client-side poll.
 */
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

/** `/api/hls/{id}/index.m3u8` — the proxied src the API hands out for Restreamer cameras. */
const HLS_PROXY_SRC = /^\/api\/hls\/(\d+)\/index\.m3u8$/

/** The camera id of a proxied HLS src, or null for any other src. */
export function hlsProxyVideoId(src: string): number | null {
  const m = src.match(HLS_PROXY_SRC)
  return m ? Number(m[1]) : null
}

/** A raw Restreamer HLS src, as /me/videos returns it for a public camera. */
const RAW_RESTREAMER_SRC = /^https?:\/\/[^?]+\/memfs\/[^/?]+\.m3u8/

/**
 * The src to hand a signed-in player for a camera from /me/videos (DAN-207).
 * A private camera already arrives as the `/api/hls/{id}` proxy form; a public
 * one arrives as its raw Restreamer URL, which would play through the
 * unsigned stream-proxy. Normalising it to the proxy form plays every
 * Restreamer camera the same way: a stream token (sent with the bearer) and
 * the signed proxy. Anything else (external HLS/MP4) is left as stored.
 */
export function watchSrc(video: { video_id: number; src: string }): string {
  return RAW_RESTREAMER_SRC.test(video.src)
    ? `/api/hls/${video.video_id}/index.m3u8`
    : video.src
}

/**
 * A short-lived playback token for a proxied camera. Browser-only and never
 * cached: the player calls it at mount and again before the token expires.
 * Throws the API's message on failure.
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

export async function fetchLightning(slug: string): Promise<LightningResult> {
  try {
    const res = await fetch(`${API_BASE}/sublocations/${slug}/lightning`, {
      headers: { Accept: 'application/json' },
    })
    if (res.status === 404) return null
    if (!res.ok) return 'unavailable'
    return (await res.json()) as Lightning
  } catch {
    return 'unavailable'
  }
}

/**
 * Active NWS watches/warnings/advisories for the sublocation's coordinates,
 * most severe first. Resolves to `[]` on 404 (no lat/lng), any upstream
 * failure, or a timeout — the API itself never errors for this endpoint,
 * but the fetch is wrapped the same defensive way as the other panel
 * fetchers in case the request itself fails client-side. Used by the route
 * loaders for the server render and by the banner's 5-minute client-side poll.
 */
export async function fetchAlerts(slug: string): Promise<Array<Alert>> {
  return get<{ alerts: Array<Alert> }>(`/sublocations/${slug}/alerts`)
    .then((r) => r.alerts)
    .catch(() => [])
}

export async function createSublocation(
  input: CreateSublocationInput,
  token?: string | null,
): Promise<Sublocation> {
  return post<Sublocation>(
    '/sublocations',
    {
      name: input.name,
      description: input.description ?? '',
      state_id: input.state_id,
      about: input.about ?? '',
      ...brandingBody(input),
      ...hostBody(input),
      ...conditionsOverrideBody(input),
    },
    token,
  )
}

export async function updateSublocation(
  id: number,
  input: UpdateSublocationInput,
  token?: string | null,
): Promise<Sublocation> {
  return put<Sublocation>(
    `/sublocations/${id}`,
    {
      name: input.name,
      description: input.description ?? '',
      state_id: input.state_id,
      about: input.about ?? '',
      ...brandingBody(input),
      ...hostBody(input),
      ...conditionsOverrideBody(input),
    },
    token,
  )
}

export async function deleteSublocation(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/sublocations/${id}`, token)
}

export async function fetchSublocationsPaginated(
  page: number,
  perPage: number,
  token?: string | null,
): Promise<PaginatedResponse<Sublocation>> {
  return authedGet<PaginatedResponse<Sublocation>>(
    `/sublocations/paginated?page=${page}&per_page=${perPage}`,
    token,
  )
}

/* ──── Videos ──── */

/**
 * `sort` mirrors the API's `GET /videos?sort=` param: `'views'` backs
 * /cameras/popular (and the home "Most watched" row), `'newest'` backs
 * /cameras/new (and the home "Newest" row). Omit for the default title order.
 */
export async function fetchVideos(options?: {
  sort?: 'views' | 'newest'
}): Promise<Array<Video>> {
  const query = options?.sort ? `?sort=${options.sort}` : ''
  return get<Array<Video>>(`/videos${query}`)
}

export async function fetchVideosByState(
  stateId: number,
): Promise<Array<Video>> {
  return get<Array<Video>>(`/videos?state_id=${stateId}`)
}

export async function fetchVideosBySublocation(
  sublocationId: number,
): Promise<Array<Video>> {
  return get<Array<Video>>(`/videos?sublocation_id=${sublocationId}`)
}

export async function deleteVideo(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/videos/${id}`, token)
}

export async function createVideo(
  input: CreateVideoInput,
  token?: string | null,
): Promise<Video> {
  return post<Video>(
    '/videos',
    {
      title: input.title,
      src: input.src,
      type: input.type,
      state_id: input.state_id,
      sublocation_id: input.sublocation_id ?? null,
      status: input.status ?? 'active',
      about: input.about ?? '',
    },
    token,
  )
}

export async function updateVideo(
  id: number,
  input: UpdateVideoInput,
  token?: string | null,
): Promise<Video> {
  return put<Video>(
    `/videos/${id}`,
    {
      title: input.title,
      src: input.src,
      type: input.type,
      state_id: input.state_id,
      sublocation_id: input.sublocation_id ?? null,
      status: input.status ?? 'active',
      about: input.about ?? '',
    },
    token,
  )
}

/** `PUT /videos/{id}/visibility` — NationCam admins only (DAN-205). */
export function setVideoVisibility(
  id: number,
  visibility: Visibility,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'PUT',
    `/videos/${id}/visibility`,
    { visibility },
    token,
  )
}

/**
 * `PUT /videos/{id}/projection` — set or clear (null) a camera's dewarp
 * setting. NationCam admins only (DAN-567). Throws the API's own message,
 * e.g. an out-of-range tilt.
 */
export function setVideoProjection(
  id: number,
  projection: Projection | null,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'PUT',
    `/videos/${id}/projection`,
    { projection },
    token,
  )
}

/**
 * `GET /dewarp-profiles` — the camera models a projection can name. Public:
 * the player resolves a camera's projection with it.
 */
export async function fetchDewarpProfiles(): Promise<Array<ListedProfile>> {
  const res = await get<{ profiles?: Array<ListedProfile> }>('/dewarp-profiles')
  return Array.isArray(res.profiles) ? res.profiles : []
}

/** `GET /dewarp-profiles/usage` — cameras per profile slug. Admins only. */
export async function fetchDewarpProfileUsage(
  token?: string | null,
): Promise<Record<string, number>> {
  const res = await meGet<{ usage?: Record<string, number> }>(
    '/dewarp-profiles/usage',
    token,
  )
  return res.usage ?? {}
}

/**
 * `POST /dewarp-profiles` — create (or import) a profile. Admins only.
 * Throws the API's own message: the invalid field, or that the slug is taken.
 */
export function createDewarpProfile(
  profile: DewarpProfile,
  token?: string | null,
): Promise<ListedProfile> {
  return meWrite<ListedProfile>('POST', '/dewarp-profiles', profile, token)
}

/** `PUT /dewarp-profiles/{slug}` — replace a profile's numbers. Admins only. */
export function updateDewarpProfile(
  profile: DewarpProfile,
  token?: string | null,
): Promise<ListedProfile> {
  return meWrite<ListedProfile>(
    'PUT',
    `/dewarp-profiles/${encodeURIComponent(profile.slug)}`,
    profile,
    token,
  )
}

/**
 * `DELETE /dewarp-profiles/{slug}` — admins only. Throws the API's message
 * when cameras still use the profile.
 */
export function deleteDewarpProfile(
  slug: string,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'DELETE',
    `/dewarp-profiles/${encodeURIComponent(slug)}`,
    undefined,
    token,
  )
}

/** `PUT /sublocations/{id}/visibility` — a private location hides itself and
 *  every camera in it. NationCam admins only (DAN-205). */
export function setSublocationVisibility(
  id: number,
  visibility: Visibility,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'PUT',
    `/sublocations/${id}/visibility`,
    { visibility },
    token,
  )
}

/** Largest page the API serves (`per_page` is capped at 500). */
const ADMIN_PAGE_SIZE = 500

/**
 * Every row of an admin paginated list, any status and visibility. The
 * console's pickers and panels need the full set, so this walks the pages.
 */
async function fetchAllPages<T>(
  fetchPage: (page: number) => Promise<PaginatedResponse<T>>,
): Promise<Array<T>> {
  const rows: Array<T> = []
  for (let page = 1; ; page++) {
    const res = await fetchPage(page)
    const data = Array.isArray(res.data) ? res.data : []
    rows.push(...data)
    if (data.length === 0 || rows.length >= res.total) break
  }
  return rows
}

/** Every camera for the admin console, private ones included. */
export function fetchAllVideosAdmin(
  token?: string | null,
): Promise<Array<Video>> {
  return fetchAllPages((page) =>
    fetchVideosPaginated(page, ADMIN_PAGE_SIZE, token),
  )
}

/** Every location for the admin console, private ones included. */
export function fetchAllSublocationsAdmin(
  token?: string | null,
): Promise<Array<Sublocation>> {
  return fetchAllPages((page) =>
    fetchSublocationsPaginated(page, ADMIN_PAGE_SIZE, token),
  )
}

export async function fetchVideosPaginated(
  page: number,
  perPage: number,
  token?: string | null,
): Promise<PaginatedResponse<Video>> {
  return authedGet<PaginatedResponse<Video>>(
    `/videos/paginated?page=${page}&per_page=${perPage}`,
    token,
  )
}

/* ──── Streams (Restreamer) ──── */

export async function fetchStreams(
  token?: string | null,
): Promise<Array<StreamDetail>> {
  return authedGet<Array<StreamDetail>>('/streams', token)
}

export async function createStream(
  input: CreateStreamInput,
  token?: string | null,
): Promise<StreamResponse> {
  return post<StreamResponse>(
    '/streams',
    { name: input.name, rtspUrl: input.rtspUrl },
    token,
  )
}

export async function deleteStream(
  id: string,
  token?: string | null,
): Promise<void> {
  return del(`/streams/${id}`, token)
}

export async function restartStream(
  id: string,
  token?: string | null,
): Promise<StreamResponse> {
  return post<StreamResponse>(`/streams/${id}/restart`, {}, token)
}

/* ──── Ads ──── */

export async function fetchAds(token?: string | null): Promise<Array<Ad>> {
  return authedGet<Array<Ad>>('/ads', token)
}

export async function createAd(
  input: AdInput,
  token?: string | null,
): Promise<Ad> {
  return post<Ad>('/ads', input, token)
}

export async function updateAd(
  id: number,
  input: AdInput,
  token?: string | null,
): Promise<Ad> {
  return put<Ad>(`/ads/${id}`, input, token)
}

export async function deleteAd(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/ads/${id}`, token)
}

/* ──── Ads — viewer delivery ──── */

/**
 * Ask the resolver for an ad. 204 (nothing sold) and *any* failure both return
 * null: an ad must never block or break the page it sits on, so the callers
 * treat null as "just show the content". Browser-only — hits the same-origin
 * `/api` proxy.
 */
async function fetchServedAd(path: string): Promise<ServedAd | null> {
  try {
    const res = await fetch(`${API_BASE}${path}`, {
      headers: { Accept: 'application/json' },
    })
    if (res.status === 204 || !res.ok) return null
    const ad = (await res.json()) as ServedAd
    // A creative stored with an http:// URL is mixed content on an https page.
    if (ad.video_url.startsWith('http://'))
      ad.video_url = `https://${ad.video_url.slice('http://'.length)}`
    return ad
  } catch {
    return null
  }
}

export function fetchNextAd(videoId: number): Promise<ServedAd | null> {
  return fetchServedAd(`/ads/next?video_id=${videoId}`)
}

export function fetchBannerAd(scope: {
  placement: 'left' | 'right' | 'mobile'
  videoId?: number
  sublocationId?: number
  stateId?: number
}): Promise<ServedAd | null> {
  const q = new URLSearchParams({ placement: scope.placement })
  if (scope.videoId) q.set('video_id', String(scope.videoId))
  if (scope.sublocationId) q.set('sublocation_id', String(scope.sublocationId))
  if (scope.stateId) q.set('state_id', String(scope.stateId))
  return fetchServedAd(`/ads/banner?${q.toString()}`)
}

/**
 * Record one impression. Fire-and-forget: these are billing rows, but a failed
 * beacon must never surface to the viewer. video_id is optional (banners may be
 * viewed off a camera page).
 */
export function recordAdImpression(adId: number, videoId?: number): void {
  const q = videoId ? `?video_id=${videoId}` : ''
  void fetch(`${API_BASE}/ads/${adId}/impression${q}`, {
    method: 'POST',
  }).catch(() => {})
}

/**
 * URL of the click tracker, which records the click then 302-redirects to the
 * ad's click_url. Use as an anchor href / `window.open` target so the redirect
 * lands in a new tab and never navigates the player away.
 */
export function adClickUrl(adId: number, videoId?: number): string {
  const q = videoId ? `?video_id=${videoId}` : ''
  return `${API_BASE}/ads/${adId}/click${q}`
}

/* ──── Submissions (contact / "Add Your Camera" form) ──── */

/**
 * Submit the public contact form. No auth — hits the same-origin `/api` proxy,
 * which forwards to the rate-limited public `POST /submissions`. Returns
 * `{ ok: true }` on success; throws on any non-2xx so the form can show an error.
 */
export async function submitContact(
  input: SubmitContactInput,
): Promise<{ ok: boolean }> {
  return post<{ ok: boolean }>('/submissions', input)
}

/** List the latest submissions, newest first (admin). */
export async function fetchSubmissions(
  token?: string | null,
  kinds?: Array<string>,
): Promise<Array<Submission>> {
  const q = kinds?.length ? `?kind=${encodeURIComponent(kinds.join(','))}` : ''
  return authedGet<Array<Submission>>(`/submissions${q}`, token)
}

/** Mark a submission handled/unhandled (admin). Returns the updated row. */
export async function markSubmissionHandled(
  id: number,
  handled: boolean,
  token?: string | null,
): Promise<Submission> {
  return patch<Submission>(`/submissions/${id}`, { handled }, token)
}

/* ──── Field notes (posts) ──── */

/** Paginated published posts, newest first (default limit 20). */
export async function fetchPosts(
  params: { limit?: number; offset?: number } = {},
): Promise<PostsListResponse> {
  const q = new URLSearchParams()
  if (params.limit) q.set('limit', String(params.limit))
  if (params.offset) q.set('offset', String(params.offset))
  const qs = q.toString()
  return get<PostsListResponse>(`/posts${qs ? `?${qs}` : ''}`)
}

/** A single published post by slug. Throws on 404 — callers that render a
 *  page from this (the /notes/$slug route) catch and 404 the route. */
export async function fetchPostBySlug(slug: string): Promise<Post> {
  return get<Post>(`/posts/${slug}`)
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
  if (scope.videoId) q.set('video_id', String(scope.videoId))
  else if (scope.sublocationId)
    q.set('sublocation_id', String(scope.sublocationId))
  else if (scope.stateId) q.set('state_id', String(scope.stateId))
  else return []
  return get<Array<RelatedPost>>(`/posts?${q.toString()}`).catch(() => [])
}

/** Every post, any status, newest first (admin). */
export async function fetchAllPosts(
  token?: string | null,
): Promise<Array<AdminPost>> {
  return authedGet<Array<AdminPost>>('/posts/all', token)
}

export async function createPost(
  input: PostInput,
  token?: string | null,
): Promise<AdminPost> {
  return post<AdminPost>('/posts', input, token)
}

export async function updatePost(
  id: number,
  input: PostInput,
  token?: string | null,
): Promise<AdminPost> {
  return put<AdminPost>(`/posts/${id}`, input, token)
}

export async function deletePost(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/posts/${id}`, token)
}

/* ──── Events ──── */

/** Every upcoming event sitewide, soonest first (limit 50) — backs /events.
 *  Failures resolve to `[]` so the page renders an empty state instead of
 *  breaking. */
export async function fetchUpcomingEvents(): Promise<Array<EventItem>> {
  return get<Array<EventItem>>('/events?upcoming=1').catch(() => [])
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
  if (scope.videoId) q.set('video_id', String(scope.videoId))
  else if (scope.sublocationId)
    q.set('sublocation_id', String(scope.sublocationId))
  else return []
  return get<Array<EventItem>>(`/events?${q.toString()}`).catch(() => [])
}

/** Every event, upcoming or past, newest starts_at first (admin). */
export async function fetchAllEvents(
  token?: string | null,
): Promise<Array<EventItem>> {
  return authedGet<Array<EventItem>>('/events/all', token)
}

export async function createEvent(
  input: EventInput,
  token?: string | null,
): Promise<EventItem> {
  return post<EventItem>('/events', input, token)
}

export async function updateEvent(
  id: number,
  input: EventInput,
  token?: string | null,
): Promise<EventItem> {
  return put<EventItem>(`/events/${id}`, input, token)
}

export async function deleteEvent(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/events/${id}`, token)
}

/* ──── Audio stations (DAN-47) ──── */

/** Every DB-backed station, any scope (admin). AzuraCast stations don't live here. */
export async function fetchAudioStations(
  token?: string | null,
): Promise<Array<AudioStation>> {
  return authedGet<Array<AudioStation>>('/audio/stations/all', token)
}

export async function createAudioStation(
  input: AudioStationInput,
  token?: string | null,
): Promise<AudioStation> {
  return post<AudioStation>('/audio/stations', input, token)
}

export async function updateAudioStation(
  id: number,
  input: AudioStationInput,
  token?: string | null,
): Promise<AudioStation> {
  return put<AudioStation>(`/audio/stations/${id}`, input, token)
}

export async function deleteAudioStation(
  id: number,
  token?: string | null,
): Promise<void> {
  return del(`/audio/stations/${id}`, token)
}

/**
 * Single camera plus its related cameras. Hitting this endpoint is what
 * increments the camera's view count — the API does that server-side.
 */
export async function fetchCamera(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
): Promise<CameraDetail> {
  return get<CameraDetail>(
    `/videos/${stateSlug}/${sublocationSlug}/${cameraSlug}`,
  )
}

/* ──── Snapshot archive ──── */

/**
 * One local day's archived stills for a camera — today's by default. Failures
 * (feature not yet available, camera with no archive) resolve to an empty
 * list rather than throwing, so callers can render nothing instead of erroring.
 */
export async function fetchFrames(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
  day?: string,
): Promise<FramesResponse> {
  const q = day ? `?day=${day}` : ''
  return get<FramesResponse>(
    `/videos/${stateSlug}/${sublocationSlug}/${cameraSlug}/frames${q}`,
  ).catch(() => ({ day: day ?? '', frames: [] }))
}

/** Local days with at least one archived still, newest first. */
export async function fetchFrameDays(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
): Promise<Array<string>> {
  return get<{ days: Array<string> }>(
    `/videos/${stateSlug}/${sublocationSlug}/${cameraSlug}/frames/days`,
  )
    .then((r) => r.days)
    .catch(() => [])
}

/* ──── Private cameras (DAN-205/DAN-383) ──── */

/** Browser-facing path of a private camera's route, e.g. `snapshot.jpg?w=640`. */
export function privateVideoPath(videoId: number, rest: string): string {
  return `/api/private/videos/${videoId}/${rest}`
}

/**
 * Fetches a bearer-authenticated image (a private still or archive frame) and
 * returns a blob. An `<img>` cannot send headers, so the caller turns this
 * into an object URL and revokes it when done. `url` is the browser-facing
 * `/api/private/videos/...` path, as the frames listing returns it.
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

/** `GET /private/videos/{id}/frames/days` — newest first; [] on failure. */
export async function fetchPrivateFrameDays(
  videoId: number,
  token?: string | null,
): Promise<Array<string>> {
  return meGet<{ days: Array<string> }>(
    `/private/videos/${videoId}/frames/days`,
    token,
  )
    .then((r) => r.days)
    .catch(() => [])
}

/** `GET /private/videos/{id}/frames?day=` — an empty day on failure. */
export async function fetchPrivateFrames(
  videoId: number,
  day: string,
  token?: string | null,
): Promise<FramesResponse> {
  return meGet<FramesResponse>(
    `/private/videos/${videoId}/frames?day=${encodeURIComponent(day)}`,
    token,
  ).catch(() => ({ day, frames: [] }))
}

/* ──── Owner accounts (DAN-39/DAN-41) ──── */

/**
 * Parses the API's `{ error, detail? }` JSON error body into one message,
 * preferring `detail` when present — it carries the specific unmet
 * condition (missing permission, limit reached, wrong status for the
 * action) that the owner/admin dashboards show inline. Falls back to the
 * raw response text, then the status text, so a non-JSON body still
 * surfaces something readable.
 */
async function apiErrorMessage(res: Response): Promise<string> {
  const text = await res.text()
  try {
    const body = JSON.parse(text) as { error?: string; detail?: string }
    if (body.detail) return body.detail
    if (body.error) return body.error
  } catch {
    // Not JSON — fall through to the raw text.
  }
  return text || res.statusText || `Request failed (${res.status})`
}

/** GET for the /me and /review families — throws the API's own error/detail
 *  message on failure (401/403/404/etc.), not a generic "GET x failed". */
async function meGet<T>(path: string, token?: string | null): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${API_BASE}${path}`, { headers })
  if (!res.ok) throw new Error(await apiErrorMessage(res))
  return res.json() as Promise<T>
}

/** POST/PUT for the /me and /review families — same error handling as
 *  `meGet`. A 204 (no body) resolves to `undefined`. */
async function meWrite<T>(
  method: 'POST' | 'PUT' | 'DELETE',
  path: string,
  body: unknown,
  token?: string | null,
): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
  }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${API_BASE}${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) throw new Error(await apiErrorMessage(res))
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

/** `GET /me` — the caller's admin flag, owner limits, and row counts. */
export function fetchMe(token?: string | null): Promise<Me> {
  return meGet<Me>('/me', token)
}

/** `GET /me/sublocations` — the caller's own sublocations, any status. */
export function fetchMySublocations(
  token?: string | null,
): Promise<Array<OwnerSublocation>> {
  return meGet<Array<OwnerSublocation>>('/me/sublocations', token)
}

export function createMySublocation(
  input: OwnerSublocationInput,
  token?: string | null,
): Promise<OwnerSublocation> {
  return meWrite<OwnerSublocation>('POST', '/me/sublocations', input, token)
}

export function updateMySublocation(
  id: number,
  input: OwnerSublocationInput,
  token?: string | null,
): Promise<OwnerSublocation> {
  return meWrite<OwnerSublocation>(
    'PUT',
    `/me/sublocations/${id}`,
    input,
    token,
  )
}

/** 409 (the API's "delete or move its cameras first") when it still has
 *  cameras — the caller shows that message inline rather than deleting. */
export function deleteMySublocation(
  id: number,
  token?: string | null,
): Promise<void> {
  return meWrite<void>('DELETE', `/me/sublocations/${id}`, undefined, token)
}

/** `GET /me/videos` — the caller's own cameras, any status. */
export function fetchMyVideos(
  token?: string | null,
): Promise<Array<OwnerVideo>> {
  return meGet<Array<OwnerVideo>>('/me/videos', token)
}

/** `GET /me/videos/status` — live/offline/paused/pending/unknown per camera
 *  the caller can view (DAN-207). Never fails per camera: an unreachable
 *  Restreamer just reads `unknown`. */
export function fetchMyVideoStatuses(
  token?: string | null,
): Promise<Array<VideoStatus>> {
  return meGet<Array<VideoStatus>>('/me/videos/status', token)
}

/** 429 past the camera limit or the daily creation limit; 503 when stream
 *  management is not configured — both carry a clear `error` message. */
export function createMyVideo(
  input: CreateOwnerVideoInput,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('POST', '/me/videos', input, token)
}

export function updateMyVideo(
  id: number,
  input: UpdateOwnerVideoInput,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('PUT', `/me/videos/${id}`, input, token)
}

/** 409 when the camera isn't `active`. */
export function pauseMyVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('POST', `/me/videos/${id}/pause`, {}, token)
}

/** 409 when the camera isn't `paused`. */
export function resumeMyVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('POST', `/me/videos/${id}/resume`, {}, token)
}

export function deleteMyVideo(
  id: number,
  token?: string | null,
): Promise<void> {
  return meWrite<void>('DELETE', `/me/videos/${id}`, undefined, token)
}

/* ──── Accounts, members and invites (DAN-381/DAN-382) ──── */

/** `GET /me/accounts` — every account the caller belongs to. */
export function fetchMyAccounts(
  token?: string | null,
): Promise<Array<MyAccount>> {
  return meGet<Array<MyAccount>>('/me/accounts', token)
}

export function fetchAccountMembers(
  accountId: number,
  token?: string | null,
): Promise<Array<AccountMember>> {
  return meGet<Array<AccountMember>>(`/accounts/${accountId}/members`, token)
}

/** 409 when it would demote the account's last admin. */
export function updateAccountMember(
  accountId: number,
  userId: string,
  input: MemberSelectionInput,
  token?: string | null,
): Promise<AccountMember> {
  return meWrite<AccountMember>(
    'PUT',
    `/accounts/${accountId}/members/${encodeURIComponent(userId)}`,
    input,
    token,
  )
}

/** Removes a member; a member removing themselves is "leave". 409 for the
 *  last admin. */
export function removeAccountMember(
  accountId: number,
  userId: string,
  token?: string | null,
): Promise<void> {
  return meWrite<void>(
    'DELETE',
    `/accounts/${accountId}/members/${encodeURIComponent(userId)}`,
    undefined,
    token,
  )
}

/** The response carries the invite token, once — never stored by the API. */
export function createAccountInvite(
  accountId: number,
  input: MemberSelectionInput,
  token?: string | null,
): Promise<CreatedInvite> {
  return meWrite<CreatedInvite>(
    'POST',
    `/accounts/${accountId}/invites`,
    input,
    token,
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
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': 'application/json',
  }
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${API_BASE}/invites/accept`, {
    method: 'POST',
    headers,
    body: JSON.stringify({ token: inviteToken }),
  })
  if (!res.ok) throw new InviteError(await apiErrorMessage(res), res.status)
  return res.json() as Promise<AccountMember>
}

/** `GET /accounts` — every account with counts (NationCam admins). */
export function fetchAllAccounts(
  token?: string | null,
): Promise<Array<AdminAccount>> {
  return meGet<Array<AdminAccount>>('/accounts', token)
}

export function createAccount(
  input: { name: string; admin_user_id?: string },
  token?: string | null,
): Promise<AdminAccount> {
  return meWrite<AdminAccount>('POST', '/accounts', input, token)
}

export function moveVideoToAccount(
  videoId: number,
  accountId: number,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'PUT',
    `/videos/${videoId}/account`,
    { account_id: accountId },
    token,
  )
}

/** Moves the location and every camera in it. */
export function moveSublocationToAccount(
  sublocationId: number,
  accountId: number,
  token?: string | null,
): Promise<unknown> {
  return meWrite<unknown>(
    'PUT',
    `/sublocations/${sublocationId}/account`,
    { account_id: accountId },
    token,
  )
}

/* ──── Admin review queue (DAN-39/DAN-41) ──── */

/** `GET /review` — every pending sublocation and camera, oldest first. */
export function fetchReviewQueue(token?: string | null): Promise<ReviewQueue> {
  return meGet<ReviewQueue>('/review', token)
}

export function approveVideo(
  id: number,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('POST', `/videos/${id}/approve`, {}, token)
}

export function rejectVideo(
  id: number,
  note: string,
  token?: string | null,
): Promise<OwnerVideo> {
  return meWrite<OwnerVideo>('POST', `/videos/${id}/reject`, { note }, token)
}

export function approveSublocation(
  id: number,
  token?: string | null,
): Promise<OwnerSublocation> {
  return meWrite<OwnerSublocation>(
    'POST',
    `/sublocations/${id}/approve`,
    {},
    token,
  )
}

export function rejectSublocation(
  id: number,
  note: string,
  token?: string | null,
): Promise<OwnerSublocation> {
  return meWrite<OwnerSublocation>(
    'POST',
    `/sublocations/${id}/reject`,
    { note },
    token,
  )
}

/* ──── Logto management connection (admin Users panel, DAN-37/DAN-41) ────
   All three endpoints are optional server-side (unset LOGTO_M2M_APP_ID/
   SECRET means the routes are never mounted, so a request 404s exactly like
   any undefined route). The Users panel renders "Not configured" for that
   one case, so these resolve to `null` on 404 specifically rather than
   throwing — any other failure (401/403/5xx) still throws so the panel can
   show a real error instead of silently looking unconfigured. */

async function adminGetOrNotConfigured<T>(
  path: string,
  token?: string | null,
): Promise<T | null> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${API_BASE}${path}`, { headers })
  if (res.status === 404) return null
  if (!res.ok) throw new Error(await apiErrorMessage(res))
  return res.json() as Promise<T>
}

/** `GET /admin/users?page=&page_size=` — `null` when not configured. */
export function fetchAdminUsers(
  page: number,
  pageSize: number,
  token?: string | null,
): Promise<AdminUsersResponse | null> {
  return adminGetOrNotConfigured<AdminUsersResponse>(
    `/admin/users?page=${page}&page_size=${pageSize}`,
    token,
  )
}

/** `GET /admin/users/stats` — `null` when not configured. */
export function fetchAdminUserStats(
  token?: string | null,
): Promise<AdminUserStats | null> {
  return adminGetOrNotConfigured<AdminUserStats>('/admin/users/stats', token)
}

/** `GET /admin/roles` — `null` when not configured. */
export function fetchAdminRoles(
  token?: string | null,
): Promise<AdminRolesResponse | null> {
  return adminGetOrNotConfigured<AdminRolesResponse>('/admin/roles', token)
}
