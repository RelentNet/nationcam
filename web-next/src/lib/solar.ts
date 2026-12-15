import { US_STATES } from './usMapData'

const rad = Math.PI / 180
const { sin, cos, atan2, asin, sqrt } = Math

/** NOAA/Meeus apparent solar coordinates, UTC instant in, degrees east out.
 * https://gml.noaa.gov/grad/solcalc/calcdetails.html */
export function subsolarPoint(date: Date) {
  const days = date.getTime() / 86400000
  const t = (days - 10957.5) / 36525 // Julian centuries since J2000 noon
  const L = (280.46646 + t * (36000.76983 + 0.0003032 * t)) * rad
  const m = (357.52911 + t * (35999.05029 - 0.0001537 * t)) * rad
  const e = 0.016708634 - t * (0.000042037 + 0.0000001267 * t)
  const center =
    (1.914602 - t * (0.004817 + 0.000014 * t)) * sin(m) +
    (0.019993 - 0.000101 * t) * sin(2 * m) +
    0.000289 * sin(3 * m)
  const omega = (125.04 - 1934.136 * t) * rad
  const lambda = L + (center - 0.00569 - 0.00478 * sin(omega)) * rad
  const epsilon = (23.439291 - 0.0130042 * t + 0.00256 * cos(omega)) * rad
  const y = Math.tan(epsilon / 2) ** 2
  // Equation of time expressed as an angle (four minutes per degree).
  const correction =
    (y * sin(2 * L) -
      2 * e * sin(m) +
      4 * e * y * sin(m) * cos(2 * L) -
      0.5 * y * y * sin(4 * L) -
      1.25 * e * e * sin(2 * m)) /
    rad
  return {
    lat: asin(sin(epsilon) * sin(lambda)) / rad,
    lng: ((720 - 360 * (days - Math.floor(days)) - correction) % 360) - 180,
  }
}

type Position = { lat: number; lng: number }

function altitude({ lat, lng }: Position, sun: Position) {
  const s =
    sin(lat * rad) * sin(sun.lat * rad) +
    cos(lat * rad) * cos(sun.lat * rad) * cos((lng - sun.lng) * rad)
  return asin(Math.max(-1, Math.min(1, s))) / rad
}

/** Geometric horizon and end of civil twilight. */
export function isDaylightAt(lat: number, lng: number, date: Date) {
  const angle = altitude({ lat, lng }, subsolarPoint(date))
  return angle >= 0 ? 'DAY' : angle >= -6 ? 'TWILIGHT' : 'NIGHT'
}

// Inverse of the mainland component in usMap.ts, before any clipping.
const n = (sin(29.5 * rad) + sin(45.5 * rad)) / 2
const c = 1 + sin(29.5 * rad) * sin(45.5 * rad)
const radius = (1300 * sqrt(c - 2 * n * sin(38.7 * rad))) / n
const originX = 487.5 - radius * sin(-0.6 * rad * n)
const originY = 305 - radius * cos(-0.6 * rad * n)

function unproject(x: number, y: number) {
  const dx = x - originX,
    dy = y - originY
  return {
    lat: asin((c - (dx * dx + dy * dy) * (n / 1300) ** 2) / (2 * n)) / rad,
    lng: atan2(dx, dy) / (n * rad) - 96,
  }
}

export const mainlandStates = US_STATES.filter(
  (s) => s.abbr !== 'AK' && s.abbr !== 'HI',
)

// The atlas contains only absolute moves and relative straight lines.
// Index non-horizontal edges once by scanline, so pointer movement tests
// only nearby edges. Shared state boundaries cancel under the even-odd rule.
type Edge = { x: number; y: number; bottom: number; slope: number }
function landRows() {
  const rows = Array.from({ length: 611 }, (): Array<Edge> => [])
  for (const { d } of mainlandStates) {
    let x = 0,
      y = 0,
      startX = 0,
      startY = 0
    for (const [, command, data] of d.matchAll(/([Mlhvz])([^Mlhvz]*)/g)) {
      const values = data.match(/-?\d*\.?\d+/g)?.map(Number) ?? []
      if (command === 'M') {
        x = startX = values[0]
        y = startY = values[1]
        continue
      }
      if (command === 'z') values.push(startX - x, startY - y)
      for (let i = 0; i < values.length;) {
        const nextX = command === 'v' ? x : x + values[i++]
        const nextY = command === 'h' ? y : y + values[i++]
        if (y !== nextY) {
          const edge = {
            x: y < nextY ? x : nextX,
            y: Math.min(y, nextY),
            bottom: Math.max(y, nextY),
            slope: (nextX - x) / (nextY - y),
          }
          for (
            let j = Math.max(0, Math.floor(edge.y));
            j < edge.bottom && j < rows.length;
            j++
          )
            rows[j].push(edge)
        }
        x = nextX
        y = nextY
      }
    }
  }
  return rows
}
let rows: ReturnType<typeof landRows> | undefined

export function invertContiguousAlbers(x: number, y: number): Position | null {
  if (!(x >= 0 && x <= 975 && y >= 0 && y <= 610)) return null
  const p = unproject(x, y)
  if (p.lat < 23 || p.lat > 51 || p.lng < -126 || p.lng > -65) return null
  rows ??= landRows()
  let inside = false
  for (const edge of rows[Math.floor(y)]) {
    if (
      y >= edge.y &&
      y < edge.bottom &&
      x < edge.x + (y - edge.y) * edge.slope
    )
      inside = !inside
  }
  return inside ? p : null
}

/** Sample in projected space to cover the entire 24..50 N, 126..66 W
 * mainland, including curved edges. At US latitudes each screen row
 * crosses at most one sunrise or sunset. Bisection avoids dividing by
 * declination at equinox and keeps every vertex inside the atlas. */
export function solarNightOverlay(date: Date) {
  const sun = subsolarPoint(date)
  function shade(limit: number) {
    const left: Array<string> = [],
      right: Array<string> = [],
      line: Array<string> = []
    for (let y = 0; y <= 610; y += 5) {
      const dark = (x: number) => altitude(unproject(x, y), sun) < limit
      const west = dark(0),
        east = dark(975)
      if (!west && !east) continue
      let a = 0,
        b = 975
      if (west !== east) {
        for (let i = 0; i < 16; i++) {
          const mid = (a + b) / 2
          if (dark(mid) === west) a = mid
          else b = mid
        }
        const x = Number(((a + b) / 2).toFixed(2))
        line.push(x + ' ' + y)
        a = west ? 0 : x
        b = east ? 975 : x
      }
      left.push(a + ' ' + y)
      right.push(b + ' ' + y)
    }
    return {
      fill: left.length
        ? 'M' + left.concat(right.reverse()).join('L') + 'Z'
        : '',
      line: line.length ? 'M' + line.join('L') : '',
    }
  }
  const horizon = shade(0)
  return {
    twilight: horizon.fill,
    night: shade(-6).fill,
    terminator: horizon.line,
  }
}

const compass = 'N NNE NE ENE E ESE SE SSE S SSW SW WSW W WNW NW NNW'.split(' ')
export function windDirectionDegrees(
  dir: string | null | undefined,
): number | null {
  const text = dir?.trim().toUpperCase()
  if (!text) return null
  const point = compass.indexOf(text)
  if (point !== -1) return point * 22.5
  const numeric = /^(\d+(?:\.\d+)?)\s*°?$/.exec(text)
  if (!numeric || Number(numeric[1]) > 360) return null
  return Number(numeric[1]) % 360
}

function minutes(label: string) {
  const match = /^(0?[1-9]|1[0-2]):([0-5]\d)\s*([AP]M)$/i.exec(label.trim())
  if (!match) return null
  return (
    (Number(match[1]) % 12) * 60 +
    Number(match[2]) +
    (match[3].toUpperCase() === 'PM' ? 720 : 0)
  )
}

export function daylightProgress(
  sunriseLabel: string,
  sunsetLabel: string,
  localNowLabel: string,
) {
  const rise = minutes(sunriseLabel),
    set = minutes(sunsetLabel),
    now = minutes(localNowLabel)
  if (rise === null || set === null || now === null || set <= rise) return null
  return {
    pct: Math.min(1, Math.max(0, (now - rise) / (set - rise))),
    isDay: now >= rise && now < set,
  }
}
