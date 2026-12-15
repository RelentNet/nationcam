import { describe, expect, it } from 'vitest'
import type { State, Sublocation, Video } from '@/lib/types'
import type { WallCamera } from '@/lib/homeWall'
import {
  WALL_SIZE,
  flagshipTier,
  formatCoords,
  isFlakySource,
  isSponsorable,
  mapCamera,
  networkStat,
  pickMostWatched,
  pickWallCameras,
  promote,
  wallCamera,
  wallOffer,
} from '@/lib/homeWall'

const state = (id: number, slug: string) =>
  ({ state_id: id, slug, name: slug }) as State

const sub = (
  id: number,
  stateId: number,
  slug: string,
  host: { name?: string; url?: string } = {},
) =>
  ({
    sublocation_id: id,
    state_id: stateId,
    slug,
    name: slug,
    host_name: host.name ?? '',
    host_url: host.url ?? '',
  }) as Sublocation

/** A camera on our streaming server (it has a still) unless `over` says otherwise. */
const cam = (
  id: number,
  stateId: number,
  subId: number | null,
  over: Partial<Video> = {},
) =>
  ({
    video_id: id,
    title: `Camera ${id}`,
    slug: `camera-${id}`,
    src: `/api/hls/${id}/index.m3u8`,
    type: 'application/x-mpegURL',
    state_id: stateId,
    sublocation_id: subId,
    status: 'active',
    ...over,
  }) as Video

/** A state DOT road feed: somebody else's stream, with or without a still. */
const road = (id: number, stateId: number, subId: number, still = true) =>
  cam(id, stateId, subId, {
    src: `https://video.dot.example/${id}/playlist.m3u8`,
    poster_url: still ? `/api/hls/${id}/poster.jpg` : undefined,
  })

const states = [
  state(1, 'louisiana'),
  state(2, 'michigan'),
  state(3, 'california'),
  state(4, 'colorado'),
  state(5, 'nevada'),
  state(6, 'iowa'),
  state(7, 'hawaii'),
]
const subs = [
  sub(10, 1, 'venice-marina', {
    name: 'Venice Marina',
    url: 'https://venicemarina.com',
  }),
  sub(20, 2, 'all-in-pickleball-gym---byron-center'),
  sub(30, 3, 'donner-pass'),
  sub(40, 4, 'copper-mountain'),
  sub(50, 5, 'las-vegas-strip'),
  sub(60, 6, 'quad-cities'),
  sub(70, 7, 'honolulu'),
]

const venice1 = cam(6, 1, 10)
const venice2 = cam(7, 1, 10)
const venice3 = cam(9, 1, 10)
const pickleball = cam(12, 2, 20)
const donner = road(15, 3, 30)
const copper = road(24, 4, 40)
const vegas = road(20, 5, 50)
const iowa = road(58, 6, 60)
const honolulu = road(30, 7, 70, false)

// Most watched first, as `fetchVideos({ sort: 'views' })` returns them.
const ranked = [
  venice2,
  venice3,
  venice1,
  pickleball,
  donner,
  honolulu,
  copper,
  vegas,
  iowa,
]

const ids = (wall: Array<WallCamera>) => wall.map((c) => c.video.video_id)

describe('wallCamera', () => {
  it('resolves the state and location', () => {
    const c = wallCamera(venice1, states, subs)
    expect(c?.stateSlug).toBe('louisiana')
    expect(c?.sublocation.slug).toBe('venice-marina')
  })

  it('is null for a camera with no page of its own', () => {
    expect(wallCamera(cam(99, 1, null), states, subs)).toBeNull()
    expect(wallCamera(cam(99, 42, 10), states, subs)).toBeNull()
    expect(wallCamera(cam(99, 1, 4242), states, subs)).toBeNull()
  })
})

describe('pickWallCameras', () => {
  it('leads with the featured camera, then one camera per other state', () => {
    const wall = pickWallCameras(venice1, ranked, states, subs)
    expect(wall).toHaveLength(WALL_SIZE)
    // Venice leads; its two sister cameras wait while other states have one.
    expect(ids(wall)).toEqual([6, 12, 15, 24, 20, 58])
    expect(new Set(wall.map((c) => c.stateSlug)).size).toBe(WALL_SIZE)
  })

  it('never puts a camera on the wall twice', () => {
    const wall = pickWallCameras(venice1, [venice1, ...ranked], states, subs)
    expect(new Set(ids(wall)).size).toBe(wall.length)
  })

  it('fills with more cameras from the same states when states run out', () => {
    const few = [venice2, venice3, venice1, pickleball]
    expect(ids(pickWallCameras(venice1, few, states, subs))).toEqual([
      6, 12, 7, 9,
    ])
  })

  it('skips tiles with no still, no page, or not live', () => {
    const paused = cam(70, 3, 30, { status: 'paused' })
    const nowhere = cam(71, 3, null)
    const wall = pickWallCameras(
      venice1,
      [honolulu, paused, nowhere, donner],
      states,
      subs,
    )
    expect(ids(wall)).toEqual([6, 15])
  })

  it('plays a live camera with no still when nothing else can lead', () => {
    // The network count would say one live camera; the wall must show it.
    expect(ids(pickWallCameras(null, [honolulu], states, subs))).toEqual([30])
    const paused = cam(6, 1, 10, { status: 'paused' })
    const nowhere = cam(71, 3, null)
    expect(
      ids(pickWallCameras(paused, [paused, nowhere, honolulu], states, subs)),
    ).toEqual([30])
    // Only the main screen: a second still-less camera is not made a tile.
    const hilo = road(31, 7, 70, false)
    expect(ids(pickWallCameras(null, [honolulu, hilo], states, subs))).toEqual([
      30,
    ])
  })

  it('stays empty when no live camera has a page', () => {
    const paused = cam(6, 1, 10, { status: 'paused' })
    expect(
      pickWallCameras(null, [paused, cam(71, 3, null)], states, subs),
    ).toEqual([])
  })

  it('has no lead when the featured camera is missing, paused or pageless', () => {
    expect(ids(pickWallCameras(null, [donner], states, subs))).toEqual([15])
    const paused = cam(6, 1, 10, { status: 'paused' })
    expect(ids(pickWallCameras(paused, [donner], states, subs))).toEqual([15])
    expect(
      ids(pickWallCameras(cam(6, 1, null), [donner], states, subs)),
    ).toEqual([15])
  })

  it('keeps a live lead that has no still: the main screen plays the stream', () => {
    expect(ids(pickWallCameras(honolulu, [donner], states, subs))).toEqual([
      30, 15,
    ])
  })

  it('is empty for an empty catalogue', () => {
    expect(pickWallCameras(null, [], [], [])).toEqual([])
  })

  it('honours a smaller wall', () => {
    expect(pickWallCameras(venice1, ranked, states, subs, 3)).toHaveLength(3)
  })
})

describe('the wall puts the best-looking cameras first', () => {
  const on = (v: Video, list = subs) => wallCamera(v, states, list)!

  it('ranks a partner camera, then a view people come for, then a road', () => {
    expect(flagshipTier(on(venice1))).toBe(0)
    expect(flagshipTier(on(pickleball))).toBe(0)
    // Named for the place: the Strip, a mountain pass.
    expect(flagshipTier(on(vegas))).toBe(1)
    expect(flagshipTier(on(donner))).toBe(1)
    expect(flagshipTier(on(iowa))).toBe(2)
  })

  it('reads the camera title as well as the location', () => {
    const titled = (title: string) =>
      flagshipTier(on(road(90, 6, 60), subs)) === 2 &&
      flagshipTier(on({ ...road(90, 6, 60), title }))
    expect(titled('Las Vegas Blvd at Bellagio')).toBe(1)
    expect(titled('Bay Bridge East Span')).toBe(1)
    expect(titled('Downtown Duluth from the Alworth Building')).toBe(1)
    expect(titled('Centennial Bridge')).toBe(2)
    // A word that only contains a scenic one is still a road.
    expect(titled('I-80 underpass at 4th Street')).toBe(2)
  })

  it('shows a scenic camera before a more-watched highway camera', () => {
    // Iowa's bridge camera is the most watched; the wall has three tiles.
    const byViews = [iowa, vegas, donner, copper, pickleball]
    expect(ids(pickWallCameras(venice1, byViews, states, subs, 4))).toEqual([
      6, 12, 20, 15,
    ])
  })

  it('keeps most-watched order among cameras that look alike', () => {
    expect(
      ids(pickWallCameras(null, [copper, vegas, donner], states, subs)),
    ).toEqual([24, 20, 15])
  })

  it('still uses a road camera when nothing better is left', () => {
    expect(ids(pickWallCameras(venice1, [iowa, vegas], states, subs))).toEqual([
      6, 20, 58,
    ])
  })
})

describe('the wall keeps flaky feeds off while healthy ones are left', () => {
  // Nevada DOT's real stream hosts, which often answer with a black still.
  const nv = (id: number, host: string) =>
    cam(id, 5, 50, {
      src: `https://${host}:443/vegasxcd02/${id}/playlist.m3u8`,
      poster_url: `/api/hls/${id}/poster.jpg`,
    })
  const bellagio = nv(20, 'd1wse2.its.nv.gov')
  const sphere = nv(21, 'd1wse2.its.nv.gov')

  it('knows the Nevada DOT hosts, and only those', () => {
    expect(isFlakySource(bellagio)).toBe(true)
    expect(isFlakySource({ src: 'https://www.nvroads.com/cam/1.m3u8' })).toBe(
      true,
    )
    expect(isFlakySource(donner)).toBe(false)
    expect(isFlakySource(venice1)).toBe(false)
    expect(isFlakySource({ src: 'https://its.nv.gov.example/x.m3u8' })).toBe(
      false,
    )
  })

  it('puts every healthy camera with a still on the wall first', () => {
    // The Strip is scenic and the most watched, yet it waits for the rest.
    const byViews = [bellagio, sphere, iowa, donner, copper, pickleball]
    expect(ids(pickWallCameras(venice1, byViews, states, subs, 5))).toEqual([
      6, 12, 15, 24, 58,
    ])
  })

  it('uses a flaky feed to fill a wall that would otherwise be short', () => {
    const byViews = [bellagio, donner, copper]
    expect(ids(pickWallCameras(venice1, byViews, states, subs))).toEqual([
      6, 15, 24, 20,
    ])
  })
})

describe('pickMostWatched', () => {
  const row = (list: Array<Video>, size: number) =>
    pickMostWatched(list, size).map((r) => [r.video.video_id, r.rank])

  it('never shows a camera with no still while enough others have one', () => {
    // Honolulu is 6th most watched and has no still: the 7th takes its tile.
    const top = pickMostWatched(ranked, 6)
    expect(top.map((r) => r.video.video_id)).toEqual([7, 9, 6, 12, 15, 24])
    expect(top.map((r) => r.video.video_id)).not.toContain(honolulu.video_id)
  })

  it('keeps each camera’s true place in the ranking', () => {
    expect(pickMostWatched(ranked, 6).map((r) => r.rank)).toEqual([
      1, 2, 3, 4, 5, 7,
    ])
  })

  it('fills with still-less cameras only when too few have a still', () => {
    const hilo = road(31, 7, 70, false)
    expect(row([honolulu, venice1, hilo, donner], 3)).toEqual([
      [30, 1],
      [6, 2],
      [15, 4],
    ])
    expect(row([honolulu, hilo], 6)).toEqual([
      [30, 1],
      [31, 2],
    ])
  })

  it('is empty for an empty ranking or a row of no tiles', () => {
    expect(pickMostWatched([], 6)).toEqual([])
    expect(pickMostWatched(ranked, 0)).toEqual([])
  })
})

describe('promote', () => {
  it('swaps the tile with the main screen and moves nothing else', () => {
    expect(promote(['a', 'b', 'c', 'd'], 2)).toEqual(['c', 'b', 'a', 'd'])
  })

  it('leaves the wall alone for the main screen or an unknown tile', () => {
    const wall = ['a', 'b', 'c']
    expect(promote(wall, 0)).toBe(wall)
    expect(promote(wall, 3)).toBe(wall)
    expect(promote(wall, -1)).toBe(wall)
  })

  it('does not change the wall it was given', () => {
    const wall = ['a', 'b', 'c']
    promote(wall, 1)
    expect(wall).toEqual(['a', 'b', 'c'])
  })
})

describe('sponsorship is offered on partner cameras only', () => {
  const on = (v: Video, list = subs) => wallCamera(v, states, list)!

  it('offers it at the cleared locations', () => {
    expect(isSponsorable(on(venice1))).toBe(true)
    // This one has no host website: the list is what clears it.
    expect(isSponsorable(on(pickleball))).toBe(true)
  })

  it('reads the slugs whatever their case or stray spaces', () => {
    const shouted = [sub(10, 1, ' Venice-Marina ')]
    expect(isSponsorable(on(venice1, shouted))).toBe(true)
  })

  it('never takes a host website as permission', () => {
    // Colorado DOT's traveller site is a host website like any other.
    const cdot = [
      sub(40, 4, 'copper-mountain', {
        name: 'COtrip',
        url: 'https://www.cotrip.org',
      }),
    ]
    expect(isSponsorable(on(copper, cdot))).toBe(false)
    expect(wallOffer(on(copper, cdot)).kind).toBe('host')
    const resort = [
      sub(40, 4, 'copper-mountain', { url: 'https://resort.example' }),
    ]
    expect(isSponsorable(on(copper, resort))).toBe(false)
  })

  it('never clears a location whose slug only starts like a cleared one', () => {
    const lookalikes = [
      sub(10, 1, 'venice-marina-road'),
      sub(11, 1, 'venice'),
      sub(20, 2, 'all-in-pickleball'),
      sub(21, 2, 'all-in-pickleball-gym---byron-center-2'),
    ]
    for (const place of lookalikes) {
      const v = cam(99, place.state_id, place.sublocation_id)
      expect(isSponsorable(on(v, lookalikes)), place.slug).toBe(false)
    }
    // The right slug in the wrong state is another place too.
    const elsewhere = [sub(30, 3, 'venice-marina')]
    expect(isSponsorable(on(donner, elsewhere))).toBe(false)
  })

  it('never offers it on a state DOT road feed', () => {
    for (const v of [donner, copper, vegas, iowa, honolulu]) {
      expect(isSponsorable(on(v)), v.slug).toBe(false)
    }
  })

  it('never offers it where the host is a road agency or public body', () => {
    const agencies = [
      { url: 'https://dot.ca.gov' },
      { url: 'https://www.iowadot.gov/' },
      { url: 'https://511.example.org' },
      { name: 'Colorado DOT', url: 'https://cotrip.org' },
      {
        name: 'Nevada Department of Transportation',
        url: 'https://nv.example',
      },
    ]
    for (const host of agencies) {
      const list = [sub(30, 3, 'donner-pass', host)]
      expect(isSponsorable(on(donner, list)), JSON.stringify(host)).toBe(false)
    }
  })

  it('makes the rail offer sponsorship from $150 on a partner camera', () => {
    const offer = wallOffer(on(venice1))
    expect(offer.kind).toBe('sponsor')
    expect(offer.title).toBe('Sponsor this camera, from $150/mo')
    expect(offer.to).toBe('/contact')
  })

  it('makes the rail offer a free camera on a road feed, with no price', () => {
    const offer = wallOffer(on(donner))
    expect(offer.kind).toBe('host')
    expect(offer.title).toBe('Host a free camera')
    expect(offer.to).toBe('/free-camera')
    expect(`${offer.title} ${offer.text}`).not.toMatch(/\$|sponsor/i)
  })

  it('offers a free camera when nothing is on the main screen', () => {
    expect(wallOffer(null).kind).toBe('host')
  })
})

describe('networkStat', () => {
  it('counts live cameras and the states they are in', () => {
    const paused = cam(70, 3, 30, { status: 'paused' })
    expect(networkStat([venice1, venice2, donner, paused])).toEqual({
      cameras: 3,
      states: 2,
    })
  })

  it('is zero for an empty catalogue', () => {
    expect(networkStat([])).toEqual({ cameras: 0, states: 0 })
  })
})

describe('mapCamera', () => {
  const video = {
    video_id: 7,
    title: 'Harbor',
    slug: 'harbor',
    state_id: 1,
    state_name: 'Louisiana',
    status: 'active',
    src: '/api/hls/7/index.m3u8',
  } as Video
  const at = (lat: number | null, lng: number | null) => ({
    video,
    stateSlug: 'louisiana',
    sublocation: { slug: 'venice-marina', name: 'Venice Marina', lat, lng },
  })

  it('places a camera at its location, sponsorable only where cleared', () => {
    expect(mapCamera(at(29.27, -89.35))).toMatchObject({
      id: 7,
      lat: 29.27,
      lng: -89.35,
      stateSlug: 'louisiana',
      locationName: 'Venice Marina',
      sponsorable: true,
    })
  })

  it('leaves a location with no coordinates off the map', () => {
    expect(mapCamera(at(null, -89.35))).toBeNull()
    expect(mapCamera(at(29.27, null))).toBeNull()
  })
})

describe('formatCoords', () => {
  it('writes hemispheres instead of signs', () => {
    expect(formatCoords(29.27661, -89.35642)).toBe('29.2766° N · 89.3564° W')
    expect(formatCoords(-1, 2)).toBe('1.0000° S · 2.0000° E')
  })
  it('is empty without coordinates', () => {
    expect(formatCoords(null, 3)).toBe('')
  })
})
