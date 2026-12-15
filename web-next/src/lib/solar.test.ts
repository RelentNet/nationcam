import { describe, expect, it } from 'vitest'
import { projectAlbersUsa } from './usMap'
import {
  daylightProgress,
  invertContiguousAlbers,
  isDaylightAt,
  mainlandStates,
  solarNightOverlay,
  subsolarPoint,
  windDirectionDegrees,
} from './solar'

describe('solar coordinates and civil twilight', () => {
  it.each([
    ['2024-06-20T12:00Z', 23.44, 0.43],
    ['2024-12-21T12:00Z', -23.44, -0.42],
    ['2024-03-20T03:06Z', 0, 135.35],
    ['2024-09-22T12:44Z', 0, -12.86],
    ['2024-03-20T00:00Z', -0.05, -178.14],
  ] as const)('locates the subsolar point at %s', (iso, lat, lng) => {
    const sun = subsolarPoint(new Date(iso))
    expect(Math.abs(sun.lat - lat)).toBeLessThan(0.2)
    expect(Math.abs(sun.lng - lng)).toBeLessThan(0.2)
  })

  it('distinguishes dawn, daylight, dusk and polar night', () => {
    const noon = new Date('2024-03-20T12:00Z')
    expect(isDaylightAt(40, -120, noon)).toBe('NIGHT')
    expect(isDaylightAt(40, -92, noon)).toBe('TWILIGHT')
    expect(isDaylightAt(40, -75, noon)).toBe('DAY')
    const midnight = new Date('2024-03-20T00:00Z')
    expect(isDaylightAt(40, -120, midnight)).toBe('DAY')
    expect(isDaylightAt(40, -85, midnight)).toBe('TWILIGHT')
    expect(isDaylightAt(40, -75, midnight)).toBe('NIGHT')
    const summer = new Date('2024-06-20T00:00Z')
    expect(isDaylightAt(90, 0, summer)).toBe('DAY')
    expect(isDaylightAt(-90, 0, summer)).toBe('NIGHT')
  })

  it('omits empty shapes and the line when the whole mainland is dark or light', () => {
    expect(solarNightOverlay(new Date('2024-06-20T18:00Z'))).toEqual({
      twilight: '',
      night: '',
      terminator: '',
    })
    const dark = solarNightOverlay(new Date('2024-12-21T06:00Z'))
    expect(dark.night).toMatch(/^M0 0L.*975 0Z$/)
    expect(dark.terminator).toBe('')
    expect(solarNightOverlay(new Date(NaN)).night).toBe('')
  })

  it.each(['03-20', '06-20', '09-22', '12-21'])(
    'keeps polygons finite, closed and clipped throughout %s',
    (day) => {
      for (let hour = 0; hour < 24; hour++) {
        const date = new Date('2024-' + day + 'T00:00Z')
        date.setUTCHours(hour)
        const { night, twilight, terminator } = solarNightOverlay(date)
        for (const path of [night, twilight, terminator]) {
          if (!path) continue
          expect(path).toMatch(/^M[\d. ]+(L[\d. ]+)*Z?$/)
          if (path !== terminator) expect(path.endsWith('Z')).toBe(true)
          const points = path
            .slice(1)
            .replace('Z', '')
            .split('L')
            .map((pair) => pair.split(' ').map(Number))
          expect(
            points.every(([x, y]) => x >= 0 && x <= 975 && y >= 0 && y <= 610),
          ).toBe(true)
        }
      }
    },
  )

  it.each([0, 12])(
    'places the equinox horizon between day and twilight at %i UTC',
    (hour) => {
      const date = new Date(Date.UTC(2024, 2, 20, hour))
      const { terminator } = solarNightOverlay(date)
      const x = Number(terminator.match(/L([\d.]+) 300L/)?.[1])
      const west = invertContiguousAlbers(x - 1, 300)!
      const east = invertContiguousAlbers(x + 1, 300)!
      expect(isDaylightAt(west.lat, west.lng, date)).toBe(
        hour ? 'TWILIGHT' : 'DAY',
      )
      expect(isDaylightAt(east.lat, east.lng, date)).toBe(
        hour ? 'DAY' : 'TWILIGHT',
      )
    },
  )
})

describe('mainland cursor', () => {
  it('keeps the scanline reader in sync with the atlas path encoding', () => {
    expect(mainlandStates).toHaveLength(49)
    for (const { d } of mainlandStates) {
      expect(d).not.toMatch(/[^Mlhvz0-9. -]/)
      for (const [, move] of d.matchAll(/M([^Mlhvz]*)/g)) {
        expect(move.match(/-?\d*\.?\d+/g)).toHaveLength(2)
      }
    }
  })
  it.each([
    [38.9, -94.58],
    [39.74, -104.99],
    [33.75, -84.39],
    [43.65, -116.2],
    [42.65, -73.75],
    [37.77, -122.42],
  ])('round trips %f, %f', (lat, lng) => {
    const { x, y } = projectAlbersUsa(lat, lng)!
    const p = invertContiguousAlbers(x, y)!
    expect(p.lat).toBeCloseTo(lat, 7)
    expect(p.lng).toBeCloseTo(lng, 7)
  })
  it.each([
    [0, 0],
    [975, 610],
    [112, 544],
    [267, 549],
    [-1, 200],
    [NaN, 100],
    [200, Infinity],
  ])('rejects margins and insets %f,%f', (x, y) => {
    expect(invertContiguousAlbers(x, y)).toBeNull()
  })
  it.each([
    [27, -90],
    [38, -73],
    [49.8, -108],
    [31, -106],
  ])('rejects water or foreign land %f,%f', (lat, lng) => {
    const { x, y } = projectAlbersUsa(lat, lng)!
    expect(invertContiguousAlbers(x, y)).toBeNull()
  })
})

describe('field instruments', () => {
  it('reads all compass points clockwise from north', () => {
    const points = 'N NNE NE ENE E ESE SE SSE S SSW SW WSW W WNW NW NNW'.split(
      ' ',
    )
    expect(points.map(windDirectionDegrees)).toEqual([
      0, 22.5, 45, 67.5, 90, 112.5, 135, 157.5, 180, 202.5, 225, 247.5, 270,
      292.5, 315, 337.5,
    ])
    expect(windDirectionDegrees(' nnw ')).toBe(337.5)
    expect(windDirectionDegrees('326.5°')).toBe(326.5)
    expect(windDirectionDegrees('360')).toBe(0)
    for (const bad of [undefined, null, '', 'calm', '-1', '361', '20mph'])
      expect(windDirectionDegrees(bad)).toBeNull()
  })
  it('clamps before sunrise and at sunset, including 12 AM and PM', () => {
    const progress = (time: string) =>
      daylightProgress('6:43 AM', '5:00 PM', time)
    expect(progress('12:00 AM')).toEqual({ pct: 0, isDay: false })
    expect(progress('06:43 am')).toEqual({ pct: 0, isDay: true })
    expect(progress('12:00 PM')?.pct).toBeCloseTo(317 / 617)
    expect(progress('5:00 PM')).toEqual({ pct: 1, isDay: false })
    expect(progress('11:59 PM')).toEqual({ pct: 1, isDay: false })
    for (const bad of ['', '13:00 AM', '0:15 PM', '7:60 AM', '07:00'])
      expect(progress(bad)).toBeNull()
    expect(daylightProgress('5:00 PM', '5:00 PM', '1:00 PM')).toBeNull()
    expect(daylightProgress('6:00 PM', '5:00 PM', '1:00 PM')).toBeNull()
  })
})
