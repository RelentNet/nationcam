import { describe, expect, it } from 'vitest'
import type {
  V1AccountBilling,
  V1Camera,
  V1PublicCamera,
  V1StaffAccount,
  V1StaffCamera,
  V1StaffLocation,
} from '@/lib/v1/shapes'
import {
  adBody,
  brandingBody,
  coordinatesBody,
  eventBody,
  hostBody,
  newCustomerBody,
  ownerLocationBody,
  staffCameraBody,
  staffLocationBody,
  staffToSublocation,
  staffToVideo,
  toAccountBilling,
  toAccountMember,
  toAccountPlan,
  toAccountStorage,
  toAd,
  toAdminAccount,
  toAdminUser,
  toBillingConfig,
  toBillingEvent,
  toBillingSummary,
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
  toServedAd,
  toStaffBilling,
  toState,
  toStreamDetail,
  toSublocation,
  withoutNulls,
} from '@/lib/v1/mappers'
import { canPlay, isPrivateCamera } from '@/lib/types'

const T = '2026-12-01T10:00:00Z'
const state = { id: 3, name: 'Louisiana', slug: 'louisiana' }
const location = { id: 7, name: 'Lake Charles', slug: 'lake-charles' }

const publicCamera: V1PublicCamera = {
  id: 42,
  name: 'Marina Cam',
  slug: 'marina-cam',
  about: 'About it',
  status: 'active',
  state,
  location,
  playback: { url: '/api/hls/42/index.m3u8', type: 'application/x-mpegURL' },
  poster_url: '/api/hls/42/poster.jpg',
  still_url: '/api/videos/louisiana/lake-charles/marina-cam/snapshot.jpg',
  view_count: 12,
  projection: null,
  created_at: T,
  updated_at: T,
}

const memberCamera: V1Camera = {
  id: 42,
  name: 'Marina Cam',
  slug: 'marina-cam',
  about: '',
  status: 'pending',
  visibility: 'private',
  state,
  location,
  location_status: 'pending',
  playback: { url: '/api/hls/42/index.m3u8', type: 'application/x-mpegURL' },
  projection: { profile: 'axis-p3807-pve' },
  review_note: 'Too dark',
  account_id: 5,
  created_at: T,
  updated_at: T,
}

const staffCamera: V1StaffCamera = {
  ...memberCamera,
  source: 'https://streamer.example/memfs/abc.m3u8',
  stream_id: 'abc',
  camera_visibility: 'public',
  location_visibility: 'private',
  owner_id: 'user_1',
}

describe('cameras', () => {
  it('maps a public camera onto the page shape', () => {
    expect(toCamera(publicCamera)).toMatchObject({
      video_id: 42,
      title: 'Marina Cam',
      src: '/api/hls/42/index.m3u8',
      type: 'application/x-mpegURL',
      state_id: 3,
      state_name: 'Louisiana',
      state_slug: 'louisiana',
      sublocation_id: 7,
      sublocation_name: 'Lake Charles',
      sublocation_slug: 'lake-charles',
      view_count: 12,
      status: 'active',
    })
  })

  it('leaves the location empty for a camera without one', () => {
    const c = toCamera({ ...publicCamera, location: undefined })
    expect(c.sublocation_id).toBeNull()
    expect(c.sublocation_slug).toBe('')
  })

  it('gives a member the playback address and the effective visibility', () => {
    const v = toOwnerVideo(memberCamera)
    expect(v.src).toBe('/api/hls/42/index.m3u8')
    expect(v.stream_id).toBeNull()
    expect(v.owner_id).toBe('')
    expect(v.visibility).toBe('private')
    expect(v.sublocation_visibility).toBe('')
    expect(v.sublocation_status).toBe('pending')
    expect(v.review_note).toBe('Too dark')
    expect(v.account_id).toBe(5)
    expect(v.projection).toEqual({ profile: 'axis-p3807-pve' })
    expect(isPrivateCamera(v)).toBe(true)
  })

  it('gives staff the stored source and the two switches apart', () => {
    const v = toOwnerVideo(staffCamera)
    expect(v.src).toBe('https://streamer.example/memfs/abc.m3u8')
    expect(v.stream_id).toBe('abc')
    expect(v.owner_id).toBe('user_1')
    expect(v.visibility).toBe('public')
    expect(v.sublocation_visibility).toBe('private')
    expect(isPrivateCamera(v)).toBe(true)

    const row = staffToVideo(staffCamera)
    expect(row.src).toBe('https://streamer.example/memfs/abc.m3u8')
    expect(row.visibility).toBe('public')
    expect(row.sublocation_visibility).toBe('private')
    expect(row.created_by).toBe('user_1')
    expect(
      staffToVideo({ ...staffCamera, location_visibility: undefined })
        .sublocation_visibility,
    ).toBe('')
  })

  it('carries the capture interval, 15 from an API that sends none', () => {
    expect(toOwnerVideo(memberCamera).capture_interval_minutes).toBe(15)
    expect(
      toOwnerVideo({ ...memberCamera, capture_interval_minutes: 5 })
        .capture_interval_minutes,
    ).toBe(5)

    const old = staffToVideo(staffCamera)
    expect(old.capture_interval_minutes).toBe(15)
    expect(old.capture_interval_set_minutes).toBe(15)
    expect(old.account_id).toBe(5)

    // Set to every minute on a plan that only allows 15: effective is 15.
    const row = staffToVideo({
      ...staffCamera,
      capture_interval_minutes: 15,
      capture_interval_set_minutes: 1,
    })
    expect(row.capture_interval_minutes).toBe(15)
    expect(row.capture_interval_set_minutes).toBe(1)
    expect(
      staffToVideo({ ...staffCamera, account_id: undefined }).account_id,
    ).toBeNull()
  })

  it('maps the capture interval answer and the capture job stats', () => {
    expect(
      toCaptureInterval({
        camera_id: 42,
        capture_interval_minutes: 1,
        effective_minutes: 5,
      }),
    ).toEqual({ video_id: 42, set_minutes: 1, effective_minutes: 5 })

    const stats = {
      camera_id: 42,
      interval_minutes: 1,
      frames: 1200,
      bytes: 240_000_000,
      avg_bytes: 200_000,
      max_bytes: 310_000,
      avg_ms: 420,
      max_ms: 2900,
      failed: 2,
      late: 1,
      unchanged: 30,
    }
    const health = toCaptureHealth({
      since: '2026-12-13T08:00:00Z',
      data: [
        { ...stats, last_capture_at: '2026-12-13T14:05:00Z' },
        { ...stats, camera_id: 43 },
      ],
    })
    expect(health.since).toBe('2026-12-13T08:00:00Z')
    expect(health.cameras[0]).toMatchObject({
      video_id: 42,
      interval_minutes: 1,
      frames: 1200,
      avg_bytes: 200_000,
      max_ms: 2900,
      late: 1,
      last_capture_at: '2026-12-13T14:05:00Z',
    })
    expect(health.cameras[1].last_capture_at).toBeNull()
    expect(
      toCaptureHealth({ since: '2026-12-13T08:00:00Z', data: null }).cameras,
    ).toEqual([])
  })

  it("reads an account's storage, largest camera first", () => {
    const storage = toAccountStorage({
      measured_at: '2026-12-13T09:00:00Z',
      bytes: 5000,
      frames: 30,
      thumb_bytes: 700,
      cameras: [
        { camera_id: 42, bytes: 1000, frames: 10, oldest_day: '2026-11-01' },
        {
          camera_id: 43,
          bytes: 4000,
          frames: 20,
          oldest_day: '2026-10-01',
          newest_day: '2026-12-13',
        },
        { camera_id: 41, bytes: 1000, frames: 0 },
      ],
    })
    expect(storage).toMatchObject({
      measured_at: '2026-12-13T09:00:00Z',
      total_bytes: 5700,
      bytes: 5000,
      thumb_bytes: 700,
      frames: 30,
    })
    expect(storage.cameras.map((c) => c.video_id)).toEqual([43, 41, 42])
    expect(storage.cameras[0]).toEqual({
      video_id: 43,
      bytes: 4000,
      frames: 20,
      oldest_day: '2026-10-01',
      newest_day: '2026-12-13',
    })
    expect(storage.cameras[2].newest_day).toBeNull()
    // An account with no photos: zeros, and a null list from the API.
    expect(
      toAccountStorage({
        measured_at: '2026-12-13T09:00:00Z',
        bytes: 0,
        frames: 0,
        thumb_bytes: 0,
        cameras: null,
      }),
    ).toMatchObject({ total_bytes: 0, frames: 0, cameras: [] })
  })

  it('writes a staff camera with v1 names, null clearing the location', () => {
    const input = {
      title: 'Cam',
      src: 'https://x/y.m3u8',
      type: 'application/x-mpegURL',
      state_id: 3,
      sublocation_id: null,
    }
    expect(staffCameraBody(input, true)).toEqual({
      name: 'Cam',
      source: 'https://x/y.m3u8',
      type: 'application/x-mpegURL',
      state_id: 3,
      location_id: null,
      status: 'active',
      about: '',
    })
    expect(staffCameraBody(input, false)).not.toHaveProperty('location_id')
  })

  it('maps a frame list', () => {
    expect(
      toFrames({
        day: '2026-12-01',
        timezone: 'America/Chicago',
        data: [
          {
            taken_at: '2026-12-01T20:15:00Z',
            local_time: '14:15',
            url: '/api/snapshots/42/2026-12-01/1415.jpg',
          },
        ],
      }),
    ).toEqual({
      day: '2026-12-01',
      frames: [{ time: '14:15', url: '/api/snapshots/42/2026-12-01/1415.jpg' }],
    })
    expect(toFrames({ day: 'd', timezone: 'z', data: null }).frames).toEqual([])
  })

  it('gives a public frame exactly time and url, and a member frame its conditions', () => {
    const plain = toFrames({
      day: 'd',
      timezone: 'z',
      data: [{ taken_at: 't', local_time: '14:15', url: '/u' }],
    }).frames[0]
    expect(Object.keys(plain)).toEqual(['time', 'url'])

    const nws = {
      source: 'nws:KMSY',
      kind: 'observed' as const,
      observed_at: '2026-07-01T18:53:00Z',
      backfilled: false,
      distance_mi: 6.2,
      temp_f: 87,
    }
    const [found, none, later] = toFrames({
      day: 'd',
      timezone: 'z',
      data: [
        {
          taken_at: 't',
          local_time: '14:15',
          url: '/u',
          conditions: {
            location_id: 7,
            primary: { reading: 0, offset_seconds: 420 },
            readings: null,
            lightning: { lightning: 0, offset_seconds: 0 },
            alerts: [0],
            unavailable: [{ unavailable: 0, offset_seconds: 0 }],
          },
        },
        {
          taken_at: 't',
          local_time: '14:30',
          url: '/v',
          conditions: null,
          conditions_note: 'weather was not being recorded yet',
        },
        {
          // The same stored reading, 15 minutes later; and an index the
          // table does not hold, which is left out.
          taken_at: 't',
          local_time: '14:30',
          url: '/w',
          conditions: {
            location_id: 7,
            primary: { reading: 0, offset_seconds: 1320 },
            readings: [
              { reading: 0, offset_seconds: 1320 },
              { reading: 9, offset_seconds: 0 },
            ],
            lightning: { lightning: 4, offset_seconds: 0 },
            alerts: [3],
            unavailable: null,
          },
        },
      ],
      conditions: {
        readings: [nws],
        lightning: [
          {
            status: 'caution',
            nearest_mi: 18.5,
            strikes_10mi: 0,
            strikes_30mi: 4,
            observed_at: '2026-07-01T19:00:00Z',
            source: 'GOES-19 GLM',
          },
        ],
        unavailable: [
          {
            source: 'open-meteo',
            observed_at: '2026-07-01T19:00:00Z',
            reason: 'timeout',
          },
        ],
        alerts: [{ event: 'Heat Advisory', severity: 'Moderate' }],
      },
    }).frames
    expect(later.conditions).toEqual({
      location_id: 7,
      primary: expect.objectContaining({
        source: 'nws:KMSY',
        offset_seconds: 1320,
      }),
      readings: [
        expect.objectContaining({ source: 'nws:KMSY', offset_seconds: 1320 }),
      ],
      lightning: null,
      alerts: [],
      unavailable: [],
    })
    expect(found.conditions).toEqual({
      location_id: 7,
      primary: {
        source: 'nws:KMSY',
        kind: 'observed',
        observed_at: '2026-07-01T18:53:00Z',
        offset_seconds: 420,
        backfilled: false,
        distance_mi: 6.2,
        temp_f: 87,
        // What the source did not give is null, never zero.
        wind_mph: null,
        gust_mph: null,
        precip_in: null,
        precip_rate_in_hr: null,
        condition: null,
      },
      readings: [],
      lightning: { status: 'caution', observed_at: '2026-07-01T19:00:00Z' },
      alerts: [{ event: 'Heat Advisory', severity: 'Moderate' }],
      unavailable: [{ source: 'open-meteo', reason: 'timeout' }],
    })
    expect(found.conditions_note).toBeUndefined()
    expect(none.conditions).toBeNull()
    expect(none.conditions_note).toBe('weather was not being recorded yet')
  })
})

describe('states and locations', () => {
  it('flattens a state', () => {
    const s = toState({
      id: 3,
      name: 'Louisiana',
      slug: 'louisiana',
      description: 'd',
      about: 'a',
      upcoming: false,
      camera_count: 4,
      branding: { hero_url: '/api/uploads/h.jpg', hero_kind: 'image' },
      created_at: T,
      updated_at: T,
    })
    expect(s).toMatchObject({
      state_id: 3,
      video_count: 4,
      hero_url: '/api/uploads/h.jpg',
      hero_kind: 'image',
      logo_url: '',
      tourism_url: '',
    })
  })

  it('flattens a public location', () => {
    const l = toSublocation({
      id: 7,
      name: 'Lake Charles',
      slug: 'lake-charles',
      description: '',
      about: '',
      address: '1 Bord du Lac',
      state,
      coordinates: { lat: 30.2, lng: -93.2 },
      host: { name: 'Marina', url: 'https://marina.example' },
      branding: {},
      state_tourism: { name: 'Explore', url: 'https://explore.example' },
      camera_count: 2,
      poster_url: '/api/hls/42/poster.jpg',
      created_at: T,
      updated_at: T,
    })
    expect(l).toMatchObject({
      sublocation_id: 7,
      state_id: 3,
      state_name: 'Louisiana',
      lat: 30.2,
      lng: -93.2,
      host_name: 'Marina',
      host_url: 'https://marina.example',
      host_since: null,
      state_tourism_name: 'Explore',
      state_tourism_url: 'https://explore.example',
      video_count: 2,
      poster_url: '/api/hls/42/poster.jpg',
      hero_kind: 'video',
    })
  })

  const staffLocation: V1StaffLocation = {
    id: 7,
    name: 'Yard',
    slug: 'yard',
    description: '',
    address: '',
    status: 'pending',
    visibility: 'private',
    state,
    camera_count: 0,
    account_id: 5,
    review_note: 'no',
    about: 'x',
    branding: { logo_url: '/logos/a.png' },
    noaa_station_id: 'none',
    usgs_site_id: '',
    owner_id: 'user_1',
    created_at: T,
    updated_at: T,
  }

  it('keeps what staff edit on a staff location', () => {
    expect(staffToSublocation(staffLocation)).toMatchObject({
      status: 'pending',
      visibility: 'private',
      about: 'x',
      logo_url: '/logos/a.png',
      noaa_station_id: 'none',
      usgs_site_id: null,
      lat: null,
      lng: null,
    })
    expect(toOwnerSublocation(staffLocation)).toMatchObject({
      sublocation_id: 7,
      owner_id: 'user_1',
      review_note: 'no',
      state_slug: 'louisiana',
      account_id: 5,
    })
  })

  it('writes optional objects whole, null to clear', () => {
    expect(coordinatesBody({ lat: 1, lng: 2 })).toEqual({ lat: 1, lng: 2 })
    expect(coordinatesBody({ lat: 1, lng: null })).toBeNull()
    expect(hostBody({ host_name: '', host_url: '' })).toBeNull()
    expect(
      hostBody({ host_name: 'M', host_url: '', host_since: '2024-05-01' }),
    ).toEqual({ name: 'M', since: '2024-05-01' })
    expect(brandingBody({ logo_url: '/logos/a.png', hero_url: '' })).toEqual({
      hero_kind: 'video',
      logo_url: '/logos/a.png',
    })
  })

  it('sends every field in an edit and leaves empties out of a create', () => {
    const input = { name: 'Yard', state_id: 3, lat: null, lng: null }
    expect(ownerLocationBody(input, true)).toEqual({
      name: 'Yard',
      description: '',
      state_id: 3,
      address: '',
      coordinates: null,
      host: null,
    })
    expect(ownerLocationBody(input, false)).toEqual({
      name: 'Yard',
      description: '',
      state_id: 3,
      address: '',
    })
    const staff = staffLocationBody(
      { ...input, lat: 1, lng: 2, noaa_station_id: null },
      true,
    )
    expect(staff.coordinates).toEqual({ lat: 1, lng: 2 })
    expect(staff.noaa_station_id).toBe('')
    expect(staff.branding).toEqual({ hero_kind: 'video' })
  })

  it('maps the project end date of a location, null when not set', () => {
    expect(staffToSublocation(staffLocation).project_end_date).toBeNull()
    expect(toOwnerSublocation(staffLocation).project_end_date).toBeNull()
    // Why a location is held for review reaches staff (DAN-627).
    expect(toOwnerSublocation(staffLocation).review_reason).toBe('')
    expect(
      toOwnerSublocation({ ...staffLocation, review_reason: 'Held.' })
        .review_reason,
    ).toBe('Held.')
    const dated = { ...staffLocation, project_end_date: '2027-03-31' }
    expect(staffToSublocation(dated).project_end_date).toBe('2027-03-31')
    expect(toOwnerSublocation(dated).project_end_date).toBe('2027-03-31')
  })

  it('sends the project end date only in an edit that holds it', () => {
    const input = { name: 'Yard', state_id: 3 }
    expect(staffLocationBody(input, true)).not.toHaveProperty(
      'project_end_date',
    )
    expect(
      staffLocationBody({ ...input, project_end_date: '2027-03-31' }, true),
    ).toMatchObject({ project_end_date: '2027-03-31' })
    // An emptied date clears it; the confirmation goes only when given.
    const cleared = staffLocationBody(
      { ...input, project_end_date: '', confirm_shorter_retention: false },
      true,
    )
    expect(cleared).toMatchObject({ project_end_date: null })
    expect(cleared).not.toHaveProperty('confirm_shorter_retention')
    expect(
      staffLocationBody(
        { ...input, project_end_date: null, confirm_shorter_retention: true },
        true,
      ),
    ).toMatchObject({ project_end_date: null, confirm_shorter_retention: true })
    // A create never carries it: the API takes it on the edit only.
    expect(
      staffLocationBody({ ...input, project_end_date: '2027-03-31' }, false),
    ).not.toHaveProperty('project_end_date')
  })
})

describe('accounts', () => {
  it('maps an account, its limits and members', () => {
    expect(
      toMyAccount({
        id: 5,
        name: 'Acme',
        personal: false,
        role: 'admin',
        all_cameras: true,
        location_count: 2,
        camera_count: 3,
        limits: { max_cameras: 10, cameras_per_day: 5 },
      }),
    ).toEqual({
      account_id: 5,
      name: 'Acme',
      personal: false,
      role: 'admin',
      all_cameras: true,
      sublocation_count: 2,
      video_count: 3,
      limits: { max_cameras: 10, per_day: 5, from_plan: false },
      // No billing in the answer (an older API): not billed.
      billing: {
        state: 'exempt',
        grace_ends_at: null,
        hold_ends_at: null,
        over_seats: null,
      },
    })
    const member = {
      user_id: 'u',
      role: 'viewer' as const,
      all_cameras: false,
      camera_ids: null,
      created_at: T,
      updated_at: T,
    }
    expect(toAccountMember(5, member)).toMatchObject({
      account_id: 5,
      video_ids: [],
    })
    expect(
      toCreatedInvite(5, {
        id: 9,
        token: 'tok',
        role: 'viewer',
        all_cameras: false,
        camera_ids: [1, 2],
        expires_at: T,
      }),
    ).toMatchObject({ invite_id: 9, account_id: 5, video_ids: [1, 2] })
  })

  const account = {
    id: 5,
    name: 'Acme',
    personal: false,
    role: 'admin' as const,
    all_cameras: true,
    location_count: 2,
    camera_count: 3,
  }

  it('maps the plan on an account, and none when it has no plan', () => {
    expect(toMyAccount(account).plan).toBeUndefined()
    expect(
      toMyAccount({
        ...account,
        plan: {
          id: 'essential',
          name: 'Essential',
          photo_retention: 'project_plus_1y',
          project_end_date: '2027-03-31',
          fastest_capture_minutes: 15,
        },
      }).plan,
    ).toEqual({
      id: 'essential',
      name: 'Essential',
      photo_retention: 'project_plus_1y',
      project_end_date: '2027-03-31',
      fastest_capture_minutes: 15,
      monthly_cents: 0,
    })
    // The date is absent while the project is running.
    expect(
      toAccountPlan({
        id: 'pro',
        name: 'Pro',
        photo_retention: '3y',
        fastest_capture_minutes: 1,
      }),
    ).toMatchObject({ id: 'pro', project_end_date: null })
    expect(
      toPlan({
        id: 'premium',
        name: 'Premium',
        photo_retention: 'permanent',
        fastest_capture_minutes: 1,
      }),
    ).toEqual({
      id: 'premium',
      name: 'Premium',
      photo_retention: 'permanent',
      fastest_capture_minutes: 1,
      monthly_cents: 0,
    })
  })

  const staffAccount: V1StaffAccount = {
    id: 5,
    name: 'Acme',
    personal: false,
    api_access: false,
    photo_retention: 'standard',
    fastest_capture_minutes: 15,
    member_count: 1,
    location_count: 2,
    camera_count: 3,
    created_by: 'u',
    created_at: T,
    updated_at: T,
  }

  it('maps a staff account with no plan to nulls and the standard rule', () => {
    expect(toAdminAccount(staffAccount)).toMatchObject({
      account_id: 5,
      sublocation_count: 2,
      video_count: 3,
      plan: null,
      photo_retention: 'standard',
      photo_retention_override: null,
      project_end_date: null,
      fastest_capture_minutes: 15,
    })
  })

  it('maps a staff account with a plan, an override and an end date', () => {
    expect(
      toAdminAccount({
        ...staffAccount,
        plan: 'pro',
        photo_retention: 'permanent',
        photo_retention_override: 'permanent',
        project_end_date: '2027-03-31',
        fastest_capture_minutes: 1,
      }),
    ).toMatchObject({
      plan: 'pro',
      photo_retention: 'permanent',
      photo_retention_override: 'permanent',
      project_end_date: '2027-03-31',
      fastest_capture_minutes: 1,
    })
  })

  it('reads a staff account from an API older than plans', () => {
    const { photo_retention, fastest_capture_minutes, ...old } = staffAccount
    void photo_retention
    void fastest_capture_minutes
    expect(toAdminAccount(old as V1StaffAccount)).toMatchObject({
      plan: null,
      photo_retention: 'standard',
      fastest_capture_minutes: 15,
    })
  })
})

describe('content', () => {
  it('maps a post with its attachment', () => {
    const p = toPost({
      id: 1,
      title: 'T',
      slug: 't',
      body_md: '',
      excerpt: '',
      cover_url: '',
      camera_id: 42,
      state: { name: 'Louisiana', slug: 'louisiana' },
      location: { name: 'Lake Charles', slug: 'lake-charles' },
      camera: { name: 'Marina Cam', slug: 'marina-cam' },
      published_at: T,
      created_at: T,
      updated_at: T,
    })
    expect(p).toMatchObject({
      post_id: 1,
      status: 'published',
      video_id: 42,
      state_id: null,
      sublocation_id: null,
      state_slug: 'louisiana',
      sublocation_slug: 'lake-charles',
      video_title: 'Marina Cam',
      video_slug: 'marina-cam',
    })
  })

  it('maps an event', () => {
    expect(
      toEvent({
        id: 2,
        title: 'Rodeo',
        description_md: '',
        starts_at: T,
        location,
        state: { name: 'Louisiana', slug: 'louisiana' },
        created_at: T,
        updated_at: T,
      }),
    ).toMatchObject({
      event_id: 2,
      ends_at: null,
      url: null,
      sublocation_id: 7,
      sublocation_slug: 'lake-charles',
      state_slug: 'louisiana',
      video_id: null,
      video_slug: '',
    })
  })

  it('maps ads, upgrading an http creative', () => {
    expect(
      toServedAd({
        id: 4,
        name: 'A',
        type: 'preroll_video',
        video_url: 'http://cdn.example/a.mp4',
      }),
    ).toEqual({
      ad_id: 4,
      name: 'A',
      type: 'preroll_video',
      video_url: 'https://cdn.example/a.mp4',
      html_code: '',
      placement: '',
      click_url: '',
    })
    expect(
      toAd({
        id: 4,
        name: 'A',
        type: 'banner_html',
        video_url: '',
        html_code: '<b>',
        click_url: '',
        placement: 'left',
        weight: 1,
        enabled: true,
        is_override: false,
        location_id: 7,
        location_name: 'Lake Charles',
        impressions: 3,
        clicks: 1,
        created_by: 'u',
        created_at: T,
        updated_at: T,
      }),
    ).toMatchObject({
      ad_id: 4,
      placement: 'left',
      starts_at: null,
      sublocation_id: 7,
      sublocation_name: 'Lake Charles',
      video_id: null,
      impressions: 3,
    })
  })

  it('writes an ad: nulls clear in an edit and are left out of a create', () => {
    const input = {
      name: 'A',
      type: 'preroll_video' as const,
      video_url: 'https://cdn.example/a.mp4',
      html_code: '',
      click_url: '',
      placement: '' as const,
      weight: 1,
      starts_at: null,
      ends_at: null,
      enabled: true,
      is_override: false,
      state_id: null,
      sublocation_id: 7,
      video_id: null,
    }
    const edit = adBody(input, true)
    expect(edit).toMatchObject({
      starts_at: null,
      state_id: null,
      location_id: 7,
      camera_id: null,
    })
    expect(JSON.parse(JSON.stringify(edit))).not.toHaveProperty('placement')
    const create = adBody(input, false)
    expect(create).not.toHaveProperty('starts_at')
    expect(create).not.toHaveProperty('camera_id')
    expect(create).toMatchObject({ location_id: 7 })
  })

  it('writes an event with v1 names', () => {
    expect(
      eventBody(
        {
          title: 'Rodeo',
          description_md: '',
          starts_at: T,
          ends_at: null,
          url: '',
          sublocation_id: 7,
          video_id: 42,
        },
        true,
      ),
    ).toEqual({
      title: 'Rodeo',
      description_md: '',
      starts_at: T,
      ends_at: null,
      url: '',
      location_id: 7,
      camera_id: 42,
    })
  })

  it('maps a stream and a user', () => {
    expect(
      toStreamDetail({
        id: 'abc',
        name: 'n',
        hls_url: 'https://s/memfs/abc.m3u8',
        status: 'running',
        runtime_seconds: 9,
        bitrate_kbit: 800,
      }),
    ).toMatchObject({
      streamId: 'abc',
      hlsUrl: 'https://s/memfs/abc.m3u8',
      runtimeSeconds: 9,
      bitrateKbit: 800,
    })
    expect(
      toAdminUser({ id: 'u', name: '', email: 'a@b.c', roles: null }),
    ).toEqual({
      id: 'u',
      name: '',
      primary_email: 'a@b.c',
      created_at: '',
      last_sign_in_at: null,
      roles: [],
    })
  })
})

describe('readings', () => {
  it('turns absent values into the nulls the panels test for', () => {
    expect(
      toLightning({
        status: 'clear',
        strikes_10mi_30min: 0,
        strikes_30mi_30min: 0,
        source: 'GOES',
        updated_at: T,
      }),
    ).toMatchObject({
      nearest_mi: null,
      last_strike_at: null,
      all_clear_at: null,
    })
    expect(toConditions({ forecast: null, hourly: null })).toEqual({
      forecast: [],
      hourly: [],
      tides: null,
      river: null,
    })
  })
})

describe('withoutNulls', () => {
  it('drops null and undefined, keeps false, 0 and empty strings', () => {
    expect(
      withoutNulls({ a: null, b: undefined, c: false, d: 0, e: '' }),
    ).toEqual({ c: false, d: 0, e: '' })
  })
})

describe('billing', () => {
  const account = {
    id: 5,
    name: 'Acme',
    personal: false,
    role: 'admin' as const,
    all_cameras: true,
    location_count: 2,
    camera_count: 3,
  }

  it("maps an account's billing summary and its dates", () => {
    expect(
      toMyAccount({
        ...account,
        billing: { state: 'past_due', grace_ends_at: T },
      }).billing,
    ).toEqual({
      state: 'past_due',
      grace_ends_at: T,
      hold_ends_at: null,
      over_seats: null,
    })
    expect(
      toMyAccount({ ...account, billing: { state: 'frozen', hold_ends_at: T } })
        .billing,
    ).toEqual({
      state: 'frozen',
      grace_ends_at: null,
      hold_ends_at: T,
      over_seats: null,
    })
    expect(
      toMyAccount({ ...account, billing: { state: 'exempt' } }).billing,
    ).toEqual({
      state: 'exempt',
      grace_ends_at: null,
      hold_ends_at: null,
      over_seats: null,
    })
  })

  it('reads a missing summary as exempt and an unheard-of state as unknown', () => {
    expect(toBillingSummary(undefined).state).toBe('exempt')
    expect(
      toBillingSummary({ state: 'suspended' as unknown as 'frozen' }).state,
    ).toBe('unknown')
  })

  it("maps a camera's service, on when the API says nothing", () => {
    expect(toOwnerVideo(memberCamera).service).toBe('on')
    expect(toOwnerVideo({ ...memberCamera, service: 'on' }).service).toBe('on')
    expect(toOwnerVideo({ ...memberCamera, service: 'frozen' }).service).toBe(
      'frozen',
    )
    expect(toOwnerVideo({ ...staffCamera, service: 'frozen' }).service).toBe(
      'frozen',
    )
  })

  const staffAccount: V1StaffAccount = {
    ...account,
    api_access: false,
    photo_retention: 'standard',
    fastest_capture_minutes: 15,
    member_count: 0,
    created_by: 'staff',
    created_at: T,
    updated_at: T,
  }

  it("maps a staff account's billing columns", () => {
    expect(
      toAdminAccount({
        ...staffAccount,
        photo_retention: 'hold',
        billing_state: 'frozen',
        billing_source: 'invoice',
        camera_seats: 4,
        paid_through: T,
        hold_ends_at: T,
      }),
    ).toMatchObject({
      photo_retention: 'hold',
      billing_state: 'frozen',
      billing_source: 'invoice',
      camera_seats: 4,
      paid_through: T,
      grace_ends_at: null,
      hold_ends_at: T,
    })
  })

  it('reads a staff account from an API older than billing as exempt', () => {
    expect(toAdminAccount(staffAccount)).toMatchObject({
      billing_state: 'exempt',
      billing_source: null,
      camera_seats: null,
      paid_through: null,
      grace_ends_at: null,
      hold_ends_at: null,
    })
  })

  const full: V1AccountBilling = {
    state: 'frozen',
    plan: 'pro',
    message: 'This account is frozen.',
    can_checkout: false,
    can_manage: false,
    status: 'past_due',
    source: 'invoice',
    camera_seats: 4,
    cameras_used: 3,
    paid_through: T,
    grace_ends_at: T,
    cancel_at_period_end: false,
    override: { mode: 'frozen', until: T },
  }

  it('maps the billing an account admin sees', () => {
    expect(toAccountBilling(full)).toEqual({
      state: 'frozen',
      plan: 'pro',
      message: 'This account is frozen.',
      full: true,
      status: 'past_due',
      source: 'invoice',
      camera_seats: 4,
      cameras_used: 3,
      paid_through: T,
      grace_ends_at: T,
      frozen_at: null,
      hold_ends_at: null,
      override: { mode: 'frozen', until: T, note: '' },
      can_checkout: false,
      can_manage: false,
      cancel_at_period_end: false,
      over_seats: null,
    })
  })

  it('maps the billing a viewer sees: the state, plan and message only', () => {
    expect(
      toAccountBilling({
        state: 'past_due',
        plan: 'pro',
        message: 'A payment is overdue.',
        can_checkout: false,
        can_manage: false,
      }),
    ).toEqual({
      state: 'past_due',
      plan: 'pro',
      message: 'A payment is overdue.',
      full: false,
      status: null,
      source: null,
      camera_seats: null,
      cameras_used: null,
      paid_through: null,
      grace_ends_at: null,
      frozen_at: null,
      hold_ends_at: null,
      override: null,
      can_checkout: false,
      can_manage: false,
      cancel_at_period_end: false,
      over_seats: null,
    })
  })

  it('maps an account over its seats, with the dates of its grace', () => {
    const over = {
      seats: 2,
      cameras: 3,
      message:
        'You are paying for 2 cameras and have 3. Remove cameras or add seats.',
    }
    // On the account list (the banner): no dates there.
    expect(
      toBillingSummary({ state: 'active', over_seats: over }).over_seats,
    ).toEqual({ ...over, since: null, stops_at: null })
    // On the billing page: when it was first seen over, and when cameras stop.
    expect(
      toAccountBilling({
        ...full,
        over_seats: { ...over, since: T, stops_at: '2027-03-17T18:00:00Z' },
      }).over_seats,
    ).toEqual({ ...over, since: T, stops_at: '2027-03-17T18:00:00Z' })
    // Within its seats, or an API older than seat enforcement: nothing.
    expect(toAccountBilling(full).over_seats).toBeNull()
    expect(toBillingSummary(undefined).over_seats).toBeNull()
  })

  it('maps the seat columns and the review switch of a staff account', () => {
    expect(
      toAdminAccount({
        ...staffAccount,
        billing_state: 'active',
        camera_seats: 2,
        over_seats: true,
        seat_cameras: 3,
        over_seats_since: T,
        always_review: true,
      }),
    ).toMatchObject({
      camera_seats: 2,
      over_seats: true,
      seat_cameras: 3,
      over_seats_since: T,
      always_review: true,
    })
    // An older API sends none of them.
    expect(toAdminAccount(staffAccount)).toMatchObject({
      over_seats: false,
      seat_cameras: 0,
      over_seats_since: null,
      always_review: false,
    })
    expect(toStaffBilling({ ...full, account_id: 5 }).always_review).toBe(false)
    expect(
      toStaffBilling({ ...full, account_id: 5, always_review: true })
        .always_review,
    ).toBe(true)
  })

  it('carries why a row is held for review, to staff only', () => {
    const why = 'A camera at this address was turned down on Mar 3, 2027.'
    expect(
      toOwnerVideo({ ...staffCamera, review_reason: why }).review_reason,
    ).toBe(why)
    expect(toOwnerVideo(staffCamera).review_reason).toBe('')
    // A member's row never has one, even if the answer carried the field.
    expect(
      toOwnerVideo({ ...memberCamera, review_reason: why }).review_reason,
    ).toBe('')
  })

  it('maps the payment flags and the plan price', () => {
    expect(
      toAccountBilling({
        ...full,
        can_checkout: true,
        can_manage: true,
        cancel_at_period_end: true,
      }),
    ).toMatchObject({
      can_checkout: true,
      can_manage: true,
      cancel_at_period_end: true,
    })
    expect(
      toPlan({
        id: 'pro',
        name: 'Pro',
        photo_retention: '3y',
        fastest_capture_minutes: 1,
        monthly_cents: 22900,
      }).monthly_cents,
    ).toBe(22900)
    expect(
      toBillingConfig({
        self_serve: true,
        provider: 'stripe',
        currency: 'usd',
        grace_days: 14,
        hold_days: 90,
      }),
    ).toEqual({
      self_serve: true,
      currency: 'usd',
      grace_days: 14,
      hold_days: 90,
    })
    // Anything but a plain true is off.
    expect(toBillingConfig(null).self_serve).toBe(false)
    expect(toBillingConfig({}).self_serve).toBe(false)
    expect(toBillingConfig({ self_serve: 'yes' } as never).self_serve).toBe(
      false,
    )
  })

  it('maps the staff billing with the override note and the stream mark', () => {
    const b = toStaffBilling({
      ...full,
      account_id: 5,
      override: { mode: 'active', note: 'Cheque in the post' },
      streams_stopped_at: T,
    })
    expect(b).toMatchObject({
      account_id: 5,
      full: true,
      override: { mode: 'active', until: null, note: 'Cheque in the post' },
      stripe_customer_id: null,
      stripe_subscription_id: null,
      streams_stopped_at: T,
    })
    expect(
      toStaffBilling({ ...full, account_id: 5, stripe_customer_id: 'cus_1' })
        .stripe_customer_id,
    ).toBe('cus_1')
  })

  it('maps a ledger row', () => {
    expect(
      toBillingEvent({
        id: 9,
        provider: 'staff',
        kind: 'state.changed',
        from_status: 'exempt',
        to_status: 'active',
        detail: { source: 'invoice' },
        actor: 'user-1',
        created_at: T,
      }),
    ).toEqual({
      event_id: 9,
      provider: 'staff',
      kind: 'state.changed',
      from_status: 'exempt',
      to_status: 'active',
      detail: { source: 'invoice' },
      actor: 'user-1',
      created_at: T,
    })
    expect(
      toBillingEvent({
        id: 10,
        provider: 'job',
        kind: 'notice.grace_ending',
        detail: null,
        created_at: T,
      }),
    ).toMatchObject({ from_status: '', to_status: '', detail: {}, actor: '' })
  })

  it('builds the one call that sets up a customer', () => {
    expect(
      newCustomerBody({
        name: ' Harbour Build ',
        plan: 'pro',
        invoice: true,
        camera_seats: 4,
        paid_through: T,
        role: 'admin',
      }),
    ).toEqual({
      name: 'Harbour Build',
      plan: 'pro',
      billing: { source: 'invoice', camera_seats: 4, paid_through: T },
      invite: { role: 'admin' },
    })
  })

  it('leaves out what the dialog did not set, and always asks for the invite', () => {
    expect(
      newCustomerBody({
        name: 'Docks',
        plan: '',
        invoice: true,
        camera_seats: null,
        paid_through: null,
        role: 'viewer',
      }),
    ).toEqual({
      name: 'Docks',
      billing: { source: 'invoice' },
      invite: { role: 'viewer' },
    })
    // Not billed by invoice: no billing at all, whatever the fields hold.
    expect(
      newCustomerBody({
        name: 'Docks',
        plan: 'essential',
        invoice: false,
        camera_seats: 4,
        paid_through: T,
        role: 'admin',
      }),
    ).toEqual({ name: 'Docks', plan: 'essential', invite: { role: 'admin' } })
  })

  it('maps the created customer and its one-time invite', () => {
    const made = toCreatedCustomer({
      ...staffAccount,
      plan: 'pro',
      billing_state: 'active',
      billing_source: 'invoice',
      invite_token: 'tok',
      invite_expires_at: T,
    })
    expect(made.invite_token).toBe('tok')
    expect(made.invite_expires_at).toBe(T)
    expect(made.account).toMatchObject({
      account_id: 5,
      plan: 'pro',
      billing_state: 'active',
      member_count: 0,
    })
    expect(made.account).not.toHaveProperty('invite_token')
  })

  it('refuses a created customer that came back without an invite', () => {
    expect(() => toCreatedCustomer(staffAccount)).toThrow(/no invite link/)
  })
})

/* Self-serve accounts and the review rule (DAN-627), and the shapes a frozen
   account's rows come in. */
describe('self-serve and frozen shapes', () => {
  const frozen: V1Camera = {
    ...memberCamera,
    visibility: 'private',
    service: 'frozen',
    playback: { ...memberCamera.playback, url: '' },
  }

  it('gives a frozen camera no address and no stream id', () => {
    const v = toOwnerVideo(frozen)
    expect(v.service).toBe('frozen')
    expect(v.src).toBe('')
    expect(v.stream_id).toBeNull()
    expect(canPlay(v)).toBe(false)
  })

  it('never keeps an address on a frozen camera, even if one was sent', () => {
    const v = toOwnerVideo({ ...memberCamera, service: 'frozen' })
    expect(memberCamera.playback.url).not.toBe('')
    expect(v.src).toBe('')
    expect(canPlay(v)).toBe(false)
  })

  it('builds nothing from an empty address, whatever the service says', () => {
    expect(canPlay({ src: '', service: 'on' })).toBe(false)
    expect(canPlay({ src: '' })).toBe(false)
    expect(canPlay({})).toBe(false)
    expect(canPlay({ src: '/api/hls/5/index.m3u8', service: 'frozen' })).toBe(
      false,
    )
    expect(canPlay({ src: '/api/hls/5/index.m3u8', service: 'on' })).toBe(true)
    expect(canPlay(toOwnerVideo(memberCamera))).toBe(true)
  })

  it('leaves a staff row its stored source when frozen', () => {
    const v = toOwnerVideo({ ...staffCamera, service: 'frozen' })
    expect(v.src).toBe(staffCamera.source)
  })

  it('gives every member the two dates on the billing page', () => {
    // A viewer: no status, yet the dates their banner shows are there.
    const viewer = toAccountBilling({
      state: 'past_due',
      plan: 'pro',
      message: 'A payment is overdue.',
      can_checkout: false,
      can_manage: false,
      grace_ends_at: T,
    })
    expect(viewer.full).toBe(false)
    expect(viewer.grace_ends_at).toBe(T)
    expect(viewer.hold_ends_at).toBeNull()
    expect(viewer.camera_seats).toBeNull()
    const held = toAccountBilling({
      state: 'frozen',
      message: 'This account is frozen.',
      can_checkout: false,
      can_manage: false,
      hold_ends_at: T,
    })
    expect(held.full).toBe(false)
    expect(held.hold_ends_at).toBe(T)
    expect(held.frozen_at).toBeNull()
  })

  it('says when the camera limit is the cameras paid for', () => {
    const base = {
      id: 5,
      name: 'Acme',
      personal: false,
      all_cameras: true,
      location_count: 0,
      camera_count: 0,
    }
    expect(
      toMyAccount({
        ...base,
        limits: { max_cameras: 3, cameras_per_day: 5, from_plan: true },
      }).limits,
    ).toEqual({ max_cameras: 3, per_day: 5, from_plan: true })
    expect(
      toMyAccount({
        ...base,
        limits: { max_cameras: 10, cameras_per_day: 5, from_plan: false },
      }).limits?.from_plan,
    ).toBe(false)
    // An unpaid shell: billed, no plan.
    expect(
      toMyAccount({ ...base, billing: { state: 'unpaid' } }).billing,
    ).toEqual({
      state: 'unpaid',
      grace_ends_at: null,
      hold_ends_at: null,
      over_seats: null,
    })
  })

  it('sends visibility on a new location only when it was chosen', () => {
    const input = { name: 'Yard', state_id: 3 }
    expect(ownerLocationBody(input, false)).not.toHaveProperty('visibility')
    expect(
      ownerLocationBody({ ...input, visibility: 'private' }, false),
    ).toMatchObject({ visibility: 'private' })
    expect(
      ownerLocationBody({ ...input, visibility: 'public' }, false),
    ).toMatchObject({ visibility: 'public' })
    // Never on an edit: a customer cannot change it.
    expect(
      ownerLocationBody({ ...input, visibility: 'public' }, true),
    ).not.toHaveProperty('visibility')
  })

  it('carries visibility on a member location and the unreviewed mark for staff', () => {
    const loc = {
      id: 7,
      name: 'Yard',
      slug: 'yard',
      description: '',
      address: '',
      status: 'approved' as const,
      visibility: 'private' as const,
      state: memberCamera.state,
      camera_count: 0,
      created_at: T,
      updated_at: T,
    }
    expect(toOwnerSublocation(loc).visibility).toBe('private')
    const staffLoc = {
      ...loc,
      about: '',
      branding: {},
      noaa_station_id: '',
      usgs_site_id: '',
    }
    expect(staffToSublocation(staffLoc).unreviewed).toBe(false)
    expect(
      staffToSublocation({ ...staffLoc, unreviewed: true }).unreviewed,
    ).toBe(true)
    expect(staffToVideo(staffCamera).unreviewed).toBe(false)
    expect(staffToVideo({ ...staffCamera, unreviewed: true }).unreviewed).toBe(
      true,
    )
  })
})
