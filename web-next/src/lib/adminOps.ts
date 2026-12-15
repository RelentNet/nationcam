// The admin console's Ops tab: where each staff tool lives, and the fleet
// numbers it shows. Pure, so vitest covers every build configuration.

import type { AuthConfig, AuthEnv } from '@/lib/authConfig'
import type { Ad, StreamDetail, Video } from '@/lib/types'
import { streamPoster } from '@/lib/seo'
import { cameraStill } from '@/lib/stills'

export const DEFAULT_IDENTITY_ADMIN_URL = 'https://id.nationcam.com/if/admin/'
export const DEFAULT_COMMAND_URL = 'https://command.nationcam.com'
export const DEFAULT_ERRORS_URL = 'https://errors.relentnet.dev'
export const DEFAULT_ANALYTICS_URL = 'https://analytics.relentnet.dev'

/** An https:// or http:// URL's parsed form, or null for anything else. */
function parseHttpUrl(url: string | null | undefined): URL | null {
  const trimmed = url?.trim()
  if (!trimmed || !/^https?:\/\//i.test(trimmed)) return null
  try {
    const u = new URL(trimmed)
    return u.protocol === 'https:' || u.protocol === 'http:' ? u : null
  } catch {
    return null
  }
}

/** An env URL when it is a valid http(s):// URL (serialized), else the fallback. */
function envUrl(env: AuthEnv, key: string, fallback: string): string {
  const parsed = parseHttpUrl(env[key])
  return parsed ? parsed.href : fallback
}

/**
 * Whether the build signs in through the Logto fallback: `resolveAuthConfig`
 * then always asks for `prompt=consent`, which no `VITE_AUTH_AUTHORITY`
 * build does.
 */
export function usesLogtoFallback(config: Pick<AuthConfig, 'prompt'>): boolean {
  return config.prompt === 'consent'
}

/**
 * Authentik's admin console for an Authentik issuer such as
 * `https://id.nationcam.com/application/o/nationcam/`: `{origin}/if/admin/`.
 * Null for empty, invalid, or non-Authentik issuers.
 */
export function authentikAdminUrl(authority: string | null | undefined) {
  const parsed = parseHttpUrl(authority)
  if (!parsed || !parsed.pathname.includes('/application/o/')) return null
  return `${parsed.origin}/if/admin/`
}

export interface OpsLinks {
  /** Authentik's admin console; null when the build uses Logto or another OIDC provider. */
  identityAdmin: string | null
  command: string
  errors: string
  analytics: string
}

export function resolveOpsLinks(
  config: Pick<AuthConfig, 'authority' | 'prompt'>,
  env: AuthEnv,
): OpsLinks {
  return {
    identityAdmin: usesLogtoFallback(config)
      ? null
      : authentikAdminUrl(config.authority),
    command: envUrl(env, 'VITE_COMMAND_URL', DEFAULT_COMMAND_URL),
    errors: envUrl(env, 'VITE_ERRORS_URL', DEFAULT_ERRORS_URL),
    analytics: envUrl(env, 'VITE_ANALYTICS_URL', DEFAULT_ANALYTICS_URL),
  }
}

export interface FleetSnapshot {
  camerasActive: number
  camerasDown: number
  camerasPending: number
  streamsRunning: number
  streamsTotal: number
  adsRunning: number
}

/** An ad that is switched on and inside its start/end window at `now`. */
export function adIsRunning(
  ad: Pick<Ad, 'enabled' | 'starts_at' | 'ends_at'>,
  now: number,
): boolean {
  if (!ad.enabled) return false
  if (ad.starts_at && Date.parse(ad.starts_at) > now) return false
  if (ad.ends_at && Date.parse(ad.ends_at) <= now) return false
  return true
}

/* ──── Cameras list: filter pills ──── */

export type CameraFilter = 'all' | 'public' | 'private' | 'pending' | 'off'

export const CAMERA_FILTERS: Array<{ value: CameraFilter; label: string }> = [
  { value: 'all', label: 'All' },
  { value: 'public', label: 'Public' },
  { value: 'private', label: 'Private' },
  { value: 'pending', label: 'Pending' },
  { value: 'off', label: 'Paused / Off' },
]

type FilterableCamera = Pick<
  Video,
  'status' | 'visibility' | 'sublocation_visibility'
>

/** Private by its own switch or its location's, as the API hides it. */
export function matchesCameraFilter(
  v: FilterableCamera,
  filter: CameraFilter,
): boolean {
  const isPrivate =
    v.visibility === 'private' || v.sublocation_visibility === 'private'
  switch (filter) {
    case 'all':
      return true
    case 'public':
      return !isPrivate
    case 'private':
      return isPrivate
    case 'pending':
      return v.status === 'pending'
    case 'off':
      return v.status === 'paused' || v.status === 'inactive'
  }
}

export function cameraFilterCounts(
  videos: Array<FilterableCamera>,
): Record<CameraFilter, number> {
  const counts = { all: 0, public: 0, private: 0, pending: 0, off: 0 }
  for (const v of videos)
    for (const f of CAMERA_FILTERS)
      if (matchesCameraFilter(v, f.value)) counts[f.value]++
  return counts
}

/* ──── Cameras list: thumbnail and public page ──── */

type LinkableCamera = Pick<
  Video,
  | 'status'
  | 'slug'
  | 'state_slug'
  | 'sublocation_slug'
  | 'visibility'
  | 'sublocation_visibility'
>

/**
 * The camera's page on the site, or null when it has none to open: not live,
 * private (by its own switch or its location's), or without a location.
 */
export function cameraPublicPath(v: LinkableCamera): string | null {
  if (v.status !== 'active' || matchesCameraFilter(v, 'private')) return null
  if (!v.state_slug || !v.sublocation_slug || !v.slug) return null
  return `/locations/${v.state_slug}/${v.sublocation_slug}/${v.slug}`
}

/**
 * Where a live camera's thumbnail can be read, best first: the API's
 * 320px still for a camera with a public page (watermarked, cached, and the
 * only still an outside stream has without hotlinking its publisher), then
 * the still beside the stored source. Empty for a camera that is not live.
 */
export function cameraThumbUrls(
  v: LinkableCamera & Pick<Video, 'src' | 'still_src'>,
): Array<string> {
  if (v.status !== 'active') return []
  const urls: Array<string> = []
  if (cameraPublicPath(v))
    urls.push(cameraStill(v.state_slug!, v.sublocation_slug!, v.slug, 320))
  const raw = streamPoster(v.src, true, v.still_src || undefined)
  if (raw) urls.push(raw)
  return urls
}

/* ──── Ads list: state, filter pills, click destination ──── */

export type AdState = 'running' | 'scheduled' | 'ended' | 'paused'

/** Where an ad is in its life at `now`: switched off wins over its window. */
export function adState(
  ad: Pick<Ad, 'enabled' | 'starts_at' | 'ends_at'>,
  now: number,
): AdState {
  if (!ad.enabled) return 'paused'
  if (ad.starts_at && Date.parse(ad.starts_at) > now) return 'scheduled'
  if (ad.ends_at && Date.parse(ad.ends_at) <= now) return 'ended'
  return 'running'
}

export type AdFilter = 'all' | 'active' | 'preroll' | 'banner' | 'paused'

export const AD_FILTERS: Array<{ value: AdFilter; label: string }> = [
  { value: 'all', label: 'All' },
  { value: 'active', label: 'Active' },
  { value: 'preroll', label: 'Pre-roll' },
  { value: 'banner', label: 'Banners' },
  { value: 'paused', label: 'Paused' },
]

type FilterableAd = Pick<Ad, 'enabled' | 'starts_at' | 'ends_at' | 'type'>

/** "Paused" is every ad not serving now: switched off, not started, or over. */
export function matchesAdFilter(
  ad: FilterableAd,
  filter: AdFilter,
  now: number,
): boolean {
  switch (filter) {
    case 'all':
      return true
    case 'active':
      return adIsRunning(ad, now)
    case 'paused':
      return !adIsRunning(ad, now)
    case 'preroll':
      return ad.type === 'preroll_video'
    case 'banner':
      return ad.type === 'banner_html'
  }
}

export function adFilterCounts(
  ads: Array<FilterableAd>,
  now: number,
): Record<AdFilter, number> {
  const counts = { all: 0, active: 0, preroll: 0, banner: 0, paused: 0 }
  for (const a of ads)
    for (const f of AD_FILTERS)
      if (matchesAdFilter(a, f.value, now)) counts[f.value]++
  return counts
}

/**
 * The site an ad's click goes to, for display: the host without `www.`
 * ("relentnet.com"). Null for an empty, relative or non-http(s) address, so a
 * `javascript:` URL is never shown as if it were a destination.
 */
export function adDisplayDomain(
  clickUrl: string | null | undefined,
): string | null {
  const parsed = parseHttpUrl(clickUrl)
  return parsed ? parsed.hostname.replace(/^www\./i, '') : null
}

/* ──── Streams: problems first ──── */

/** 0 = failed, 1 = not running for another reason, 2 = running. */
function streamRank(s: Pick<StreamDetail, 'status'>): number {
  return s.status === 'running' ? 2 : s.status === 'failed' ? 0 : 1
}

/** A copy sorted failed, then otherwise stopped, then running; by name within. */
export function sortStreamsByHealth<
  T extends Pick<StreamDetail, 'status' | 'name'>,
>(streams: Array<T>): Array<T> {
  return [...streams].sort(
    (a, b) => streamRank(a) - streamRank(b) || a.name.localeCompare(b.name),
  )
}

export function formatUptime(seconds: number): string {
  if (seconds <= 0) return 'not started'
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (h > 0) return `${h}h ${m}m uptime`
  if (m > 0) return `${m}m uptime`
  return `${seconds}s uptime`
}

/* ──── Ops: what needs a person ──── */

export interface AttentionItem {
  /** The console section that fixes it (an `AdminTab`). */
  tab: 'streams' | 'review' | 'cameras' | 'submissions'
  text: string
  cta: string
}

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`

/** Real problems only, worst first; empty when everything is fine. */
export function attentionItems(
  snap: FleetSnapshot,
  pendingReview: number,
  openLeads: number,
): Array<AttentionItem> {
  const items: Array<AttentionItem> = []
  const down = snap.streamsTotal - snap.streamsRunning
  if (down > 0)
    items.push({
      tab: 'streams',
      text: `${down} of ${plural(snap.streamsTotal, 'stream', 'streams')} down`,
      cta: 'Inspect streams',
    })
  if (pendingReview > 0)
    items.push({
      tab: 'review',
      text: `${pendingReview} waiting in the review queue`,
      cta: 'Review queue',
    })
  if (snap.camerasDown > 0)
    items.push({
      tab: 'cameras',
      text: `${plural(snap.camerasDown, 'camera', 'cameras')} paused or off`,
      cta: 'Filter cameras',
    })
  if (openLeads > 0)
    items.push({
      tab: 'submissions',
      text: `${plural(openLeads, 'open lead', 'open leads')} in the inbox`,
      cta: 'Open inbox',
    })
  return items
}

export function fleetSnapshot(
  videos: Array<Pick<Video, 'status'>>,
  streams: Array<Pick<StreamDetail, 'status'>>,
  ads: Array<Pick<Ad, 'enabled' | 'starts_at' | 'ends_at'>>,
  now: number,
): FleetSnapshot {
  const count = <T>(xs: Array<T>, f: (x: T) => boolean) => xs.filter(f).length
  return {
    camerasActive: count(videos, (v) => v.status === 'active'),
    camerasDown: count(
      videos,
      (v) => v.status === 'paused' || v.status === 'inactive',
    ),
    camerasPending: count(videos, (v) => v.status === 'pending'),
    streamsRunning: count(streams, (s) => s.status === 'running'),
    streamsTotal: streams.length,
    adsRunning: count(ads, (a) => adIsRunning(a, now)),
  }
}
