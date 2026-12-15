import { Link } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { ImageOff, Lock, Play, Snowflake, Square } from 'lucide-react'
import type { OwnerVideo, VideoState } from '@/lib/types'
import { canPlay, isPrivateCamera } from '@/lib/types'
import { fetchPrivateImage, privateVideoPath } from '@/lib/api'
import { cameraStill } from '@/lib/stills'
import StreamPlayer from '@/components/StreamPlayer'

/** The tile's status pill. A tile is a video surface, so it keeps the same
 *  dark look in both themes, and its pills are drawn for that background:
 *  LIVE (red, pulsing) only while the player runs; a reachable stream shown
 *  as a still is Online. Unknown (no poll yet, or a source the status
 *  endpoint cannot see) draws nothing. */
const TILE_STATE: Record<
  string,
  { label: string; className: string; dot: string } | undefined
> = {
  playing: { label: 'Live', className: 'bg-live text-white', dot: 'bg-white' },
  live: {
    label: 'Online',
    className: 'bg-black/65 text-white',
    dot: 'bg-emerald-400',
  },
  offline: {
    label: 'Offline',
    className: 'bg-black/65 text-red-300',
    dot: 'bg-red-400',
  },
  // The player was started but no picture is coming through.
  unavailable: {
    label: 'Unavailable',
    className: 'bg-black/65 text-red-300',
    dot: 'bg-red-400',
  },
  paused: {
    label: 'Paused',
    className: 'bg-black/65 text-white/80',
    dot: 'bg-white/60',
  },
  pending: {
    label: 'In review',
    className: 'bg-black/65 text-amber-200',
    dot: 'bg-amber-300',
  },
  frozen: {
    label: 'Frozen',
    className: 'bg-black/65 text-sky-200',
    dot: 'bg-sky-300',
  },
}

/** How long a running player may go without a new frame before the tile
 *  stops calling it live. */
const STALE_PLAYBACK_MS = 6000
/** How long a started player may take to show its first frame. A player
 *  that never gets one (its stream token was refused, the stream is down)
 *  reads Unavailable, not the status poll's Online. */
const FIRST_FRAME_MS = 8000

function TileState({ state }: { state: string }) {
  const c = TILE_STATE[state]
  if (!c) return null
  return (
    <span
      data-state={state}
      className={`inline-flex shrink-0 items-center gap-1.5 rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold tracking-[0.04em] uppercase backdrop-blur-sm ${c.className}`}
    >
      <span
        aria-hidden="true"
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${c.dot}`}
        style={
          state === 'playing'
            ? { animation: 'pulse-live 2s ease-in-out infinite' }
            : undefined
        }
      />
      {/* A tile in the 16-up phone grid keeps the dot and drops the word. */}
      <span className="sr-only @min-[13rem]:not-sr-only">{c.label}</span>
    </span>
  )
}

/** How long the pointer rests on a tile before its live player starts, so
 *  sweeping across the wall does not spin players up behind the cursor. */
const HOVER_LIVE_DELAY_MS = 400

/** Cameras whose public still failed once this page view: they go straight to
 *  the bearer route when a tile remounts (page, layout or wall-mode change). */
const publicStillFailed = new Set<number>()

/** A coarse pointer (phone, tablet) has no hover: the first tap plays live,
 *  the second opens the camera. */
function noHover(): boolean {
  try {
    return window.matchMedia('(hover: none)').matches
  } catch {
    return false
  }
}

/**
 * A private camera's 320-wide still, refreshed in place: the previous blob
 * stays on screen until the next one has loaded, then it is revoked. Revoked
 * on unmount too. `path` null holds off (public camera, or no still yet).
 */
function useWallPrivateStill(
  path: string | null,
  getToken: () => Promise<string | null>,
  tick: number,
  paused: boolean,
): { url: string | null; failed: boolean } {
  const [state, setState] = useState<{ url: string | null; failed: boolean }>({
    url: null,
    failed: false,
  })
  const urlRef = useRef<string | null>(null)

  useEffect(() => {
    if (path === null || paused) return
    let cancelled = false
    getToken()
      .then((token) => fetchPrivateImage(path, token))
      .then((blob) => {
        if (cancelled) return
        const next = URL.createObjectURL(blob)
        const prev = urlRef.current
        urlRef.current = next
        setState({ url: next, failed: false })
        if (prev) URL.revokeObjectURL(prev)
      })
      .catch(() => {
        if (!cancelled)
          setState((s) => ({ url: s.url, failed: s.url === null }))
      })
    return () => {
      cancelled = true
    }
  }, [path, tick, paused])

  useEffect(
    () => () => {
      if (urlRef.current) URL.revokeObjectURL(urlRef.current)
      urlRef.current = null
    },
    [],
  )

  return state
}

/** True when the camera is in a state worth asking a player to connect to.
 *  A frozen camera never is: the API refuses its stream and its stills. */
function canPlayLive(camera: OwnerVideo, state: VideoState | undefined) {
  return canPlay(camera) && camera.status === 'active' && state !== 'offline'
}

export interface WallTileProps {
  camera: OwnerVideo
  /** From the status endpoint; undefined until the first poll lands. */
  state: VideoState | undefined
  isLive: boolean
  /** Bumps once a minute (while visible) to refresh stills. */
  stillTick: number
  /** Fullscreen wall: the tile fills its grid cell instead of keeping 16:9. */
  fill: boolean
  getToken: () => Promise<string | null>
  onStartLive: (id: number) => void
  onStopLive: (id: number) => void
}

export default function WallTile({
  camera,
  state,
  isLive,
  stillTick,
  fill,
  getToken,
  onStartLive,
  onStopLive,
}: WallTileProps) {
  const isPrivate = isPrivateCamera(camera)
  // A private camera of an account that is not in service (DAN-627): no
  // still is asked for and no player started, since the API refuses both.
  const frozen = camera.service === 'frozen'
  const showsStill =
    !frozen && (camera.status === 'active' || camera.status === 'paused')
  const playable = canPlayLive(camera, state)

  // Whether the running player is really showing pictures: frames keep
  // coming (timeupdate), or an error emptied it. Media events do not
  // bubble, but they do pass through the capture phase of the tile.
  const rootRef = useRef<HTMLDivElement>(null)
  const [playback, setPlayback] = useState<'connecting' | 'playing' | 'failed'>(
    'connecting',
  )
  useEffect(() => {
    setPlayback('connecting')
    const root = rootRef.current
    if (!isLive || !root) return
    let last = 0
    const onFrame = () => {
      last = Date.now()
      setPlayback('playing')
    }
    const onFail = () => setPlayback('failed')
    const bad = ['error', 'emptied', 'abort', 'ended']
    root.addEventListener('timeupdate', onFrame, true)
    root.addEventListener('playing', onFrame, true)
    for (const t of bad) root.addEventListener(t, onFail, true)
    const started = Date.now()
    const timer = setInterval(() => {
      const now = Date.now()
      if (
        last > 0
          ? now - last > STALE_PLAYBACK_MS
          : now - started > FIRST_FRAME_MS
      )
        setPlayback('failed')
    }, 1000)
    return () => {
      root.removeEventListener('timeupdate', onFrame, true)
      root.removeEventListener('playing', onFrame, true)
      for (const t of bad) root.removeEventListener(t, onFail, true)
      clearInterval(timer)
    }
  }, [isLive])

  // Public cameras use the public still (no bearer, shared 60 s cache);
  // private ones — and a public one whose still fails — use the
  // bearer-authenticated route.
  const [publicFailed, setPublicFailed] = useState(() =>
    publicStillFailed.has(camera.video_id),
  )
  const publicUrl =
    showsStill &&
    !isPrivate &&
    !publicFailed &&
    camera.sublocation_status === 'approved' &&
    camera.state_slug &&
    camera.sublocation_slug &&
    camera.slug
      ? cameraStill(
          camera.state_slug,
          camera.sublocation_slug,
          camera.slug,
          320,
          stillTick || undefined,
        )
      : null
  const privatePath =
    showsStill && publicUrl === null
      ? privateVideoPath(camera.video_id, 'snapshot.jpg?w=320')
      : null
  const privateStill = useWallPrivateStill(
    privatePath,
    getToken,
    stillTick,
    isLive,
  )
  const stillUrl = publicUrl ?? privateStill.url
  const stillFailed = publicUrl === null && privateStill.failed

  // Hover starts the live player after a short rest; leaving cancels the wait
  // (a player already started stays until it is stopped or evicted).
  const hoverTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const cancelHover = () => {
    if (hoverTimer.current) clearTimeout(hoverTimer.current)
    hoverTimer.current = null
  }
  useEffect(() => cancelHover, [])

  const onEnter = () => {
    if (!playable || isLive || noHover()) return
    cancelHover()
    hoverTimer.current = setTimeout(
      () => onStartLive(camera.video_id),
      HOVER_LIVE_DELAY_MS,
    )
  }

  // The tile link opens the camera page; on a touch screen the first tap on a
  // playable, not-yet-live tile plays it instead.
  const onLinkClick = (e: React.MouseEvent) => {
    if (playable && !isLive && noHover()) {
      e.preventDefault()
      onStartLive(camera.video_id)
    }
  }

  const location = camera.sublocation_name
    ? `${camera.sublocation_name}, ${camera.state_name}`
    : camera.state_name

  return (
    <div
      ref={rootRef}
      data-testid="wall-tile"
      data-video-id={camera.video_id}
      onMouseEnter={onEnter}
      onMouseLeave={cancelHover}
      className={`group @container relative overflow-hidden rounded-md bg-neutral-950 ring-1 ring-white/5 transition-shadow duration-150 hover:ring-accent/70 ${
        fill ? 'h-full min-h-0' : 'aspect-video'
      }`}
    >
      {/* Still, or live player over it */}
      {stillUrl && !isLive && (
        <img
          src={stillUrl}
          alt=""
          loading="lazy"
          onError={() => {
            if (publicUrl !== null) {
              publicStillFailed.add(camera.video_id)
              setPublicFailed(true)
            }
          }}
          className="absolute inset-0 h-full w-full object-cover"
        />
      )}
      {frozen && (
        <div
          data-testid="wall-tile-frozen"
          className="absolute inset-0 flex flex-col items-center justify-center gap-1.5 px-3 text-center text-white/60"
        >
          <Snowflake size={18} />
          <span className="font-mono text-xs">
            Frozen: this account's payment is overdue
          </span>
        </div>
      )}
      {!frozen && !stillUrl && !isLive && (
        <div className="absolute inset-0 flex items-center justify-center text-white/55">
          {stillFailed || !showsStill ? (
            <span className="flex flex-col items-center gap-1.5 px-3 text-center font-mono text-xs">
              <ImageOff size={18} />
              {camera.status === 'pending'
                ? 'Awaiting review'
                : camera.status === 'rejected' || camera.status === 'inactive'
                  ? 'Not available'
                  : 'No still yet'}
            </span>
          ) : (
            <div className="h-full w-full animate-pulse bg-white/[0.04]" />
          )}
        </div>
      )}
      {isLive && (
        <StreamPlayer
          src={camera.src}
          type={camera.type}
          autoplay
          muted
          controls={false}
          live={false}
          fluid={false}
          videoId={camera.video_id}
          poster={stillUrl ?? undefined}
          getToken={getToken}
          projection={camera.projection}
          className="absolute inset-0 h-full w-full rounded-none"
        />
      )}

      {/* The whole tile opens the camera page */}
      <Link
        to="/dashboard/cameras/$videoId"
        params={{ videoId: String(camera.video_id) }}
        onClick={onLinkClick}
        aria-label={`Open ${camera.title}`}
        className="absolute inset-0 z-10 rounded-md focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent"
      />

      {/* Hover affordance: a still that can go live says so */}
      {playable && !isLive && (
        <span
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center opacity-0 transition-opacity duration-200 group-hover:opacity-100"
        >
          <span className="flex h-11 w-11 items-center justify-center rounded-full bg-black/55 text-white ring-1 ring-white/25 backdrop-blur-sm">
            <Play size={18} className="translate-x-px" />
          </span>
        </span>
      )}

      {/* Caption: title, location, state */}
      <div className="pointer-events-none absolute inset-x-0 top-0 z-20 flex items-start justify-between gap-1.5 bg-gradient-to-b from-black/75 to-transparent p-2 pb-6 @min-[13rem]:gap-2 @min-[13rem]:p-2.5 @min-[13rem]:pb-7">
        <div className="min-w-0 flex-1">
          <p className="mb-0 flex min-w-0 items-center gap-1.5 font-sans text-xs font-semibold text-white @min-[13rem]:text-sm">
            {isPrivate && (
              <Lock
                size={12}
                className="shrink-0 text-orange-300"
                aria-label="Private"
              />
            )}
            <span className="truncate">{camera.title}</span>
          </p>
          <p className="mb-0 hidden truncate font-mono text-[11px] text-white/70 @min-[11rem]:block">
            {location}
          </p>
        </div>
        <TileState
          state={
            frozen
              ? 'frozen'
              : isLive && playback === 'playing'
                ? 'playing'
                : isLive && playback === 'failed'
                  ? 'unavailable'
                  : (state ?? 'unknown')
          }
        />
      </div>

      {/* Live toggle sits above the link so it is its own click target */}
      {playable && (
        <button
          type="button"
          onClick={() =>
            isLive ? onStopLive(camera.video_id) : onStartLive(camera.video_id)
          }
          aria-label={
            isLive ? `Stop live ${camera.title}` : `Play live ${camera.title}`
          }
          className={`absolute right-2 bottom-2 z-20 flex h-8 w-8 items-center justify-center rounded-md bg-black/65 text-white ring-1 ring-white/15 backdrop-blur-sm transition-[opacity,background-color] duration-150 group-focus-within:opacity-100 group-hover:opacity-100 hover:bg-accent hover:text-on-accent focus-visible:opacity-100 [@media(hover:none)]:opacity-100 ${
            isLive ? 'opacity-100' : 'opacity-0'
          }`}
        >
          {isLive ? <Square size={14} /> : <Play size={14} />}
        </button>
      )}
    </div>
  )
}
