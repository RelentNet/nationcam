/**
 * The home page's Live Wall: which cameras go on it, and what the action rail
 * offers beside the one on the main screen. Pure, so the server render and
 * the browser pick the same wall.
 */
import type { State, Sublocation, Video } from '@/lib/types'
import type { MapCameraItem } from '@/lib/usMap'
import { streamPoster } from '@/lib/seo'

/** One main screen and five tiles. */
export const WALL_SIZE = 6

/** The home page's multiviewer strip and program bus: ten channels. */
export const FILMSTRIP_SIZE = 10

/** A camera with what the wall needs to link to it. */
export interface WallCamera {
  video: Video
  stateSlug: string
  sublocation: Sublocation
}

/**
 * The camera with its state and location, or null when it has no page of its
 * own (no location, or a state the catalogue did not return).
 */
export function wallCamera(
  video: Video,
  states: Array<State>,
  sublocations: Array<Sublocation>,
): WallCamera | null {
  const stateSlug = states.find((s) => s.state_id === video.state_id)?.slug
  const sublocation = sublocations.find(
    (s) => s.sublocation_id === video.sublocation_id,
  )
  return stateSlug && sublocation ? { video, stateSlug, sublocation } : null
}

/**
 * How good a camera looks on the wall, lowest first:
 *
 * - 0: a partner camera on our own streaming server (HD, and ours to show).
 * - 1: a view people come for (a skyline, a landmark, a mountain pass, the
 *   water), told from the names of the camera and its location.
 * - 2: everything else, which is mostly a state DOT's view of a road.
 *
 * ponytail: a keyword list, so a scenic camera with a plain name ranks as a
 * road. When that starts to matter, give cameras a staff-set rank in the API
 * and sort on that instead.
 */
const SCENIC =
  /\b(strip|bellagio|sphere|las vegas|bay bridge|golden gate|skyline|downtown|summit|pass|tahoe|mountain|ski|marina|harbor|beach|waikiki|lake|pier)\b/i

export function flagshipTier(cam: WallCamera): 0 | 1 | 2 {
  if (/^\/api\/hls\/\d+\/index\.m3u8$/.test(cam.video.src)) return 0
  return SCENIC.test(`${cam.video.title} ${cam.sublocation.name}`) ? 1 : 2
}

/**
 * Feeds whose stills often come back black or refused: Nevada DOT's
 * (`*.its.nv.gov`, also reached through nvroads.com). They fill the wall only
 * after every other camera with a still, so a healthy network never shows a
 * dead tile.
 */
const FLAKY_SOURCE =
  /^https?:\/\/([^/]*\.)?(its\.nv\.gov|nvroads\.com)(:\d+)?\//i

export function isFlakySource(video: Pick<Video, 'src'>): boolean {
  return FLAKY_SOURCE.test(video.src)
}

/**
 * The wall's cameras, main screen first.
 *
 * `lead` (the page's featured camera) takes the main screen when it is live
 * and has a page. The tiles are live cameras with a page and a still, best
 * looking first (`flagshipTier`) and most watched first within a tier (the
 * order of `ranked`): one from each state not on the wall yet, then the best
 * of the rest when there are fewer states than tiles.
 *
 * When that leaves the wall empty (no lead, and no live camera has a still),
 * the first live camera with a page takes the main screen, which plays the
 * stream and needs no still. A flaky source (`isFlakySource`) takes a tile
 * only when every other camera with a still is already on the wall. The wall never reads "no live camera" while the
 * network count beside it says there are some.
 */
export function pickWallCameras(
  lead: Video | null,
  ranked: Array<Video>,
  states: Array<State>,
  sublocations: Array<Sublocation>,
  size: number = WALL_SIZE,
): Array<WallCamera> {
  const wall: Array<WallCamera> = []
  const seen = new Set<number>()
  const add = (cam: WallCamera | null) => {
    if (!cam || wall.length >= size || seen.has(cam.video.video_id)) return
    seen.add(cam.video.video_id)
    wall.push(cam)
  }

  if (lead?.status === 'active') add(wallCamera(lead, states, sublocations))

  const candidates = ranked
    .filter((v) => v.status === 'active' && hasPoster(v))
    .map((v) => wallCamera(v, states, sublocations))
    .filter((c): c is WallCamera => c !== null)
    // Array.prototype.sort is stable: `ranked` order holds within a tier.
    .sort((a, b) => flagshipTier(a) - flagshipTier(b))
    .sort((a, b) => +isFlakySource(a.video) - +isFlakySource(b.video))

  const statesOnWall = new Set(wall.map((c) => c.stateSlug))
  for (const cam of candidates) {
    if (statesOnWall.has(cam.stateSlug) || isFlakySource(cam.video)) continue
    const before = wall.length
    add(cam)
    if (wall.length > before) statesOnWall.add(cam.stateSlug)
  }
  for (const cam of candidates) add(cam)

  if (wall.length === 0 && size > 0) {
    for (const v of ranked) {
      const cam = v.status === 'active' && wallCamera(v, states, sublocations)
      if (cam) return [cam]
    }
  }
  return wall
}

/** Whether a live camera has a still to show in a tile. */
export function hasPoster(video: Video): boolean {
  return streamPoster(video.src, true, video.poster_url) !== undefined
}

/**
 * The "Most watched" row: the first `size` cameras of `ranked` that have a
 * still, each with its true place in the ranking (so a tile's number agrees
 * with /cameras/popular even when a camera above it was left out). A camera
 * with no still is an empty black tile, so one is only used to fill the row
 * when fewer than `size` cameras have a still.
 */
export function pickMostWatched(
  ranked: Array<Video>,
  size: number,
): Array<{ video: Video; rank: number }> {
  const all = ranked.map((video, i) => ({ video, rank: i + 1 }))
  const withStill = all.filter((r) => hasPoster(r.video))
  if (withStill.length >= size) return withStill.slice(0, size)
  const fill = all.filter((r) => !hasPoster(r.video))
  return [...withStill, ...fill.slice(0, size - withStill.length)].sort(
    (a, b) => a.rank - b.rank,
  )
}

/**
 * Promote the tile at `index` to the main screen. The camera that was there
 * takes the tile's place, so no other tile moves.
 */
export function promote<T>(wall: Array<T>, index: number): Array<T> {
  if (index <= 0 || index >= wall.length) return wall
  const next = wall.slice()
  ;[next[0], next[index]] = [next[index], next[0]]
  return next
}

/* ──── What the rail offers ──── */

/**
 * The locations cleared for paid sponsorship, each as its exact
 * `state/location` slugs. The whole list: a location is added here by hand
 * once the right to sell a sponsor on its cameras is agreed.
 */
export const CLEARED_SPONSOR_LOCATIONS: ReadonlySet<string> = new Set([
  'louisiana/venice-marina',
  'michigan/all-in-pickleball-gym---byron-center',
])

/**
 * Whether a sponsor may be sold on this camera: only at a cleared location,
 * matched exactly. Nothing else is read. A host website is not permission (a
 * state DOT's traveller site is a host website too), and a slug that merely
 * starts like a cleared one is another place.
 */
export function isSponsorable(cam: {
  stateSlug: string
  sublocation: Pick<Sublocation, 'slug'>
}): boolean {
  const key = `${cam.stateSlug.trim()}/${cam.sublocation.slug.trim()}`
  return CLEARED_SPONSOR_LOCATIONS.has(key.toLowerCase())
}

/** Sponsorship, per camera per month: shared with one other sponsor. */
export const SPONSOR_SHARED_MONTHLY = 150
/** Sponsorship, per camera per month: the only sponsor. */
export const SPONSOR_EXCLUSIVE_MONTHLY = 300

export interface WallOffer {
  kind: 'sponsor' | 'host'
  title: string
  text: string
  to: '/contact' | '/free-camera'
}

/** The rail's offer for the camera on the main screen. */
export function wallOffer(cam: WallCamera | null): WallOffer {
  if (cam && isSponsorable(cam)) {
    return {
      kind: 'sponsor',
      title: `Sponsor this camera, from $${SPONSOR_SHARED_MONTHLY}/mo`,
      text: 'Your 10-second video plays before this live feed, with a tracked link to your business.',
      to: '/contact',
    }
  }
  return {
    kind: 'host',
    title: 'Host a free camera',
    text: 'Have a view worth watching? We supply the camera and give it a public page.',
    to: '/free-camera',
  }
}

/** The live network, counted from the catalogue: cameras and states. */
export function networkStat(videos: Array<Video>): {
  cameras: number
  states: number
} {
  const live = videos.filter((v) => v.status === 'active')
  return {
    cameras: live.length,
    states: new Set(live.map((v) => v.state_id)).size,
  }
}

/* ──── The map ──── */

/** Where a camera stands, as the map and the program monitor need it. */
export interface MapSource {
  video: Video
  stateSlug: string
  sublocation: Pick<Sublocation, 'slug' | 'name' | 'lat' | 'lng'>
}

/**
 * A camera as a map pin, or null when its location has no coordinates (it
 * cannot be placed, so it is left off the map rather than guessed).
 */
export function mapCamera(cam: MapSource): MapCameraItem | null {
  const { lat, lng } = cam.sublocation
  if (lat == null || lng == null || !Number.isFinite(lat + lng)) return null
  return {
    id: cam.video.video_id,
    title: cam.video.title,
    slug: cam.video.slug,
    stateSlug: cam.stateSlug,
    stateName: cam.video.state_name,
    locationSlug: cam.sublocation.slug,
    locationName: cam.sublocation.name,
    lat,
    lng,
    poster: streamPoster(cam.video.src, true, cam.video.poster_url) ?? null,
    status: cam.video.status,
    sponsorable: isSponsorable(cam),
  }
}

/** "29.2766° N · 89.3564° W", or '' when the location has no coordinates. */
export function formatCoords(lat: number | null, lng: number | null): string {
  if (lat == null || lng == null) return ''
  const part = (v: number, pos: string, neg: string) =>
    `${Math.abs(v).toFixed(4)}° ${v >= 0 ? pos : neg}`
  return `${part(lat, 'N', 'S')} · ${part(lng, 'E', 'W')}`
}
