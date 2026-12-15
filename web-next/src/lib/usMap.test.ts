import { describe, expect, it } from 'vitest'
import { US_STATES } from './usMapData'
import {
  US_REGIONS,
  clusterMapCameras,
  locationLabel,
  pinLabel,
  projectAlbersUsa,
  regionCounts,
  regionForState,
  routePlateFor,
} from './usMap'
import type { MapCameraItem } from './usMap'

describe('Census Albers USA, 975 x 610', () => {
  it('includes 50 states and DC with distinct paths and slugs', () => {
    expect(new Set(US_STATES.map((s) => s.slug)).size).toBe(51)
    expect(new Set(US_STATES.map((s) => s.abbr)).size).toBe(51)
    expect(US_STATES.some((s) => s.abbr === 'DC')).toBe(true)
    for (const state of US_STATES) expect(state.d).toMatch(/^M.*z$/)
  })
  // geoAlbersUsa reference points and getBBox() bounds of the bundled SVG paths.
  it.each([
    [
      'Venice Marina',
      29.27,
      -89.35,
      629.602,
      515.794,
      [535, 433.1, 639, 523.6],
    ],
    ['Duluth', 46.78, -92.1, 558.838, 119.54, [479.3, 62.2, 597.6, 195.3]],
    ['San Francisco', 37.77, -122.42, 34.8, 261.541, [18.5, 160, 162.8, 407]],
    [
      'Honolulu',
      21.3069,
      -157.8583,
      266.96,
      549.19,
      [216.3, 528.2, 332.1, 603.1],
    ],
    ['Juneau', 58.3, -134.42, 176.94, 556.099, [-57.6, 465, 202.9, 604.1]],
    ['Ketchikan', 55.34, -131.64, 195.712, 574.738, [-57.6, 465, 202.9, 604.1]],
    ['Anchorage', 61.218, -149.9, 112.279, 544.279, [-57.6, 465, 202.9, 604.1]],
  ] as const)(
    'places %s in its state',
    (_, lat, lng, x, y, [west, north, east, south]) => {
      const point = projectAlbersUsa(lat, lng)!
      expect(point.x).toBeCloseTo(x, 2)
      expect(point.y).toBeCloseTo(y, 2)
      expect(point.x).toBeGreaterThan(west)
      expect(point.x).toBeLessThan(east)
      expect(point.y).toBeGreaterThan(north)
      expect(point.y).toBeLessThan(south)
    },
  )
  it('clips bad and overseas fixes', () => {
    expect(projectAlbersUsa(NaN, -90)).toBeNull()
    expect(projectAlbersUsa(0, 0)).toBeNull()
    expect(projectAlbersUsa(21, 202)).toBeNull()
  })
})

describe('camera beacons', () => {
  it('keeps western region jumps within the atlas', () => {
    for (const region of US_REGIONS)
      expect(region.viewBox[0]).toBeGreaterThanOrEqual(0)
  })
  const copies = (count: number, lat: number, lng: number) =>
    Array.from({ length: count }, (_, id): MapCameraItem => ({
      id,
      lat,
      lng,
      title: 'Channel ' + id,
      slug: String(id),
      stateSlug: '',
      stateName: '',
      locationSlug: '',
      locationName: '',
      poster: null,
      status: 'live',
      sponsorable: false,
    }))
  it('keeps a dense group keyboard-reachable on a phone', () => {
    const pins = clusterMapCameras(copies(18, 46.78, -92.1), 5, 320)
    const center = projectAlbersUsa(46.78, -92.1)!
    expect(pins).toHaveLength(18)
    for (const pin of pins) {
      expect((Math.abs(pin.y - center.y) * 320) / 195).toBeLessThan(84)
      expect((Math.abs(pin.x - center.x) * 320) / 195).toBeLessThan(144)
    }
  })
  it.each([
    ['Great Lakes', 5, 46.78, -92.1],
    ['Hawaii', 4, 21.28, -157.83],
    ['Gulf Coast', 3, 29.27, -89.35],
    ['Heartland', 3, 41.51, -90.52],
  ] as const)(
    'separates co-located cameras in %s',
    (region, count, lat, lng) => {
      const cams = copies(count, lat, lng)
      const national = clusterMapCameras(cams, 1)
      expect(national).toHaveLength(1)
      expect(national[0].cameras).toEqual(cams)
      const [x, y, w, h] = US_REGIONS.find((r) => r.label === region)!.viewBox
      const pins = clusterMapCameras(cams, 975 / w)
      expect(pins).toHaveLength(count)
      expect(new Set(pins.map((p) => [p.x, p.y].join())).size).toBe(count)
      for (const pin of pins) {
        expect(pin.cameras).toHaveLength(1)
        expect(pin.x).toBeGreaterThan(x)
        expect(pin.x).toBeLessThan(x + w)
        expect(pin.y).toBeGreaterThan(y)
        expect(pin.y).toBeLessThan(y + h)
      }
    },
  )
})

describe('highway plates', () => {
  it.each([
    ['iowa', 'quad-cities', 'I-74 Mississippi River Bridge', 'IA', 'I-74'],
    ['california', 'donner-pass', 'I-80 at Castle Peak', 'CA', 'I-80'],
    ['indiana', 'indianapolis', 'I-65 / I-70 North Split', 'IN', 'I-65'],
    ['colorado', 'loveland-pass', 'US-6 near Loveland', 'CO', 'US-6'],
    ['nevada', 'tahoe', 'View on SR-431', 'NV', 'SR-431'],
    ['california', 'coast', 'HWY 101 North', 'CA', 'HWY-101'],
    ['wisconsin', 'milwaukee', 'Hoan Bridge South', 'WI', 'I-794'],
    ['louisiana', 'venice-marina', 'Venice 1', 'LA', 'LA-23'],
    ['louisiana', 'other', 'Venice Marina', 'LA', ''],
    ['iowa', 'other', 'Clinton Bridge', 'IA', 'US-30'],
    ['california', 'other', 'Bay Bridge', 'CA', 'I-80'],
    ['maryland', 'chesapeake', 'Bay Bridge', 'MD', ''],
    ['iowa', 'clinton', 'Clinton Mississippi River Bridge', 'IA', 'US-30'],
    ['iowa', 'quad-cities', 'Centennial Bridge', 'IA', 'US-67'],
    [
      'michigan',
      'all-in-pickleball-gym---byron-center',
      'All In Pickleball Court 5',
      'MI',
      '',
    ],
    [
      'california',
      'san-francisco-bay-bridge',
      'Bay Bridge East Span',
      'CA',
      'I-80',
    ],
    ['hawaii', 'honolulu', 'Pali Highway at Waokanaka', 'HI', 'HI-61'],
    ['hawaii', 'honolulu', 'Waikiki Beach', 'HI', ''],
    ['wisconsin', 'madison', 'Join us 24 7', 'WI', ''],
    ['delaware', 'lewes', 'Phase I 2', 'DE', ''],
    ['delaware', 'rehoboth-beach', 'Sr 5 Lounge', 'DE', ''],
    ['iowa', 'clinton-bridge', 'Harbor', 'IA', ''],
    ['wisconsin', 'hoan-bridge', 'Riverwalk', 'WI', ''],
    ['california', 'coast', 'SR 1a', 'CA', 'SR-1A'],
    ['california', 'coast', 'Phase I 2 on I-80', 'CA', 'I-80'],
    ['california', 'coast', 'Construction Phase I-80', 'CA', 'I-80'],
    ['new-york-city', 'downtown', 'Skyline', '', ''],
    ['maine', 'portland', 'Harbor 2', 'ME', ''],
  ])('identifies %s / %s / %s', (state, location, title, stateAbbr, route) => {
    expect(routePlateFor(state, location, title)).toEqual({ stateAbbr, route })
  })
})

describe('regions', () => {
  const at = (
    id: number,
    stateSlug: string,
    lat: number,
    lng: number,
    loc = stateSlug,
  ): MapCameraItem => ({
    id,
    lat,
    lng,
    title: 'Camera ' + id,
    slug: String(id),
    stateSlug,
    stateName: stateSlug,
    locationSlug: loc,
    locationName: loc === 'venice-marina' ? 'Venice Marina' : loc,
    poster: null,
    status: 'active',
    sponsorable: false,
  })
  const venice = [1, 2, 3].map((id) =>
    at(id, 'louisiana', 29.27, -89.35, 'venice-marina'),
  )
  const honolulu = at(4, 'hawaii', 21.3069, -157.8583)
  const duluth = at(5, 'minnesota', 46.78, -92.1)
  // Donner Pass is inside the Nevada box too; California still frames it.
  const sf = at(6, 'California', 37.77, -122.42)
  const donner = at(7, 'California', 39.32, -120.33)
  const all = [...venice, honolulu, duluth, sf, donner]
  const box = (label: string) =>
    US_REGIONS.find((r) => r.label === label)!.viewBox

  it("counts each camera once, in its state's region", () => {
    const counts = regionCounts(all)
    const of = (label: string) =>
      counts[US_REGIONS.findIndex((r) => r.label === label)]
    expect(counts).toHaveLength(US_REGIONS.length)
    expect(of('All USA')).toBe(7)
    expect(of('Gulf Coast')).toBe(3)
    expect(of('Hawaii')).toBe(1)
    expect(of('Great Lakes')).toBe(1)
    expect(of('California')).toBe(2)
    expect(of('Nevada')).toBe(0)
    expect(counts.slice(1).reduce((a, b) => a + b)).toBe(of('All USA'))
  })

  it('frames a state in the region that holds its cameras', () => {
    expect(regionForState('louisiana', all)).toBe(box('Gulf Coast'))
    expect(regionForState('hawaii', all)).toBe(box('Hawaii'))
    expect(regionForState('minnesota', all)).toBe(box('Great Lakes'))
    expect(regionForState('California', all)).toBe(box('California'))
  })

  it('goes back to All USA for no state, or one with nothing on the map', () => {
    expect(regionForState(null, all)).toBe(box('All USA'))
    expect(regionForState('texas', all)).toBe(box('All USA'))
  })

  it('names a cluster by its place, whichever camera in it is chosen', () => {
    expect(locationLabel(venice)).toBe('Venice Marina')
    expect(pinLabel(venice)).toBe('Venice Marina')
    expect(pinLabel([venice[0]])).toBe('Camera 1')
  })
})
