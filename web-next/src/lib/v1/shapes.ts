import type { Projection } from '@/lib/dewarp/projection'
import type {
  AccountRole,
  AdPlacement,
  AdType,
  BillingSource,
  BillingState,
  CameraService,
  OwnerVideoStatus,
  PostStatus,
  SublocationStatus,
  SubmissionDetails,
  VideoState,
  Visibility,
} from '@/lib/types'

/* ════════════════════════════════════════════════
   What `/api/v1` answers (DAN-584), as far as the web
   app reads it. The exact contract is the API's own
   spec at /api/v1/openapi.json; these are the fields
   the mappers in ./mappers.ts turn into the app's
   internal types (lib/types.ts). Nothing outside
   lib/v1 and lib/api.ts should import from here.
   ════════════════════════════════════════════════ */

/** A list answer. `next_cursor` is absent on the last page. */
export interface V1Page<T> {
  data: Array<T> | null
  next_cursor?: string
}

export interface V1Ref {
  id: number
  name: string
  slug: string
}

export interface V1NameSlug {
  name: string
  slug: string
}

export interface V1Branding {
  hero_url?: string
  hero_kind?: 'image' | 'video'
  logo_url?: string
  sponsor_url?: string
  sponsor_link?: string
  title_url?: string
  tourism_name?: string
  tourism_url?: string
}

export interface V1Coordinates {
  lat: number
  lng: number
}

export interface V1Host {
  name?: string
  url?: string
  since?: string
}

/* ──── Catalogue ──── */

export interface V1PublicState {
  id: number
  name: string
  slug: string
  description: string
  about: string
  upcoming: boolean
  camera_count: number
  branding: V1Branding
  created_at: string
  updated_at: string
}

export interface V1StaffState extends V1PublicState {
  location_count: number
}

export interface V1PublicLocation {
  id: number
  name: string
  slug: string
  description: string
  about: string
  address: string
  state: V1Ref
  coordinates?: V1Coordinates
  host?: V1Host
  branding: V1Branding
  state_tourism?: { name?: string; url?: string }
  camera_count: number
  poster_url?: string
  created_at: string
  updated_at: string
}

export interface V1Playback {
  url: string
  type: string
}

export interface V1PublicCamera {
  id: number
  name: string
  slug: string
  about: string
  status: 'active' | 'paused'
  state: V1Ref
  location?: V1Ref
  playback: V1Playback
  poster_url?: string
  still_url?: string
  view_count: number
  projection: Projection | null
  created_at: string
  updated_at: string
}

export interface V1PublicCameraWithRelated {
  camera: V1PublicCamera
  related: Array<V1PublicCamera> | null
}

/** One stored weather sample linked to a frame (`include=conditions`). A
 *  value the source did not give is absent. */
export interface V1FrameReading {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  observed_at: string
  offset_seconds: number
  backfilled: boolean
  distance_mi?: number
  temp_f?: number
  feels_f?: number
  humidity_pct?: number
  wind_mph?: number
  gust_mph?: number
  wind_dir_deg?: number
  precip_in?: number
  precip_rate_in_hr?: number
  visibility_mi?: number
  weather_code?: number
  condition?: string
}

export interface V1FrameConditions {
  location_id: number
  primary: V1FrameReading | null
  readings: Array<V1FrameReading> | null
  lightning: {
    status: 'clear' | 'caution' | 'alert'
    nearest_mi?: number
    strikes_10mi: number
    strikes_30mi: number
    observed_at: string
    offset_seconds: number
    source: string
  } | null
  alerts: Array<{ event: string; severity: string }> | null
  unavailable: Array<{
    source: string
    observed_at: string
    offset_seconds: number
    reason: string
  }> | null
}

/** One stored weather sample in a frame list's table: a reading without
 *  the offset, which belongs to each frame that refers to it. */
export type V1StoredReading = Omit<V1FrameReading, 'offset_seconds'>

/** A frame list's top-level `conditions` (`include=conditions`): every
 *  distinct stored value the frames refer to, once each. */
export interface V1FrameConditionsTable {
  readings: Array<V1StoredReading> | null
  lightning: Array<
    Omit<NonNullable<V1FrameConditions['lightning']>, 'offset_seconds'>
  > | null
  unavailable: Array<{
    source: string
    observed_at: string
    reason: string
  }> | null
  alerts: Array<{ event: string; severity: string }> | null
}

/** A listed frame's conditions: each value as an index into the list's
 *  table, with the frame's own offsets. */
export interface V1FrameConditionsRefs {
  location_id: number
  primary: { reading: number; offset_seconds: number } | null
  readings: Array<{ reading: number; offset_seconds: number }> | null
  lightning: { lightning: number; offset_seconds: number } | null
  alerts: Array<number> | null
  unavailable: Array<{ unavailable: number; offset_seconds: number }> | null
}

export interface V1Frame {
  taken_at: string
  /** `HH:MM` on the archive's clock. */
  local_time: string
  url: string
  /** Only with `include=conditions` (a member's frame list): what was stored
   *  for the place and time, as indexes into the list's `conditions`, or
   *  null with `conditions_note` saying why. */
  conditions?: V1FrameConditionsRefs | null
  conditions_note?: string
}

export interface V1FrameList {
  day: string
  timezone: string
  data: Array<V1Frame> | null
  /** Only with `include=conditions`. */
  conditions?: V1FrameConditionsTable
}

export interface V1FrameDayList {
  timezone: string
  data: Array<string> | null
}

export interface V1Post {
  id: number
  title: string
  slug: string
  body_md: string
  excerpt: string
  cover_url: string
  state_id?: number
  location_id?: number
  camera_id?: number
  state?: V1NameSlug
  location?: V1NameSlug
  camera?: V1NameSlug
  published_at?: string
  created_at: string
  updated_at: string
}

export interface V1StaffPost {
  id: number
  title: string
  slug: string
  body_md: string
  excerpt: string
  cover_url: string
  status: PostStatus
  state_id?: number
  location_id?: number
  camera_id?: number
  state_name?: string
  location_name?: string
  camera_name?: string
  published_at?: string
  created_by: string
  created_at: string
  updated_at: string
}

export interface V1Event {
  id: number
  title: string
  description_md: string
  starts_at: string
  ends_at?: string
  url?: string
  location: V1Ref
  state: V1NameSlug
  camera?: V1Ref
  /** Staff list only. */
  created_by?: string
  created_at: string
  updated_at: string
}

export interface V1ServedAd {
  id: number
  name: string
  type: AdType
  video_url?: string
  html_code?: string
  placement?: string
  click_url?: string
  tracked_click_url?: string
}

export interface V1StaffAd {
  id: number
  name: string
  type: AdType
  video_url: string
  html_code: string
  click_url: string
  placement: string
  weight: number
  starts_at?: string
  ends_at?: string
  enabled: boolean
  is_override: boolean
  state_id?: number
  location_id?: number
  camera_id?: number
  state_name?: string
  location_name?: string
  camera_name?: string
  impressions: number
  clicks: number
  created_by: string
  created_at: string
  updated_at: string
}

export interface V1StaffAudioStation {
  id: number
  name: string
  stream_url: string
  enabled: boolean
  sort_order: number
  state_id?: number
  location_id?: number
  state_name?: string
  location_name?: string
  created_at: string
  updated_at: string
}

export interface V1StaffSubmission {
  id: number
  name: string
  email: string
  message: string
  kind: string
  handled: boolean
  company?: string
  phone?: string
  site_city?: string
  site_state?: string
  details?: SubmissionDetails | null
  created_at: string
}

export interface V1Stream {
  id: string
  name: string
  hls_url: string
  status: string
  runtime_seconds: number
  fps?: number
  bitrate_kbit?: number
  memory_mb?: number
  cpu_usage?: number
}

/* ──── Members ──── */

export interface V1Credential {
  kind: 'session' | 'token' | 'site'
  admin: boolean
  user_id?: string
  account_id?: number
  scopes?: Array<string> | null
}

export interface V1Account {
  id: number
  name: string
  personal: boolean
  role?: AccountRole
  all_cameras: boolean
  location_count: number
  camera_count: number
  /** `from_plan`: the camera limit is the number of cameras the account pays
   *  for (DAN-627). Absent from an API older than that. */
  limits?: { max_cameras: number; cameras_per_day: number; from_plan?: boolean }
  /** Absent with no plan. */
  plan?: V1AccountPlan
  /** Where the account stands with its payments (DAN-627). Absent from an
   *  API older than billing. */
  billing?: V1BillingSummary
}

/** The billing part of an account, as every member sees it. */
export interface V1BillingSummary {
  state: BillingState
  /** Only while past due. */
  grace_ends_at?: string
  /** Only while frozen. */
  hold_ends_at?: string
  /** Set while the account has more private cameras in service than it
   *  pays for, and only for its admins. */
  over_seats?: V1OverSeats
}

/** An account with more private cameras in service than it pays for
 *  (DAN-627). Absent from an API older than seat enforcement. */
export interface V1OverSeats {
  seats: number
  cameras: number
  message: string
  /** When the hourly job first saw it over; absent until it has. */
  since?: string
  /** When the newest cameras beyond the seats stop: 14 days after `since`. */
  stops_at?: string
}

/** `GET /accounts/{account_id}/billing`. A viewer gets `state`, `plan`,
 *  `message`, the two `can_` flags and, like every member, the two dates
 *  their banner shows (`grace_ends_at`, `hold_ends_at`); `status` and the
 *  rest are an account admin's. */
export interface V1AccountBilling {
  state: BillingState
  plan?: string
  message: string
  can_checkout: boolean
  can_manage: boolean
  status?: BillingState
  source?: BillingSource
  camera_seats?: number
  cameras_used?: number
  paid_through?: string
  grace_ends_at?: string
  frozen_at?: string
  hold_ends_at?: string
  cancel_at_period_end?: boolean
  override?: { mode: 'active' | 'frozen'; until?: string; note?: string }
  /** Account admins and staff only. */
  over_seats?: V1OverSeats
}

/** `GET` and `PATCH /staff/accounts/{account_id}/billing`. */
export interface V1StaffBilling extends V1AccountBilling {
  account_id: number
  stripe_customer_id?: string
  stripe_subscription_id?: string
  streams_stopped_at?: string
  /** Everything the account adds is reviewed (DAN-627). Absent from an API
   *  older than the switch. */
  always_review?: boolean
}

/** One row of `GET /staff/accounts/{account_id}/billing/events`. */
export interface V1BillingEvent {
  id: number
  provider: 'stripe' | 'staff' | 'job'
  kind: string
  from_status?: string
  to_status?: string
  detail: Record<string, unknown> | null
  actor?: string
  created_at: string
}

/** One plan of `GET /plans`. */
export interface V1Plan {
  id: string
  name: string
  photo_retention: string
  fastest_capture_minutes: number
  /** US cents per camera per month. Absent from an API older than card
   *  payment, and then nothing is sold. */
  monthly_cents?: number
}

/** `GET /billing/config`: whether card payment is on. */
export interface V1BillingConfig {
  self_serve: boolean
  provider?: string
  currency: string
  grace_days: number
  hold_days: number
}

/** `POST /accounts/{id}/billing/checkout` and `/portal`. */
export interface V1Redirect {
  url: string
}

/** The plan an account is on, as its members see it. */
export interface V1AccountPlan extends V1Plan {
  /** `YYYY-MM-DD`; absent while the project is running. */
  project_end_date?: string
}

export interface V1Camera {
  id: number
  name: string
  slug: string
  about: string
  status: OwnerVideoStatus
  visibility: Visibility
  state: V1Ref
  location?: V1Ref
  location_status?: SublocationStatus
  playback: V1Playback
  projection: Projection | null
  review_note?: string
  account_id?: number
  /** How often the camera is really photographed (DAN-208): 1, 5 or 15.
   *  Absent from an API older than capture intervals. */
  capture_interval_minutes?: number
  /** `frozen`: private, and its account is not in service (DAN-627). Absent
   *  from an API older than billing. */
  service?: CameraService
  created_at: string
  updated_at: string
}

export interface V1StaffCamera extends V1Camera {
  source: string
  still_source?: string
  stream_id?: string
  camera_visibility: Visibility
  location_visibility?: Visibility
  owner_id?: string
  /** Went live with no review: a private camera of a paying account
   *  (DAN-627). Making it public needs `confirm_unreviewed`. */
  unreviewed?: boolean
  /** Why a camera that would have gone live with no review is waiting for
   *  one (DAN-627). Staff only. */
  review_reason?: string
  /** The interval as set; `capture_interval_minutes` is the effective one. */
  capture_interval_set_minutes?: number
}

/** `PUT /cameras/{id}/capture-interval`. */
export interface V1CaptureInterval {
  camera_id: number
  /** What is set for the camera. */
  capture_interval_minutes: number
  /** How often it is really photographed. */
  effective_minutes: number
}

/** One camera of `GET /staff/archive/stats`. */
export interface V1ArchiveCameraStats {
  camera_id: number
  interval_minutes: number
  frames: number
  bytes: number
  avg_bytes: number
  max_bytes: number
  avg_ms: number
  max_ms: number
  failed: number
  late: number
  unchanged: number
  last_capture_at?: string
}

/** `GET /staff/archive/stats`. */
export interface V1ArchiveStats {
  since: string
  data: Array<V1ArchiveCameraStats> | null
}

/** One camera of `GET /staff/accounts/{account_id}/storage`. */
export interface V1CameraStorage {
  camera_id: number
  bytes: number
  frames: number
  /** `YYYY-MM-DD`; absent when it has no photo. */
  oldest_day?: string
  newest_day?: string
}

/** `GET /staff/accounts/{account_id}/storage`. */
export interface V1AccountStorage {
  measured_at: string
  bytes: number
  frames: number
  /** The smaller copies made of the photos, on top of `bytes`. */
  thumb_bytes: number
  cameras: Array<V1CameraStorage> | null
}

export interface V1Location {
  id: number
  name: string
  slug: string
  description: string
  address: string
  status: SublocationStatus
  visibility: Visibility
  state: V1Ref
  coordinates?: V1Coordinates
  host?: V1Host
  camera_count: number
  review_note?: string
  account_id?: number
  /** `YYYY-MM-DD`; absent when not set. Only staff set it. */
  project_end_date?: string
  created_at: string
  updated_at: string
}

export interface V1StaffLocation extends V1Location {
  about: string
  branding: V1Branding
  noaa_station_id: string
  usgs_site_id: string
  owner_id?: string
  /** Approved with no review (DAN-627), as on a camera. */
  unreviewed?: boolean
  /** As on a camera. */
  review_reason?: string
}

export interface V1CameraStatus {
  camera_id: number
  state: VideoState
}

export interface V1Member {
  user_id: string
  role: AccountRole
  all_cameras: boolean
  camera_ids: Array<number> | null
  created_at: string
  updated_at: string
}

export interface V1CreatedInvite {
  id: number
  token: string
  role: AccountRole
  all_cameras: boolean
  camera_ids: Array<number> | null
  expires_at: string
}

export interface V1StaffAccount {
  id: number
  name: string
  personal: boolean
  personal_owner_id?: string
  api_access: boolean
  /** Absent with no plan. */
  plan?: string
  /** The rule in force: the override, else the plan's, else `standard`. */
  photo_retention: string
  /** Absent when the account follows its plan. */
  photo_retention_override?: string
  /** `YYYY-MM-DD`; absent while the project is running. */
  project_end_date?: string
  fastest_capture_minutes: number
  /** What the account gets right now (DAN-627). Absent from an API older
   *  than billing. */
  billing_state?: BillingState
  billing_source?: BillingSource
  camera_seats?: number
  paid_through?: string
  grace_ends_at?: string
  hold_ends_at?: string
  /** More private cameras in service than it pays for (DAN-627). Absent
   *  from an API older than seat enforcement. */
  over_seats?: boolean
  seat_cameras?: number
  over_seats_since?: string
  always_review?: boolean
  member_count: number
  location_count: number
  camera_count: number
  created_by: string
  created_at: string
  updated_at: string
}

/** The answer to `POST /staff/accounts`: the invite is there only when one
 *  was asked for, and its token is shown this once. */
export interface V1CreatedStaffAccount extends V1StaffAccount {
  invite_token?: string
  invite_expires_at?: string
}

export interface V1ReviewQueue {
  locations: Array<V1StaffLocation> | null
  cameras: Array<V1StaffCamera> | null
}

export interface V1StaffUser {
  id: string
  name: string
  email: string
  created_at?: string
  last_sign_in_at?: string
  roles: Array<string> | null
}

export interface V1StaffRole {
  id: string
  name: string
  description: string
  is_default: boolean
  user_count: number
  scopes: Array<string> | null
}

/** The `placement` an ad may be written with (never ''). */
export type V1AdPlacement = AdPlacement

/* ──── Site conditions (DAN-588) ──── */

/** A stored weather sample; every value is absent when its source gave none. */
export interface V1SiteReading {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  observed_at: string
  distance_mi?: number
  temp_f?: number
  feels_f?: number
  humidity_pct?: number
  wind_mph?: number
  gust_mph?: number
  wind_dir_deg?: number
  precip_in?: number
  visibility_mi?: number
  cloud_cover_pct?: number
  weather_code?: number
}

/** `GET /accounts/{id}/site-conditions`: one location's line. */
export interface V1SiteConditions {
  location_id: number
  name: string
  service: 'on' | 'frozen'
  has_coordinates: boolean
  reading?: V1SiteReading
  lightning?: {
    status: 'clear' | 'caution' | 'alert'
    nearest_mi?: number
    strikes_10mi: number
    strikes_30mi: number
    observed_at: string
    source: string
  }
  alerts_in_force?: number
}

/* ──── Site history and weather days (DAN-577 step 4) ──── */

export interface V1WeatherDayRules {
  rain_in?: number
  gust_mph?: number
  min_temp_f?: number
  max_temp_f?: number
  lightning_alert_minutes?: number
  nws_severity?: 'Minor' | 'Moderate' | 'Severe' | 'Extreme'
  hours?: { from: string; to: string }
}

export interface V1WeatherDayRulesAnswer {
  rules: V1WeatherDayRules
  is_default: boolean
  defaults: V1WeatherDayRules
}

export interface V1WeatherDaySource {
  source: string
  kind: 'observed' | 'model' | 'reanalysis'
  rain_in?: number
  rain_hours?: number
  max_wind_mph?: number
  max_gust_mph?: number
  min_temp_f?: number
  max_temp_f?: number
  samples: number
  expected_samples: number
  coverage: number
  /** Absent from an API older than rain coverage. */
  rain_samples?: number
  rain_expected?: number
  rain_coverage?: number
  /** Readings fetched after the fact (a `backfill:` source). Absent from an
   *  API older than the gap fill. */
  backfilled?: boolean
}

export interface V1WeatherDay {
  day: string
  from: string
  to: string
  complete: boolean
  closed: boolean
  primary_source?: string | null
  sources: Array<V1WeatherDaySource> | null
  lightning_alert_minutes?: number
  lightning_caution_minutes?: number
  lightning_samples: number
  lightning_expected_samples: number
  lightning_coverage: number
  alerts: Array<{
    event: string
    severity: string
    from: string
    to: string
  }> | null
  weather_day: {
    flag: 'weather_day' | 'none' | 'unknown'
    reasons: Array<{
      rule: string
      source?: string
      kind?: 'observed' | 'model' | 'reanalysis'
      coverage?: number | null
      detail: string
    }> | null
  }
}

export interface V1WeatherDays {
  location_id: number
  timezone: string
  timezone_known: boolean
  rules: V1WeatherDayRules
  rules_account_id?: number | null
  rules_default: boolean
  coverage_threshold: number
  note?: string
  data: Array<V1WeatherDay> | null
}

export interface V1AlertRecord {
  id: string
  source: string
  event: string
  severity: string
  headline?: string
  onset?: string
  ends?: string
  first_seen_at: string
  last_seen_at: string
}

export interface V1AlertHistory {
  data: Array<V1AlertRecord> | null
  next_cursor?: string
  note?: string
}
