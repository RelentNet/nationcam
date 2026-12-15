import { Link } from '@tanstack/react-router'
import {
  ArrowRight,
  Maximize2,
  Pause,
  Play,
  Repeat,
  Sunrise,
  Sunset,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { Frame } from '@/lib/types'
import { afterLoadIdle } from '@/lib/afterLoadIdle'
import { archiveStill } from '@/lib/stills'
import {
  THUMB_WINDOW_RADIUS,
  THUMB_WINDOW_WHOLE,
  clampFrameIndex,
  indexAtScroll,
  spacerWidth,
  thumbWindow,
} from '@/lib/thumbWindow'
import { usePrivateImages } from '@/hooks/usePrivateImages'
import { SectionTitle } from '@/components/viewing/Chrome'
import FrameConditionsRow from '@/components/FrameConditionsRow'

/** A `Frame` that also knows whether it came from yesterday's archive. */
export interface StripFrame extends Frame {
  yesterday?: boolean
}

/** "14:15" → 855 (minutes since midnight). */
function frameMinutes(time: string): number {
  const [h, m] = time.split(':').map(Number)
  return h * 60 + m
}

/** "6:42 AM" → 402. Returns null for anything that doesn't parse — the
 *  weather API's sunrise/sunset are always this shape, but a camera with no
 *  weather data passes undefined through here. */
function clockMinutes(label: string | null | undefined): number | null {
  if (!label) return null
  const m = /^(\d{1,2}):(\d{2})\s*(AM|PM)$/i.exec(label.trim())
  if (!m) return null
  let hours = Number(m[1]) % 12
  if (m[3].toUpperCase() === 'PM') hours += 12
  return hours * 60 + Number(m[2])
}

/** Index of the frame closest to a clock time, or null with no frames. */
function nearestFrameIndex(
  frames: Array<StripFrame>,
  targetMinutes: number | null,
): number | null {
  if (targetMinutes == null || frames.length === 0) return null
  let best = 0
  let bestDelta = Infinity
  frames.forEach((frame, i) => {
    const delta = Math.abs(frameMinutes(frame.time) - targetMinutes)
    if (delta < bestDelta) {
      bestDelta = delta
      best = i
    }
  })
  return best
}

/** "14:15" → "2:15 PM". */
function timeLabel(time: string): string {
  const [h, m] = time.split(':').map(Number)
  const period = h >= 12 ? 'PM' : 'AM'
  const hour12 = h % 12 === 0 ? 12 : h % 12
  return `${hour12}:${String(m).padStart(2, '0')} ${period}`
}

const THUMB_W = 96
const THUMB_H = 54
const PREVIEW_W = 800
const PREVIEW_H = 450

/** The thumbnail row as laid out below: a 96px image in a 1px border, `gap-2`
 *  between two, `px-5` before the first. `thumbWindow`'s spacers and the
 *  scroll arithmetic depend on these matching the class names. */
const THUMB_LAYOUT = { width: THUMB_W + 2, gap: 8, pad: 20 }

/** Speeds the timelapse can play at, in frames per second. A dense day (a
 *  camera photographed every 1 or 5 minutes, DAN-208) also gets `DENSE_SPEED`:
 *  1,440 stills at 8 a second would take three minutes. */
const SPEEDS: ReadonlyArray<number> = [2, 4, 8]
const DENSE_SPEED = 24
const DENSE_SPEEDS: ReadonlyArray<number> = [...SPEEDS, DENSE_SPEED]
const DEFAULT_SPEED = 4

/** While playing, preload this many frames ahead, capped at this many
 *  concurrent image loads. */
const PRELOAD_AHEAD = 6
const MAX_IN_FLIGHT = 10

/** Member mode: around the scrub position, keep this many thumbnails loaded
 *  on each side, and the frame before it at preview size. */
const MEMBER_THUMB_RADIUS = 6
const MEMBER_PREVIEW_BEHIND = 1

/**
 * Turns the strip into the signed-in member's viewer
 * (`/dashboard/cameras/$videoId`): frame URLs are the bearer-authenticated
 * `/api/private/videos/{id}/frames/...` ones, which an `<img>` cannot load by
 * itself, so every image is fetched with the token and shown from an object
 * URL (`usePrivateImages`), and only the frames near the scrub position are
 * fetched. The page supplies its own heading and day picker, so the strip
 * renders no section head and no public archive link. A frame that carries
 * `conditions` (the member frame list asked for with them) gets a conditions
 * line under the picture (`FrameConditionsRow`); the public strip never
 * renders one.
 */
export interface MemberStrip {
  getToken: () => Promise<string | null>
  /** The day the frames are from, for labels ("Sat, Sep 26"). */
  dayLabel: string
  /** Open the selected still full size; adds the control when set. */
  onOpen?: (frame: StripFrame) => void
}

interface StripBaseProps {
  /** Names the place in headings and alt text (a member passes the camera title). */
  sublocationName: string
  frames: Array<StripFrame>
  /** From the sublocation's weather, e.g. "6:42 AM" — undefined/null skips the mark. */
  sunrise?: string | null
  sunset?: string | null
}

interface PublicStripProps extends StripBaseProps {
  stateSlug: string
  sublocationSlug: string
  cameraSlug: string
  /** The archive page: the frames are one named day ("Sat, Sep 26"), so the
   *  strip drops its own heading and archive link and labels itself by day. */
  dayLabel?: string
  member?: undefined
}

interface MemberStripProps extends StripBaseProps {
  member: MemberStrip
}

type SnapshotStripProps = PublicStripProps | MemberStripProps

/**
 * "Today at <sublocation>" (or "Last 24 hours at <sublocation>" once
 * yesterday's frames are included): a scrubbable, playable strip of the
 * camera's archived stills. A range slider and a thumbnail strip both drive
 * the same selected index; sunrise/sunset get a small badge on the closest
 * frame when the weather data has those times. With two or more frames, a
 * Play/Pause button runs the strip forward as a timelapse. Renders nothing
 * when there are no frames yet (a brand-new camera, or before the first
 * capture).
 *
 * With `member` set it is the same viewer over one day of a member's
 * bearer-authenticated stills — see `MemberStrip`.
 */
export default function SnapshotStrip(props: SnapshotStripProps) {
  if (props.frames.length === 0) return null
  return <SnapshotViewer {...props} />
}

function SnapshotViewer(props: SnapshotStripProps) {
  const { sublocationName, frames, sunrise, sunset, member } = props
  // The one named day the frames are from, when the page says so.
  const dayLabel = member ? member.dayLabel : props.dayLabel
  const [selection, setIndex] = useState(frames.length - 1)
  // A shorter list can arrive without a remount. Use a valid index on this
  // render and forget the old selection so it won't return as the list grows.
  const index = clampFrameIndex(selection, frames.length)
  if (selection !== index) setIndex(index)
  const [playing, setPlaying] = useState(false)
  const [loop, setLoop] = useState(false)
  const [speed, setSpeed] = useState(DEFAULT_SPEED)
  // Where the thumbnail row was scrolled to by hand since the selection last
  // changed; null/stale means the row is windowed around the selection.
  const [scrolled, setScrolled] = useState<{
    forIndex: number
    center: number
  } | null>(null)

  // The thumbnail row is ~25 full-size archive stills (~190 KB each) that
  // `loading="lazy"` still fetches at once (a horizontal strip sits inside the
  // lazy-load margin), so they wait for the page to load first (DAN-239).
  const [thumbsReady, setThumbsReady] = useState(false)
  useEffect(() => {
    afterLoadIdle(() => setThumbsReady(true))
  }, [])

  const preloadedRef = useRef<Set<string>>(new Set())
  const inFlightRef = useRef(0)

  const isMember = member != null
  const playable = frames.length >= 2
  const hasYesterday = frames.some((f) => f.yesterday)

  // Advance one frame at `speed` fps while playing.
  useEffect(() => {
    if (!playing || !playable) return
    const id = window.setInterval(() => {
      setIndex((i) => (i < frames.length - 1 ? i + 1 : i))
    }, 1000 / speed)
    return () => window.clearInterval(id)
  }, [playing, playable, speed, frames.length])

  // Stop at the last frame, or loop back to the start.
  useEffect(() => {
    if (!playing || index < frames.length - 1) return
    if (loop) {
      setIndex(0)
    } else {
      setPlaying(false)
    }
  }, [playing, index, loop, frames.length])

  // Preload a few frames ahead so playback doesn't stutter, capped at
  // MAX_IN_FLIGHT concurrent image loads.
  useEffect(() => {
    // Member frames need the bearer token: `usePrivateImages` below loads them.
    if (!playing || isMember) return
    for (
      let i = index + 1;
      i <= Math.min(index + PRELOAD_AHEAD, frames.length - 1);
      i++
    ) {
      const frame = frames[i]
      if (preloadedRef.current.has(frame.url)) continue
      if (inFlightRef.current >= MAX_IN_FLIGHT) break
      preloadedRef.current.add(frame.url)
      inFlightRef.current += 1
      const img = new Image()
      img.onload = img.onerror = () => {
        inFlightRef.current -= 1
      }
      img.src = archiveStill(frame.url, 640)
    }
  }, [playing, index, frames, isMember])

  // Member mode: the frames to hold as object URLs — the selected one first,
  // then the next few at preview size (what the public strip preloads while
  // playing), then the thumbnails either side of it.
  const memberPaths: Array<string> = []
  const heldPreviewRef = useRef<string | null>(null)
  if (isMember) {
    const last = frames.length - 1
    memberPaths.push(archiveStill(frames[index].url, 640))
    for (
      let i = Math.max(0, index - MEMBER_PREVIEW_BEHIND);
      i <= Math.min(index + PRELOAD_AHEAD, last);
      i++
    ) {
      if (i !== index) memberPaths.push(archiveStill(frames[i].url, 640))
    }
    for (
      let i = Math.max(0, index - MEMBER_THUMB_RADIUS);
      i <= Math.min(index + MEMBER_THUMB_RADIUS, last);
      i++
    ) {
      memberPaths.push(archiveStill(frames[i].url, 320))
    }
    // The preview on screen stays wanted until its replacement has loaded.
    if (heldPreviewRef.current) memberPaths.push(heldPreviewRef.current)
  }
  const {
    urls: memberUrls,
    failed: memberFailed,
    retry: retryMember,
  } = usePrivateImages(memberPaths, member?.getToken)

  // A dense day renders only the thumbnails near an anchor (`thumbWindow`):
  // the selected still, or where the row was scrolled to by hand since.
  const anchor =
    scrolled && scrolled.forIndex === index ? scrolled.center : index
  const win = thumbWindow(frames.length, anchor)
  const windowed = win.windowed

  // Keep the selected thumbnail in view: in member mode since only the ones
  // around it are loaded, and on a dense day since only the ones around it
  // are rendered. Scrolls the strip itself, never the page.
  const containerRef = useRef<HTMLDivElement>(null)
  const thumbRowRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!isMember && !windowed) return
    const row = thumbRowRef.current
    const thumb = row?.querySelector<HTMLElement>(`[data-thumb="${index}"]`)
    if (!row || !thumb) return
    const rowBox = row.getBoundingClientRect()
    const box = thumb.getBoundingClientRect()
    row.scrollLeft += box.left - rowBox.left - (rowBox.width - box.width) / 2
  }, [isMember, windowed, index, frames.length])

  const sunriseIndex = nearestFrameIndex(frames, clockMinutes(sunrise))
  const sunsetIndex = nearestFrameIndex(frames, clockMinutes(sunset))
  const selected = frames[index]

  // Member mode: show the selected frame once it has loaded; until then the
  // previous one stays up, so scrubbing and playback never flash empty.
  const selectedPath = archiveStill(selected.url, 640)
  if (isMember && memberUrls.has(selectedPath)) {
    heldPreviewRef.current = selectedPath
  }
  // A still that failed to load must never show as the previous one under the
  // new time: the failure is shown instead, and tried once more each time the
  // frame is selected again (and from its Retry button).
  const selectedFailed = isMember && memberFailed.has(selectedPath)
  useEffect(() => {
    if (isMember) retryMember(selectedPath)
  }, [isMember, selectedPath, retryMember])
  const memberPreview = heldPreviewRef.current
    ? memberUrls.get(heldPreviewRef.current)
    : undefined
  const speeds = frames.length > THUMB_WINDOW_WHOLE ? DENSE_SPEEDS : SPEEDS
  const selectedAlt = `${sublocationName} at ${timeLabel(selected.time)}${selected.yesterday ? ' (yesterday)' : ''}`

  function openSelected() {
    setPlaying(false)
    member?.onOpen?.(selected)
  }

  function togglePlay() {
    if (!playable) return
    if (!playing && index === frames.length - 1) setIndex(0)
    setPlaying((p) => !p)
  }

  // A dense day: scrolling the row by hand moves the window with it, so the
  // row never shows an empty stretch. Small moves change nothing.
  function handleThumbScroll(event: React.UIEvent<HTMLDivElement>) {
    if (!windowed) return
    const row = event.currentTarget
    const center = indexAtScroll(
      row.scrollLeft,
      row.clientWidth,
      frames.length,
      THUMB_LAYOUT,
    )
    setScrolled((prev) => {
      const current = prev && prev.forIndex === index ? prev.center : index
      return Math.abs(center - current) >= THUMB_WINDOW_RADIUS / 2
        ? { forIndex: index, center }
        : prev
    })
  }

  function selectThumb(i: number) {
    setIndex(i)
    // On a dense day the clicked thumbnail is unmounted once the selection
    // moves far enough away, which would drop keyboard focus out of the
    // strip; hold it on the strip itself instead.
    if (windowed) containerRef.current?.focus()
  }

  function stepBy(delta: number) {
    setIndex((i) => clampFrameIndex(i + delta, frames.length))
  }

  // Space toggles play, arrow keys step one frame — but only while focus is
  // inside the strip, and only if we own the key: stopPropagation keeps
  // useArrowKeyNav's prev/next camera shortcuts from also firing.
  function handleKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
      return
    }
    if (event.key === ' ' || event.key === 'Spacebar') {
      event.preventDefault()
      event.stopPropagation()
      togglePlay()
    } else if (event.key === 'ArrowLeft') {
      event.preventDefault()
      event.stopPropagation()
      stepBy(-1)
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      event.stopPropagation()
      stepBy(1)
    }
  }

  return (
    <section
      aria-label={
        dayLabel
          ? `Stills at ${sublocationName} on ${dayLabel}`
          : hasYesterday
            ? `Last 24 hours of stills at ${sublocationName}`
            : `Today's stills at ${sublocationName}`
      }
    >
      {!props.member && !props.dayLabel && (
        <SectionTitle
          title={`${hasYesterday ? 'Last 24 hours at' : 'Today at'} ${sublocationName}`}
          aside={
            <Link
              to="/locations/$slug/$sublocationSlug/$cameraSlug/archive"
              params={{
                slug: props.stateSlug,
                sublocationSlug: props.sublocationSlug,
                cameraSlug: props.cameraSlug,
              }}
              className="inline-flex items-center gap-1 text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
            >
              Browse the archive <ArrowRight size={14} aria-hidden="true" />
            </Link>
          }
        />
      )}

      <div
        ref={containerRef}
        tabIndex={0}
        onKeyDown={handleKeyDown}
        className="overflow-hidden rounded-[2px] border border-border bg-surface0"
      >
        <div className="relative aspect-video bg-crust">
          {!member ? (
            <picture key={selected.url}>
              {/* 640 is the widest resized copy; a paused still on a wide
                  screen gets the frame as captured. Playback stays on 640,
                  which is what the preloader fetched. */}
              {!playing && (
                <source media="(min-width: 1024px)" srcSet={selected.url} />
              )}
              <img
                src={archiveStill(selected.url, 640)}
                alt={selectedAlt}
                width={PREVIEW_W}
                height={PREVIEW_H}
                loading="lazy"
                className="h-full w-full object-cover"
              />
            </picture>
          ) : (
            <>
              {selectedFailed ? (
                <div
                  role="alert"
                  className="flex h-full flex-col items-center justify-center gap-3 px-4 text-center"
                >
                  <p className="mb-0 text-sm text-subtext1">
                    The {timeLabel(selected.time)} still could not be loaded.
                  </p>
                  <button
                    type="button"
                    onClick={() => retryMember(selectedPath)}
                    className="rounded-[2px] border border-border px-3 py-1.5 text-sm font-medium text-text transition-colors hover:bg-surface1"
                  >
                    Try again
                  </button>
                </div>
              ) : memberPreview ? (
                <img
                  src={memberPreview}
                  alt={selectedAlt}
                  width={PREVIEW_W}
                  height={PREVIEW_H}
                  className="h-full w-full object-cover"
                />
              ) : (
                <div className="flex h-full items-center justify-center text-sm text-subtext1">
                  Loading…
                </div>
              )}
              {member.onOpen && !selectedFailed && (
                <button
                  type="button"
                  onClick={openSelected}
                  aria-label={`Open the ${timeLabel(selected.time)} still full size`}
                  className="group absolute inset-0 cursor-zoom-in focus:outline-none"
                >
                  <span className="absolute top-3 right-3 inline-flex items-center gap-1.5 rounded-[2px] bg-black/70 px-2 py-1 text-xs font-medium text-white transition-colors group-hover:bg-black/80 group-focus-visible:ring-2 group-focus-visible:ring-accent">
                    <Maximize2 size={12} /> Full size
                  </span>
                </button>
              )}
            </>
          )}
        </div>

        {member && <FrameConditionsRow frame={selected} />}

        <div className="px-5 py-4">
          <div className="mb-3 flex items-center justify-between text-text">
            <span className="flex items-baseline gap-2">
              <span className="num text-lg leading-none font-medium">
                {timeLabel(selected.time)}
              </span>
              {selected.yesterday && (
                <span className="text-xs text-subtext1">Yesterday</span>
              )}
              <span className="num text-xs text-subtext1">
                {index + 1} of {frames.length}
              </span>
            </span>
            {(sunriseIndex === index || sunsetIndex === index) && (
              <span className="inline-flex items-center gap-1 text-xs text-subtext1">
                {sunriseIndex === index ? (
                  <>
                    <Sunrise size={13} className="text-accent" /> Sunrise
                  </>
                ) : (
                  <>
                    <Sunset size={13} className="text-accent" /> Sunset
                  </>
                )}
              </span>
            )}
          </div>

          <div className="flex items-center gap-3">
            {playable && (
              <button
                type="button"
                onClick={togglePlay}
                aria-label={
                  playing
                    ? 'Pause timelapse'
                    : dayLabel
                      ? `Play ${dayLabel} as a timelapse`
                      : 'Play last 24 hours as a timelapse'
                }
                className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[2px] bg-accent text-on-accent transition-colors hover:bg-accent-hover"
              >
                {playing ? (
                  <Pause size={16} fill="currentColor" />
                ) : (
                  <Play size={16} fill="currentColor" className="ml-0.5" />
                )}
              </button>
            )}
            <input
              type="range"
              min={0}
              max={frames.length - 1}
              step={1}
              value={index}
              onChange={(e) => setIndex(Number(e.target.value))}
              className="snapshot-scrubber w-full"
              aria-label={
                dayLabel
                  ? `Scrub through the stills from ${dayLabel}`
                  : hasYesterday
                    ? 'Scrub through the last 24 hours of stills'
                    : "Scrub through today's stills"
              }
            />
          </div>

          {playable && (
            <div className="num mt-2 flex items-center justify-end gap-3 text-xs text-subtext1">
              <button
                type="button"
                onClick={() => setLoop((l) => !l)}
                aria-pressed={loop}
                aria-label={loop ? 'Disable loop' : 'Enable loop'}
                className={`inline-flex h-8 items-center gap-1 rounded-[2px] px-2 transition-colors ${
                  loop ? 'bg-surface2 text-text' : 'hover:text-text'
                }`}
              >
                <Repeat size={13} /> Loop
              </button>
              <div
                role="group"
                aria-label="Playback speed"
                className="flex items-center gap-1"
              >
                {speeds.map((s) => (
                  <button
                    key={s}
                    type="button"
                    onClick={() => setSpeed(s)}
                    aria-pressed={speed === s}
                    aria-label={`${s}× speed`}
                    className={`h-8 min-w-8 rounded-[2px] px-2 transition-colors ${
                      speed === s ? 'bg-surface2 text-text' : 'hover:text-text'
                    }`}
                  >
                    {s}×
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>

        <div
          ref={thumbRowRef}
          onScroll={handleThumbScroll}
          className="flex gap-2 overflow-x-auto border-t border-border px-5 py-3"
        >
          {win.before > 0 && (
            <span
              aria-hidden="true"
              className="block shrink-0"
              style={{ width: spacerWidth(win.before, THUMB_LAYOUT) }}
            />
          )}
          {frames.slice(win.start, win.end).map((frame, offset) => {
            const i = win.start + offset
            return (
              <button
                key={frame.url}
                type="button"
                data-thumb={i}
                onClick={() => selectThumb(i)}
                aria-current={i === index ? 'true' : undefined}
                aria-label={`View still from ${timeLabel(frame.time)}${frame.yesterday ? ' yesterday' : ''}`}
                className={`relative shrink-0 overflow-hidden rounded-[2px] border transition-colors ${
                  i === index
                    ? 'border-accent'
                    : 'border-transparent hover:border-overlay0'
                }`}
              >
                {!member ? (
                  <img
                    src={thumbsReady ? archiveStill(frame.url, 320) : undefined}
                    alt=""
                    width={THUMB_W}
                    height={THUMB_H}
                    loading="lazy"
                    className="block h-[54px] w-24 object-cover"
                  />
                ) : memberUrls.has(archiveStill(frame.url, 320)) ? (
                  <img
                    src={memberUrls.get(archiveStill(frame.url, 320))}
                    alt=""
                    width={THUMB_W}
                    height={THUMB_H}
                    className="block h-[54px] w-24 object-cover"
                  />
                ) : (
                  <span className="num flex h-[54px] w-24 items-center justify-center bg-crust text-xs text-subtext1">
                    {timeLabel(frame.time)}
                  </span>
                )}
                {(i === sunriseIndex || i === sunsetIndex) && (
                  <span className="absolute right-1 bottom-1 rounded-[2px] bg-black/60 p-0.5">
                    {i === sunriseIndex ? (
                      <Sunrise size={10} className="text-white" />
                    ) : (
                      <Sunset size={10} className="text-white" />
                    )}
                  </span>
                )}
              </button>
            )
          })}
          {win.after > 0 && (
            <span
              aria-hidden="true"
              className="block shrink-0"
              style={{ width: spacerWidth(win.after, THUMB_LAYOUT) }}
            />
          )}
        </div>
      </div>
    </section>
  )
}
