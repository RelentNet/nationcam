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
 * Locations cleared for paid sponsorship, as `state/location` slug prefixes.
 * A location with a host website is cleared too (see `isSponsorable`).
 */
export const CLEARED_SPONSOR_LOCATIONS = [
  'louisiana/venice-marina',
  'michigan/all-in-pickleball',
]

/** A host that is a road agency or another public body, never a partner. */
const PUBLIC_AGENCY = /\.gov(\/|:|$)|\bdot\b|511|department of transportation/i

/**
 * Whether a sponsor may be sold on this camera. Only partner cameras: ones at
 * a cleared location, or at a location whose host has its own website. A state
 * DOT road feed is somebody else's stream with no host of ours, so it is never
 * offered for sponsorship.
 */
export function isSponsorable(cam: WallCamera): boolean {
  const { host_name: name, host_url: url } = cam.sublocation
  if (PUBLIC_AGENCY.test(url || '') || PUBLIC_AGENCY.test(name || '')) {
    return false
  }
  const key = `${cam.stateSlug}/${cam.sublocation.slug}`
  return (
    CLEARED_SPONSOR_LOCATIONS.some((p) => key.startsWith(p)) || Boolean(url)
  )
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
