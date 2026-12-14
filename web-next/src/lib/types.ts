import type { Projection } from '@/lib/dewarp/projection'

/**
 * Per-location branding, editable in the dashboard and stored on both states and
 * sublocations. Empty fields fall back to the site defaults in the hero. `hero_url`
 * is an uploaded image path when `hero_kind` is 'image', or a 3rd-party video URL
 * when 'video'.
 */
export interface Branding {
  hero_url: string
  hero_kind: 'image' | 'video'
  logo_url: string
  sponsor_url: string
  sponsor_link: string
  /** Wordmark that replaces the hero's text title when set. */
  title_url: string
  /** Official tourism site, shown as a pill at the top of the hero. */
  tourism_name: string
  tourism_url: string
}

/**
 * Editorial "About this location / camera" copy, written in the dashboard and
 * rendered by EditorialText. Light markdown: '## ' headings, blank-line-separated
 * paragraphs, '- ' bullets. Empty means the page renders no About section.
 */
export interface Editorial {
  about: string
}

/**
 * Host / visit details on a sublocation. `lat`/`lng` unlock the "Right now"
 * weather panel; the host fields feed the hosted-by row and "Plan a visit" card.
 * `host_since` is a `YYYY-MM-DD` date or null.
 */
export interface Host {
  lat: number | null
  lng: number | null
  host_name: string
  host_url: string
  host_since: string | null
  address: string
}

/**
 * Per-sublocation override for which NOAA tide station and USGS river gauge
 * the conditions page uses, instead of always taking the nearest one (which
 * can land on the wrong body of water). `null`/empty means "use the nearest
 * lookup"; the sentinel `'none'` disables that source entirely.
 */
export interface ConditionsOverride {
  noaa_station_id: string | null
  usgs_site_id: string | null
}

export interface State extends Branding, Editorial {
  state_id: number
  name: string
  description: string
  slug: string
  created_at: string
  updated_at: string
  video_count: number
  /** A camera is confirmed here but not live yet — shown prominently on /locations. */
  upcoming: boolean
}

export interface Sublocation
  extends Branding, Editorial, Host, ConditionsOverride {
  sublocation_id: number
  name: string
  description: string
  state_id: number
  slug: string
  created_at: string
  updated_at: string
  state_name: string
  /** The state's tourism link — the hero falls back to it when the
   *  sublocation's own `tourism_url` is empty. */
  state_tourism_name: string
  state_tourism_url: string
  video_count: number
  /** A recent still from the first live camera here, or '' — for poster
   *  tiles. Public pages only. */
  poster_url: string
  /** Only on the staff list (`GET /staff/locations`, DAN-205): a
   *  private location hides itself and every camera in it. */
  visibility?: Visibility
  /** Only on the admin list: review status. */
  status?: SublocationStatus
  /** Only on the admin list: approved with no review (DAN-627). */
  unreviewed?: boolean
  /** Only on the staff list (DAN-586): the day the project here ends,
   *  `YYYY-MM-DD`, or null. It wins over the account's own date. */
  project_end_date?: string | null
}

/** DAN-205: `private` cameras and locations are visible to account members
 *  and NationCam admins only. */
export type Visibility = 'public' | 'private'

/** `heat_stress.level` on `Weather` — a WBGT-style flag-condition estimate. */
export type HeatStressLevel = 'low' | 'moderate' | 'high' | 'extreme'

/** `storm_potential.level` on `Weather` — CAPE/lightning-potential estimate,
 *  forecast-model only, never live strike detection. */
export type StormPotentialLevel = 'low' | 'moderate' | 'high'

/**
 * Current conditions from `GET /catalogue/locations/{slug}/weather` (Open-Meteo).
 * The outdoor-activity fields below (DAN-32) are all best-effort estimates
 * from forecast models, never on-site sensors or live lightning detection —
 * each is omitted from the response when Open-Meteo didn't offer it or its
 * upstream call failed, so every one of them is optional here too.
 */
export interface Weather {
  temp_f: number
  feels_f: number
  humidity: number
  weather_code: number
  condition: string
  wind_mph: number
  wind_dir_deg: number
  wind_dir: string
  gust_mph: number
  high_f: number
  rain_pct: number
  sunrise: string
  sunset: string
  timezone: string
  timezone_abbr: string
  marine: { wave_ft: number; period_s: number; water_f: number } | null
  fetched_at: string

  dew_point_f?: number
  uv_index?: number
  /** Today's forecast peak UV index. */
  uv_index_max?: number
  wet_bulb_f?: number
  /** Estimated from wet-bulb temperature when available, else apparent
   *  temperature — see `label` for the "(estimate)" disclaimer text. */
  heat_stress?: { level: HeatStressLevel; label: string }
  cloud_cover_pct?: number
  visibility_mi?: number
  pressure_inhg?: number
  /** vs. the pressure reading ~3 hours ago. */
  pressure_trend?: 'rising' | 'steady' | 'falling'
  precip_last_hour_in?: number
  rain_next_hour_pct?: number
  /** From CAPE and forecast-model lightning potential — not real strike
   *  detection. */
  storm_potential?: { level: StormPotentialLevel }
  us_aqi?: { value: number; category: string }
}

/** One day of `Conditions.forecast`. */
export interface ForecastDay {
  date: string
  high_f: number
  low_f: number
  precip_chance: number
  wind_max_mph: number
  sunrise: string
  sunset: string
}

/** One predicted high or low tide in `Conditions.tides.predictions`. */
export interface TidePrediction {
  time: string
  height_ft: number
  type: 'high' | 'low'
}

/** One hour of `Conditions.hourly` — the 12-hour strip (DAN-32). */
export interface HourlyPoint {
  hour: string
  temp_f: number
  rain_pct: number
  wind_mph: number
  uv_index: number
}

/** `GET /catalogue/locations/{slug}/conditions` — the "is it worth going today"
 *  page: a 3-day forecast plus, where public data exists nearby, NOAA tide
 *  predictions and USGS river stage. `tides`/`river` are null when no
 *  station/gauge is within range, or when the sublocation's override turns
 *  that source off. `source` is `'override'` when a sublocation's
 *  `noaa_station_id`/`usgs_site_id` pinned it, `'nearest'` when it was
 *  picked by distance. `hourly` is up to the next 12 hours from now, empty
 *  when the forecast fetch failed. */
export interface Conditions {
  forecast: Array<ForecastDay>
  hourly: Array<HourlyPoint>
  tides: {
    station_name: string
    predictions: Array<TidePrediction>
    source: 'override' | 'nearest'
  } | null
  river: {
    site_name: string
    stage_ft: number
    observed_at: string
    source: 'override' | 'nearest'
  } | null
}

/** `status` on `Lightning` — the API's 10 mi / 30 mi / 30 min policy. */
export type LightningStatus = 'clear' | 'caution' | 'alert'

/**
 * `GET /catalogue/locations/{slug}/lightning` — satellite lightning status for the
 * sublocation's coordinates from NOAA GOES-19 GLM (DAN-34). `alert` = any
 * flash within 10 mi in the last 30 min (`all_clear_at` is the latest such
 * flash + 30 min); `caution` = within 30 mi; `clear` otherwise. `nearest_mi`
 * and `last_strike_at` describe the flashes within 30 mi in the window and
 * are null when there were none. Satellite-detected, informational only —
 * never a certified safety system, and the UI must say so.
 */
export interface Lightning {
  status: LightningStatus
  nearest_mi: number | null
  last_strike_at: string | null
  strikes_10mi_30min: number
  strikes_30mi_30min: number
  all_clear_at: string | null
  source: string
  updated_at: string
}

/**
 * What the lightning fetch resolves to: the status, `'unavailable'` when the
 * feed is stale or the request failed (503 — render a muted "no data" card),
 * or `null` when the sublocation has no coordinates (404 — render nothing).
 */
export type LightningResult = Lightning | 'unavailable' | null

/** One strike near a location, from `GET /locations/{id}/lightning/strikes`. */
export interface LightningStrike {
  at: string
  distance_mi: number
  /** Direction from the location to the strike, degrees clockwise from north. */
  bearing_deg: number
}

/**
 * A weather sample the recorder stored (DAN-587): which source it came from
 * and what kind of value it is. `open-meteo` is a weather model's value for
 * the location's coordinates; `nws:{station}` was measured at a station
 * `distance_mi` away.
 */
export interface SiteReading {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  observed_at: string
  distance_mi: number | null
  temp_f: number | null
  wind_mph: number | null
  gust_mph: number | null
}

/**
 * One location's line in `GET /accounts/{id}/site-conditions` (DAN-588): the
 * latest stored reading, lightning status and alert count. Each part is null
 * when nothing recent is stored, which means unknown, never "clear" or zero.
 */
export interface SiteConditionsLine {
  location_id: number
  name: string
  service: 'on' | 'frozen'
  has_coordinates: boolean
  reading: SiteReading | null
  lightning: {
    status: LightningStatus
    nearest_mi: number | null
    observed_at: string
  } | null
  alerts_in_force: number | null
}

/** `severity` on `Alert` — NWS's fixed vocabulary, most to least severe. */
export type AlertSeverity =
  'Extreme' | 'Severe' | 'Moderate' | 'Minor' | 'Unknown'

/**
 * One active NWS watch/warning/advisory from
 * `GET /catalogue/locations/{slug}/alerts` (DAN-35), sourced from
 * `api.weather.gov/alerts/active`. `description` is truncated to 400
 * characters server-side; `instruction` is null when NWS didn't send one;
 * `ends` falls back to the feature's `expires` when NWS left `ends` unset
 * (common for watches), and is null when neither is present.
 */
export interface Alert {
  id: string
  event: string
  severity: AlertSeverity
  urgency: string
  headline: string
  description: string
  instruction: string | null
  onset: string
  ends: string | null
  sender: string
}

/** `GET /catalogue/locations/{slug}/alerts` — active NWS alerts for the
 *  sublocation's coordinates, most severe first then soonest-ending.
 *  Always `{ alerts: [] }` on 404/failure so a banner section can render
 *  nothing rather than an error. */
export interface AlertsResponse {
  alerts: Array<Alert>
}

export interface Video extends Editorial {
  video_id: number
  title: string
  src: string
  type: string
  slug: string
  state_id: number
  sublocation_id: number | null
  /** 'paused' is an owner-initiated pause (DAN-39/DAN-40) — still public,
   *  but CameraPlayer/PosterTile show a placeholder/badge instead of the
   *  live player. 'pending'/'rejected' exist in the database but the public
   *  API never returns them here. */
  status: 'active' | 'inactive' | 'paused' | 'pending' | 'rejected'
  created_by: string
  created_at: string
  updated_at: string
  state_name: string
  sublocation_name: string
  /** Only present on `GET /videos?sort=views|newest` rows (and `Camera`). */
  view_count?: number
  /** Only present on `Camera` (the per-camera endpoint resolves these slugs)
   *  — undefined on every other `Video` row. Lets the paused-camera
   *  placeholder build the snapshot URL and the "browse other cameras" link
   *  without needing a stricter prop type at every `CameraPlayer` call site. */
  state_slug?: string
  sublocation_slug?: string
  /** The camera's dewarp setting (DAN-567); null/absent = plain video. */
  projection?: Projection | null
  /** The API's address of the camera's latest still, on public catalogue
   *  rows; absent when the camera has none. It is how a camera that is not
   *  on the streaming server (an outside stream with a still source) gets a
   *  poster: its `src` says nothing about one. */
  poster_url?: string
  /** Only on the admin list: where the still of a camera on an outside
   *  stream is read from, '' for none. */
  still_src?: string
  /** Only on the admin list (`GET /staff/cameras`, DAN-205). */
  visibility?: Visibility
  /** Only on the admin list: the camera's location visibility, '' when it
   *  has no location. */
  sublocation_visibility?: Visibility | ''
  /** Only on the admin list: went live with no review (DAN-627), so making
   *  it public is the review and has to be confirmed. */
  unreviewed?: boolean
  /** Only on the admin list: the owning account, null with none. */
  account_id?: number | null
  /** Only on the admin list (DAN-208): how often the camera is really
   *  photographed for the archive, in minutes (1, 5 or 15). */
  capture_interval_minutes?: number
  /** Only on the admin list: the interval as set for the camera. It differs
   *  from the effective one when the account's plan does not allow it. */
  capture_interval_set_minutes?: number
}

/**
 * A video as returned by the per-camera endpoint, which also resolves the
 * state/sublocation slugs needed to build camera URLs. `view_count` is only
 * present on the primary camera, not on the `related` entries.
 */
export interface Camera extends Video {
  state_slug: string
  sublocation_slug: string
  view_count?: number
}

export interface CameraDetail {
  camera: Camera
  related: Array<Camera>
}

export interface CreateStateInput
  extends Partial<Branding>, Partial<Editorial> {
  name: string
  description?: string
  upcoming?: boolean
}

export interface UpdateStateInput
  extends Partial<Branding>, Partial<Editorial> {
  name: string
  description?: string
  upcoming?: boolean
}

export interface CreateSublocationInput
  extends
    Partial<Branding>,
    Partial<Editorial>,
    Partial<Host>,
    Partial<ConditionsOverride> {
  name: string
  description?: string
  state_id: number
}

export interface UpdateSublocationInput
  extends
    Partial<Branding>,
    Partial<Editorial>,
    Partial<Host>,
    Partial<ConditionsOverride> {
  name: string
  description?: string
  state_id: number
  /** `YYYY-MM-DD`, or null to clear; left out, the date is left alone. */
  project_end_date?: string | null
  /** Needed when the date would keep photos for less time than now. */
  confirm_shorter_retention?: boolean
}

export interface CreateVideoInput extends Partial<Editorial> {
  title: string
  src: string
  type: string
  state_id: number
  sublocation_id?: number | null
  status?: string
  /** Where the still of a camera on an outside stream is read from; ''
   *  clears it, undefined leaves it alone. */
  still_src?: string
}

export interface UpdateVideoInput extends Partial<Editorial> {
  title: string
  src: string
  type: string
  state_id: number
  sublocation_id?: number | null
  status?: string
  /** Where the still of a camera on an outside stream is read from; ''
   *  clears it, undefined leaves it alone. */
  still_src?: string
}

/* ──── Ads ──── */

export type AdType = 'preroll_video' | 'banner_html'
export type AdPlacement = 'left' | 'right' | 'mobile'

/**
 * An ad row as returned by `GET /api/ads`. Scope is whichever of
 * state_id/sublocation_id/video_id is set (at most one); all null = House.
 * `*_name`/`video_title` and impression/click counts are join/aggregate
 * columns the list endpoint adds for display.
 */
export interface Ad {
  ad_id: number
  name: string
  type: AdType
  video_url: string
  html_code: string
  click_url: string
  placement: AdPlacement | ''
  weight: number
  starts_at: string | null
  ends_at: string | null
  enabled: boolean
  is_override: boolean
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
  created_by: string
  created_at: string
  updated_at: string
  state_name: string
  sublocation_name: string
  video_title: string
  impressions: number
  clicks: number
}

/**
 * The ad the resolver serves to viewers (`GET /catalogue/ads/next` and
 * `/ads/banner`) — a slimmer row than the dashboard `Ad` (no counts, no
 * lifecycle columns).
 */
export interface ServedAd {
  ad_id: number
  name: string
  type: AdType
  video_url: string
  html_code: string
  placement: AdPlacement | ''
  click_url: string
}

export interface AdInput {
  name: string
  type: AdType
  video_url: string
  html_code: string
  click_url: string
  placement: AdPlacement | ''
  weight: number
  starts_at: string | null
  ends_at: string | null
  enabled: boolean
  is_override: boolean
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
}

/* ──── Field notes (posts) ──── */

export type PostStatus = 'draft' | 'published'

/**
 * A field-notes post as returned by the public listing/article endpoints
 * (`GET /catalogue/posts`, `GET /catalogue/posts/{slug}`) — includes the resolved scope name/slug
 * so the list and article pages can link straight to the attached
 * camera/sublocation/state without a second request. `state_name`/`state_slug`
 * and `sublocation_name`/`sublocation_slug` resolve from whichever attachment
 * is actually set: a post scoped to a sublocation has no direct `state_id`, so
 * `state_slug` comes from that sublocation's parent state; a post scoped to a
 * camera has neither directly, so both come from the camera's own
 * state/sublocation.
 */
export interface Post {
  post_id: number
  title: string
  slug: string
  body_md: string
  excerpt: string
  cover_url: string
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
  status: PostStatus
  published_at: string | null
  created_by: string
  created_at: string
  updated_at: string
  state_name: string
  state_slug: string
  sublocation_name: string
  sublocation_slug: string
  video_title: string
  video_slug: string
}

/** The notes listing — a page of `Post` plus whether another page follows. */
export interface PostsListResponse {
  data: Array<Post>
  has_more: boolean
}

/**
 * A related post from the scoped listings
 * (`GET /catalogue/posts?camera_id=|location_id=|state_id=`) that back the "Field
 * notes" block. No joined scope names here — the caller already knows the
 * scope it asked for.
 */
export interface RelatedPost {
  post_id: number
  title: string
  slug: string
  body_md: string
  excerpt: string
  cover_url: string
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
  status: PostStatus
  published_at: string | null
  created_by: string
  created_at: string
  updated_at: string
}

/** A post row in the admin dashboard (`GET /staff/posts`) — every status, with
 *  scope names for the list row (the dashboard links by id, not by URL). */
export interface AdminPost {
  post_id: number
  title: string
  slug: string
  body_md: string
  excerpt: string
  cover_url: string
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
  status: PostStatus
  published_at: string | null
  created_by: string
  created_at: string
  updated_at: string
  state_name: string
  sublocation_name: string
  video_title: string
}

export interface PostInput {
  title: string
  body_md: string
  excerpt: string
  cover_url: string
  status: PostStatus
  state_id: number | null
  sublocation_id: number | null
  video_id: number | null
}

/* ──── Events ──── */

/**
 * A host's event (tournament, rodeo, festival) as returned by every listing
 * — public and admin alike. Unlike posts, `sublocation_id` is always set (an
 * event always belongs to one place); `video_id` is an optional, additional
 * "watch here" pointer to a specific camera in that sublocation. Every query
 * joins the sublocation and its parent state, so the frontend can link
 * straight to the camera or sublocation page without a second request.
 */
export interface EventItem {
  event_id: number
  title: string
  description_md: string
  starts_at: string
  ends_at: string | null
  url: string | null
  sublocation_id: number
  video_id: number | null
  created_by: string
  created_at: string
  updated_at: string
  sublocation_name: string
  sublocation_slug: string
  state_name: string
  state_slug: string
  video_title: string
  video_slug: string
}

export interface EventInput {
  title: string
  description_md: string
  starts_at: string
  ends_at: string | null
  url: string
  sublocation_id: number
  video_id: number | null
}

/* ──── Submissions (contact / "Add Your Camera" form) ──── */

/** A contact-form submission as returned by `GET /staff/submissions` (admin). */
export interface Submission {
  submission_id: number
  name: string
  email: string
  message: string
  kind: string
  handled: boolean
  created_at: string
  /** Structured answers (DAN-226). Rows from before it carry empty values. */
  company?: string
  phone?: string
  site_city?: string
  site_state?: string
  details?: SubmissionDetails | null
}

/** Flat answers stored beside the message: readable labels, numbers, flags. */
export type SubmissionDetails = Record<
  string,
  string | number | boolean | Array<string>
>

/** The public payload sent by the public forms to `POST /catalogue/submissions`. */
export interface SubmitContactInput {
  name: string
  email: string
  message: string
  kind: string
  company?: string
  phone?: string
  site_city?: string
  site_state?: string
  details?: SubmissionDetails
}

/**
 * True when a player, a poster or a stream link may be built for the camera.
 * A frozen camera (DAN-627) comes with an empty address and no stream id, and
 * the API refuses its stream and stills: every screen shows a placeholder
 * instead. An empty address alone is treated the same way, whatever the
 * reason, so nothing is ever built from ''.
 */
export function canPlay(v: { src?: string; service?: CameraService }): boolean {
  return v.service !== 'frozen' && Boolean(v.src)
}

/** A camera is private when its own visibility or its location's is. */
export function isPrivateCamera(v: {
  visibility?: string
  sublocation_visibility?: string
}): boolean {
  return v.visibility === 'private' || v.sublocation_visibility === 'private'
}

/* ──── Streams (Restreamer) ──── */

export interface StreamDetail {
  streamId: string
  name: string
  hlsUrl: string
  status: string
  runtimeSeconds: number
  fps?: number
  bitrateKbit?: number
  memoryMb?: number
  cpuUsage?: number
}

export interface StreamResponse {
  streamId: string
  name: string
  hlsUrl: string
  status: string
}

export interface CreateStreamInput {
  name: string
  rtspUrl: string
}

/* ──── Snapshot archive ──── */

/**
 * One archived still from `GET .../frames`. `time` is `HH:MM` in the camera's
 * local (America/Chicago) day; `url` is the browser-facing path returned by
 * the API (`/api/snapshots/{video_id}/{day}/{HHMM}.jpg`) — used as-is.
 */
export interface Frame {
  time: string
  url: string
  /**
   * Only on a member's frame list asked for with conditions (DAN-577): what
   * the weather recorder stored for the place and time of the still, or null
   * with `conditions_note` saying why there is nothing. Absent on every
   * public frame list.
   */
  conditions?: FrameConditions | null
  conditions_note?: string
}

/** One stored weather sample linked to a still. `observed_at` is the
 *  sample's own time and `offset_seconds` how long before the still that
 *  was. A model reading is not a measurement; a station reading says how far
 *  away the station is. */
export interface FrameReading {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  observed_at: string
  offset_seconds: number
  backfilled: boolean
  distance_mi: number | null
  temp_f: number | null
  wind_mph: number | null
  gust_mph: number | null
  precip_in: number | null
  precip_rate_in_hr: number | null
  condition: string | null
}

export interface FrameConditions {
  location_id: number
  /** The reading to show; null when no source had one recorded at the time. */
  primary: FrameReading | null
  readings: Array<FrameReading>
  /** Satellite-detected, informational only. null = unknown, never clear. */
  lightning: { status: LightningStatus; observed_at: string } | null
  alerts: Array<{ event: string; severity: string }>
  /** Sources that were asked at the time and did not answer. */
  unavailable: Array<{ source: string; reason: string }>
}

/** `GET .../frames?day=YYYY-MM-DD` — one local day's stills, sorted by time. */
export interface FramesResponse {
  day: string
  frames: Array<Frame>
}

/* ──── Owner accounts (DAN-39/DAN-41) ──── */

/** Who the caller is (`GET /credential`), whether they are NationCam staff,
 *  and the accounts they belong to (`GET /accounts`). `limits` are the
 *  personal account's; null for someone who has no account yet. */
export interface Me {
  user_id: string
  is_admin: boolean
  limits: AccountLimits | null
  personal_account_id: number | null
  accounts: Array<MyAccount>
}

/** What makes adding a camera to an account answer 429. */
export interface AccountLimits {
  max_cameras: number
  per_day: number
  /** True when `max_cameras` is the number of cameras the account pays for
   *  (DAN-627), false for the fixed limit of an account nobody bills. */
  from_plan: boolean
}

/* ──── Accounts and members (DAN-381/DAN-382) ──── */

export type AccountRole = 'admin' | 'viewer'

/** One row of `GET /accounts` — an account the caller belongs to, with
 *  the caller's own role and camera access in it. */
export interface MyAccount {
  account_id: number
  name: string
  personal: boolean
  role: AccountRole
  all_cameras: boolean
  sublocation_count: number
  video_count: number
  limits?: AccountLimits
  /** The plan the account is on (DAN-586); absent with none. Read-only:
   *  only NationCam staff change it. */
  plan?: AccountPlan
  /** Where the account stands with its payments (DAN-627). `exempt` for an
   *  account nobody bills, which is every account from before billing. */
  billing: BillingSummary
}

/* ──── Billing (DAN-627) ──── */

/** What an account gets right now. `exempt`: not billed here, its plan alone
 *  decides. `unknown`: a state this build does not know, served as exempt. */
export type BillingState =
  'exempt' | 'unpaid' | 'active' | 'past_due' | 'frozen' | 'ended' | 'unknown'

export type BillingSource = 'stripe' | 'invoice'

/** `frozen`: a private camera of an account that is not in service. It
 *  cannot be watched and is not photographed; its photos are kept. */
export type CameraService = 'on' | 'frozen'

/** The billing part of one of the caller's accounts. The dates are ISO
 *  instants, null unless the state has one. */
export interface BillingSummary {
  state: BillingState
  /** When a past-due account's private cameras stop. */
  grace_ends_at: string | null
  /** Until when a frozen account's photos are all kept. */
  hold_ends_at: string | null
  /** Set, for the account's admins, while it has more private cameras in
   *  service than it pays for. */
  over_seats: OverSeats | null
}

/** An account with more private cameras in service than it pays for
 *  (DAN-627): it can add and resume nothing, and at `stops_at` its newest
 *  private cameras beyond the seats are stopped until seats cover them. */
export interface OverSeats {
  seats: number
  cameras: number
  /** The API's sentence: "You are paying for N cameras and have M. ..." */
  message: string
  /** ISO instants; null until the hourly job has seen the account over. */
  since: string | null
  stops_at: string | null
}

/** `GET /accounts/{id}/billing`. `full` is false for a viewer, who gets the
 *  state, plan, message and the two dates their banner shows
 *  (`grace_ends_at`, `hold_ends_at`); every other field is then null. */
export interface AccountBilling {
  state: BillingState
  plan: string | null
  message: string
  full: boolean
  status: BillingState | null
  source: BillingSource | null
  camera_seats: number | null
  cameras_used: number | null
  paid_through: string | null
  grace_ends_at: string | null
  frozen_at: string | null
  hold_ends_at: string | null
  override: BillingOverride | null
  /** The caller may start a card payment for this account now. */
  can_checkout: boolean
  /** The caller may open the payment provider's own page for it. */
  can_manage: boolean
  /** The subscription ends when the paid period does. */
  cancel_at_period_end: boolean
  /** Account admins and staff only; null when within its seats. */
  over_seats: OverSeats | null
}

/** `GET /billing/config`. `self_serve` false: plans are arranged with
 *  NationCam and nothing on the site offers a card payment. */
export interface BillingConfig {
  self_serve: boolean
  currency: string
  grace_days: number
  hold_days: number
}

/** Staff holding an account active or frozen whatever its status. */
export interface BillingOverride {
  mode: 'active' | 'frozen'
  /** ISO instant, or null: until staff clear it. */
  until: string | null
  /** Only staff see it. */
  note: string
}

/** `GET /staff/accounts/{id}/billing` (NationCam staff). */
export interface StaffBilling extends AccountBilling {
  account_id: number
  stripe_customer_id: string | null
  stripe_subscription_id: string | null
  /** Set while a freeze is holding the account's private streams stopped. */
  streams_stopped_at: string | null
  /** Everything the account adds is reviewed, whatever it pays for. */
  always_review: boolean
}

/** One row of an account's billing ledger. */
export interface BillingEvent {
  event_id: number
  provider: 'stripe' | 'staff' | 'job'
  kind: string
  from_status: string
  to_status: string
  detail: Record<string, unknown>
  actor: string
  created_at: string
}

/** What the "New customer" dialog sends (`POST /staff/accounts`). */
export interface NewCustomerInput {
  name: string
  /** A plan id, or '' for none. */
  plan: string
  /** Bill by invoice from the start; false leaves the account not billed. */
  invoice: boolean
  /** Cameras paid for, or null to leave it unset. */
  camera_seats: number | null
  /** ISO instant, or null for open-ended. */
  paid_through: string | null
  /** The first person's role. */
  role: AccountRole
}

/** The new account and the invitation for its first person. The token is
 *  returned this once only. */
export interface CreatedCustomer {
  account: AdminAccount
  invite_token: string
  invite_expires_at: string
}

/** How long an account's photos are kept. `unknown`: a rule this API build
 *  does not know, under which nothing is deleted. */
export type PhotoRetention =
  'standard' | 'project_plus_1y' | '3y' | 'permanent' | 'hold' | 'unknown'

/** One plan an account can be on (`GET /plans`). */
export interface Plan {
  id: string
  name: string
  photo_retention: string
  fastest_capture_minutes: number
  /** US cents per camera per month; 0 when the API did not say. */
  monthly_cents: number
}

/** The plan on one of the caller's accounts, with the rule in force. */
export interface AccountPlan extends Plan {
  /** `YYYY-MM-DD`, or null while the project is running. */
  project_end_date: string | null
}

/** `GET /accounts/{id}/members` row. Members are known by user id only. */
export interface AccountMember {
  account_id: number
  user_id: string
  role: AccountRole
  all_cameras: boolean
  video_ids: Array<number>
  created_at: string
  updated_at: string
}

/** Body of `PUT /accounts/{id}/members/{user_id}` and `POST .../invites`. */
export interface MemberSelectionInput {
  role: AccountRole
  all_cameras: boolean
  video_ids: Array<number>
}

/** `POST /accounts/{id}/invites` — `token` is returned this once only. */
export interface CreatedInvite {
  invite_id: number
  account_id: number
  token: string
  role: AccountRole
  all_cameras: boolean
  video_ids: Array<number>
  expires_at: string
}

/** `GET /staff/accounts` row (NationCam staff). */
export interface AdminAccount {
  account_id: number
  name: string
  personal: boolean
  personal_owner_id?: string
  created_by: string
  created_at: string
  updated_at: string
  member_count: number
  sublocation_count: number
  video_count: number
  /** The plan id (DAN-586), or null with none. */
  plan: string | null
  /** The rule in force: the override, else the plan's, else `standard`. */
  photo_retention: string
  /** A rule set in place of the plan's, or null when it follows the plan. */
  photo_retention_override: string | null
  /** `YYYY-MM-DD`, or null while the project is running. */
  project_end_date: string | null
  fastest_capture_minutes: number
  /** What the account gets right now (DAN-627); `exempt` when not billed. */
  billing_state: BillingState
  billing_source: BillingSource | null
  /** Cameras paid for, or null when not set. */
  camera_seats: number | null
  /** ISO instants; null when the account has none. */
  paid_through: string | null
  grace_ends_at: string | null
  hold_ends_at: string | null
  /** More private cameras in service than it pays for (DAN-627). */
  over_seats: boolean
  /** Private cameras in service: what counts against `camera_seats`. */
  seat_cameras: number
  /** ISO instant the account was first seen over, or null. */
  over_seats_since: string | null
  /** Everything the account adds is reviewed. */
  always_review: boolean
}

export type SublocationStatus = 'pending' | 'approved' | 'rejected'

/**
 * A sublocation row as returned by the owner (`/accounts/{id}/locations`) and admin
 * review (`/review-queue`) endpoints — every status, with `owner_id`/`review_note`
 * that the public `Sublocation` type never carries.
 */
export interface OwnerSublocation {
  sublocation_id: number
  name: string
  description: string
  state_id: number
  slug: string
  status: SublocationStatus
  owner_id: string
  review_note: string
  lat: number | null
  lng: number | null
  host_name: string
  host_url: string
  host_since: string | null
  address: string
  created_at: string
  updated_at: string
  state_name: string
  state_slug: string
  video_count: number
  /** The owning account (DAN-381); null on legacy admin-owned rows. */
  account_id?: number | null
  /** The day the project here ends (DAN-586), `YYYY-MM-DD`, or null. */
  project_end_date?: string | null
  /** Read-only for members (DAN-205). On a paying account a location is
   *  private unless it was asked to be public (DAN-627). */
  visibility?: Visibility
  /** Staff only (the review queue): why a location that would have been
   *  approved with no review is waiting for one. '' otherwise. */
  review_reason?: string
}

/** A camera's live state on the Overwatch wall (`GET /accounts/{id}/cameras/status`). */
export type VideoState = 'live' | 'offline' | 'paused' | 'pending' | 'unknown'

export interface VideoStatus {
  video_id: number
  state: VideoState
}

export type OwnerVideoStatus =
  'pending' | 'active' | 'inactive' | 'paused' | 'rejected'

/**
 * A camera row as returned by the owner (`/accounts/{id}/cameras`) and admin review
 * (`/review-queue`) operations — every status, with `owner_id`/`stream_id`/
 * `review_note` and the parent sublocation's own status (so a pending
 * sublocation's still-pending camera can be told apart from an approved
 * one), none of which the public `Video` type carries.
 */
export interface OwnerVideo {
  video_id: number
  title: string
  slug: string
  src: string
  type: string
  state_id: number
  sublocation_id: number | null
  status: OwnerVideoStatus
  owner_id: string
  stream_id: string | null
  review_note: string
  about: string
  created_at: string
  updated_at: string
  state_name: string
  state_slug: string
  sublocation_name: string
  sublocation_slug: string
  sublocation_status: string
  /** The camera's dewarp setting (DAN-567); null/absent = plain video. */
  projection?: Projection | null
  /** The owning account (DAN-381); null on legacy admin-owned rows. */
  account_id?: number | null
  /** Staff only (the review queue): why a camera that would have gone live
   *  with no review is waiting for one. '' otherwise. */
  review_reason?: string
  /** The camera's own visibility and its location's (DAN-205). A camera is
   *  private when either is — see `isPrivateCamera`. */
  visibility?: Visibility
  sublocation_visibility?: Visibility | ''
  /** How often the camera is photographed for the archive, in minutes
   *  (DAN-208). Read-only for members: NationCam sets it. */
  capture_interval_minutes?: number
  /** `frozen` when the camera is private and its account is not in service
   *  (DAN-627): show a placeholder, ask for no stream and no still. */
  service?: CameraService
}

/** The answer to setting a camera's capture interval (DAN-208). */
export interface CaptureInterval {
  video_id: number
  /** What is now set for the camera. */
  set_minutes: number
  /** How often it is really photographed: slower than the setting when the
   *  account's plan does not allow it. */
  effective_minutes: number
}

/** What the capture job measured for one camera since the API last started. */
export interface CaptureCameraStats {
  video_id: number
  interval_minutes: number
  /** Photos stored, and their total, average and largest size in bytes. */
  frames: number
  bytes: number
  avg_bytes: number
  max_bytes: number
  /** Average and slowest capture, in milliseconds. */
  avg_ms: number
  max_ms: number
  failed: number
  /** Skipped: not started within 30 seconds of their minute. */
  late: number
  /** Stored, but identical to the camera's previous photo. */
  unchanged: number
  /** ISO time of the last photo stored, or null if none was. */
  last_capture_at: string | null
}

/** `GET /staff/archive/stats` (DAN-208). */
export interface CaptureHealth {
  /** ISO time counting started: the API's last start. */
  since: string
  cameras: Array<CaptureCameraStats>
}

/** One camera's share of an account's photo storage. */
export interface CameraStorage {
  video_id: number
  bytes: number
  frames: number
  /** `YYYY-MM-DD` of its first and last photo, or null with none. */
  oldest_day: string | null
  newest_day: string | null
}

/** `GET /staff/accounts/{account_id}/storage` (DAN-585): how much disk an
 *  account's archived photos take, as of the last daily measurement. */
export interface AccountStorage {
  /** ISO time the archive was measured. */
  measured_at: string
  /** Photos and the smaller copies made of them, together. */
  total_bytes: number
  /** The photos alone, and the smaller copies alone. */
  bytes: number
  thumb_bytes: number
  frames: number
  /** Largest first. */
  cameras: Array<CameraStorage>
}

/** A member's location form (`POST /accounts/{id}/locations`, `PATCH /locations/{id}`). */
export interface OwnerSublocationInput {
  /** Create only: the account to file the location under (caller must be
   *  its admin). Omitted = the caller's personal account. */
  account_id?: number
  name: string
  description?: string
  state_id: number
  address?: string
  lat?: number | null
  lng?: number | null
  host_name?: string
  host_url?: string
  host_since?: string | null
  /** Create only (DAN-627). `private` needs a paying account, where it is
   *  the default and skips review; `public` is reviewed on every account.
   *  Omitted = the account's default. */
  visibility?: Visibility
}

/** A new camera for an account (`POST /accounts/{id}/cameras`). */
export interface CreateOwnerVideoInput {
  title: string
  rtsp_url: string
  sublocation_id: number
  about?: string
}

/** A member's camera edit (`PATCH /cameras/{id}`). */
export interface UpdateOwnerVideoInput {
  title: string
  about?: string
}

/** `GET /review-queue` — every pending sublocation and camera, oldest first. */
export interface ReviewQueue {
  sublocations: Array<OwnerSublocation>
  videos: Array<OwnerVideo>
}

/* ──── Logto management connection (admin Users panel, DAN-37/DAN-41) ──── */

/** One row of `GET /staff/users` — a Logto user with its role names resolved. */
export interface AdminUser {
  id: string
  name: string
  primary_email: string
  created_at: string
  last_sign_in_at: string | null
  roles: Array<string>
}

/** One page of `GET /staff/users`; `next_cursor` is absent on the last. */
export interface AdminUsersResponse {
  total: number
  users: Array<AdminUser>
  next_cursor?: string
}

/** `GET /staff/users/stats`. */
export interface AdminUserStats {
  total: number
  new_7d: number
  new_30d: number
  admins: number
}

/** One row of `GET /staff/roles`. */
export interface AdminRole {
  id: string
  name: string
  description: string
  is_default: boolean
  user_count: number
  scopes: Array<string>
}

export interface AdminRolesResponse {
  roles: Array<AdminRole>
}

/* ──── Audio stations (DAN-47) ──── */

/**
 * A DB-backed radio station as returned by `GET /staff/audio-stations` (admin).
 * Scope is optional and single-level: state_id or sublocation_id, never both,
 * and there is no per-camera scope. `*_name` are join columns for display.
 */
export interface AudioStation {
  audio_station_id: number
  name: string
  stream_url: string
  enabled: boolean
  sort_order: number
  state_id: number | null
  sublocation_id: number | null
  created_at: string
  updated_at: string
  state_name: string
  sublocation_name: string
}

export interface AudioStationInput {
  name: string
  stream_url: string
  enabled: boolean
  sort_order: number
  state_id: number | null
  sublocation_id: number | null
}

/* ──── Site history and weather days (DAN-577 step 4) ──── */

/** An NWS severity a weather-day rule can name, most severe last. */
export type RuleSeverity = 'Minor' | 'Moderate' | 'Severe' | 'Extreme'

/**
 * An account's rules for what counts as a weather day
 * (`GET/PUT /accounts/{id}/weather-day-rules`). A rule left out is not
 * applied. `hours` is a working window on the location's own clock,
 * `HH:MM`, `to` may be `24:00`.
 */
export interface WeatherDayRules {
  rain_in?: number
  gust_mph?: number
  min_temp_f?: number
  max_temp_f?: number
  lightning_alert_minutes?: number
  nws_severity?: RuleSeverity
  hours?: { from: string; to: string }
}

/** The rules in force for an account, and the defaults. */
export interface WeatherDayRulesAnswer {
  rules: WeatherDayRules
  is_default: boolean
  defaults: WeatherDayRules
}

/** `weather_day.flag`: `unknown` when too little was recorded (or the day
 *  is not over) to say no rule would have been met. Never stored. */
export type WeatherDayFlag = 'weather_day' | 'none' | 'unknown'

export interface WeatherDayReason {
  rule: string
  /** The source that met the rule, or null for a coverage or alert
   *  reason. */
  source: string | null
  /** That source's kind: a measured `observed` station or a `model`. */
  kind: 'observed' | 'model' | 'reanalysis' | null
  /** That source's share of the samples the rule reads (0 to 1). */
  coverage: number | null
  detail: string
}

/** One source's figures for a day; a figure is null when the source gave
 *  none (unknown, never zero). */
export interface WeatherDaySource {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  rain_in: number | null
  rain_hours: number | null
  max_wind_mph: number | null
  max_gust_mph: number | null
  min_temp_f: number | null
  max_temp_f: number | null
  samples: number
  expected_samples: number
  coverage: number
  /** Rain is judged on its own coverage: steps (or, for a station, clock
   *  hours) with a rain figure, of those the span has. */
  rain_samples: number
  rain_expected: number
  rain_coverage: number
  /** Fetched after the fact, not recorded at the time: never shown as
   *  recorded. */
  backfilled: boolean
}

/** One local day at a location, from `list-location-weather-days`. */
export interface WeatherDay {
  day: string
  from: string
  to: string
  complete: boolean
  closed: boolean
  primary_source: string | null
  sources: Array<WeatherDaySource>
  lightning_alert_minutes: number | null
  lightning_caution_minutes: number | null
  lightning_samples: number
  lightning_expected_samples: number
  lightning_coverage: number
  alerts: Array<{ event: string; severity: string; from: string; to: string }>
  weather_day: { flag: WeatherDayFlag; reasons: Array<WeatherDayReason> }
}

/** `GET /locations/{id}/weather-days`. */
export interface WeatherDays {
  location_id: number
  timezone: string
  /** False: the location's zone is not known yet and the days are UTC. */
  timezone_known: boolean
  rules: WeatherDayRules
  /** The account whose rules judged these days: the caller's own account
   *  that gives them access, or null for the defaults. */
  rules_account_id: number | null
  rules_default: boolean
  coverage_threshold: number
  note: string | null
  data: Array<WeatherDay>
}

/** An NWS alert the recorder saw in force at a location. */
export interface AlertRecord {
  id: string
  source: string
  event: string
  severity: string
  headline: string
  onset: string | null
  ends: string | null
  first_seen_at: string
  last_seen_at: string
}

/** One page of `GET /locations/{id}/alerts/history`. */
export interface AlertHistoryPage {
  data: Array<AlertRecord>
  next_cursor: string | null
  note: string | null
}
