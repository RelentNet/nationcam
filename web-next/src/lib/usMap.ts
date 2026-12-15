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
  { label: 'California', viewBox: [-126, 117, 468, 292.8] },
  { label: 'Nevada', viewBox: [-10, 185, 292.5, 183] },
  { label: 'Rockies', viewBox: [166, 176, 312, 195.2] },
  { label: 'Heartland', viewBox: [448, 177, 292.5, 183] },
  { label: 'Great Lakes', viewBox: [463, 63, 292.5, 183] },
  { label: 'Mid-Atlantic', viewBox: [745, 199, 195, 122] },
  { label: 'Hawaii', viewBox: [187, 508, 175.5, 109.8] },
]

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

const routes: Record<string, string> = {
  'venice-marina': 'LA-23',
  'san-francisco-bay-bridge': 'I-80',
  'donner-pass': 'I-80',
  'quad-cities': 'I-74',
  clinton: 'US-30',
  'hoan-bridge': 'I-794',
  'byron-center': 'US-131',
  madison: 'US-12',
  'rehoboth-beach': 'DE-1',
  'indian-river-inlet': 'DE-1',
  'copper-mountain': 'CO-91',
  duluth: 'I-35',
  frisco: 'CO-9',
  'las-vegas-strip': 'SR-604',
  'jefferson-city': 'US-54',
  'lake-tahoe-east-shore': 'SR-431',
  'national-harbor': 'I-95',
  'nice-bridge': 'US-301',
  honolulu: 'HI-92',
  'osage-beach': 'US-54',
  rocheport: 'I-70',
  lewes: 'US-9',
  'tahoe-city': 'SR-89',
}

const landmarks: Array<[RegExp, string]> = [
  [/venice marina/i, 'LA-23'],
  [/hoan bridge/i, 'I-794'],
  [/byron center/i, 'US-131'],
  [/centennial bridge/i, 'US-67'],
  [/clinton .*bridge/i, 'US-30'],
  [/bay bridge east span/i, 'I-80'],
  [/lewis and clark bridge/i, 'I-265'],
  [/lincoln and kennedy/i, 'I-65'],
  [/mesaba avenue/i, 'MN-194'],
  [/pali highway/i, 'HI-61'],
  [/kalakaua/i, 'Kalakaua Av'],
]

export function routePlateFor(
  stateSlug: string,
  locationSlug: string,
  cameraTitle: string,
) {
  const stateAbbr =
    US_STATES.find((state) => state.slug === stateSlug)?.abbr ??
    stateSlug.toUpperCase()
  const match = /\b(I|US|SR|HWY)[ -]*(\d{1,3}[a-z]?)\b/i.exec(cameraTitle)
  const route = match
    ? match[1].toUpperCase() + '-' + match[2].toUpperCase()
    : (landmarks.find(([pattern]) =>
        pattern.test(cameraTitle + ' ' + locationSlug.replaceAll('-', ' ')),
      )?.[1] ??
      (Object.hasOwn(routes, locationSlug) ? routes[locationSlug] : ''))
  return { stateAbbr, route }
}
