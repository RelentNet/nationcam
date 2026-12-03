import {
  AlertTriangle,
  Maximize,
  Minimize,
  Pause,
  Play,
  RefreshCw,
  Volume2,
  VolumeX,
  ZoomIn,
  ZoomOut,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type HlsType from 'hls.js'
import type { StreamToken } from '@/lib/api'
import type { DewarpRenderer } from '@/lib/dewarp/renderer'
import type {
  DewarpParams,
  DewarpProfile,
  Projection,
} from '@/lib/dewarp/projection'
import { createDewarpRenderer } from '@/lib/dewarp/renderer'
import { dewarpAspect, resolveProjection } from '@/lib/dewarp/projection'
import { viewFor } from '@/lib/dewarp/mapping'
import { singleProfile, useDewarpProfiles } from '@/lib/dewarp/profiles'
import LiveBadge from '@/components/LiveBadge'
import { fetchStreamToken, hlsProxyVideoId } from '@/lib/api'

interface StreamPlayerProps {
  /** Video source URL — supports HLS (.m3u8), MP4, WebM, etc. */
  src: string
  /** MIME type hint (optional — auto-detected from URL if omitted) */
  type?: string
  /** Start playing automatically */
  autoplay?: boolean
  /** Start muted */
  muted?: boolean
  /** Show player controls */
  controls?: boolean
  /** Show LIVE badge */
  live?: boolean
  /** Additional CSS classes on the outer container */
  className?: string
  /** Maintain 16:9 aspect ratio */
  fluid?: boolean
  /**
   * Offer the AzuraCast audio-channel picker (Live audio + radio stations).
   * Off by default so grid previews never get it — the camera page enables it.
   */
  audioChannels?: boolean
  /** Camera id; scopes the station list to this camera's state/sublocation. */
  videoId?: number
  /** Still frame shown while the stream loads (see `streamPoster`). */
  poster?: string
  /**
   * Private cameras (DAN-205): the caller's bearer-token getter. When set,
   * every `GET /videos/{id}/stream-token` (mount, renewal, recovery) carries
   * `Authorization: Bearer …`. Public cameras leave it unset and send no
   * header, exactly as before.
   */
  getToken?: () => Promise<string | null>
  /**
   * The camera's projection (DAN-567). When set to a known profile, the
   * picture is drawn through the dewarp shader onto a canvas instead of
   * showing the `<video>` directly. Null/undefined, an unknown profile, or a
   * browser without WebGL all show the plain video exactly as before.
   */
  projection?: Projection | null
  /**
   * Resolve the projection against this profile instead of the one the API
   * serves under that slug. For the admin's preview of a profile that is
   * being edited and is not saved yet.
   */
  dewarpProfile?: DewarpProfile | null
}

/**
 * Development only: a projection in this localStorage key overrides the
 * prop, so a profile can be tried against any stream before the API has one.
 */
const DEV_PROJECTION_KEY = 'nationcam.dewarp.preview'

interface AudioStation {
  name: string
  shortcode: string
  stream_url: string
}

/** How long to wait for MANIFEST_PARSED before declaring the stream dead. */
const LOAD_TIMEOUT_MS = 15_000
/** How many fatal HLS errors we tolerate before giving up. */
const MAX_RETRIES = 3
/** Renew the stream token this many seconds before it expires (DAN-242). */
const TOKEN_RENEW_EARLY_S = 60
/** After a failed renewal, try again this many seconds later. */
const TOKEN_RETRY_S = 15

/** Digital zoom limits and step sizes (locked decisions, DAN-46). */
const MIN_ZOOM = 1
const MAX_ZOOM = 4
const WHEEL_ZOOM_STEP = 0.1
const BUTTON_ZOOM_STEP = 0.5

function clampNum(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max)
}

function detectType(src: string): string {
  if (src.includes('.m3u8')) return 'application/x-mpegURL'
  if (src.includes('.mpd')) return 'application/dash+xml'
  if (src.includes('.mp4')) return 'video/mp4'
  if (src.includes('.webm')) return 'video/webm'
  return ''
}

/**
 * Route an external (or raw Restreamer, in admin/owner previews) HLS URL
 * through the Go API stream proxy so that hls.js can fetch manifests and
 * segments without CORS issues. Proxied `/api/hls/...` srcs never go through
 * here — they are same-origin and signed (see the init effect).
 */
function proxyHlsUrl(src: string): string {
  return `/api/stream-proxy?url=${encodeURIComponent(src)}`
}

export default function StreamPlayer({
  src,
  type,
  autoplay = false,
  muted = true,
  controls = true,
  live = false,
  className = '',
  fluid = true,
  audioChannels = false,
  videoId,
  poster,
  getToken,
  projection,
  dewarpProfile,
}: StreamPlayerProps) {
  const videoRef = useRef<HTMLVideoElement>(null)
  const audioRef = useRef<HTMLAudioElement>(null)
  const hlsRef = useRef<HlsType | null>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const retriesRef = useRef(0)
  const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  // Latest getter, read at fetch time so a new function identity never
  // re-runs the init effect (and never restarts the stream).
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken

  const [playing, setPlaying] = useState(autoplay)
  const [isMuted, setIsMuted] = useState(muted)
  const [volume, setVolume] = useState(muted ? 0 : 0.8)
  const [isFullscreen, setIsFullscreen] = useState(false)
  const [isLoading, setIsLoading] = useState(true)
  const [isError, setIsError] = useState(false)
  // Rendered as the `stream-ready` class (fades the video in). It must be
  // React state: React rewrites the <video> className on every zoom change,
  // which wiped a class added via classList and left the video at opacity 0.
  const [isReady, setIsReady] = useState(false)
  const readyRef = useRef(false)
  readyRef.current = isReady

  // Digital zoom: CSS transform (translate then scale, transform-origin
  // center) on the <video> element. panX/panY are raw CSS px offsets.
  const [xform, setXform] = useState({ zoom: 1, panX: 0, panY: 0 })
  // Mirror for the native wheel listener, which is registered once.
  const xformRef = useRef(xform)
  xformRef.current = xform
  const pointersRef = useRef(new Map<number, { x: number; y: number }>())
  const pinchRef = useRef<{ lastDist: number } | null>(null)
  const dragRef = useRef<{
    x: number
    y: number
    panX: number
    panY: number
  } | null>(null)

  // Audio channels: 'live' = the camera's native audio, otherwise a station
  // shortcode. Radio replaces native audio (video muted, hidden <audio> plays).
  const [stations, setStations] = useState<Array<AudioStation>>([])
  const [channel, setChannel] = useState('live')
  const [menuOpen, setMenuOpen] = useState(false)
  const menuRef = useRef<HTMLDivElement>(null)
  const radioActive = channel !== 'live'
  // Tracks whether radio was playing, so switching back to "Live audio"
  // restores native audio without unmuting on the initial (default) live state.
  const wasRadioRef = useRef(false)

  const resolvedType = type ?? detectType(src)
  const isHls = resolvedType === 'application/x-mpegURL'

  // ── Dewarp (DAN-567) ──
  // The projection is keyed by its JSON so a new object with the same
  // contents (every parent render) never rebuilds the renderer.
  const [devProjection, setDevProjection] = useState<Projection | null>(null)
  useEffect(() => {
    if (!import.meta.env.DEV) return
    try {
      const raw = window.localStorage.getItem(DEV_PROJECTION_KEY)
      if (raw) setDevProjection(JSON.parse(raw) as Projection)
    } catch {
      /* no override */
    }
  }, [])
  const projectionKey = JSON.stringify(devProjection ?? projection ?? null)
  // Profiles are data the API serves. The list is only fetched for a camera
  // that has a projection; every other camera never asks.
  const hasProjection = projectionKey !== 'null'
  const profiles = useDewarpProfiles(hasProjection && !dewarpProfile)
  const draftProfileKey = dewarpProfile ? JSON.stringify(dewarpProfile) : ''
  // Keyed by the resolved numbers, so the list arriving with the same
  // profile (the usual case for a built-in one) does not rebuild the renderer.
  const dewarpKey = useMemo(() => {
    const table = draftProfileKey
      ? singleProfile(JSON.parse(draftProfileKey) as DewarpProfile)
      : profiles.table
    return JSON.stringify(
      resolveProjection(JSON.parse(projectionKey) as Projection | null, table),
    )
  }, [projectionKey, draftProfileKey, profiles.table])
  const dewarp = useMemo(
    () => JSON.parse(dewarpKey) as DewarpParams | null,
    [dewarpKey],
  )
  // The camera names a profile that is not built in and the list has not
  // arrived: keep the raw multi-sensor frame hidden until we know.
  const dewarpPending =
    hasProjection && dewarp === null && !draftProfileKey && !profiles.settled
  // WebGL missing, context lost, or the frame could not be read: show the
  // plain video for the rest of this camera's session, with no error.
  const [dewarpFailed, setDewarpFailed] = useState(false)
  // The canvas fades in on its first drawn frame, not on MANIFEST_PARSED.
  const [dewarpDrawn, setDewarpDrawn] = useState(false)
  const dewarpOn = dewarp !== null && !dewarpFailed
  const dewarpHostRef = useRef<HTMLDivElement>(null)
  const rendererRef = useRef<DewarpRenderer | null>(null)

  /** Tear down any active HLS instance + timeout. */
  const cleanup = useCallback(() => {
    if (hlsRef.current) {
      hlsRef.current.destroy()
      hlsRef.current = null
    }
    if (timeoutRef.current) {
      clearTimeout(timeoutRef.current)
      timeoutRef.current = null
    }
  }, [])

  /** Full reset — clears error state, retries, and re-initialises. */
  const retry = useCallback(() => {
    retriesRef.current = 0
    setIsError(false)
    setIsLoading(true)
    // Trigger re-init by toggling a dependency (src is stable so we use a key
    // trick at the call-site level OR just re-set source on the video element).
    cleanup()
    setIsReady(false)
    const video = videoRef.current
    if (video) {
      // Force the effect to re-run by re-setting src attribute.
      video.removeAttribute('src')
      video.load()
    }
    // We need to trigger the effect below — simplest way is a state toggle.
    setRetryCounter((c) => c + 1)
  }, [cleanup])

  // Invisible counter just to re-trigger the init effect on retry.
  const [retryCounter, setRetryCounter] = useState(0)

  // ── Initialise video source ──
  useEffect(() => {
    const video = videoRef.current
    if (!video) return

    setIsLoading(true)
    setIsError(false)
    setIsReady(false)
    retriesRef.current = 0

    const markReady = () => {
      setIsLoading(false)
      setIsError(false)
      if (timeoutRef.current) {
        clearTimeout(timeoutRef.current)
        timeoutRef.current = null
      }
      setIsReady(true)
    }

    const markError = () => {
      cleanup()
      setIsLoading(false)
      setIsError(true)
    }

    // Start a loading timeout — if we don't get MANIFEST_PARSED in time, error.
    timeoutRef.current = setTimeout(() => {
      if (!readyRef.current) {
        console.warn('[StreamPlayer] load timeout for', src)
        markError()
      }
    }, LOAD_TIMEOUT_MS)

    if (isHls) {
      // Dynamically import hls.js — it's ~300KB and only needed for HLS streams.
      let cancelled = false
      // A Restreamer camera arrives as /api/hls/{id}/index.m3u8 and plays
      // through our signed proxy (DAN-242): it needs a short-lived token from
      // the API, attached to every manifest/segment request and renewed
      // before it expires. Anything else (external sources, the raw src in
      // admin/owner previews) keeps going through /api/stream-proxy.
      const proxyVideoId = hlsProxyVideoId(src)
      let token: StreamToken | null = null
      let renewTimer: ReturnType<typeof setTimeout> | null = null
      let renewing: Promise<void> | null = null

      const renewToken = (): Promise<void> => {
        if (proxyVideoId === null) return Promise.resolve()
        if (!renewing) {
          renewing = (async () => {
            const bearer = getTokenRef.current
              ? await getTokenRef.current()
              : null
            return fetchStreamToken(proxyVideoId, bearer)
          })()
            .then((t) => {
              if (cancelled) return
              token = t
              scheduleRenew(Math.max(t.ttl_seconds - TOKEN_RENEW_EARLY_S, 15))
            })
            .catch(() => {
              // Keep the current token and try again shortly; segments
              // only start failing once it is actually past expiry.
              if (!cancelled) scheduleRenew(TOKEN_RETRY_S)
            })
            .finally(() => {
              renewing = null
            })
        }
        return renewing
      }
      function scheduleRenew(seconds: number) {
        if (renewTimer) clearTimeout(renewTimer)
        renewTimer = setTimeout(() => {
          void renewToken()
        }, seconds * 1000)
      }

      const ready =
        proxyVideoId === null
          ? Promise.resolve()
          : renewToken().then(() => {
              if (!token) throw new Error('no stream token')
            })

      Promise.all([import('hls.js'), ready]).then(
        ([{ default: Hls }]) => {
          if (cancelled) return

          if (Hls.isSupported()) {
            const hls = new Hls({
              enableWorker: true,
              lowLatencyMode: true,
              xhrSetup:
                proxyVideoId === null
                  ? undefined
                  : (xhr, url) => {
                      // Headers can only be set on an opened request; hls.js
                      // opens it itself afterwards when we have not.
                      if (!xhr.readyState) xhr.open('GET', url, true)
                      if (token) xhr.setRequestHeader(token.header, token.token)
                    },
            })
            hls.loadSource(proxyVideoId === null ? proxyHlsUrl(src) : src)
            hls.attachMedia(video)
            hls.on(Hls.Events.MANIFEST_PARSED, () => {
              markReady()
              if (autoplay) {
                video.play().catch(() => {
                  /* browser may block autoplay */
                })
              }
            })
            hls.on(Hls.Events.ERROR, (_event, data) => {
              if (data.fatal) {
                retriesRef.current++
                console.warn(
                  `[StreamPlayer] fatal HLS error (${retriesRef.current}/${MAX_RETRIES})`,
                  data.type,
                  data.details,
                )
                if (retriesRef.current >= MAX_RETRIES) {
                  markError()
                  return
                }
                if (data.type === Hls.ErrorTypes.NETWORK_ERROR) {
                  // A 403 here is most likely an expired token (a laptop that
                  // slept through the renewal): fetch a fresh one first.
                  void renewToken().then(() => {
                    if (!cancelled) hls.startLoad()
                  })
                } else if (data.type === Hls.ErrorTypes.MEDIA_ERROR) {
                  hls.recoverMediaError()
                } else {
                  markError()
                }
              }
            })
            hlsRef.current = hls
          } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
            // Safari native HLS (no MSE/MMS) cannot attach a header, so it
            // plays a signed manifest URL whose segment URIs the proxy signs.
            video.src =
              proxyVideoId === null || !token
                ? proxyHlsUrl(src)
                : token.signed_manifest_url
            video.addEventListener('loadedmetadata', markReady)
            video.addEventListener('error', markError)
          } else {
            markError()
          }
        },
        () => {
          if (!cancelled) markError()
        },
      )

      return () => {
        cancelled = true
        if (renewTimer) clearTimeout(renewTimer)
        cleanup()
      }
    } else {
      // Native playback (MP4, WebM, etc.) — no proxy needed.
      video.src = src
      const onData = () => {
        markReady()
        if (autoplay) video.play().catch(() => {})
      }
      const onError = () => markError()
      video.addEventListener('loadeddata', onData)
      video.addEventListener('error', onError)
      return () => {
        video.removeEventListener('loadeddata', onData)
        video.removeEventListener('error', onError)
        cleanup()
      }
    }
  }, [src, isHls, autoplay, cleanup, retryCounter])

  // A new camera or projection gets a fresh attempt at the dewarp.
  useEffect(() => {
    setDewarpFailed(false)
  }, [src, dewarpKey])

  // ── Dewarp renderer lifecycle ──
  // The canvas is created here rather than in JSX: a WebGL context cannot be
  // re-created on a canvas that has released one, and this effect may run
  // more than once for the same DOM node.
  useEffect(() => {
    const video = videoRef.current
    const host = dewarpHostRef.current
    const box = containerRef.current
    if (!dewarp || dewarpFailed || !video || !host || !box) return
    setDewarpDrawn(false)
    const canvas = document.createElement('canvas')
    host.appendChild(canvas)
    const renderer = createDewarpRenderer(canvas, video, dewarp, {
      onFirstFrame: () => setDewarpDrawn(true),
      onFail: () => setDewarpFailed(true),
    })
    if (!renderer) {
      canvas.remove()
      setDewarpFailed(true)
      return
    }
    rendererRef.current = renderer
    const layout = () => {
      renderer.resize(box.clientWidth, box.clientHeight)
      renderer.setView(
        viewFor(
          dewarp,
          box.clientWidth,
          box.clientHeight,
          document.fullscreenElement === box ? 'contain' : 'cover',
          xformRef.current,
        ),
      )
    }
    layout()
    const ro =
      typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(layout)
    ro?.observe(box)
    document.addEventListener('fullscreenchange', layout)
    return () => {
      ro?.disconnect()
      document.removeEventListener('fullscreenchange', layout)
      rendererRef.current = null
      renderer.destroy()
      canvas.remove()
    }
  }, [dewarp, dewarpFailed])

  // Zoom and pan are applied inside the shader, so a zoomed view reads the
  // full-resolution frame instead of enlarging a finished canvas.
  useEffect(() => {
    const box = containerRef.current
    if (!dewarp || !box) return
    rendererRef.current?.setView(
      viewFor(
        dewarp,
        box.clientWidth,
        box.clientHeight,
        isFullscreen ? 'contain' : 'cover',
        xform,
      ),
    )
  }, [dewarp, xform, isFullscreen])

  // ── Sync playing state ──
  useEffect(() => {
    const video = videoRef.current
    if (!video) return
    const onPlay = () => setPlaying(true)
    const onPause = () => setPlaying(false)
    video.addEventListener('play', onPlay)
    video.addEventListener('pause', onPause)
    return () => {
      video.removeEventListener('play', onPlay)
      video.removeEventListener('pause', onPause)
    }
  }, [])

  const togglePlay = useCallback(() => {
    const video = videoRef.current
    if (!video) return
    if (video.paused) {
      video.play().catch(() => {})
    } else {
      video.pause()
    }
  }, [])

  // When a radio station is playing it — not the muted video — is the audio
  // source, so the mute/volume controls act on the <audio> element instead.
  const toggleMute = useCallback(() => {
    const el = radioActive ? audioRef.current : videoRef.current
    if (!el) return
    el.muted = !el.muted
    setIsMuted(el.muted)
    if (!el.muted && volume === 0) {
      el.volume = 0.5
      setVolume(0.5)
    }
  }, [radioActive, volume])

  const handleVolume = useCallback(
    (e: React.ChangeEvent<HTMLInputElement>) => {
      const el = radioActive ? audioRef.current : videoRef.current
      if (!el) return
      const v = parseFloat(e.target.value)
      el.volume = v
      el.muted = v === 0
      setVolume(v)
      setIsMuted(v === 0)
    },
    [radioActive],
  )

  const toggleFullscreen = useCallback(() => {
    const container = containerRef.current
    if (!container) return
    // State follows the fullscreenchange event below, not the request — a
    // rejected request must not leave the button reading "Exit fullscreen".
    if (document.fullscreenElement) {
      document.exitFullscreen().catch(() => {})
    } else {
      // Fullscreen always starts at 1x: a zoomed frame entering fullscreen
      // read as "cropped" on an ultrawide.
      setXform({ zoom: 1, panX: 0, panY: 0 })
      container.requestFullscreen().catch(() => {})
    }
  }, [])

  useEffect(() => {
    const handler = () => {
      const fs = !!document.fullscreenElement
      setIsFullscreen(fs)
      // Exiting fullscreen resets zoom (acceptance: zoom resets on fs exit).
      if (!fs) setXform({ zoom: 1, panX: 0, panY: 0 })
    }
    document.addEventListener('fullscreenchange', handler)
    return () => document.removeEventListener('fullscreenchange', handler)
  }, [])

  // A new camera (src change) resets zoom/pan back to 1x.
  useEffect(() => {
    setXform({ zoom: 1, panX: 0, panY: 0 })
  }, [src])

  /** Clamp pan so the scaled video never reveals empty space in the container. */
  const clampPan = useCallback((panX: number, panY: number, zoom: number) => {
    const el = containerRef.current
    const maxX = el ? (el.clientWidth * (zoom - 1)) / 2 : 0
    const maxY = el ? (el.clientHeight * (zoom - 1)) / 2 : 0
    return {
      panX: clampNum(panX, -maxX, maxX),
      panY: clampNum(panY, -maxY, maxY),
    }
  }, [])

  const zoomIn = useCallback(() => {
    setXform((prev) => {
      const zoom = clampNum(prev.zoom + BUTTON_ZOOM_STEP, MIN_ZOOM, MAX_ZOOM)
      return { zoom, ...clampPan(prev.panX, prev.panY, zoom) }
    })
  }, [clampPan])

  const zoomOut = useCallback(() => {
    setXform((prev) => {
      const zoom = clampNum(prev.zoom - BUTTON_ZOOM_STEP, MIN_ZOOM, MAX_ZOOM)
      return { zoom, ...clampPan(prev.panX, prev.panY, zoom) }
    })
  }, [clampPan])

  const resetZoom = useCallback(() => {
    setXform({ zoom: 1, panX: 0, panY: 0 })
  }, [])

  // Wheel-to-zoom around the cursor. Must be a non-passive native listener —
  // React's synthetic onWheel is passive, so preventDefault() there would not
  // stop the page from scrolling while zooming over the video.
  useEffect(() => {
    const el = containerRef.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      const factor =
        e.deltaY < 0 ? 1 + WHEEL_ZOOM_STEP : 1 / (1 + WHEEL_ZOOM_STEP)
      // At the limit (scrolling down at 1x, up at 4x) let the page scroll.
      const cur = xformRef.current.zoom
      if (clampNum(cur * factor, MIN_ZOOM, MAX_ZOOM) === cur) return
      e.preventDefault()
      const rect = el.getBoundingClientRect()
      const offsetX = e.clientX - (rect.left + rect.width / 2)
      const offsetY = e.clientY - (rect.top + rect.height / 2)
      setXform((prev) => {
        const zoom = clampNum(prev.zoom * factor, MIN_ZOOM, MAX_ZOOM)
        const panX = offsetX - (zoom / prev.zoom) * (offsetX - prev.panX)
        const panY = offsetY - (zoom / prev.zoom) * (offsetY - prev.panY)
        return { zoom, ...clampPan(panX, panY, zoom) }
      })
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [clampPan])

  // Pointer-based pan (single pointer, zoom > 1) and pinch-zoom (two
  // pointers) on the video itself (or the dewarp canvas standing in for it),
  // so the controls bar keeps its own clicks.
  const onVideoPointerDown = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      pointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
      const pts = [...pointersRef.current.values()]
      if (pts.length === 2) {
        e.currentTarget.setPointerCapture(e.pointerId)
        const [a, b] = pts
        pinchRef.current = { lastDist: Math.hypot(a.x - b.x, a.y - b.y) }
        dragRef.current = null
      } else if (pts.length === 1 && xform.zoom > 1) {
        e.preventDefault() // no text selection while panning
        e.currentTarget.setPointerCapture(e.pointerId)
        dragRef.current = {
          x: e.clientX,
          y: e.clientY,
          panX: xform.panX,
          panY: xform.panY,
        }
      }
    },
    [xform],
  )

  const onVideoPointerMove = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      if (!pointersRef.current.has(e.pointerId)) return
      pointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
      const pts = [...pointersRef.current.values()]
      const el = containerRef.current
      if (pts.length === 2 && pinchRef.current && el) {
        e.preventDefault()
        const [a, b] = pts
        const dist = Math.hypot(a.x - b.x, a.y - b.y)
        const factor = dist / pinchRef.current.lastDist
        pinchRef.current.lastDist = dist
        const rect = el.getBoundingClientRect()
        const offsetX = (a.x + b.x) / 2 - (rect.left + rect.width / 2)
        const offsetY = (a.y + b.y) / 2 - (rect.top + rect.height / 2)
        setXform((prev) => {
          const zoom = clampNum(prev.zoom * factor, MIN_ZOOM, MAX_ZOOM)
          const panX = offsetX - (zoom / prev.zoom) * (offsetX - prev.panX)
          const panY = offsetY - (zoom / prev.zoom) * (offsetY - prev.panY)
          return { zoom, ...clampPan(panX, panY, zoom) }
        })
      } else if (pts.length === 1 && dragRef.current) {
        const start = dragRef.current
        const dx = e.clientX - start.x
        const dy = e.clientY - start.y
        setXform((prev) => ({
          ...prev,
          ...clampPan(start.panX + dx, start.panY + dy, prev.zoom),
        }))
      }
    },
    [clampPan],
  )

  const onVideoPointerUp = useCallback((e: React.PointerEvent<HTMLElement>) => {
    pointersRef.current.delete(e.pointerId)
    if (pointersRef.current.size < 2) pinchRef.current = null
    if (pointersRef.current.size === 0) dragRef.current = null
  }, [])

  // ── Audio channels: fetch station list (client-only) ──
  // Empty list (unset/unreachable AzuraCast) → no picker renders.
  useEffect(() => {
    if (!audioChannels) return
    let cancelled = false
    fetch(`/api/audio/stations${videoId ? `?video_id=${videoId}` : ''}`)
      .then((r) => (r.ok ? r.json() : []))
      .then((data) => {
        if (!cancelled && Array.isArray(data)) setStations(data)
      })
      .catch(() => {
        /* optional feature — silently show no picker */
      })
    return () => {
      cancelled = true
    }
  }, [audioChannels, videoId])

  // Close the audio menu on a click anywhere outside it.
  useEffect(() => {
    if (!menuOpen) return
    const onDown = (e: PointerEvent) => {
      if (!menuRef.current?.contains(e.target as Node)) setMenuOpen(false)
    }
    document.addEventListener('pointerdown', onDown)
    return () => document.removeEventListener('pointerdown', onDown)
  }, [menuOpen])

  // A new camera resets the picker back to live audio (fresh camera starts
  // muted like any other, so clear the "was radio" restore flag too).
  useEffect(() => {
    setChannel('live')
    wasRadioRef.current = false
  }, [src])

  // ── Audio channels: drive the hidden <audio> from the selected channel ──
  useEffect(() => {
    const video = videoRef.current
    const audio = audioRef.current
    if (!video || !audio) return

    const station = stations.find((s) => s.shortcode === channel)
    if (!station) {
      // Live audio — stop the radio. Only unmute if the user actively switched
      // back from a station; on the initial/default live state leave the
      // camera's mute as-is (it starts muted, and unmuting would break autoplay).
      audio.pause()
      audio.removeAttribute('src')
      if (wasRadioRef.current) {
        // Carry the radio's mute/volume over so the icon keeps matching
        // what is audible (a muted radio stays muted as live audio).
        wasRadioRef.current = false
        video.muted = audio.muted
        video.volume = audio.volume
        setIsMuted(audio.muted)
        setVolume(audio.volume)
      }
      return
    }

    // Radio replaces native audio: mute the video, play the station.
    wasRadioRef.current = true
    video.muted = true
    audio.src = station.stream_url
    audio.muted = false
    audio.volume = 1
    setIsMuted(false)
    setVolume(1)
    if (!video.paused) audio.play().catch(() => {})

    // Keep radio play/pause in lockstep with the video.
    const onPlay = () => audio.play().catch(() => {})
    const onPause = () => audio.pause()
    video.addEventListener('play', onPlay)
    video.addEventListener('pause', onPause)
    return () => {
      video.removeEventListener('play', onPlay)
      video.removeEventListener('pause', onPause)
      audio.pause()
      audio.removeAttribute('src')
    }
  }, [channel, stations])

  const zoomClass =
    xform.zoom > 1
      ? 'touch-none cursor-grab active:cursor-grabbing'
      : 'touch-pan-y'

  return (
    <div
      ref={containerRef}
      // A dewarped camera's box takes the panorama's own shape (2:1 for the
      // P3807) instead of 16:9, so the whole width shows with nothing
      // cropped and no bars.
      className={`stream-player group ${fluid && !dewarpOn ? 'aspect-video' : ''} ${xform.zoom > 1 ? 'is-zoomed' : ''} ${className}`}
      style={
        fluid && dewarpOn
          ? { aspectRatio: String(dewarpAspect(dewarp)) }
          : undefined
      }
    >
      <video
        ref={videoRef}
        muted={muted}
        playsInline
        onPointerDown={onVideoPointerDown}
        onPointerMove={onVideoPointerMove}
        onPointerUp={onVideoPointerUp}
        onPointerCancel={onVideoPointerUp}
        // touch-pan-y at 1x: one finger still scrolls the page, but a pinch
        // reaches the player instead of zooming the whole page.
        // Size and object-fit live in styles.css (`.stream-player video`) so the
        // fullscreen override is a plain cascade, not a fight with utilities.
        // While the dewarp canvas is showing, the video stays in place as the
        // decoder (never `stream-ready`, so it stays transparent) and the
        // canvas above it takes the pointer events and the zoom.
        className={
          dewarpOn
            ? 'pointer-events-none'
            : `${isReady && !dewarpPending ? 'stream-ready' : ''} ${zoomClass}`
        }
        style={
          dewarpOn
            ? undefined
            : {
                transform: `translate(${xform.panX}px, ${xform.panY}px) scale(${xform.zoom})`,
                transformOrigin: 'center center',
              }
        }
      />

      {/* Dewarped picture (DAN-567): the renderer's canvas is mounted in here. */}
      {dewarpOn && (
        <div
          ref={dewarpHostRef}
          onPointerDown={onVideoPointerDown}
          onPointerMove={onVideoPointerMove}
          onPointerUp={onVideoPointerUp}
          onPointerCancel={onVideoPointerUp}
          className={`stream-dewarp ${isReady && dewarpDrawn ? 'stream-ready' : ''} ${zoomClass}`}
        />
      )}

      {/* Hidden radio audio — replaces native audio when a station is picked. */}
      <audio ref={audioRef} className="hidden" />

      {/* Loading: the camera's latest still if there is one, else a shimmer */}
      {isLoading && !isError && (
        <div className="absolute inset-0 flex items-center justify-center bg-crust">
          {poster ? (
            <img src={poster} alt="" className="stream-poster" />
          ) : (
            <div
              className="h-full w-full bg-gradient-to-r from-crust via-surface0 to-crust bg-[length:200%_100%]"
              style={{ animation: 'shimmer 1.5s ease-in-out infinite' }}
            />
          )}
        </div>
      )}

      {/* Error state */}
      {isError && (
        <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-crust">
          <AlertTriangle size={28} className="text-overlay1" />
          <p className="mb-0 font-mono text-xs text-subtext0">
            Stream unavailable
          </p>
          <button
            onClick={retry}
            className="inline-flex items-center gap-1.5 rounded-lg border border-overlay0 bg-surface0 px-3 py-1.5 font-mono text-xs text-subtext1 transition-colors hover:border-accent/40 hover:text-accent"
          >
            <RefreshCw size={12} />
            Retry
          </button>
        </div>
      )}

      {/* LIVE badge */}
      {live && <LiveBadge className="absolute top-3 left-3 z-10" />}

      {/* Custom controls */}
      {controls && !isError && (
        <div className="stream-controls">
          <button onClick={togglePlay} aria-label={playing ? 'Pause' : 'Play'}>
            {playing ? <Pause size={16} /> : <Play size={16} />}
          </button>

          <div className="volume-group flex items-center">
            <button
              onClick={toggleMute}
              aria-label={isMuted ? 'Unmute' : 'Mute'}
            >
              {isMuted ? <VolumeX size={16} /> : <Volume2 size={16} />}
            </button>
            <div className="volume-slider">
              <input
                type="range"
                min="0"
                max="1"
                step="0.05"
                value={isMuted ? 0 : volume}
                onChange={handleVolume}
                className="ml-1 w-14"
                aria-label="Volume"
              />
            </div>
          </div>

          <div className="flex-1" />

          {audioChannels && stations.length > 0 && (
            <div className="relative" ref={menuRef}>
              <button
                onClick={() => setMenuOpen((o) => !o)}
                aria-label="Audio channel"
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                className={`px-1.5 font-mono text-xs font-semibold tracking-wide uppercase ${radioActive ? 'text-accent' : ''}`}
              >
                Audio
              </button>
              {menuOpen && (
                <div
                  role="menu"
                  className="absolute right-0 bottom-full z-20 mb-2 w-52 overflow-hidden rounded-lg border border-overlay0 bg-crust/95 py-1.5 shadow-xl backdrop-blur"
                >
                  <div className="px-4 pt-1 pb-1.5 font-mono text-[10px] font-semibold tracking-wider text-overlay1 uppercase">
                    Audio channel
                  </div>
                  <AudioMenuItem
                    label="Live audio"
                    active={!radioActive}
                    onSelect={() => {
                      setChannel('live')
                      setMenuOpen(false)
                    }}
                  />
                  {stations.map((s) => (
                    <AudioMenuItem
                      key={s.shortcode}
                      label={s.name}
                      active={channel === s.shortcode}
                      onSelect={() => {
                        setChannel(s.shortcode)
                        setMenuOpen(false)
                      }}
                    />
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="zoom-controls flex items-center">
            <button onClick={zoomOut} aria-label="Zoom out">
              <ZoomOut size={16} />
            </button>
            {xform.zoom !== 1 && (
              <button
                onClick={resetZoom}
                aria-label="Reset zoom"
                className="zoom-readout"
              >
                {xform.zoom.toFixed(1)}x
              </button>
            )}
            <button onClick={zoomIn} aria-label="Zoom in">
              <ZoomIn size={16} />
            </button>
          </div>

          <button
            onClick={toggleFullscreen}
            aria-label={isFullscreen ? 'Exit fullscreen' : 'Fullscreen'}
          >
            {isFullscreen ? <Minimize size={16} /> : <Maximize size={16} />}
          </button>
        </div>
      )}
    </div>
  )
}

function AudioMenuItem({
  label,
  active,
  onSelect,
}: {
  label: string
  active: boolean
  onSelect: () => void
}) {
  return (
    <button
      role="menuitemradio"
      aria-checked={active}
      onClick={onSelect}
      className={`block w-full px-4 py-2.5 text-left font-mono text-sm transition-colors hover:bg-surface0 ${
        active ? 'text-accent' : 'text-subtext1'
      }`}
    >
      {label}
    </button>
  )
}
