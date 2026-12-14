import type {
  V1Account,
  V1AccountBilling,
  V1AccountPlan,
  V1AccountStorage,
  V1AlertHistory,
  V1AlertRecord,
  V1ArchiveStats,
  V1BillingConfig,
  V1BillingEvent,
  V1BillingSummary,
  V1Branding,
  V1Camera,
  V1CaptureInterval,
  V1CreatedInvite,
  V1CreatedStaffAccount,
  V1Event,
  V1FrameConditions,
  V1FrameConditionsRefs,
  V1FrameConditionsTable,
  V1FrameList,
  V1FrameReading,
  V1Location,
  V1Member,
  V1OverSeats,
  V1Plan,
  V1Post,
  V1PublicCamera,
  V1PublicLocation,
  V1PublicState,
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
  V1StaffSubmission,
  V1StaffUser,
  V1StoredReading,
  V1Stream,
  V1WeatherDay,
  V1WeatherDayRules,
  V1WeatherDayRulesAnswer,
  V1WeatherDays,
} from '@/lib/v1/shapes'
import type {
  AccountBilling,
  AccountMember,
  AccountPlan,
  AccountStorage,
  Ad,
  AdInput,
  AdPlacement,
  AdminAccount,
  AdminPost,
  AdminRole,
  AdminUser,
  Alert,
  AlertHistoryPage,
  AlertRecord,
  AudioStation,
  AudioStationInput,
  BillingConfig,
  BillingEvent,
  BillingState,
  BillingSummary,
  Branding,
  Camera,
  CaptureHealth,
  CaptureInterval,
  Conditions,
  ConditionsOverride,
  CreateVideoInput,
  CreatedCustomer,
  CreatedInvite,
  EventInput,
  EventItem,
  Frame,
  FrameConditions,
  FrameReading,
  FramesResponse,
  Host,
  Lightning,
  MemberSelectionInput,
  MyAccount,
  NewCustomerInput,
  OverSeats,
  OwnerSublocation,
  OwnerSublocationInput,
  OwnerVideo,
  Plan,
  Post,
  PostInput,
  RelatedPost,
  ServedAd,
  SiteConditionsLine,
  StaffBilling,
  State,
  StreamDetail,
  Sublocation,
  Submission,
  UpdateSublocationInput,
  Video,
  Weather,
  WeatherDay,
  WeatherDayRules,
  WeatherDayRulesAnswer,
  WeatherDays,
} from '@/lib/types'

/* ════════════════════════════════════════════════
   v1 shapes → the app's own types, and the app's form
   inputs → v1 request bodies (DAN-584). Pure functions,
   unit-tested in mappers.test.ts. The screens keep the
   names they were written with (video, sublocation);
   this file is the one place the two vocabularies meet.
   ════════════════════════════════════════════════ */

function isStaffCamera(c: V1Camera | V1StaffCamera): c is V1StaffCamera {
  return 'camera_visibility' in c
}

function isStaffLocation(
  l: V1Location | V1StaffLocation,
): l is V1StaffLocation {
  return 'branding' in l
}

function branding(b: V1Branding | undefined): Branding {
  return {
    hero_url: b?.hero_url ?? '',
    hero_kind: b?.hero_kind ?? 'video',
    logo_url: b?.logo_url ?? '',
    sponsor_url: b?.sponsor_url ?? '',
    sponsor_link: b?.sponsor_link ?? '',
    title_url: b?.title_url ?? '',
    tourism_name: b?.tourism_name ?? '',
    tourism_url: b?.tourism_url ?? '',
  }
}

/* ──── States and locations ──── */

/** A catalogue or staff state. */
export function toState(s: V1PublicState): State {
  return {
    state_id: s.id,
    name: s.name,
    description: s.description,
    slug: s.slug,
    about: s.about,
    upcoming: s.upcoming,
    video_count: s.camera_count,
    created_at: s.created_at,
    updated_at: s.updated_at,
    ...branding(s.branding),
  }
}

/** A public location (catalogue). */
export function toSublocation(l: V1PublicLocation): Sublocation {
  return {
    sublocation_id: l.id,
    name: l.name,
    description: l.description,
    about: l.about,
    slug: l.slug,
    state_id: l.state.id,
    state_name: l.state.name,
    state_tourism_name: l.state_tourism?.name ?? '',
    state_tourism_url: l.state_tourism?.url ?? '',
    video_count: l.camera_count,
    poster_url: l.poster_url ?? '',
    lat: l.coordinates?.lat ?? null,
    lng: l.coordinates?.lng ?? null,
    host_name: l.host?.name ?? '',
    host_url: l.host?.url ?? '',
    host_since: l.host?.since || null,
    address: l.address,
    noaa_station_id: null,
    usgs_site_id: null,
    created_at: l.created_at,
    updated_at: l.updated_at,
    ...branding(l.branding),
  }
}

/** A location on the staff list: everything the console edits. */
export function staffToSublocation(l: V1StaffLocation): Sublocation {
  return {
    sublocation_id: l.id,
    name: l.name,
    description: l.description,
    about: l.about,
    slug: l.slug,
    state_id: l.state.id,
    state_name: l.state.name,
    state_tourism_name: '',
    state_tourism_url: '',
    video_count: l.camera_count,
    poster_url: '',
    lat: l.coordinates?.lat ?? null,
    lng: l.coordinates?.lng ?? null,
    host_name: l.host?.name ?? '',
    host_url: l.host?.url ?? '',
    host_since: l.host?.since || null,
    address: l.address,
    noaa_station_id: l.noaa_station_id || null,
    usgs_site_id: l.usgs_site_id || null,
    visibility: l.visibility,
    status: l.status,
    unreviewed: l.unreviewed === true,
    project_end_date: l.project_end_date || null,
    created_at: l.created_at,
    updated_at: l.updated_at,
    ...branding(l.branding),
  }
}

/** A member's or the review queue's location. */
export function toOwnerSublocation(
  l: V1Location | V1StaffLocation,
): OwnerSublocation {
  return {
    sublocation_id: l.id,
    name: l.name,
    description: l.description,
    slug: l.slug,
    status: l.status,
    state_id: l.state.id,
    state_name: l.state.name,
    state_slug: l.state.slug,
    owner_id: isStaffLocation(l) ? (l.owner_id ?? '') : '',
    review_note: l.review_note ?? '',
    lat: l.coordinates?.lat ?? null,
    lng: l.coordinates?.lng ?? null,
    host_name: l.host?.name ?? '',
    host_url: l.host?.url ?? '',
    host_since: l.host?.since || null,
    address: l.address,
    video_count: l.camera_count,
    account_id: l.account_id ?? null,
    project_end_date: l.project_end_date || null,
    visibility: l.visibility,
    review_reason: isStaffLocation(l) ? (l.review_reason ?? '') : '',
    created_at: l.created_at,
    updated_at: l.updated_at,
  }
}

/* ──── Cameras ──── */

/** A public camera (catalogue), with the slugs its page address needs. */
export function toCamera(c: V1PublicCamera): Camera {
  return {
    video_id: c.id,
    title: c.name,
    slug: c.slug,
    about: c.about,
    src: c.playback.url,
    type: c.playback.type,
    status: c.status,
    state_id: c.state.id,
    state_name: c.state.name,
    state_slug: c.state.slug,
    sublocation_id: c.location?.id ?? null,
    sublocation_name: c.location?.name ?? '',
    sublocation_slug: c.location?.slug ?? '',
    view_count: c.view_count,
    projection: c.projection,
    poster_url: c.poster_url,
    created_by: '',
    created_at: c.created_at,
    updated_at: c.updated_at,
  }
}

/**
 * A camera on the staff list. `src` is the stored source (what the edit form
 * shows and the console's previews play); `visibility` is the camera's own
 * switch and `sublocation_visibility` its location's, as `isPrivateCamera`
 * and the "Private via location" label expect.
 */
export function staffToVideo(c: V1StaffCamera): Video {
  return {
    video_id: c.id,
    title: c.name,
    slug: c.slug,
    about: c.about,
    src: c.source,
    still_src: c.still_source ?? '',
    type: c.playback.type,
    status: c.status,
    state_id: c.state.id,
    state_name: c.state.name,
    state_slug: c.state.slug,
    sublocation_id: c.location?.id ?? null,
    sublocation_name: c.location?.name ?? '',
    sublocation_slug: c.location?.slug ?? '',
    projection: c.projection,
    visibility: c.camera_visibility,
    sublocation_visibility: c.location_visibility ?? '',
    unreviewed: c.unreviewed === true,
    account_id: c.account_id ?? null,
    capture_interval_minutes: c.capture_interval_minutes || 15,
    capture_interval_set_minutes:
      c.capture_interval_set_minutes || c.capture_interval_minutes || 15,
    created_by: c.owner_id ?? '',
    created_at: c.created_at,
    updated_at: c.updated_at,
  }
}

/**
 * A member's camera, or one from a staff operation (the review queue and its
 * approve/reject answers). A member's `src` is the playback address (the
 * `/api/hls/{id}/index.m3u8` form for every camera on our streaming server)
 * and its `visibility` is the effective one; a staff row carries the stored
 * source and the two switches apart.
 */
export function toOwnerVideo(c: V1Camera | V1StaffCamera): OwnerVideo {
  const staff = isStaffCamera(c)
  return {
    video_id: c.id,
    title: c.name,
    slug: c.slug,
    about: c.about,
    // A frozen camera's playback address is '' from the API; it is forced
    // here too, so no screen can build a player from a stale one.
    src: staff ? c.source : c.service === 'frozen' ? '' : c.playback.url,
    type: c.playback.type,
    status: c.status,
    state_id: c.state.id,
    state_name: c.state.name,
    state_slug: c.state.slug,
    sublocation_id: c.location?.id ?? null,
    sublocation_name: c.location?.name ?? '',
    sublocation_slug: c.location?.slug ?? '',
    sublocation_status: c.location_status ?? '',
    owner_id: staff ? (c.owner_id ?? '') : '',
    stream_id: staff ? (c.stream_id ?? null) : null,
    review_note: c.review_note ?? '',
    projection: c.projection,
    account_id: c.account_id ?? null,
    review_reason: staff ? (c.review_reason ?? '') : '',
    visibility: staff ? c.camera_visibility : c.visibility,
    sublocation_visibility: staff ? (c.location_visibility ?? '') : '',
    // An API older than capture intervals sends none: every camera was 15.
    capture_interval_minutes: c.capture_interval_minutes || 15,
    // An API older than billing sends none: nothing was ever frozen.
    service: c.service === 'frozen' ? 'frozen' : 'on',
    created_at: c.created_at,
    updated_at: c.updated_at,
  }
}

export function toCaptureInterval(c: V1CaptureInterval): CaptureInterval {
  return {
    video_id: c.camera_id,
    set_minutes: c.capture_interval_minutes,
    effective_minutes: c.effective_minutes,
  }
}

export function toCaptureHealth(s: V1ArchiveStats): CaptureHealth {
  return {
    since: s.since,
    cameras: (s.data ?? []).map((c) => ({
      video_id: c.camera_id,
      interval_minutes: c.interval_minutes,
      frames: c.frames,
      bytes: c.bytes,
      avg_bytes: c.avg_bytes,
      max_bytes: c.max_bytes,
      avg_ms: c.avg_ms,
      max_ms: c.max_ms,
      failed: c.failed,
      late: c.late,
      unchanged: c.unchanged,
      last_capture_at: c.last_capture_at || null,
    })),
  }
}

export function toAccountStorage(s: V1AccountStorage): AccountStorage {
  const bytes = s.bytes || 0
  const thumbBytes = s.thumb_bytes || 0
  return {
    measured_at: s.measured_at,
    total_bytes: bytes + thumbBytes,
    bytes,
    thumb_bytes: thumbBytes,
    frames: s.frames || 0,
    cameras: (s.cameras ?? [])
      .map((c) => ({
        video_id: c.camera_id,
        bytes: c.bytes || 0,
        frames: c.frames || 0,
        oldest_day: c.oldest_day || null,
        newest_day: c.newest_day || null,
      }))
      .sort((a, b) => b.bytes - a.bytes || a.video_id - b.video_id),
  }
}

function toFrameReading(r: V1FrameReading): FrameReading {
  return {
    source: r.source,
    kind: r.kind,
    observed_at: r.observed_at,
    offset_seconds: r.offset_seconds,
    backfilled: r.backfilled,
    distance_mi: r.distance_mi ?? null,
    temp_f: r.temp_f ?? null,
    wind_mph: r.wind_mph ?? null,
    gust_mph: r.gust_mph ?? null,
    precip_in: r.precip_in ?? null,
    precip_rate_in_hr: r.precip_rate_in_hr ?? null,
    condition: r.condition ? r.condition : null,
  }
}

export function toFrameConditions(c: V1FrameConditions): FrameConditions {
  return {
    location_id: c.location_id,
    primary: c.primary ? toFrameReading(c.primary) : null,
    readings: (c.readings ?? []).map(toFrameReading),
    lightning: c.lightning
      ? { status: c.lightning.status, observed_at: c.lightning.observed_at }
      : null,
    alerts: (c.alerts ?? []).map((a) => ({
      event: a.event,
      severity: a.severity,
    })),
    unavailable: (c.unavailable ?? []).map((u) => ({
      source: u.source,
      reason: u.reason,
    })),
  }
}

/**
 * A listed frame's conditions, written out from the list's table: the list
 * sends each stored value once and every frame refers to it by index. An
 * index the table does not hold is left out, never guessed.
 */
export function toFrameConditionsFromRefs(
  c: V1FrameConditionsRefs,
  table: V1FrameConditionsTable | undefined,
): FrameConditions {
  const readings = table?.readings ?? []
  const lightning = table?.lightning ?? []
  const unavailable = table?.unavailable ?? []
  const alerts = table?.alerts ?? []
  const reading = (ref: {
    reading: number
    offset_seconds: number
  }): FrameReading | null => {
    const r = readings[ref.reading] as V1StoredReading | undefined
    return r
      ? toFrameReading({ ...r, offset_seconds: ref.offset_seconds })
      : null
  }
  const strike = c.lightning ? lightning[c.lightning.lightning] : undefined
  return {
    location_id: c.location_id,
    primary: c.primary ? reading(c.primary) : null,
    readings: (c.readings ?? [])
      .map(reading)
      .filter((r): r is FrameReading => r !== null),
    lightning: strike
      ? { status: strike.status, observed_at: strike.observed_at }
      : null,
    alerts: (c.alerts ?? [])
      .map((i) => alerts[i] as (typeof alerts)[number] | undefined)
      .filter((a) => a !== undefined)
      .map((a) => ({ event: a.event, severity: a.severity })),
    unavailable: (c.unavailable ?? [])
      .map(
        (u) =>
          unavailable[u.unavailable] as
            (typeof unavailable)[number] | undefined,
      )
      .filter((u) => u !== undefined)
      .map((u) => ({ source: u.source, reason: u.reason })),
  }
}

/**
 * A frame list. A frame only gets `conditions` when the API sent the field
 * (a member's list asked for with `include=conditions`); a public list, and
 * an API older than the field, give exactly `{ time, url }`.
 */
export function toFrames(f: V1FrameList): FramesResponse {
  return {
    day: f.day,
    frames: (f.data ?? []).map((x) => {
      const frame: Frame = { time: x.local_time, url: x.url }
      if (x.conditions !== undefined) {
        frame.conditions = x.conditions
          ? toFrameConditionsFromRefs(x.conditions, f.conditions)
          : null
        if (x.conditions_note) frame.conditions_note = x.conditions_note
      }
      return frame
    }),
  }
}

/* ──── Accounts and members ──── */

export function toMyAccount(a: V1Account): MyAccount {
  return {
    account_id: a.id,
    name: a.name,
    personal: a.personal,
    // A NationCam admin or a token reaches an account without a membership;
    // the dashboard only lists accounts the person belongs to.
    role: a.role ?? 'viewer',
    all_cameras: a.all_cameras,
    sublocation_count: a.location_count,
    video_count: a.camera_count,
    limits: a.limits
      ? {
          max_cameras: a.limits.max_cameras,
          per_day: a.limits.cameras_per_day,
          // An API older than plan limits sends none: the fixed limit.
          from_plan: a.limits.from_plan === true,
        }
      : undefined,
    plan: a.plan ? toAccountPlan(a.plan) : undefined,
    billing: toBillingSummary(a.billing),
  }
}

/* ──── Billing (DAN-627) ──── */

const BILLING_STATES: Array<BillingState> = [
  'exempt',
  'unpaid',
  'active',
  'past_due',
  'frozen',
  'ended',
  'unknown',
]

/** A state this page does not know is `unknown`, which every screen treats
 *  as exempt, the way the API serves it. */
function billingState(state: string | undefined, absent: BillingState) {
  if (state === undefined || state === '') return absent
  return BILLING_STATES.find((s) => s === state) ?? 'unknown'
}

/** An API older than billing sends nothing: every account was exempt. */
export function toBillingSummary(
  b: V1BillingSummary | undefined,
): BillingSummary {
  return {
    state: billingState(b?.state, 'exempt'),
    grace_ends_at: b?.grace_ends_at || null,
    hold_ends_at: b?.hold_ends_at || null,
    over_seats: toOverSeats(b?.over_seats),
  }
}

/** An API older than seat enforcement sends none: no account was over. */
export function toOverSeats(o: V1OverSeats | undefined): OverSeats | null {
  if (!o) return null
  return {
    seats: o.seats,
    cameras: o.cameras,
    message: o.message,
    since: o.since || null,
    stops_at: o.stops_at || null,
  }
}

/** A viewer's answer has no `status`; that is what tells the two apart. */
export function toAccountBilling(b: V1AccountBilling): AccountBilling {
  const full = b.status !== undefined
  return {
    state: billingState(b.state, 'exempt'),
    plan: b.plan || null,
    message: b.message,
    full,
    status: full ? billingState(b.status, 'exempt') : null,
    source: b.source ?? null,
    camera_seats: b.camera_seats ?? null,
    cameras_used: b.cameras_used ?? null,
    paid_through: b.paid_through || null,
    grace_ends_at: b.grace_ends_at || null,
    frozen_at: b.frozen_at || null,
    hold_ends_at: b.hold_ends_at || null,
    override: b.override
      ? {
          mode: b.override.mode,
          until: b.override.until || null,
          note: b.override.note ?? '',
        }
      : null,
    can_checkout: b.can_checkout === true,
    can_manage: b.can_manage === true,
    cancel_at_period_end: b.cancel_at_period_end === true,
    over_seats: toOverSeats(b.over_seats),
  }
}

/** Anything short of a plain `self_serve: true` is off. */
export function toBillingConfig(
  c: Partial<V1BillingConfig> | null | undefined,
): BillingConfig {
  return {
    self_serve: c?.self_serve === true,
    currency: c?.currency || 'usd',
    grace_days: c?.grace_days ?? 14,
    hold_days: c?.hold_days ?? 90,
  }
}

export function toStaffBilling(b: V1StaffBilling): StaffBilling {
  return {
    ...toAccountBilling(b),
    account_id: b.account_id,
    stripe_customer_id: b.stripe_customer_id || null,
    stripe_subscription_id: b.stripe_subscription_id || null,
    streams_stopped_at: b.streams_stopped_at || null,
    always_review: b.always_review === true,
  }
}

export function toBillingEvent(e: V1BillingEvent): BillingEvent {
  return {
    event_id: e.id,
    provider: e.provider,
    kind: e.kind,
    from_status: e.from_status ?? '',
    to_status: e.to_status ?? '',
    detail: e.detail ?? {},
    actor: e.actor ?? '',
    created_at: e.created_at,
  }
}

/**
 * The body of `POST /staff/accounts` for a customer NationCam sold to: the
 * account, its plan, invoice billing and the invitation for its first
 * person, in one call. What is not set is left out.
 */
export function newCustomerBody(input: NewCustomerInput) {
  return {
    name: input.name.trim(),
    ...(input.plan ? { plan: input.plan } : {}),
    ...(input.invoice
      ? {
          billing: {
            source: 'invoice' as const,
            ...(input.camera_seats !== null
              ? { camera_seats: input.camera_seats }
              : {}),
            ...(input.paid_through ? { paid_through: input.paid_through } : {}),
          },
        }
      : {}),
    invite: { role: input.role },
  }
}

/** Throws when the API sent no invitation: the dialog always asks for one,
 *  and an account made without it would have no way in. */
export function toCreatedCustomer(a: V1CreatedStaffAccount): CreatedCustomer {
  if (!a.invite_token) {
    throw new Error(
      'The account was created, but the API sent no invite link. Invite its first person from the account instead.',
    )
  }
  return {
    account: toAdminAccount(a),
    invite_token: a.invite_token,
    invite_expires_at: a.invite_expires_at ?? '',
  }
}

export function toPlan(p: V1Plan): Plan {
  return {
    id: p.id,
    name: p.name,
    photo_retention: p.photo_retention,
    fastest_capture_minutes: p.fastest_capture_minutes,
    monthly_cents: p.monthly_cents && p.monthly_cents > 0 ? p.monthly_cents : 0,
  }
}

export function toAccountPlan(p: V1AccountPlan): AccountPlan {
  return { ...toPlan(p), project_end_date: p.project_end_date || null }
}

export function toAdminAccount(a: V1StaffAccount): AdminAccount {
  return {
    account_id: a.id,
    name: a.name,
    personal: a.personal,
    personal_owner_id: a.personal_owner_id,
    created_by: a.created_by,
    created_at: a.created_at,
    updated_at: a.updated_at,
    member_count: a.member_count,
    sublocation_count: a.location_count,
    video_count: a.camera_count,
    plan: a.plan || null,
    // An API older than plans sends none of these: the rule then is the one
    // every camera had.
    photo_retention: a.photo_retention || 'standard',
    photo_retention_override: a.photo_retention_override || null,
    project_end_date: a.project_end_date || null,
    fastest_capture_minutes: a.fastest_capture_minutes || 15,
    // An API older than billing sends none: every account was exempt.
    billing_state: billingState(a.billing_state, 'exempt'),
    billing_source: a.billing_source ?? null,
    camera_seats: a.camera_seats ?? null,
    paid_through: a.paid_through || null,
    grace_ends_at: a.grace_ends_at || null,
    hold_ends_at: a.hold_ends_at || null,
    // An API older than seat enforcement sends none of these.
    over_seats: a.over_seats === true,
    seat_cameras: a.seat_cameras ?? 0,
    over_seats_since: a.over_seats_since || null,
    always_review: a.always_review === true,
  }
}

export function toAccountMember(accountId: number, m: V1Member): AccountMember {
  return {
    account_id: accountId,
    user_id: m.user_id,
    role: m.role,
    all_cameras: m.all_cameras,
    video_ids: m.camera_ids ?? [],
    created_at: m.created_at,
    updated_at: m.updated_at,
  }
}

export function toCreatedInvite(
  accountId: number,
  i: V1CreatedInvite,
): CreatedInvite {
  return {
    invite_id: i.id,
    account_id: accountId,
    token: i.token,
    role: i.role,
    all_cameras: i.all_cameras,
    video_ids: i.camera_ids ?? [],
    expires_at: i.expires_at,
  }
}

export function memberSelectionBody(input: MemberSelectionInput) {
  return {
    role: input.role,
    all_cameras: input.all_cameras,
    camera_ids: input.video_ids,
  }
}

/* ──── Content ──── */

export function toPost(p: V1Post): Post {
  return {
    ...toRelatedPost(p),
    state_name: p.state?.name ?? '',
    state_slug: p.state?.slug ?? '',
    sublocation_name: p.location?.name ?? '',
    sublocation_slug: p.location?.slug ?? '',
    video_title: p.camera?.name ?? '',
    video_slug: p.camera?.slug ?? '',
  }
}

/** The catalogue only ever answers published posts. */
export function toRelatedPost(p: V1Post): RelatedPost {
  return {
    post_id: p.id,
    title: p.title,
    slug: p.slug,
    body_md: p.body_md,
    excerpt: p.excerpt,
    cover_url: p.cover_url,
    state_id: p.state_id ?? null,
    sublocation_id: p.location_id ?? null,
    video_id: p.camera_id ?? null,
    status: 'published',
    published_at: p.published_at ?? null,
    created_by: '',
    created_at: p.created_at,
    updated_at: p.updated_at,
  }
}

export function toAdminPost(p: V1StaffPost): AdminPost {
  return {
    post_id: p.id,
    title: p.title,
    slug: p.slug,
    body_md: p.body_md,
    excerpt: p.excerpt,
    cover_url: p.cover_url,
    state_id: p.state_id ?? null,
    sublocation_id: p.location_id ?? null,
    video_id: p.camera_id ?? null,
    status: p.status,
    published_at: p.published_at ?? null,
    created_by: p.created_by,
    created_at: p.created_at,
    updated_at: p.updated_at,
    state_name: p.state_name ?? '',
    sublocation_name: p.location_name ?? '',
    video_title: p.camera_name ?? '',
  }
}

export function toEvent(e: V1Event): EventItem {
  return {
    event_id: e.id,
    title: e.title,
    description_md: e.description_md,
    starts_at: e.starts_at,
    ends_at: e.ends_at ?? null,
    url: e.url || null,
    sublocation_id: e.location.id,
    sublocation_name: e.location.name,
    sublocation_slug: e.location.slug,
    state_name: e.state.name,
    state_slug: e.state.slug,
    video_id: e.camera?.id ?? null,
    video_title: e.camera?.name ?? '',
    video_slug: e.camera?.slug ?? '',
    created_by: e.created_by ?? '',
    created_at: e.created_at,
    updated_at: e.updated_at,
  }
}

function placement(p: string | undefined): AdPlacement | '' {
  return p === 'left' || p === 'right' || p === 'mobile' ? p : ''
}

export function toServedAd(a: V1ServedAd): ServedAd {
  let videoUrl = a.video_url ?? ''
  // A creative stored with an http:// URL is mixed content on an https page.
  if (videoUrl.startsWith('http://'))
    videoUrl = `https://${videoUrl.slice('http://'.length)}`
  return {
    ad_id: a.id,
    name: a.name,
    type: a.type,
    video_url: videoUrl,
    html_code: a.html_code ?? '',
    placement: placement(a.placement),
    click_url: a.click_url ?? '',
  }
}

export function toAd(a: V1StaffAd): Ad {
  return {
    ad_id: a.id,
    name: a.name,
    type: a.type,
    video_url: a.video_url,
    html_code: a.html_code,
    click_url: a.click_url,
    placement: placement(a.placement),
    weight: a.weight,
    starts_at: a.starts_at ?? null,
    ends_at: a.ends_at ?? null,
    enabled: a.enabled,
    is_override: a.is_override,
    state_id: a.state_id ?? null,
    sublocation_id: a.location_id ?? null,
    video_id: a.camera_id ?? null,
    created_by: a.created_by,
    created_at: a.created_at,
    updated_at: a.updated_at,
    state_name: a.state_name ?? '',
    sublocation_name: a.location_name ?? '',
    video_title: a.camera_name ?? '',
    impressions: a.impressions,
    clicks: a.clicks,
  }
}

export function toAudioStation(s: V1StaffAudioStation): AudioStation {
  return {
    audio_station_id: s.id,
    name: s.name,
    stream_url: s.stream_url,
    enabled: s.enabled,
    sort_order: s.sort_order,
    state_id: s.state_id ?? null,
    sublocation_id: s.location_id ?? null,
    state_name: s.state_name ?? '',
    sublocation_name: s.location_name ?? '',
    created_at: s.created_at,
    updated_at: s.updated_at,
  }
}

export function toSubmission(s: V1StaffSubmission): Submission {
  return {
    submission_id: s.id,
    name: s.name,
    email: s.email,
    message: s.message,
    kind: s.kind,
    handled: s.handled,
    created_at: s.created_at,
    company: s.company ?? '',
    phone: s.phone ?? '',
    site_city: s.site_city ?? '',
    site_state: s.site_state ?? '',
    details: s.details ?? null,
  }
}

export function toStreamDetail(s: V1Stream): StreamDetail {
  return {
    streamId: s.id,
    name: s.name,
    hlsUrl: s.hls_url,
    status: s.status,
    runtimeSeconds: s.runtime_seconds,
    fps: s.fps,
    bitrateKbit: s.bitrate_kbit,
    memoryMb: s.memory_mb,
    cpuUsage: s.cpu_usage,
  }
}

export function toAdminUser(u: V1StaffUser): AdminUser {
  return {
    id: u.id,
    name: u.name,
    primary_email: u.email,
    created_at: u.created_at ?? '',
    last_sign_in_at: u.last_sign_in_at ?? null,
    roles: u.roles ?? [],
  }
}

export function toAdminRole(r: V1StaffRole): AdminRole {
  return { ...r, scopes: r.scopes ?? [] }
}

/* ──── Request bodies ──── */

/**
 * For a create: v1's optional fields are left out, never `null` (a `null`
 * only means something in an edit, where it clears the value).
 */
export function withoutNulls<T extends Record<string, unknown>>(
  body: T,
): Partial<T> {
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(body)) {
    if (v !== null && v !== undefined) out[k] = v
  }
  return out as Partial<T>
}

/**
 * The branding object, whole: v1 replaces it as one value, so every field
 * the form has is sent and an empty one clears that field.
 */
export function brandingBody(input: Partial<Branding>): V1Branding {
  const b: V1Branding = { hero_kind: input.hero_kind ?? 'video' }
  if (input.hero_url) b.hero_url = input.hero_url
  if (input.logo_url) b.logo_url = input.logo_url
  if (input.sponsor_url) b.sponsor_url = input.sponsor_url
  if (input.sponsor_link) b.sponsor_link = input.sponsor_link
  if (input.title_url) b.title_url = input.title_url
  if (input.tourism_name) b.tourism_name = input.tourism_name
  if (input.tourism_url) b.tourism_url = input.tourism_url
  return b
}

/** `coordinates`, or null when either half is missing (null clears it). */
export function coordinatesBody(input: {
  lat?: number | null
  lng?: number | null
}): { lat: number; lng: number } | null {
  return input.lat != null && input.lng != null
    ? { lat: input.lat, lng: input.lng }
    : null
}

/** `host`, or null when the form has nothing for it (null clears it). */
export function hostBody(
  input: Partial<Pick<Host, 'host_name' | 'host_url' | 'host_since'>>,
): { name?: string; url?: string; since?: string } | null {
  const host: { name?: string; url?: string; since?: string } = {}
  if (input.host_name) host.name = input.host_name
  if (input.host_url) host.url = input.host_url
  if (input.host_since) host.since = input.host_since
  return Object.keys(host).length > 0 ? host : null
}

/**
 * A member's location form as a v1 body. `edit` sends every field so an
 * emptied one is cleared (`PATCH` leaves alone what is left out, and the
 * form always holds the whole row); a create leaves optional values out.
 */
export function ownerLocationBody(input: OwnerSublocationInput, edit: boolean) {
  const body = {
    name: input.name,
    description: input.description ?? '',
    state_id: input.state_id,
    address: input.address ?? '',
    coordinates: coordinatesBody(input),
    host: hostBody(input),
  }
  if (edit) return body
  // Create only, and only when chosen: left out, the API picks the account's
  // default (private on a paying account, public elsewhere).
  return input.visibility
    ? { ...withoutNulls(body), visibility: input.visibility }
    : withoutNulls(body)
}

/** The staff location form as a v1 body; see `ownerLocationBody` for `edit`. */
export function staffLocationBody(
  input: UpdateSublocationInput & Partial<ConditionsOverride>,
  edit: boolean,
) {
  const body = {
    name: input.name,
    description: input.description ?? '',
    state_id: input.state_id,
    about: input.about ?? '',
    address: input.address ?? '',
    branding: brandingBody(input),
    coordinates: coordinatesBody(input),
    host: hostBody(input),
    noaa_station_id: input.noaa_station_id || '',
    usgs_site_id: input.usgs_site_id || '',
  }
  if (!edit) return withoutNulls(body)
  // Only an edit takes the project end date (DAN-586): sent when the form
  // holds it, null to clear, with the confirmation only once it was given.
  if (input.project_end_date === undefined) return body
  return {
    ...body,
    project_end_date: input.project_end_date || null,
    ...(input.confirm_shorter_retention
      ? { confirm_shorter_retention: true }
      : {}),
  }
}

/** The staff camera form as a v1 body; see `ownerLocationBody` for `edit`. */
export function staffCameraBody(input: CreateVideoInput, edit: boolean) {
  const body = {
    name: input.title,
    source: input.src,
    still_source: input.still_src,
    type: input.type,
    state_id: input.state_id,
    location_id: input.sublocation_id ?? null,
    status: input.status ?? 'active',
    about: input.about ?? '',
  }
  return edit ? body : withoutNulls(body)
}

export function adBody(input: AdInput, edit: boolean) {
  const body = {
    name: input.name,
    type: input.type,
    video_url: input.video_url,
    html_code: input.html_code,
    click_url: input.click_url,
    // '' is "no placement" in the form; v1 takes left, right or mobile, and
    // drops the field for a pre-roll.
    placement: input.placement === '' ? undefined : input.placement,
    weight: input.weight,
    starts_at: input.starts_at,
    ends_at: input.ends_at,
    enabled: input.enabled,
    is_override: input.is_override,
    state_id: input.state_id,
    location_id: input.sublocation_id,
    camera_id: input.video_id,
  }
  return edit ? body : withoutNulls(body)
}

export function postBody(input: PostInput, edit: boolean) {
  const body = {
    title: input.title,
    body_md: input.body_md,
    excerpt: input.excerpt,
    cover_url: input.cover_url,
    status: input.status,
    state_id: input.state_id,
    location_id: input.sublocation_id,
    camera_id: input.video_id,
  }
  return edit ? body : withoutNulls(body)
}

export function eventBody(input: EventInput, edit: boolean) {
  const body = {
    title: input.title,
    description_md: input.description_md,
    starts_at: input.starts_at,
    ends_at: input.ends_at,
    url: input.url,
    location_id: input.sublocation_id,
    camera_id: input.video_id,
  }
  return edit ? body : withoutNulls(body)
}

export function audioStationBody(input: AudioStationInput, edit: boolean) {
  const body = {
    name: input.name,
    stream_url: input.stream_url,
    enabled: input.enabled,
    sort_order: input.sort_order,
    state_id: input.state_id,
    location_id: input.sublocation_id,
  }
  return edit ? body : withoutNulls(body)
}

/* ──── Weather readings ────
   Same fields as before; v1 leaves an absent value out where the old routes
   sent `null`, and the panels test for `null`. */

export function toWeather(
  w: Omit<Weather, 'marine'> & Partial<Pick<Weather, 'marine'>>,
): Weather {
  return { ...w, marine: w.marine ?? null }
}

export function toConditions(c: {
  forecast: Conditions['forecast'] | null
  hourly: Conditions['hourly'] | null
  tides?:
    | (Omit<NonNullable<Conditions['tides']>, 'predictions'> & {
        predictions: NonNullable<Conditions['tides']>['predictions'] | null
      })
    | null
  river?: Conditions['river']
}): Conditions {
  return {
    forecast: c.forecast ?? [],
    hourly: c.hourly ?? [],
    tides: c.tides
      ? { ...c.tides, predictions: c.tides.predictions ?? [] }
      : null,
    river: c.river ?? null,
  }
}

export function toLightning(
  l: Omit<Lightning, 'nearest_mi' | 'last_strike_at' | 'all_clear_at'> &
    Partial<Pick<Lightning, 'nearest_mi' | 'last_strike_at' | 'all_clear_at'>>,
): Lightning {
  return {
    ...l,
    nearest_mi: l.nearest_mi ?? null,
    last_strike_at: l.last_strike_at ?? null,
    all_clear_at: l.all_clear_at ?? null,
  }
}

export function toAlert(
  a: Omit<Alert, 'instruction' | 'ends'> &
    Partial<Pick<Alert, 'instruction' | 'ends'>>,
): Alert {
  return { ...a, instruction: a.instruction ?? null, ends: a.ends ?? null }
}

/** A location's stored conditions (DAN-588). What the API leaves out is
 *  null here: unknown, never "clear" and never zero. */
export function toSiteConditionsLine(l: V1SiteConditions): SiteConditionsLine {
  return {
    location_id: l.location_id,
    name: l.name,
    service: l.service,
    has_coordinates: l.has_coordinates,
    reading: l.reading
      ? {
          source: l.reading.source,
          kind: l.reading.kind,
          observed_at: l.reading.observed_at,
          distance_mi: l.reading.distance_mi ?? null,
          temp_f: l.reading.temp_f ?? null,
          wind_mph: l.reading.wind_mph ?? null,
          gust_mph: l.reading.gust_mph ?? null,
        }
      : null,
    lightning: l.lightning
      ? {
          status: l.lightning.status,
          nearest_mi: l.lightning.nearest_mi ?? null,
          observed_at: l.lightning.observed_at,
        }
      : null,
    alerts_in_force: l.alerts_in_force ?? null,
  }
}

/* ──── Site history and weather days (DAN-577 step 4) ──── */

/** The rules as the screens hold them: only the rules that are set. */
export function toWeatherDayRules(
  r: V1WeatherDayRules | null | undefined,
): WeatherDayRules {
  const out: WeatherDayRules = {}
  if (!r) return out
  if (r.rain_in != null) out.rain_in = r.rain_in
  if (r.gust_mph != null) out.gust_mph = r.gust_mph
  if (r.min_temp_f != null) out.min_temp_f = r.min_temp_f
  if (r.max_temp_f != null) out.max_temp_f = r.max_temp_f
  if (r.lightning_alert_minutes != null)
    out.lightning_alert_minutes = r.lightning_alert_minutes
  if (r.nws_severity) out.nws_severity = r.nws_severity
  if (r.hours) out.hours = { from: r.hours.from, to: r.hours.to }
  return out
}

export function toWeatherDayRulesAnswer(
  a: V1WeatherDayRulesAnswer,
): WeatherDayRulesAnswer {
  return {
    rules: toWeatherDayRules(a.rules),
    is_default: a.is_default,
    defaults: toWeatherDayRules(a.defaults),
  }
}

/** A figure the API leaves out is null here: unknown, never zero. */
export function toWeatherDay(d: V1WeatherDay): WeatherDay {
  return {
    day: d.day,
    from: d.from,
    to: d.to,
    complete: d.complete,
    closed: d.closed,
    primary_source: d.primary_source ?? null,
    sources: (d.sources ?? []).map((s) => ({
      source: s.source,
      kind: s.kind,
      rain_in: s.rain_in ?? null,
      rain_hours: s.rain_hours ?? null,
      max_wind_mph: s.max_wind_mph ?? null,
      max_gust_mph: s.max_gust_mph ?? null,
      min_temp_f: s.min_temp_f ?? null,
      max_temp_f: s.max_temp_f ?? null,
      samples: s.samples,
      expected_samples: s.expected_samples,
      coverage: s.coverage,
      // An API older than rain coverage: no rain coverage, so rain unknown.
      rain_samples: s.rain_samples ?? 0,
      rain_expected: s.rain_expected ?? 0,
      rain_coverage: s.rain_coverage ?? 0,
      backfilled: s.backfilled ?? s.source.startsWith('backfill:'),
    })),
    lightning_alert_minutes: d.lightning_alert_minutes ?? null,
    lightning_caution_minutes: d.lightning_caution_minutes ?? null,
    lightning_samples: d.lightning_samples,
    lightning_expected_samples: d.lightning_expected_samples,
    lightning_coverage: d.lightning_coverage,
    alerts: d.alerts ?? [],
    weather_day: {
      flag: d.weather_day.flag,
      reasons: (d.weather_day.reasons ?? []).map((r) => ({
        rule: r.rule,
        source: r.source || null,
        kind: r.kind ?? null,
        coverage: r.coverage ?? null,
        detail: r.detail,
      })),
    },
  }
}

export function toWeatherDays(w: V1WeatherDays): WeatherDays {
  return {
    location_id: w.location_id,
    timezone: w.timezone,
    timezone_known: w.timezone_known,
    rules: toWeatherDayRules(w.rules),
    rules_account_id: w.rules_account_id ?? null,
    rules_default: w.rules_default,
    coverage_threshold: w.coverage_threshold,
    note: w.note ?? null,
    data: (w.data ?? []).map(toWeatherDay),
  }
}

export function toAlertRecord(a: V1AlertRecord): AlertRecord {
  return {
    id: a.id,
    source: a.source,
    event: a.event,
    severity: a.severity,
    headline: a.headline ?? '',
    onset: a.onset ?? null,
    ends: a.ends ?? null,
    first_seen_at: a.first_seen_at,
    last_seen_at: a.last_seen_at,
  }
}

export function toAlertHistoryPage(p: V1AlertHistory): AlertHistoryPage {
  return {
    data: (p.data ?? []).map(toAlertRecord),
    next_cursor: p.next_cursor ?? null,
    note: p.note ?? null,
  }
}
