import { describe, expect, it } from 'vitest'
import type { State, Sublocation, Video } from '@/lib/types'
import type { WallCamera } from '@/lib/homeWall'
import {
  WALL_SIZE,
  isSponsorable,
  networkStat,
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
