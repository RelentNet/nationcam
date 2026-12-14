import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as api from '@/lib/api'
import { ApiV1Error, errorText } from '@/lib/v1/http'

// The client layer against a stubbed fetch: which v1 operation each function
// calls, with which credential, and what it makes of the answer. Signed-in
// screens cannot be driven in a browser without the sign-in provider, so
// this is where their calls are checked.
vi.hoisted(() => {
  process.env.API_URL = 'http://api.test'
  process.env.SITE_API_KEY = 'test-site-key'
})
vi.mock('@tanstack/react-start/server', () => ({
  getRequestHeaders: () => new Headers({ 'x-forwarded-for': '203.0.113.9' }),
}))

const T = '2026-12-01T10:00:00Z'
const SITE = 'Bearer nc_site_test-site-key'

type Handler = (req: {
  method: string
  path: string
  query: URLSearchParams
  headers: Headers
  body: any
}) => Response | unknown

/** `"GET /v1/accounts"` → handler. An unlisted call fails the test. */
let routes: Record<string, Handler> = {}
let calls: Array<{
  method: string
  path: string
  search: string
  headers: Headers
  body: any
}> = []

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}
function v1err(status: number, code: string, message: string) {
  return json({ error: { code, message } }, status)
}

beforeEach(() => {
  routes = {}
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = new URL(String(input), 'http://browser.test')
      const method = init.method ?? 'GET'
      const headers = new Headers(init.headers)
      const body =
        typeof init.body === 'string' ? JSON.parse(init.body) : undefined
      calls.push({
        method,
        path: url.pathname,
        search: url.search,
        headers,
        body,
      })
      const handler = routes[`${method} ${url.pathname}`] as Handler | undefined
      if (!handler)
        return Promise.reject(new Error(`unexpected ${method} ${url.pathname}`))
      const out = handler({
        method,
        path: url.pathname,
        query: url.searchParams,
        headers,
        body,
      })
      return Promise.resolve(out instanceof Response ? out : json(out))
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

const ref = { id: 3, name: 'Louisiana', slug: 'louisiana' }
const loc = { id: 7, name: 'Yard', slug: 'yard' }
function camera(id: number, extra: object = {}) {
  return {
    id,
    name: `Cam ${id}`,
    slug: `cam-${id}`,
    about: '',
    status: 'active',
    visibility: 'public',
    state: ref,
    location: loc,
    location_status: 'approved',
    playback: {
      url: `/api/hls/${id}/index.m3u8`,
      type: 'application/x-mpegURL',
    },
    projection: null,
    account_id: 5,
    created_at: T,
    updated_at: T,
    ...extra,
  }
}
function location(id: number, extra: object = {}) {
  return {
    id,
    name: `Loc ${id}`,
    slug: `loc-${id}`,
    description: '',
    address: '',
    status: 'approved',
    visibility: 'public',
    state: ref,
    camera_count: 1,
    account_id: 5,
    created_at: T,
    updated_at: T,
    ...extra,
  }
}
function account(id: number, extra: object = {}) {
  return {
    id,
    name: `Account ${id}`,
    personal: false,
    role: 'admin',
    all_cameras: true,
    location_count: 1,
    camera_count: 1,
    limits: { max_cameras: 10, cameras_per_day: 5 },
    ...extra,
  }
}

describe('every call is a v1 operation or media', () => {
  it('never asks for an unversioned JSON route', async () => {
    routes = new Proxy(
      {},
      {
        get: () => () => json({ data: [], camera: camera(1), related: [] }),
      },
    )
    await api.fetchStates()
    await api.fetchVideos()
    await api.fetchCamera('a', 'b', 'c')
    await api.fetchUpcomingEvents()
    await api.fetchMyAccounts('tok')
    await api.fetchAllVideosAdmin('tok')
    await api.fetchReviewQueue('tok')
    await api.fetchAds('tok')
    for (const c of calls) expect(c.path).toMatch(/^\/v1\//)
  })
})

describe('public reads', () => {
  it('are catalogue operations made as the website', async () => {
    routes['GET /v1/catalogue/states'] = () => ({ data: [] })
    await api.fetchStates()
    expect(calls[0].headers.get('authorization')).toBe(SITE)
    expect(calls[0].headers.get('x-site-visitor')).toBe('203.0.113.9')
  })

  it('follow the cursor for every camera, with popular for views', async () => {
    routes['GET /v1/catalogue/cameras'] = ({ query }) =>
      query.get('cursor')
        ? { data: [{ ...camera(2), view_count: 1 }] }
        : { data: [{ ...camera(1), view_count: 9 }], next_cursor: 'n' }
    const rows = await api.fetchVideos({ sort: 'views' })
    expect(rows.map((r) => r.video_id)).toEqual([1, 2])
    expect(calls[0].search).toBe('?sort=popular&limit=200')
    expect(calls[1].search).toBe('?sort=popular&limit=200&cursor=n')
    await api.fetchVideosBySublocation(7)
    expect(calls[2].search).toBe('?location_id=7&limit=200')
  })

  it('page posts by number over the cursor', async () => {
    const posts = Array.from({ length: 5 }, (_, i) => ({
      id: i + 1,
      title: `P${i + 1}`,
      slug: `p${i + 1}`,
      body_md: '',
      excerpt: '',
      cover_url: '',
      created_at: T,
      updated_at: T,
    }))
    routes['GET /v1/catalogue/posts'] = ({ query }) =>
      query.get('cursor')
        ? { data: posts.slice(3) }
        : { data: posts.slice(0, 3), next_cursor: 'n' }
    const first = await api.fetchPosts({ limit: 2 })
    expect(first.data.map((p) => p.slug)).toEqual(['p1', 'p2'])
    expect(first.has_more).toBe(true)
    expect(calls).toHaveLength(1)
    // The catalogue gives at most 100 posts a page (other lists 200).
    expect(calls[0].search).toBe('?limit=100')
    const second = await api.fetchPosts({ limit: 2, offset: 2 })
    expect(second.data.map((p) => p.slug)).toEqual(['p3', 'p4'])
    expect(second.has_more).toBe(true)
    const last = await api.fetchPosts({ limit: 2, offset: 4 })
    expect(last.data.map((p) => p.slug)).toEqual(['p5'])
    expect(last.has_more).toBe(false)
  })

  const post = (id: number, slug: string) => ({
    id,
    title: slug,
    slug,
    body_md: '',
    excerpt: '',
    cover_url: '',
    created_at: T,
    updated_at: T,
  })

  it('reads every published post in one walk, for the sitemap', async () => {
    // 250 posts: three pages of 100.
    const all = Array.from({ length: 250 }, (_, i) => post(i + 1, `p${i + 1}`))
    routes['GET /v1/catalogue/posts'] = ({ query }) => {
      const from = Number(query.get('cursor') ?? 0)
      const next = from + 100
      return next < all.length
        ? { data: all.slice(from, next), next_cursor: String(next) }
        : { data: all.slice(from) }
    }
    const posts = await api.fetchAllPublishedPosts()
    expect(posts).toHaveLength(250)
    expect(posts[249].slug).toBe('p250')
    // One request a page, never back to the start.
    expect(calls.map((c) => c.search)).toEqual([
      '?limit=100',
      '?limit=100&cursor=100',
      '?limit=100&cursor=200',
    ])
  })

  it('bounds how far a numbered page of posts walks', async () => {
    // An endless list: every page is full and names a next one.
    routes['GET /v1/catalogue/posts'] = ({ query }) => {
      const from = Number(query.get('cursor') ?? 0)
      return {
        data: Array.from({ length: 100 }, (_, i) =>
          post(from + i + 1, `p${from + i + 1}`),
        ),
        next_cursor: String(from + 100),
      }
    }
    // Page 3 of 12 a page needs rows 25-36: one request, not three.
    const third = await api.fetchPosts({ limit: 12, offset: 24 })
    expect(third.data[0].slug).toBe('p25')
    expect(third.has_more).toBe(true)
    expect(calls).toHaveLength(1)

    // The last reachable page stops at the bound and offers no next page.
    calls = []
    const edge = await api.fetchPosts({
      limit: 12,
      offset: api.POSTS_REACHABLE - 4,
    })
    expect(edge.data).toHaveLength(4)
    expect(edge.has_more).toBe(false)
    expect(calls.length).toBeLessThanOrEqual(11)

    // Past the bound nothing is read at all.
    calls = []
    const far = await api.fetchPosts({ limit: 12, offset: 12_000_000 })
    expect(far).toEqual({ data: [], has_more: false })
    expect(calls).toHaveLength(0)
  })

  it("keep lightning's three outcomes apart", async () => {
    const path = 'GET /v1/catalogue/locations/yard/lightning'
    routes[path] = () => ({
      status: 'clear',
      strikes_10mi_30min: 0,
      strikes_30mi_30min: 0,
      source: 'GOES',
      updated_at: T,
    })
    expect(await api.fetchLightning('yard')).toMatchObject({
      status: 'clear',
      nearest_mi: null,
    })
    routes[path] = () => v1err(404, 'not_found', 'no coordinates')
    expect(await api.fetchLightning('yard')).toBeNull()
    routes[path] = () => v1err(503, 'unavailable', 'stale')
    expect(await api.fetchLightning('yard')).toBe('unavailable')
    routes[path] = () => v1err(429, 'rate_limited', 'slow down')
    expect(await api.fetchLightning('yard')).toBe('unavailable')
  })

  it('read alerts from data and fall back to none', async () => {
    routes['GET /v1/catalogue/locations/yard/alerts'] = () => ({
      data: [{ id: 'a', event: 'Flood', severity: 'Severe' }],
    })
    expect(await api.fetchAlerts('yard')).toMatchObject([
      { id: 'a', instruction: null, ends: null },
    ])
    routes['GET /v1/catalogue/locations/yard/alerts'] = () =>
      v1err(404, 'not_found', 'x')
    expect(await api.fetchAlerts('yard')).toEqual([])
  })

  it('read a location by id with the bearer, never by slug', async () => {
    const base = 'GET /v1/locations/7'
    routes[`${base}/weather`] = () => ({ temp_f: 68, fetched_at: T })
    routes[`${base}/conditions`] = () => ({ forecast: null, hourly: null })
    routes[`${base}/lightning`] = () => ({
      status: 'caution',
      nearest_mi: 20.7,
      strikes_10mi_30min: 0,
      strikes_30mi_30min: 1,
      source: 'GOES',
      updated_at: T,
    })
    routes[`${base}/lightning/strikes`] = () => ({
      data: [{ at: T, distance_mi: 20.7, bearing_deg: 90 }],
    })
    routes[`${base}/alerts`] = () => ({
      data: [{ id: 'a', event: 'Flood', severity: 'Severe' }],
    })
    expect(await api.fetchSiteWeather(7, 'tok')).toMatchObject({
      temp_f: 68,
      marine: null,
    })
    expect(await api.fetchSiteConditions(7, 'tok')).toEqual({
      forecast: [],
      hourly: [],
      tides: null,
      river: null,
    })
    expect(await api.fetchSiteLightning(7, 'tok')).toMatchObject({
      status: 'caution',
      all_clear_at: null,
    })
    expect(await api.fetchSiteLightningStrikes(7, 'tok')).toEqual([
      { at: T, distance_mi: 20.7, bearing_deg: 90 },
    ])
    expect(await api.fetchSiteAlerts(7, 'tok')).toMatchObject([
      { id: 'a', instruction: null, ends: null },
    ])
    expect(calls).toHaveLength(5)
    for (const c of calls) {
      expect(c.headers.get('authorization')).toBe('Bearer tok')
      expect(c.path).toMatch(/\/v1\/locations\/7\//)
      expect(c.path).not.toMatch(/catalogue|_site/)
    }
  })

  it("read a location's stored history by id with the bearer", async () => {
    const base = 'GET /v1/locations/7'
    routes[`${base}/weather-days`] = ({ query }) => {
      expect(query.get('from')).toBe('2026-12-01')
      expect(query.get('to')).toBe('2026-12-14')
      return {
        location_id: 7,
        timezone: 'America/Chicago',
        timezone_known: true,
        rules: { rain_in: 0.1 },
        rules_default: true,
        coverage_threshold: 0.75,
        note: 'nothing',
        data: null,
      }
    }
    routes[`${base}/alerts/history`] = ({ query }) => {
      expect(query.get('cursor')).toBe('c1')
      return {
        data: [
          {
            id: 'a',
            source: 'nws',
            event: 'Flood Watch',
            severity: 'Severe',
            first_seen_at: T,
            last_seen_at: T,
          },
        ],
        next_cursor: 'c2',
      }
    }
    routes[base] = () => v1err(404, 'not_found', 'location not found')
    const days = await api.fetchSiteWeatherDays(7, 'tok', {
      from: '2026-12-01',
      to: '2026-12-14',
    })
    expect(days).toMatchObject({
      data: [],
      note: 'nothing',
      rules: { rain_in: 0.1 },
    })
    expect(await api.fetchSiteAlertHistory(7, 'tok', { cursor: 'c1' })).toEqual(
      {
        data: [
          {
            id: 'a',
            source: 'nws',
            event: 'Flood Watch',
            severity: 'Severe',
            headline: '',
            onset: null,
            ends: null,
            first_seen_at: T,
            last_seen_at: T,
          },
        ],
        next_cursor: 'c2',
        note: null,
      },
    )
    expect(await api.fetchSiteLocation(7, 'tok')).toBeNull()
    for (const c of calls) {
      expect(c.headers.get('authorization')).toBe('Bearer tok')
      expect(c.path).not.toMatch(/catalogue|_site/)
    }
    // A failure is an error, never an empty record.
    routes[`${base}/weather-days`] = () => v1err(403, 'forbidden', 'frozen')
    await expect(api.fetchSiteWeatherDays(7, 'tok')).rejects.toThrow('frozen')
  })

  it("read and set an account's weather-day rules", async () => {
    const path = '/v1/accounts/3/weather-day-rules'
    const answer = {
      rules: { gust_mph: 45 },
      is_default: false,
      defaults: { rain_in: 0.1, gust_mph: 30 },
    }
    routes[`GET ${path}`] = () => answer
    routes[`PUT ${path}`] = ({ body }) => {
      expect(body).toEqual({ rules: { gust_mph: 45 } })
      return answer
    }
    expect(await api.fetchWeatherDayRules(3, 'tok')).toEqual(answer)
    expect(await api.setWeatherDayRules(3, { gust_mph: 45 }, 'tok')).toEqual(
      answer,
    )
    // null goes back to the defaults, and is sent as null, not left out.
    routes[`PUT ${path}`] = ({ body }) => {
      expect(body).toEqual({ rules: null })
      return { ...answer, is_default: true }
    }
    expect(await api.setWeatherDayRules(3, null, 'tok')).toMatchObject({
      is_default: true,
    })
    routes[`PUT ${path}`] = () =>
      v1err(
        403,
        'forbidden',
        'only an admin of this account can change its weather-day rules',
      )
    await expect(
      api.setWeatherDayRules(3, { gust_mph: 45 }, 'tok'),
    ).rejects.toThrow('only an admin')
  })

  it("keep a member's lightning outcomes apart", async () => {
    const path = 'GET /v1/locations/7/lightning'
    routes[path] = () => v1err(404, 'not_found', 'location not found')
    expect(await api.fetchSiteLightning(7, 'tok')).toBeNull()
    routes[path] = () => v1err(403, 'forbidden', 'frozen')
    expect(await api.fetchSiteLightning(7, 'tok')).toBeNull()
    routes[path] = () => v1err(503, 'unavailable', 'stale')
    expect(await api.fetchSiteLightning(7, 'tok')).toBe('unavailable')
    routes[path] = () => v1err(429, 'rate_limited', 'slow down')
    expect(await api.fetchSiteLightning(7, 'tok')).toBe('unavailable')
    // A stale strikes feed is an error, never an empty list.
    routes['GET /v1/locations/7/lightning/strikes'] = () =>
      v1err(503, 'unavailable', 'stale')
    await expect(api.fetchSiteLightningStrikes(7, 'tok')).rejects.toThrow()
  })

  it('fall back to no panel and no alerts for a member', async () => {
    routes['GET /v1/locations/7/weather'] = () => v1err(404, 'not_found', 'x')
    routes['GET /v1/locations/7/conditions'] = () =>
      v1err(403, 'forbidden', 'x')
    routes['GET /v1/locations/7/alerts'] = () => v1err(404, 'not_found', 'x')
    expect(await api.fetchSiteWeather(7, 'tok')).toBeNull()
    expect(await api.fetchSiteConditions(7, 'tok')).toBeNull()
    expect(await api.fetchSiteAlerts(7, 'tok')).toEqual([])
  })

  it("read an account's stored site conditions in one call", async () => {
    routes['GET /v1/accounts/1/site-conditions'] = () => ({
      data: [
        {
          location_id: 7,
          name: 'Pier',
          service: 'on',
          has_coordinates: true,
          reading: {
            source: 'open-meteo',
            kind: 'model',
            observed_at: T,
            temp_f: 68.4,
          },
          alerts_in_force: 0,
        },
        {
          location_id: 71,
          name: 'Dock',
          service: 'on',
          has_coordinates: false,
        },
      ],
    })
    const lines = await api.fetchAccountSiteConditions(1, 'tok')
    expect(calls).toHaveLength(1)
    expect(calls[0].headers.get('authorization')).toBe('Bearer tok')
    expect(lines[0]).toMatchObject({
      location_id: 7,
      reading: { temp_f: 68.4, distance_mi: null },
      lightning: null,
      alerts_in_force: 0,
    })
    expect(lines[1]).toMatchObject({ reading: null, alerts_in_force: null })
    routes['GET /v1/accounts/1/site-conditions'] = () =>
      v1err(404, 'not_found', 'account not found')
    await expect(api.fetchAccountSiteConditions(1, 'tok')).rejects.toThrow()
  })

  it('treat 200 {} as no ad, and any failure too', async () => {
    routes['GET /v1/catalogue/ads/next'] = () => ({})
    expect(await api.fetchNextAd(42)).toBeNull()
    expect(calls[0].search).toBe('?camera_id=42')
    routes['GET /v1/catalogue/ads/next'] = () => ({
      ad: {
        id: 4,
        name: 'A',
        type: 'preroll_video',
        video_url: 'https://c/a.mp4',
      },
    })
    expect(await api.fetchNextAd(42)).toMatchObject({ ad_id: 4 })
    routes['GET /v1/catalogue/ads/banner'] = () => v1err(500, 'internal', 'x')
    expect(
      await api.fetchBannerAd({ placement: 'left', sublocationId: 7 }),
    ).toBeNull()
    expect(calls[2].search).toBe('?placement=left&location_id=7')
  })

  it('record an impression and submit a form through the catalogue', async () => {
    routes['POST /v1/catalogue/ads/4/impression'] = () =>
      new Response(null, { status: 204 })
    api.recordAdImpression(4, 42)
    await vi.waitFor(() => expect(calls).toHaveLength(1))
    expect(calls[0].search).toBe('?camera_id=42')
    routes['POST /v1/catalogue/submissions'] = () => json({ ok: true }, 201)
    expect(
      await api.submitContact({
        name: 'n',
        email: 'e@x.y',
        message: 'm',
        kind: 'contact',
      }),
    ).toEqual({ ok: true })
    routes['POST /v1/catalogue/submissions'] = () =>
      v1err(429, 'rate_limited', 'too many submissions, try again shortly')
    await expect(
      api.submitContact({
        name: 'n',
        email: 'e@x.y',
        message: 'm',
        kind: 'contact',
      }),
    ).rejects.toThrow('too many submissions, try again shortly')
  })

  it('keep the ad click redirect on its unversioned address', () => {
    expect(api.adClickUrl(4, 42)).toBe('/api/ads/4/click?video_id=42')
  })
})

describe('the dashboard', () => {
  it('reads who the caller is and one list per account', async () => {
    routes['GET /v1/credential'] = () => ({
      kind: 'session',
      admin: false,
      user_id: 'user_1',
    })
    routes['GET /v1/accounts'] = () => ({
      data: [account(5, { personal: true }), account(6, { role: 'viewer' })],
    })
    routes['GET /v1/accounts/5/cameras'] = () => ({ data: [camera(1)] })
    routes['GET /v1/accounts/6/cameras'] = () => ({
      data: [camera(2, { account_id: 6, visibility: 'private' })],
    })
    routes['GET /v1/accounts/5/locations'] = () => ({ data: [location(7)] })
    routes['GET /v1/accounts/6/locations'] = () => ({ data: null })

    const me = await api.fetchMe('tok')
    expect(me).toMatchObject({
      user_id: 'user_1',
      is_admin: false,
      personal_account_id: 5,
      limits: { max_cameras: 10, per_day: 5 },
    })
    expect(me.accounts.map((a) => [a.account_id, a.role])).toEqual([
      [5, 'admin'],
      [6, 'viewer'],
    ])
    const before = calls.length
    const videos = await api.fetchMyVideos('tok', me.accounts)
    const locations = await api.fetchMySublocations('tok', me.accounts)
    // With the accounts in hand, /accounts is not asked for again.
    expect(calls.slice(before).map((c) => c.path)).toEqual([
      '/v1/accounts/5/cameras',
      '/v1/accounts/6/cameras',
      '/v1/accounts/5/locations',
      '/v1/accounts/6/locations',
    ])
    expect(videos.map((v) => [v.video_id, v.account_id, v.src])).toEqual([
      [1, 5, '/api/hls/1/index.m3u8'],
      [2, 6, '/api/hls/2/index.m3u8'],
    ])
    expect(locations).toHaveLength(1)
    for (const c of calls)
      expect(c.headers.get('authorization')).toBe('Bearer tok')
  })

  it('has no limits or personal account for someone new', async () => {
    routes['GET /v1/credential'] = () => ({
      kind: 'session',
      admin: true,
      user_id: 'u',
    })
    routes['GET /v1/accounts'] = () => ({ data: [] })
    expect(await api.fetchMe('tok')).toEqual({
      user_id: 'u',
      is_admin: true,
      limits: null,
      personal_account_id: null,
      accounts: [],
    })
  })

  it("files a first location under the caller's own account", async () => {
    routes['POST /v1/accounts/personal'] = () => account(9, { personal: true })
    routes['POST /v1/accounts/9/locations'] = ({ body }) =>
      json(
        location(11, { name: body.name, account_id: 9, status: 'pending' }),
        201,
      )
    const made = await api.createMySublocation(
      { name: 'Dock', state_id: 3, lat: null, lng: null },
      'tok',
    )
    expect(made).toMatchObject({
      sublocation_id: 11,
      account_id: 9,
      status: 'pending',
    })
    expect(calls[1].body).toEqual({
      name: 'Dock',
      description: '',
      state_id: 3,
      address: '',
    })

    routes['POST /v1/accounts/5/locations'] = () => json(location(12), 201)
    await api.createMySublocation(
      { account_id: 5, name: 'Pier', state_id: 3 },
      'tok',
    )
    expect(calls.map((c) => c.path)).toEqual([
      '/v1/accounts/personal',
      '/v1/accounts/9/locations',
      '/v1/accounts/5/locations',
    ])
  })

  it('edits a location with a PATCH that can clear', async () => {
    routes['PATCH /v1/locations/7'] = () => location(7)
    await api.updateMySublocation(
      7,
      { name: 'Yard', state_id: 3, lat: 30, lng: -93, host_name: 'H' },
      'tok',
    )
    expect(calls[0].body).toEqual({
      name: 'Yard',
      description: '',
      state_id: 3,
      address: '',
      coordinates: { lat: 30, lng: -93 },
      host: { name: 'H' },
    })
  })

  it("gives the API's reason when a location cannot be deleted", async () => {
    const reason =
      'this location still has 2 camera(s); delete them or move them to another location first'
    routes['DELETE /v1/staff/locations/7'] = () =>
      v1err(409, 'conflict', reason)
    const err = await api.deleteSublocation(7, 'tok').catch((e: unknown) => e)
    expect(err).toMatchObject({ status: 409, code: 'conflict' })
    expect(errorText(err, 'Failed to delete sublocation.')).toBe(reason)
    expect(errorText(null, 'Failed to delete sublocation.')).toBe(
      'Failed to delete sublocation.',
    )
  })

  it('adds, edits, pauses and deletes a camera', async () => {
    routes['POST /v1/accounts/5/cameras'] = () =>
      json(camera(3, { status: 'pending' }), 201)
    routes['PATCH /v1/cameras/3'] = () => camera(3)
    routes['POST /v1/cameras/3/pause'] = () => camera(3, { status: 'paused' })
    routes['POST /v1/cameras/3/resume'] = () =>
      v1err(409, 'conflict', 'only a paused camera can be resumed')
    routes['DELETE /v1/cameras/3'] = () => new Response(null, { status: 204 })

    await api.createMyVideo(
      5,
      { title: 'Gate', rtsp_url: 'rtsp://cam/1', sublocation_id: 7 },
      'tok',
    )
    expect(calls[0].body).toEqual({
      name: 'Gate',
      rtsp_url: 'rtsp://cam/1',
      location_id: 7,
      about: '',
    })
    await api.updateMyVideo(3, { title: 'Gate 2' }, 'tok')
    expect(calls[1].body).toEqual({ name: 'Gate 2', about: '' })
    expect((await api.pauseMyVideo(3, 'tok')).status).toBe('paused')
    await expect(api.resumeMyVideo(3, 'tok')).rejects.toThrow(
      'only a paused camera can be resumed',
    )
    await expect(api.deleteMyVideo(3, 'tok')).resolves.toBeUndefined()
  })

  it('shows the limit message when adding a camera is refused', async () => {
    routes['POST /v1/accounts/5/cameras'] = () =>
      v1err(429, 'rate_limited', 'this account already has 10 cameras')
    await expect(
      api.createMyVideo(
        5,
        { title: 't', rtsp_url: 'rtsp://x', sublocation_id: 7 },
        'tok',
      ),
    ).rejects.toThrow('this account already has 10 cameras')
  })
})

describe('the camera page and Overwatch', () => {
  it('finds one camera, or null when the caller may not see it', async () => {
    routes['GET /v1/cameras/42'] = () => camera(42, { visibility: 'private' })
    expect(await api.fetchMyVideo(42, 'tok')).toMatchObject({
      video_id: 42,
      visibility: 'private',
      src: '/api/hls/42/index.m3u8',
    })
    routes['GET /v1/cameras/42'] = () =>
      v1err(404, 'not_found', 'camera 42 not found')
    expect(await api.fetchMyVideo(42, 'tok')).toBeNull()
    routes['GET /v1/cameras/42'] = () => v1err(500, 'internal', 'boom')
    await expect(api.fetchMyVideo(42, 'tok')).rejects.toBeInstanceOf(ApiV1Error)
  })

  it("reads one account's statuses, every page", async () => {
    routes['GET /v1/accounts/5/cameras/status'] = ({ query }) =>
      query.get('cursor')
        ? { data: [{ camera_id: 2, state: 'offline' }] }
        : { data: [{ camera_id: 1, state: 'live' }], next_cursor: 'n' }
    expect(await api.fetchMyVideoStatuses(5, 'tok')).toEqual([
      { video_id: 1, state: 'live' },
      { video_id: 2, state: 'offline' },
    ])
  })

  it('reads the member archive, falling back to empty', async () => {
    routes['GET /v1/cameras/42/frames/days'] = () => ({
      timezone: 'America/Chicago',
      data: ['2026-12-01'],
    })
    routes['GET /v1/cameras/42/frames'] = () => ({
      day: '2026-12-01',
      timezone: 'America/Chicago',
      data: [
        {
          taken_at: T,
          local_time: '04:00',
          url: '/api/v1/cameras/42/frames/2026-12-01/0400.jpg',
        },
      ],
    })
    expect(await api.fetchPrivateFrameDays(42, 'tok')).toEqual(['2026-12-01'])
    expect(await api.fetchPrivateFrames(42, '2026-12-01', 'tok')).toEqual({
      day: '2026-12-01',
      frames: [
        { time: '04:00', url: '/api/v1/cameras/42/frames/2026-12-01/0400.jpg' },
      ],
    })
    routes['GET /v1/cameras/42/frames'] = () => v1err(404, 'not_found', 'x')
    expect(await api.fetchPrivateFrames(42, '2026-12-01', 'tok')).toEqual({
      day: '2026-12-01',
      frames: [],
    })
  })

  it('asks for conditions only when told to', async () => {
    const asked: Array<string | null> = []
    routes['GET /v1/cameras/42/frames'] = ({ query }) => {
      asked.push(query.get('include'))
      return {
        day: '2026-12-01',
        timezone: 'America/Chicago',
        data: [
          {
            taken_at: T,
            local_time: '04:00',
            url: '/u',
            ...(query.get('include') === 'conditions'
              ? {
                  conditions: null,
                  conditions_note: 'location has no coordinates',
                }
              : {}),
          },
        ],
      }
    }
    const plain = await api.fetchPrivateFrames(42, '2026-12-01', 'tok')
    expect(Object.keys(plain.frames[0])).toEqual(['time', 'url'])
    const withConditions = await api.fetchPrivateFrames(
      42,
      '2026-12-01',
      'tok',
      true,
    )
    expect(withConditions.frames[0]).toEqual({
      time: '04:00',
      url: '/u',
      conditions: null,
      conditions_note: 'location has no coordinates',
    })
    expect(asked).toEqual([null, 'conditions'])
  })

  it('keeps private stills on their media address', () => {
    expect(api.privateVideoPath(42, 'snapshot.jpg?w=320')).toBe(
      '/api/private/videos/42/snapshot.jpg?w=320',
    )
  })
})

describe('members and invites', () => {
  const member = {
    user_id: 'user_2',
    role: 'viewer',
    all_cameras: false,
    camera_ids: [1],
    created_at: T,
    updated_at: T,
  }

  it('lists, changes and removes members with v1 names', async () => {
    routes['GET /v1/accounts/5/members'] = () => ({ data: [member] })
    routes['PUT /v1/accounts/5/members/user%7C2'] = () => member
    routes['DELETE /v1/accounts/5/members/user_2'] = () =>
      v1err(409, 'conflict', 'an account must keep at least one admin')
    expect(await api.fetchAccountMembers(5, 'tok')).toMatchObject([
      { account_id: 5, user_id: 'user_2', video_ids: [1] },
    ])
    await api.updateAccountMember(
      5,
      'user|2',
      { role: 'viewer', all_cameras: false, video_ids: [1, 2] },
      'tok',
    )
    expect(calls[1].body).toEqual({
      role: 'viewer',
      all_cameras: false,
      camera_ids: [1, 2],
    })
    await expect(api.removeAccountMember(5, 'user_2', 'tok')).rejects.toThrow(
      'an account must keep at least one admin',
    )
  })

  it('makes an invite and accepts one, the token in the body', async () => {
    routes['POST /v1/accounts/5/invites'] = () =>
      json(
        {
          id: 8,
          token: 'secret',
          role: 'viewer',
          all_cameras: true,
          camera_ids: null,
          expires_at: T,
        },
        201,
      )
    expect(
      await api.createAccountInvite(
        5,
        { role: 'viewer', all_cameras: true, video_ids: [] },
        'tok',
      ),
    ).toMatchObject({
      invite_id: 8,
      account_id: 5,
      token: 'secret',
      video_ids: [],
    })

    routes['POST /v1/invites/accept'] = () => ({ ...member, account_id: 5 })
    expect(await api.acceptInvite('secret', 'tok')).toMatchObject({
      account_id: 5,
      user_id: 'user_2',
    })
    expect(calls[1].body).toEqual({ token: 'secret' })
    expect(calls[1].search).toBe('')

    routes['POST /v1/invites/accept'] = () =>
      v1err(410, 'gone', 'this invitation has expired')
    const err = await api.acceptInvite('secret', 'tok').catch((e) => e)
    expect(err).toBeInstanceOf(api.InviteError)
    expect(err.status).toBe(410)
    expect(err.message).toBe('this invitation has expired')
  })
})

describe('the staff console', () => {
  const staffCamera = (id: number, extra: object = {}) =>
    camera(id, {
      source: `https://s/memfs/${id}.m3u8`,
      stream_id: `s${id}`,
      camera_visibility: 'public',
      owner_id: 'user_1',
      ...extra,
    })
  const staffLocation = (id: number, extra: object = {}) =>
    location(id, {
      about: '',
      branding: {},
      noaa_station_id: '',
      usgs_site_id: '',
      ...extra,
    })

  it('walks the staff lists by cursor', async () => {
    routes['GET /v1/staff/cameras'] = ({ query }) =>
      query.get('cursor')
        ? { data: [staffCamera(2, { location_visibility: 'private' })] }
        : { data: [staffCamera(1)], next_cursor: 'n' }
    const rows = await api.fetchAllVideosAdmin('tok')
    expect(
      rows.map((r) => [r.video_id, r.src, r.sublocation_visibility]),
    ).toEqual([
      [1, 'https://s/memfs/1.m3u8', ''],
      [2, 'https://s/memfs/2.m3u8', 'private'],
    ])
    routes['GET /v1/staff/locations'] = () => ({ data: [staffLocation(7)] })
    expect((await api.fetchAllSublocationsAdmin('tok'))[0]).toMatchObject({
      sublocation_id: 7,
      status: 'approved',
      visibility: 'public',
    })
    routes['GET /v1/staff/states'] = () => ({
      data: [
        {
          ...ref,
          description: '',
          about: '',
          upcoming: false,
          camera_count: 2,
          location_count: 1,
          branding: {},
          created_at: T,
          updated_at: T,
        },
      ],
    })
    expect((await api.fetchStatesAdmin('tok'))[0]).toMatchObject({
      state_id: 3,
      video_count: 2,
    })
  })

  it('edits a camera with PATCH and deletes a state by id', async () => {
    routes['PATCH /v1/staff/cameras/1'] = () => staffCamera(1)
    await api.updateVideo(
      1,
      {
        title: 'Cam',
        src: 'https://s/memfs/1.m3u8',
        type: 'application/x-mpegURL',
        state_id: 3,
        sublocation_id: 7,
        status: 'inactive',
      },
      'tok',
    )
    expect(calls[0].body).toEqual({
      name: 'Cam',
      source: 'https://s/memfs/1.m3u8',
      type: 'application/x-mpegURL',
      state_id: 3,
      location_id: 7,
      status: 'inactive',
      about: '',
    })
    routes['DELETE /v1/staff/states/3'] = () =>
      new Response(null, { status: 204 })
    await api.deleteState(3, 'tok')
    routes['POST /v1/staff/states'] = () =>
      v1err(422, 'validation_failed', 'validation failed')
    await expect(api.createState({ name: '' }, 'tok')).rejects.toThrow(
      'validation failed',
    )
    expect(calls[2].body).toEqual({
      name: '',
      description: '',
      about: '',
      upcoming: false,
      branding: { hero_kind: 'video' },
    })
  })

  it('sets visibility, dewarp and the owning account', async () => {
    for (const p of [
      'PUT /v1/cameras/1/visibility',
      'PUT /v1/locations/7/visibility',
      'PUT /v1/cameras/1/projection',
      'PUT /v1/cameras/1/account',
      'PUT /v1/locations/7/account',
    ])
      routes[p] = () => ({})
    await api.setVideoVisibility(1, 'private', 'tok')
    await api.setSublocationVisibility(7, 'public', 'tok')
    await api.setVideoProjection(1, null, 'tok')
    await api.moveVideoToAccount(1, 5, 'tok')
    await api.moveSublocationToAccount(7, 5, 'tok')
    expect(calls.map((c) => c.body)).toEqual([
      { visibility: 'private' },
      { visibility: 'public' },
      { projection: null },
      { account_id: 5 },
      { account_id: 5 },
    ])
    routes['PUT /v1/cameras/1/projection'] = () =>
      json(
        {
          error: {
            code: 'validation_failed',
            message: 'validation failed',
            fields: [
              { field: 'body.projection', message: 'tilt out of range' },
            ],
          },
        },
        422,
      )
    await expect(
      api.setVideoProjection(
        1,
        { profile: 'axis-p3807-pve', tilt: 999 },
        'tok',
      ),
    ).rejects.toThrow('projection: tilt out of range')
  })

  it('reads the review queue and decides', async () => {
    routes['GET /v1/review-queue'] = () => ({
      locations: [staffLocation(7, { status: 'pending', owner_id: 'user_1' })],
      cameras: [
        staffCamera(1, { status: 'pending', location_status: 'pending' }),
      ],
    })
    const queue = await api.fetchReviewQueue('tok')
    expect(queue.sublocations[0]).toMatchObject({
      sublocation_id: 7,
      owner_id: 'user_1',
    })
    expect(queue.videos[0]).toMatchObject({
      video_id: 1,
      owner_id: 'user_1',
      src: 'https://s/memfs/1.m3u8',
      sublocation_status: 'pending',
    })
    routes['POST /v1/cameras/1/reject'] = () =>
      staffCamera(1, { status: 'rejected' })
    expect((await api.rejectVideo(1, 'too dark', 'tok')).status).toBe(
      'rejected',
    )
    expect(calls[1].body).toEqual({ note: 'too dark' })
    routes['POST /v1/locations/7/approve'] = () =>
      v1err(409, 'conflict', 'only a pending location can be approved')
    await expect(api.approveSublocation(7, 'tok')).rejects.toThrow(
      'only a pending location can be approved',
    )
  })

  it('manages accounts; a refused delete shows why', async () => {
    const row = {
      id: 5,
      name: 'Acme',
      personal: false,
      api_access: false,
      member_count: 1,
      location_count: 2,
      camera_count: 3,
      created_by: 'u',
      created_at: T,
      updated_at: T,
    }
    routes['GET /v1/staff/accounts'] = () => ({ data: [row] })
    expect((await api.fetchAllAccounts('tok'))[0]).toMatchObject({
      account_id: 5,
      sublocation_count: 2,
      video_count: 3,
    })
    routes['PATCH /v1/staff/accounts/5'] = () => ({ ...row, name: 'Acme 2' })
    expect((await api.renameAccount(5, 'Acme 2', 'tok')).name).toBe('Acme 2')
    routes['DELETE /v1/staff/accounts/5'] = () =>
      v1err(409, 'conflict', 'the account still owns 2 locations and 3 cameras')
    await expect(api.deleteAccount(5, 'tok')).rejects.toThrow(
      'the account still owns 2 locations and 3 cameras',
    )
  })

  it('reads users by cursor; 503 unavailable means not configured', async () => {
    routes['GET /v1/staff/users'] = () => ({
      data: [{ id: 'u', name: 'N', email: 'n@x.y', roles: ['admin'] }],
      next_cursor: 'p2',
      total: 41,
    })
    expect(await api.fetchAdminUsers(20, undefined, 'tok')).toEqual({
      total: 41,
      next_cursor: 'p2',
      users: [
        {
          id: 'u',
          name: 'N',
          primary_email: 'n@x.y',
          created_at: '',
          last_sign_in_at: null,
          roles: ['admin'],
        },
      ],
    })
    await api.fetchAdminUsers(20, 'p2', 'tok')
    expect(calls[1].search).toBe('?limit=20&cursor=p2')

    const down = () =>
      v1err(503, 'unavailable', 'the sign-in provider connection is not set up')
    routes['GET /v1/staff/users'] = down
    routes['GET /v1/staff/users/stats'] = down
    routes['GET /v1/staff/roles'] = down
    expect(await api.fetchAdminUsers(20, undefined, 'tok')).toBeNull()
    expect(await api.fetchAdminUserStats('tok')).toBeNull()
    expect(await api.fetchAdminRoles('tok')).toBeNull()

    routes['GET /v1/staff/users'] = () =>
      v1err(502, 'upstream_failed', 'the sign-in provider did not answer')
    await expect(api.fetchAdminUsers(20, undefined, 'tok')).rejects.toThrow(
      'the sign-in provider did not answer',
    )
    routes['GET /v1/staff/roles'] = () => v1err(403, 'forbidden', 'staff only')
    await expect(api.fetchAdminRoles('tok')).rejects.toThrow('staff only')
  })

  it('writes content with v1 names', async () => {
    routes['POST /v1/staff/posts'] = ({ body }) =>
      json(
        {
          id: 1,
          ...body,
          slug: 's',
          created_by: 'u',
          created_at: T,
          updated_at: T,
        },
        201,
      )
    await api.createPost(
      {
        title: 'T',
        body_md: '',
        excerpt: '',
        cover_url: '',
        status: 'draft',
        state_id: null,
        sublocation_id: null,
        video_id: 42,
      },
      'tok',
    )
    expect(calls[0].body).toEqual({
      title: 'T',
      body_md: '',
      excerpt: '',
      cover_url: '',
      status: 'draft',
      camera_id: 42,
    })
    routes['PATCH /v1/staff/audio-stations/2'] = ({ body }) => ({
      id: 2,
      ...body,
      created_at: T,
      updated_at: T,
    })
    await api.updateAudioStation(
      2,
      {
        name: 'KXYZ',
        stream_url: 'https://r/x',
        enabled: true,
        sort_order: 0,
        state_id: null,
        sublocation_id: 7,
      },
      'tok',
    )
    expect(calls[1].body).toMatchObject({ state_id: null, location_id: 7 })
    routes['GET /v1/staff/submissions'] = () => ({ data: [] })
    await api.fetchSubmissions('tok', ['construction', 'camera'])
    expect(calls[2].search).toBe('?kind=construction%2Ccamera')
    routes['POST /v1/staff/streams'] = ({ body }) =>
      json(
        {
          id: 'abc',
          name: body.name,
          hls_url: 'https://s/memfs/abc.m3u8',
          status: 'running',
          runtime_seconds: 0,
        },
        201,
      )
    expect(
      await api.createStream({ name: 'gate', rtspUrl: 'rtsp://cam/1' }, 'tok'),
    ).toMatchObject({ streamId: 'abc', hlsUrl: 'https://s/memfs/abc.m3u8' })
    expect(calls[3].body).toEqual({ name: 'gate', rtsp_url: 'rtsp://cam/1' })
  })
})
