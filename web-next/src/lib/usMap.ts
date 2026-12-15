import { US_STATES } from './usMapData'

export interface MapCameraItem {
  id: number
  title: string
  slug: string
  stateSlug: string
  stateName: string
  locationSlug: string
  locationName: string
  lat: number
  lng: number
  poster: string | null
  status: string
  sponsorable: boolean
}

interface Point {
  x: number
  y: number
}
const radians = Math.PI / 180

// Spherical Albers equal-area. Project the unrotated local centre once,
// then rotate each longitude around the component's central meridian.
function albers(
  parallel1: number,
  parallel2: number,
  meridian: number,
  centerLng: number,
  centerLat: number,
  scale: number,
  tx: number,
  ty: number,
) {
  const sin1 = Math.sin(parallel1 * radians)
  const n = (sin1 + Math.sin(parallel2 * radians)) / 2
  const c = 1 + sin1 * (2 * n - sin1)
  const radius = (lat: number) =>
    (scale * Math.sqrt(c - 2 * n * Math.sin(lat * radians))) / n
  const originX = tx - radius(centerLat) * Math.sin(centerLng * radians * n)
  const originY = ty - radius(centerLat) * Math.cos(centerLng * radians * n)
  return (lat: number, lng: number) => {
    const theta = (((lng - meridian + 540) % 360) - 180) * radians * n
    const r = radius(lat)
    return {
      x: originX + r * Math.sin(theta),
      y: originY + r * Math.cos(theta),
    }
  }
}

// geoAlbersUsa().scale(1300).translate([487.5, 305]), as in us-atlas.
// Alaska is at 35% scale. Component clips also catch the Aleutians east of 180.
const mainland = albers(29.5, 45.5, -96, -0.6, 38.7, 1300, 487.5, 305)
const alaska = albers(55, 65, -154, -2, 58.5, 455, 88.4, 566.3)
const hawaii = albers(8, 18, -157, -3, 19.9, 1300, 221, 580.6)

export function projectAlbersUsa(lat: number, lng: number): Point | null {
  if (
    !Number.isFinite(lat) ||
    !Number.isFinite(lng) ||
    Math.abs(lat) > 90 ||
    Math.abs(lng) > 180
  )
    return null
  const us = mainland(lat, lng)
  if (us.x >= -104 && us.x <= 1079 && us.y >= -4.4 && us.y <= 614.4) return us
  const ak = alaska(lat, lng)
  if (ak.x > -65 && ak.x < 209.3 && ak.y > 461 && ak.y < 609.2) return ak
  const hi = hawaii(lat, lng)
  return hi.x > 209.3 && hi.x < 338 && hi.y > 520.8 && hi.y < 609.2 ? hi : null
}

export type MapBox = [number, number, number, number]
export const US_REGIONS: Array<{ label: string; viewBox: MapBox }> = [
  { label: 'All USA', viewBox: [0, 0, 975, 610] },
  { label: 'Gulf Coast', viewBox: [494, 411, 273, 170.8] },
  { label: 'California', viewBox: [0, 117, 468, 292.8] },
  { label: 'Nevada', viewBox: [0, 185, 292.5, 183] },
  { label: 'Rockies', viewBox: [166, 176, 312, 195.2] },
  { label: 'Heartland', viewBox: [448, 177, 292.5, 183] },
  { label: 'Great Lakes', viewBox: [463, 63, 292.5, 183] },
  { label: 'Mid-Atlantic', viewBox: [745, 199, 195, 122] },
  { label: 'Hawaii', viewBox: [187, 508, 175.5, 109.8] },
]

const inBox = (p: Point, [x, y, w, h]: MapBox) =>
  p.x >= x && p.x <= x + w && p.y >= y && p.y <= y + h

/**
 * Cameras per region of `US_REGIONS`, in the same order: All USA holds every
 * camera on the map, and each state's cameras count once, in the region that
 * frames that state (`regionForState`), so the regions add up to the whole.
 */
export function regionCounts(cameras: Array<MapCameraItem>): Array<number> {
  const placed = cameras.filter((c) => projectAlbersUsa(c.lat, c.lng))
  const counts = US_REGIONS.map((_, i) => (i ? 0 : placed.length))
  const home = new Map<string, number>()
  for (const c of placed) {
    if (!home.has(c.stateSlug)) {
      const box = regionForState(c.stateSlug, placed)
      home.set(
        c.stateSlug,
        US_REGIONS.findIndex((r) => r.viewBox === box),
      )
    }
    const i = home.get(c.stateSlug)!
    if (i > 0) counts[i]++
  }
  return counts
}

/**
 * The region that frames a state: the one named after it, else the tightest
 * one holding every camera the state has on the map, else the one holding
 * most of them, else All USA.
 */
export function regionForState(
  stateSlug: string | null,
  cameras: Array<MapCameraItem>,
): MapBox {
  const usa = US_REGIONS[0].viewBox
  const own = cameras.filter((c) => c.stateSlug === stateSlug)
  const points = own.flatMap((c) => projectAlbersUsa(c.lat, c.lng) ?? [])
  if (!points.length) return usa
  const named = US_REGIONS.find((r) => r.label === own[0].stateName)
  if (named) return named.viewBox
  const scored = US_REGIONS.slice(1).map(({ viewBox }) => ({
    viewBox,
    held: points.filter((p) => inBox(p, viewBox)).length,
  }))
  // Equal boxes tie-break on whose centre is nearer the state's cameras.
  const cx = points.reduce((t, p) => t + p.x, 0) / points.length
  const cy = points.reduce((t, p) => t + p.y, 0) / points.length
  const off = ([x, y, w, h]: MapBox) =>
    Math.hypot(x + w / 2 - cx, y + h / 2 - cy)
  const all = scored
    .filter((r) => r.held === points.length)
    .sort(
      (a, b) => a.viewBox[2] - b.viewBox[2] || off(a.viewBox) - off(b.viewBox),
    )
  if (all.length) return all[0].viewBox
  const most = scored.sort((a, b) => b.held - a.held)[0]
  return most.held ? most.viewBox : usa
}

/** "Venice Marina", "Iowa", "CA / NV" or "5 states" for a group of cameras. */
export function locationLabel(cameras: Array<MapCameraItem>): string {
  const first = cameras[0]
  if (cameras.every((c) => c.locationSlug === first.locationSlug))
    return first.locationName.split(' - ').at(-1) || first.locationName
  const names = [...new Set(cameras.map((c) => c.stateName))]
  if (names.length === 1) return names[0]
  return names.length > 3
    ? names.length + ' states'
    : names
        .map((name) => US_STATES.find((s) => s.name === name)?.abbr ?? name)
        .join(' / ')
}

/** A pin's tag: a cluster always names its place, a lone camera its title. */
export function pinLabel(cameras: Array<MapCameraItem>): string {
  return cameras.length > 1 ? locationLabel(cameras) : cameras[0].title
}

export interface CameraCluster extends Point {
  cameras: Array<MapCameraItem>
  // The true position for the leader line on a displaced pin.
  anchor?: Point
}

/** zoomLevel is the viewBox magnification (1 = whole USA). Distances
 * for touching and clicking must stay constant as the SVG resizes. */
export function clusterMapCameras(
  cameras: Array<MapCameraItem>,
  zoomLevel: number,
  width = 975,
): Array<CameraCluster> {
  const scale = (Math.max(1, width) * Math.max(1, zoomLevel)) / 975
  const groups: Array<CameraCluster> = []
  for (const camera of cameras) {
    const point = projectAlbersUsa(camera.lat, camera.lng)
    if (!point) continue
    const near = groups.find(
      (g) => Math.hypot(g.x - point.x, g.y - point.y) * scale < 36,
    )
    if (!near) groups.push({ ...point, cameras: [camera] })
    else {
      const count = near.cameras.push(camera)
      near.x += (point.x - near.x) / count
      near.y += (point.y - near.y) / count
    }
  }
  if (zoomLevel < 2) return groups
  // Start each fan at twelve o'clock. Leave room for neighbours from
  // other towns, even where two fans meet.
  const pins: Array<CameraCluster> = []
  for (const group of groups) {
    const count = group.cameras.length
    for (const [index, camera] of group.cameras.entries()) {
      const anchor = projectAlbersUsa(camera.lat, camera.lng)!
      let x = anchor.x,
        y = anchor.y
      // Each successive ring holds six more cameras.
      let ring = 1
      let offset = index
      while (offset >= 6 * ring) {
        offset -= 6 * ring
        ring++
      }
      const slots = 6 * ring
      const used = Math.min(slots, count - index + offset)
      let step = 0
      while (
        (count > 1 && step === 0) ||
        pins.some((pin) => Math.hypot(pin.x - x, pin.y - y) * scale < 32)
      ) {
        const angle = 2 * Math.PI * (offset / used + step / slots)
        const radius = ((ring + Math.floor(step / slots)) * 34) / scale
        x = group.x + radius * Math.sin(angle)
        y = group.y - radius * Math.cos(angle)
        step++
      }
      pins.push({ x, y, cameras: [camera], anchor: step ? anchor : undefined })
    }
  }
  return pins
}

// A city or venue alone doesn't identify a highway. Match specific road
// names in the camera title, scoped to their state (e.g. CA vs MD Bay Bridge).
const landmarks: Array<[string, RegExp, string]> = [
  ['WI', /\bHoan Bridge\b/i, 'I-794'],
  ['IA', /\bCentennial Bridge\b/i, 'US-67'],
  ['IA', /\bClinton\b.*\bBridge\b/i, 'US-30'],
  ['CA', /\bBay Bridge\b/i, 'I-80'],
  ['IN', /\bLewis and Clark Bridge\b/i, 'I-265'],
  ['IN', /\bLincoln and Kennedy Bridges?\b/i, 'I-65'],
  ['MN', /\bMesaba Avenue\b/i, 'MN-194'],
  ['HI', /\bPali Highway\b/i, 'HI-61'],
  ['HI', /\bKalakaua (?:Ave(?:nue)?|at Beachwalk)\b/i, 'Kalakaua Av'],
]

export function routePlateFor(
  stateSlug: string,
  locationSlug: string,
  cameraTitle: string,
) {
  const stateAbbr =
    US_STATES.find((state) => state.slug === stateSlug)?.abbr ?? ''
  if (!stateAbbr) return { stateAbbr, route: '' }

  // The Roman numeral in "Phase I 2" also matches the spaced interstate form.
  const match = /\b(I|US|SR|HWY)[ -]*(\d{1,3}[A-Za-z]?)\b/.exec(
    cameraTitle.replace(/\bphase\s+I(?=\s+\d)/gi, ' '),
  )
  if (match)
    return { stateAbbr, route: match[1] + '-' + match[2].toUpperCase() }

  const landmark = landmarks.find(
    ([state, pattern]) => state === stateAbbr && pattern.test(cameraTitle),
  )
  const terminus = stateAbbr === 'LA' && locationSlug === 'venice-marina'
  return { stateAbbr, route: landmark?.[2] ?? (terminus ? 'LA-23' : '') }
}
