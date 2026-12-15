/**
 * The home page's Live Wall: which cameras go on it, and what the action rail
 * offers beside the one on the main screen. Pure, so the server render and
 * the browser pick the same wall.
 */
import type { State, Sublocation, Video } from '@/lib/types'
import { streamPoster } from '@/lib/seo'

/** One main screen and five tiles. */
export const WALL_SIZE = 6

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
 * The wall's cameras, main screen first.
 *
 * `lead` (the page's featured camera) takes the main screen when it is live
 * and has a page. The tiles are live cameras with a page and a still, taken in
 * the order of `ranked` (most watched first): one from each state not on the
 * wall yet, then the best of the rest when there are fewer states than tiles.
 *
 * When that leaves the wall empty (no lead, and no live camera has a still),
 * the first live camera with a page takes the main screen, which plays the
 * stream and needs no still. The wall never reads "no live camera" while the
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
    .filter(
      (v) =>
        v.status === 'active' &&
        streamPoster(v.src, true, v.poster_url) !== undefined,
    )
    .map((v) => wallCamera(v, states, sublocations))
    .filter((c): c is WallCamera => c !== null)

  const statesOnWall = new Set(wall.map((c) => c.stateSlug))
  for (const cam of candidates) {
    if (statesOnWall.has(cam.stateSlug)) continue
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
export function isSponsorable(cam: WallCamera): boolean {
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
