/**
 * The camera directories' instant filter (/locations, /cameras/popular): a
 * search box and one state pill. Pure, so it is tested without a browser. It
 * never reorders: a ranked list stays ranked.
 */
import type { Video } from '@/lib/types'

/** Whether a camera's title, location or state contains the query. */
export function matchesCamera(video: Video, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return [video.title, video.sublocation_name, video.state_name].some((s) =>
    (s || '').toLowerCase().includes(q),
  )
}

/** The cameras that match the query and, unless `all`, are in that state. */
export function filterCameras<T extends Video>(
  videos: Array<T>,
  query: string,
  stateId: number | 'all',
): Array<T> {
  return videos.filter(
    (v) =>
      (stateId === 'all' || v.state_id === stateId) && matchesCamera(v, query),
  )
}

/** Cameras per state id. */
export function countByState(videos: Array<Video>): Map<number, number> {
  const counts = new Map<number, number>()
  for (const v of videos) {
    counts.set(v.state_id, (counts.get(v.state_id) ?? 0) + 1)
  }
  return counts
}

/** "1 camera", "12 cameras". */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`
}
