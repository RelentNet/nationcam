import { describe, expect, it } from 'vitest'
import {
  DEFAULT_ANALYTICS_URL,
  DEFAULT_COMMAND_URL,
  DEFAULT_ERRORS_URL,
  adDisplayDomain,
  adFilterCounts,
  adIsRunning,
  adState,
  attentionItems,
  authentikAdminUrl,
  cameraFilterCounts,
  cameraPublicPath,
  cameraThumbUrls,
  fleetSnapshot,
  formatUptime,
  matchesAdFilter,
  matchesCameraFilter,
  resolveOpsLinks,
  sortStreamsByHealth,
  usesLogtoFallback,
} from './adminOps'
import { resolveAuthConfig } from './authConfig'

const AUTHENTIK = 'https://id.nationcam.com/application/o/nationcam/'

describe('authentikAdminUrl', () => {
  it('takes the issuer origin for Authentik issuers', () => {
    expect(authentikAdminUrl(AUTHENTIK)).toBe(
      'https://id.nationcam.com/if/admin/',
    )
    expect(
      authentikAdminUrl('https://sso.example.com:8443/application/o/nc/'),
    ).toBe('https://sso.example.com:8443/if/admin/')
  })

  it('is null for empty, invalid, non-http or non-Authentik issuers', () => {
    expect(authentikAdminUrl('')).toBeNull()
    expect(authentikAdminUrl(null)).toBeNull()
    expect(authentikAdminUrl(undefined)).toBeNull()
    expect(authentikAdminUrl('not a url')).toBeNull()
    expect(authentikAdminUrl('javascript:alert(1)')).toBeNull()
    expect(
      authentikAdminUrl('https:id.nationcam.com/application/o/nc/'),
    ).toBeNull()
    expect(authentikAdminUrl('https://accounts.google.com')).toBeNull()
  })
})

describe('resolveOpsLinks', () => {
  it('links Authentik when the build signs in through it', () => {
    const config = resolveAuthConfig({ VITE_AUTH_AUTHORITY: AUTHENTIK })
    expect(usesLogtoFallback(config)).toBe(false)
    expect(resolveOpsLinks(config, {})).toEqual({
      identityAdmin: 'https://id.nationcam.com/if/admin/',
      command: DEFAULT_COMMAND_URL,
      errors: DEFAULT_ERRORS_URL,
      analytics: DEFAULT_ANALYTICS_URL,
    })
  })

  it('has no identity link on the Logto fallback', () => {
    const config = resolveAuthConfig({
      VITE_LOGTO_ENDPOINT: 'https://auth.nationcam.com',
    })
    expect(usesLogtoFallback(config)).toBe(true)
    expect(resolveOpsLinks(config, {}).identityAdmin).toBeNull()
  })

  it('omits identityAdmin for unparseable or non-Authentik authorities', () => {
    const bad = resolveAuthConfig({ VITE_AUTH_AUTHORITY: 'nope' })
    expect(resolveOpsLinks(bad, {}).identityAdmin).toBeNull()
    const google = resolveAuthConfig({
      VITE_AUTH_AUTHORITY: 'https://accounts.google.com',
    })
    expect(resolveOpsLinks(google, {}).identityAdmin).toBeNull()
  })

  it('uses env overrides only when they are valid http(s):// URLs', () => {
    const config = resolveAuthConfig({ VITE_AUTH_AUTHORITY: AUTHENTIK })
    expect(
      resolveOpsLinks(config, {
        VITE_COMMAND_URL: ' https://cmd.example.com ',
        VITE_ERRORS_URL: 'https://glitch.example.com/org/1/',
      }),
    ).toMatchObject({
      command: 'https://cmd.example.com/',
      errors: 'https://glitch.example.com/org/1/',
    })
    expect(
      resolveOpsLinks(config, {
        VITE_COMMAND_URL: 'https:cmd.example.com',
        VITE_ERRORS_URL: 'x',
      }),
    ).toMatchObject({
      command: DEFAULT_COMMAND_URL,
      errors: DEFAULT_ERRORS_URL,
    })
  })
})

describe('fleetSnapshot', () => {
  const now = Date.parse('2026-12-14T12:00:00Z')

  it('counts cameras, streams and running ads', () => {
    const snap = fleetSnapshot(
      [
        { status: 'active' },
        { status: 'active' },
        { status: 'paused' },
        { status: 'inactive' },
        { status: 'pending' },
        { status: 'rejected' },
      ],
      [{ status: 'running' }, { status: 'failed' }],
      [
        { enabled: true, starts_at: null, ends_at: null },
        { enabled: false, starts_at: null, ends_at: null },
      ],
      now,
    )
    expect(snap).toEqual({
      camerasActive: 2,
      camerasDown: 2,
      camerasPending: 1,
      streamsRunning: 1,
      streamsTotal: 2,
      adsRunning: 1,
    })
  })

  it('respects an ad window', () => {
    const ad = (starts_at: string | null, ends_at: string | null) => ({
      enabled: true,
      starts_at,
      ends_at,
    })
    expect(adIsRunning(ad('2026-12-15T00:00:00Z', null), now)).toBe(false)
    expect(adIsRunning(ad(null, '2026-12-14T12:00:00Z'), now)).toBe(false)
    expect(
      adIsRunning(ad('2026-12-01T00:00:00Z', '2026-12-31T00:00:00Z'), now),
    ).toBe(true)
  })
})

describe('camera filters', () => {
  const cams = [
    {
      status: 'active',
      visibility: 'public',
      sublocation_visibility: 'public',
    },
    {
      status: 'active',
      visibility: 'private',
      sublocation_visibility: 'public',
    },
    // Public by its own switch, hidden by its location.
    {
      status: 'paused',
      visibility: 'public',
      sublocation_visibility: 'private',
    },
    { status: 'pending', visibility: 'public', sublocation_visibility: '' },
    { status: 'inactive' },
    { status: 'rejected', visibility: 'public' },
  ] as const

  it('counts every pill from one list', () => {
    expect(cameraFilterCounts([...cams])).toEqual({
      all: 6,
      public: 4,
      private: 2,
      pending: 1,
      off: 2,
    })
  })

  it('treats a camera in a private location as private', () => {
    expect(matchesCameraFilter(cams[2], 'private')).toBe(true)
    expect(matchesCameraFilter(cams[2], 'public')).toBe(false)
  })

  it('keeps rejected cameras out of Paused / Off, like the Ops count', () => {
    expect(matchesCameraFilter(cams[5], 'off')).toBe(false)
    expect(cameraFilterCounts([...cams]).off).toBe(
      fleetSnapshot([...cams], [], [], 0).camerasDown,
    )
  })
})

describe('ad state and filters', () => {
  const NOW = Date.parse('2026-12-15T12:00:00Z')
  const base = { enabled: true, starts_at: null, ends_at: null }
  const ads = [
    { ...base, type: 'banner_html' },
    { ...base, type: 'preroll_video', enabled: false },
    { ...base, type: 'preroll_video', starts_at: '2027-01-01T00:00:00Z' },
    { ...base, type: 'banner_html', ends_at: '2026-12-01T00:00:00Z' },
  ] as const

  it('names where an ad is in its life', () => {
    expect(ads.map((a) => adState(a, NOW))).toEqual([
      'running',
      'paused',
      'scheduled',
      'ended',
    ])
    // Switched off wins over an expired window.
    expect(
      adState(
        { ...base, enabled: false, ends_at: '2020-01-01T00:00:00Z' },
        NOW,
      ),
    ).toBe('paused')
  })

  it('puts every ad in exactly one of Active and Paused', () => {
    const counts = adFilterCounts([...ads], NOW)
    expect(counts).toEqual({
      all: 4,
      active: 1,
      preroll: 2,
      banner: 2,
      paused: 3,
    })
    expect(counts.active + counts.paused).toBe(counts.all)
    expect(matchesAdFilter(ads[2], 'paused', NOW)).toBe(true)
  })

  // The API's two ad types, as the ads table's CHECK spells them.
  it('files each ad under Pre-roll or Banners by its API type', () => {
    const preroll = { ...base, type: 'preroll_video' } as const
    const banner = { ...base, type: 'banner_html' } as const
    expect(matchesAdFilter(preroll, 'preroll', NOW)).toBe(true)
    expect(matchesAdFilter(preroll, 'banner', NOW)).toBe(false)
    expect(matchesAdFilter(banner, 'banner', NOW)).toBe(true)
    expect(matchesAdFilter(banner, 'preroll', NOW)).toBe(false)
    const counts = adFilterCounts([preroll, preroll, preroll, banner], NOW)
    expect(counts.preroll).toBe(3)
    expect(counts.banner).toBe(1)
    expect(counts.preroll + counts.banner).toBe(counts.all)
  })
})

describe('adDisplayDomain', () => {
  it('shows the host without www', () => {
    expect(adDisplayDomain('https://www.relentnet.com/?utm_source=nc')).toBe(
      'relentnet.com',
    )
    expect(adDisplayDomain(' http://Shop.Example.com:8080/a ')).toBe(
      'shop.example.com',
    )
  })

  it('is null for anything that is not an http(s) address', () => {
    expect(adDisplayDomain('')).toBeNull()
    expect(adDisplayDomain(null)).toBeNull()
    expect(adDisplayDomain(undefined)).toBeNull()
    expect(adDisplayDomain('relentnet.com')).toBeNull()
    expect(adDisplayDomain('/contact')).toBeNull()
    expect(adDisplayDomain('javascript:alert(1)')).toBeNull()
    expect(adDisplayDomain('<html><head>')).toBeNull()
  })
})

describe('sortStreamsByHealth', () => {
  it('puts failed first, then stopped, then running, by name within', () => {
    const streams = [
      { name: 'Venice', status: 'running' },
      { name: 'Test NC', status: 'finished' },
      { name: 'All In Gym', status: 'running' },
      { name: 'One Accord', status: 'failed' },
      { name: 'Alpha', status: 'failed' },
    ]
    const sorted = sortStreamsByHealth(streams)
    expect(sorted.map((s) => s.name)).toEqual([
      'Alpha',
      'One Accord',
      'Test NC',
      'All In Gym',
      'Venice',
    ])
    // A copy: the console's own list is not reordered.
    expect(streams[0].name).toBe('Venice')
  })
})

describe('formatUptime', () => {
  it('reads as hours, minutes or seconds', () => {
    expect(formatUptime(0)).toBe('not started')
    expect(formatUptime(42)).toBe('42s uptime')
    expect(formatUptime(125)).toBe('2m uptime')
    expect(formatUptime(51240)).toBe('14h 14m uptime')
  })
})

describe('attentionItems', () => {
  const calm = {
    camerasActive: 55,
    camerasDown: 0,
    camerasPending: 0,
    streamsRunning: 6,
    streamsTotal: 6,
    adsRunning: 4,
  }

  it('is empty when nothing needs a person', () => {
    expect(attentionItems(calm, 0, 0)).toEqual([])
  })

  it('lists each problem with the section that fixes it, streams first', () => {
    const items = attentionItems(
      { ...calm, streamsRunning: 4, camerasDown: 1 },
      3,
      2,
    )
    expect(items.map((i) => i.tab)).toEqual([
      'streams',
      'review',
      'cameras',
      'submissions',
    ])
    expect(items.map((i) => i.text)).toEqual([
      '2 of 6 streams down',
      '3 waiting in the review queue',
      '1 camera paused or off',
      '2 open leads in the inbox',
    ])
  })
})

describe('camera thumbnail and public page', () => {
  const cam = {
    status: 'active',
    slug: 'east-span',
    state_slug: 'california',
    sublocation_slug: 'bay-bridge',
    visibility: 'public',
    sublocation_visibility: 'public',
    src: 'https://streamer.nationcam.com/memfs/abc-123.m3u8',
    still_src: '',
  } as const

  it('links a live public camera to its page and the API still', () => {
    expect(cameraPublicPath(cam)).toBe(
      '/locations/california/bay-bridge/east-span',
    )
    expect(cameraThumbUrls(cam)).toEqual([
      '/api/videos/california/bay-bridge/east-span/snapshot.jpg?w=320',
      'https://streamer.nationcam.com/memfs/abc-123.jpg',
    ])
  })

  it('gives a private camera no public page, only the still by its source', () => {
    const hidden = { ...cam, sublocation_visibility: 'private' } as const
    expect(cameraPublicPath(hidden)).toBeNull()
    expect(cameraThumbUrls(hidden)).toEqual([
      'https://streamer.nationcam.com/memfs/abc-123.jpg',
    ])
  })

  it("falls back to an outside stream's own still when it has no page", () => {
    expect(
      cameraThumbUrls({
        ...cam,
        sublocation_slug: '',
        src: 'https://dot.example.gov/live/1.m3u8',
        still_src: 'https://dot.example.gov/still/1.jpg',
      }),
    ).toEqual(['https://dot.example.gov/still/1.jpg'])
  })

  it('has nothing for a camera that is not live', () => {
    expect(cameraPublicPath({ ...cam, status: 'paused' })).toBeNull()
    expect(cameraThumbUrls({ ...cam, status: 'pending' })).toEqual([])
    expect(
      cameraThumbUrls({ ...cam, sublocation_slug: '', src: 'x.mp4' }),
    ).toEqual([])
  })
})
