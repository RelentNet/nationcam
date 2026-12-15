import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Minus, Plus, RotateCcw, Sun } from 'lucide-react'
import { RouteSign } from './RouteSign'
import type { CSSProperties, RefObject } from 'react'
import type { CameraCluster, MapBox, MapCameraItem } from '@/lib/usMap'
import { US_STATES } from '@/lib/usMapData'
import {
  US_REGIONS,
  clusterMapCameras,
  locationLabel,
  pinLabel,
  projectAlbersUsa,
  regionCounts,
  regionForState,
  routePlateFor,
} from '@/lib/usMap'
import {
  invertContiguousAlbers,
  isDaylightAt,
  mainlandStates,
  solarNightOverlay,
} from '@/lib/solar'
import { formatCoords } from '@/lib/homeWall'

export type { MapCameraItem } from '@/lib/usMap'

export interface UsCameraMapProps {
  cameras: Array<MapCameraItem>
  selectedCameraId?: number | null
  selectedStateSlug?: string | null
  onSelectCamera?: (cam: MapCameraItem) => void
  onSelectState?: (stateSlug: string | null) => void
  onReset?: () => void
  compact?: boolean
  /** Frame the region of `selectedStateSlug` whenever it changes from
   *  outside the map (a state filter beside it); All USA for null. */
  frameSelectedState?: boolean
}

// The states read brighter where cameras are live and the rest sink into the
// carbon, by re-pointing the two tokens styles.css mixes the fills from.
const contrast = {
  '--color-subtext1': 'var(--color-text)',
  '--color-surface1': 'var(--color-surface0)',
} as CSSProperties

const usa = US_REGIONS[0].viewBox
const ratio = usa[3] / usa[2]
const minWidth = 65

function graticule() {
  const lines: Array<string> = []
  for (let lat = 25; lat <= 50; lat += 5) {
    const points = []
    for (let lng = -130; lng <= -65; lng += 2) {
      const p = projectAlbersUsa(lat, lng)
      if (p) points.push(`${p.x.toFixed(1)} ${p.y.toFixed(1)}`)
    }
    lines.push('M' + points.join('L'))
  }
  for (let lng = -125; lng <= -65; lng += 5) {
    const a = projectAlbersUsa(25, lng)
    const b = projectAlbersUsa(48, lng)
    if (a && b) lines.push(`M${a.x} ${a.y}L${b.x} ${b.y}`)
  }
  return lines.join('')
}
const grid = graticule()

function useViewport() {
  const [target, setTarget] = useState(usa)
  const [view, setView] = useState(usa)
  const current = useRef(usa)
  useEffect(() => {
    const start = current.current
    if (start === target) return
    const time = performance.now()
    const duration = window.matchMedia('(prefers-reduced-motion: reduce)')
      .matches
      ? 0
      : 360
    let frame: number
    function tick(now: number) {
      const t = duration ? Math.min(1, Math.max(0, (now - time) / duration)) : 1
      current.current =
        t === 1
          ? target
          : (start.map(
              (v, i) => v + (target[i] - v) * (1 - (1 - t) ** 3),
            ) as MapBox)
      setView(current.current)
      if (t < 1) frame = requestAnimationFrame(tick)
    }
    frame = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(frame)
  }, [target])
  function zoom(
    width: number,
    x = target[0] + target[2] / 2,
    y = target[1] + target[3] / 2,
  ) {
    const w = Math.max(minWidth, width)
    const h = w * ratio
    setTarget(
      w >= 975
        ? usa
        : [
            Math.max(0, Math.min(975 - w, x - w / 2)),
            Math.max(0, Math.min(610 - h, y - h / 2)),
            w,
            h,
          ],
    )
  }
  return { view, target, setTarget, zoom }
}

function isLive(camera: MapCameraItem) {
  return /^(live|active|online)$/i.test(camera.status)
}

function SolarOverlay({ date }: { date: Date }) {
  const id = useId()
  const { night, twilight, terminator } = useMemo(
    () => solarNightOverlay(date),
    [date],
  )
  if (!twilight) return null
  return (
    <g pointerEvents="none">
      <defs>
        <clipPath id={id}>
          {mainlandStates.map((state) => (
            <path key={state.slug} d={state.d} />
          ))}
        </clipPath>
      </defs>
      <g clipPath={`url(#${id})`}>
        <path
          d={twilight}
          className="fill-[#334965]/20 [html.dark_&]:fill-[#090b29]/30"
        />
        {night && (
          <path
            d={night}
            className="fill-[#283c58]/25 [html.dark_&]:fill-[#030519]/45"
          />
        )}
        {terminator && (
          <path
            d={terminator}
            fill="none"
            vectorEffect="non-scaling-stroke"
            strokeDasharray="5 3"
            className="stroke-[#675741]/70 [html.dark_&]:stroke-[#ffc569]/65"
          />
        )}
      </g>
    </g>
  )
}

// Keep pointer updates local. Project against the current SVG transform,
// including any regional crop, without relaying out pins on every move.
function MapReadout({
  canvas,
  readout,
  date,
}: {
  canvas: RefObject<HTMLDivElement | null>
  readout: string
  date: Date | null
}) {
  const [point, setPoint] =
    useState<ReturnType<typeof invertContiguousAlbers>>(null)
  const phase =
    point && date ? ' · ' + isDaylightAt(point.lat, point.lng, date) : ''
  const cursor = point
    ? `CURSOR ${point.lat.toFixed(2)}° N · ${(-point.lng).toFixed(2)}° W${phase}`
    : ''
  useEffect(() => {
    const node = canvas.current
    const svg = node?.querySelector('svg')
    if (!node || !svg) return
    const clear = () => setPoint(null)
    const move = (event: PointerEvent) => {
      const matrix = svg.getScreenCTM()
      if (!matrix || event.pointerType === 'touch') return clear()
      const { x, y } = new DOMPoint(
        event.clientX,
        event.clientY,
      ).matrixTransform(matrix.inverse())
      setPoint(invertContiguousAlbers(x, y))
    }
    node.addEventListener('pointermove', move)
    node.addEventListener('pointerleave', clear)
    node.addEventListener('pointercancel', clear)
    node.addEventListener('click', clear)
    return () => {
      node.removeEventListener('pointermove', move)
      node.removeEventListener('pointerleave', clear)
      node.removeEventListener('pointercancel', clear)
      node.removeEventListener('click', clear)
    }
  }, [canvas])
  return (
    <div className="flex min-h-8 w-[320px] shrink-0 items-center border-l border-border px-3 font-mono text-xs whitespace-nowrap text-subtext1 uppercase tabular-nums @max-[340px]/atlas:px-1 @max-[340px]/atlas:text-[11px] @max-[760px]/atlas:order-first @max-[760px]/atlas:w-full @max-[760px]/atlas:border-b @max-[760px]/atlas:border-l-0">
      <span aria-live="polite" className={cursor ? 'sr-only' : ''}>
        {readout}
      </span>
      <span aria-hidden="true">{cursor}</span>
    </div>
  )
}

function Preview({ group }: { group: CameraCluster }) {
  const lead = group.cameras[0]
  const count = group.cameras.length
  const place = locationLabel(group.cameras)
  const plate = routePlateFor(lead.stateSlug, lead.locationSlug, lead.title)
  const [image, setImage] = useState<'loading' | 'ready' | 'error'>(
    lead.poster ? 'loading' : 'error',
  )
  return (
    <>
      <div className="relative grid aspect-video place-items-center bg-[#10151e]">
        {image !== 'ready' && (
          <span className="font-mono text-xs tracking-widest text-slate-300">
            {image === 'loading' ? 'LOADING' : 'NO PREVIEW'}
          </span>
        )}
        {lead.poster && (
          <img
            src={lead.poster}
            alt=""
            onLoad={() => setImage('ready')}
            onError={() => setImage('error')}
            className={`absolute inset-0 size-full object-cover ${image === 'ready' ? '' : 'invisible'}`}
          />
        )}
        <span className="absolute top-2 left-2 inline-flex items-center gap-1.5 bg-black/85 px-2 py-1 font-mono text-xs leading-none font-semibold text-white">
          {isLive(lead) ? (
            <>
              <i className="size-2 rounded-full bg-[#e62824]" />
              LIVE
            </>
          ) : (
            'OFFLINE'
          )}
        </span>
        {plate.route && (
          <RouteSign {...plate} className="absolute right-2 bottom-2" />
        )}
      </div>
      <div className="px-2 py-2 font-mono text-[11px]">
        <strong className="block truncate text-text">
          {count > 1 || lead.title === place
            ? place
            : `${lead.title} · ${place}`}
        </strong>
        {count > 1 ? `${count} cameras · Click to zoom` : 'Click to watch'}
      </div>
    </>
  )
}

// Reserve space for pins first, then add labels only where they fit.
function layout(
  groups: Array<CameraCluster>,
  [left, top, w, h]: MapBox,
  width: number,
  selected?: number | null,
) {
  const height = width * ratio
  const pins = groups.flatMap((group) => {
    const x = ((group.x - left) * width) / w
    const y = ((group.y - top) * height) / h
    const anchor = group.anchor ?? group
    if (
      anchor.x < left ||
      anchor.x > left + w ||
      anchor.y < top ||
      anchor.y > top + h
    )
      return []
    const active = group.cameras.find((c) => c.id === selected)
    const camera = active ?? group.cameras[0]
    return [
      {
        group,
        camera,
        active,
        x: Math.max(18, Math.min(width - 18, x)),
        y: Math.max(18, Math.min(height - 18, y)),
        label: pinLabel(group.cameras),
        side: '',
      },
    ]
  })
  // Near the edge of a regional crop, move clipped spokes inwards
  // without stacking the buttons on top of one another.
  const placed: Array<{ x: number; y: number }> = []
  for (const pin of pins) {
    const free = (x: number, y: number) =>
      placed.every((p) => Math.hypot(p.x - x, p.y - y) >= 30)
    if (!free(pin.x, pin.y)) {
      let best = Infinity
      let next = { x: pin.x, y: pin.y }
      for (let y = 18; y <= height - 18; y += 32)
        for (let x = 18; x <= width - 18; x += 32) {
          const distance = Math.hypot(pin.x - x, pin.y - y)
          if (distance < best && free(x, y)) {
            best = distance
            next = { x, y }
          }
        }
      pin.x = next.x
      pin.y = next.y
    }
    placed.push(pin)
  }
  const occupied = pins.map(({ x, y }) => ({
    x: x - 16,
    y: y - 16,
    w: 32,
    h: 32,
  }))
  for (const pin of [...pins].sort(
    (a, b) =>
      Number(!!b.active) - Number(!!a.active) ||
      b.group.cameras.length - a.group.cameras.length,
  )) {
    if (!pin.active && (width < 600 || pin.group.cameras.length === 1)) continue
    const labelWidth = Math.min(180, pin.label.length * 7 + 16)
    for (const side of ['right', 'left']) {
      const x = side === 'right' ? pin.x + 18 : pin.x - 18 - labelWidth
      const y = pin.y - 12
      if (
        x < 0 ||
        x + labelWidth > width ||
        occupied.some(
          (r) =>
            x < r.x + r.w &&
            x + labelWidth > r.x &&
            y < r.y + r.h &&
            y + 24 > r.y,
        )
      )
        continue
      pin.side = side
      occupied.push({ x: x - 12, y: y - 4, w: labelWidth + 24, h: 32 })
      break
    }
  }
  return pins
}

export function UsCameraMap({
  cameras,
  selectedCameraId,
  selectedStateSlug,
  onSelectCamera,
  onSelectState,
  onReset,
  compact = false,
  frameSelectedState = false,
}: UsCameraMapProps) {
  const canvas = useRef<HTMLDivElement>(null)
  // The atlas can render on the server. Pins need the real container
  // width for both clustering and placement, even on the first frame.
  const [width, setWidth] = useState(0)
  const [hover, setHover] = useState<number | null>(null)
  const [solar, setSolar] = useState(true)
  const [date, setDate] = useState<Date | null>(null)
  useEffect(() => {
    const tick = () => setDate(new Date())
    tick()
    const timer = setInterval(tick, 5 * 60_000)
    return () => clearInterval(timer)
  }, [])
  const [localId, setLocalId] = useState<number | null>(null)
  const selected = selectedCameraId === undefined ? localId : selectedCameraId
  const { view, target, setTarget, zoom } = useViewport()
  const [left, top, w, h] = view
  const groups = useMemo(
    () => (width ? clusterMapCameras(cameras, 975 / target[2], width) : []),
    [cameras, target, width],
  )
  const pins = layout(groups, view, width, selected)
  const highlighted = useMemo(
    () => new Set(cameras.filter(isLive).map((c) => c.stateSlug)),
    [cameras],
  )
  const states = useMemo(
    () =>
      US_STATES.filter((state) =>
        cameras.some((c) => c.stateSlug === state.slug),
      ),
    [cameras],
  )
  const focused = pins.find((p) => p.group.cameras[0].id === hover)
  const active = pins.find((p) => p.active)
  const tooltip = focused ?? (active && !active.side ? active : undefined)
  const preview = focused && width >= 300
  const tipWidth = preview
    ? Math.min(202, Math.floor(((width * ratio - 78) * 16) / 9))
    : 224
  const tipGap = !preview && tooltip?.group.anchor ? 92 : 24
  // In translateY, 100% is the actual tooltip height, including wrapped text.
  const tipY =
    tooltip &&
    (tooltip.y > (width * ratio) / 2
      ? `calc(${tooltip.y - tipGap}px - 100%)`
      : `${tooltip.y + tipGap}px`)
  const focusAfterZoom = useRef<number | null>(null)
  const counts = useMemo(() => regionCounts(cameras), [cameras])
  const regions = useRef<HTMLElement>(null)
  // A state change the map made itself (a region button, Reset) keeps its
  // own framing; any other one frames the state's region.
  const ownChange = useRef(false)
  const chosenCamera = cameras.find((c) => c.id === selected)
  // Paused cameras are on the map but never counted as live.
  const live = cameras.filter(isLive)
  const liveStates = new Set(live.map((c) => c.stateSlug)).size
  const readout = chosenCamera
    ? formatCoords(chosenCamera.lat, chosenCamera.lng)
    : selectedStateSlug
      ? `${live.filter((c) => c.stateSlug === selectedStateSlug).length} live · ${US_STATES.find((s) => s.slug === selectedStateSlug)?.abbr ?? ''}`
      : `${live.length} live · ${liveStates} ${liveStates === 1 ? 'state' : 'states'}`

  useEffect(() => {
    if (!frameSelectedState) return
    if (ownChange.current) {
      ownChange.current = false
      return
    }
    setTarget(regionForState(selectedStateSlug ?? null, cameras))
    // Only a new state reframes: a search narrowing the pins does not.
  }, [frameSelectedState, selectedStateSlug])
  useEffect(() => {
    // Keep the pressed region in view on the compact ribbon, scrolling the
    // ribbon alone (never the page).
    const nav = regions.current
    const pressed = nav?.querySelector<HTMLElement>('[aria-pressed="true"]')
    if (!compact || !nav || !pressed) return
    const scroll =
      pressed.offsetLeft -
      nav.offsetLeft -
      (nav.clientWidth - pressed.offsetWidth) / 2
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
    nav.scrollTo({ left: scroll, behavior: reduced ? 'auto' : 'smooth' })
  }, [compact, target])

  useEffect(() => {
    const node = canvas.current!
    const resize = new ResizeObserver(([entry]) => {
      if (entry.contentRect.width) setWidth(entry.contentRect.width)
    })
    resize.observe(node)
    return () => resize.disconnect()
  }, [])
  useEffect(() => {
    if (view !== target || focusAfterZoom.current == null) return
    canvas.current
      ?.querySelector<HTMLButtonElement>(
        `[data-pin="${focusAfterZoom.current}"]`,
      )
      ?.focus({ preventScroll: true })
    focusAfterZoom.current = null
  }, [view, target])

  function choose(group: CameraCluster, keyboard: boolean) {
    if (group.cameras.length > 1) {
      setHover(null)
      if (keyboard) focusAfterZoom.current = group.cameras[0].id
      const points = group.cameras.map((c) => projectAlbersUsa(c.lat, c.lng)!)
      const xs = points.map((p) => p.x),
        ys = points.map((p) => p.y)
      const span = Math.max(
        Math.max(...xs) - Math.min(...xs),
        (Math.max(...ys) - Math.min(...ys)) / ratio,
      )
      zoom(
        Math.max(195, span * 1.5),
        (Math.min(...xs) + Math.max(...xs)) / 2,
        (Math.min(...ys) + Math.max(...ys)) / 2,
      )
    } else {
      setLocalId(group.cameras[0].id)
      onSelectCamera?.(group.cameras[0])
    }
  }

  return (
    <section
      aria-label="US camera map"
      className={`camera-map ${compact ? 'camera-map-compact' : ''}`}
    >
      <nav
        ref={regions}
        className={`map-regions ${compact ? 'flex! overflow-x-auto overscroll-x-contain [scrollbar-width:none]' : ''}`}
        aria-label="Jump to region"
      >
        {US_REGIONS.map((region, i) => (
          <button
            key={region.label}
            className={`flex items-center justify-between gap-2 px-3 whitespace-nowrap ${
              compact
                ? 'min-h-[38px]! shrink-0 grow text-[14px]! last:border-r-0'
                : 'min-h-11! min-w-0 @max-[420px]/atlas:gap-1 @max-[420px]/atlas:px-2 @max-[420px]/atlas:text-[14px]!'
            }`}
            type="button"
            aria-pressed={target === region.viewBox}
            onClick={() => {
              setTarget(region.viewBox)
              if (selectedStateSlug) {
                ownChange.current = true
                onSelectState?.(null)
              }
            }}
          >
            <span className="min-w-0 truncate">{region.label}</span>
            <span
              className={`num shrink-0 font-mono text-xs font-semibold tracking-normal ${counts[i] ? '' : 'opacity-50'}`}
            >
              {counts[i]}
            </span>
          </button>
        ))}
      </nav>
      <div className="min-w-0 self-center">
        <div className="map-canvas" ref={canvas}>
          <svg
            className="absolute inset-0 size-full"
            viewBox={view.join(' ')}
            aria-hidden="true"
            style={contrast}
          >
            {US_STATES.map((state) => {
              const available = states.includes(state)
              return (
                <path
                  key={state.slug}
                  d={state.d}
                  vectorEffect="non-scaling-stroke"
                  className="map-state"
                  data-selectable={available && !!onSelectState}
                  data-live={highlighted.has(state.slug)}
                  data-selected={selectedStateSlug === state.slug}
                  onClick={
                    available && onSelectState
                      ? () =>
                          onSelectState(
                            selectedStateSlug === state.slug
                              ? null
                              : state.slug,
                          )
                      : undefined
                  }
                >
                  <title>{state.name}</title>
                </path>
              )
            })}
            {solar && date && <SolarOverlay date={date} />}
            <path
              d={grid}
              className="map-grid"
              vectorEffect="non-scaling-stroke"
            />
            {pins.map(
              ({ group, x, y }) =>
                group.anchor && (
                  <line
                    key={group.cameras[0].id}
                    x1={group.anchor.x}
                    y1={group.anchor.y}
                    x2={left + (x * w) / width}
                    y2={top + (y * h) / (width * ratio)}
                    stroke="var(--color-accent)"
                    opacity=".65"
                    vectorEffect="non-scaling-stroke"
                  />
                ),
            )}
          </svg>
          {pins.map(({ group, camera, active: chosen, x, y, side, label }) => {
            const id = group.cameras[0].id
            const count = group.cameras.length
            return (
              <button
                type="button"
                className="map-pin"
                key={group.cameras.map((c) => c.id).join('-')}
                data-pin={id}
                style={{ transform: `translate(${x}px, ${y}px)` }}
                data-live={group.cameras.some(isLive)}
                data-selected={!!chosen}
                aria-pressed={count > 1 ? undefined : !!chosen}
                aria-label={
                  count > 1
                    ? `Zoom to ${count} cameras in ${locationLabel(group.cameras)}`
                    : `${camera.title}, ${camera.locationName}, ${camera.stateName}`
                }
                onPointerEnter={(event) => {
                  if (event.pointerType !== 'touch') setHover(id)
                }}
                onPointerLeave={() => setHover(null)}
                onFocus={(event) => {
                  if (
                    event.currentTarget.matches(':focus-visible') ||
                    matchMedia('(hover:hover)').matches
                  )
                    setHover(id)
                }}
                onBlur={() => setHover(null)}
                onKeyDown={(event) => {
                  if (event.key === 'Escape') setHover(null)
                }}
                onClick={(e) => choose(group, e.detail === 0)}
              >
                {chosen && (
                  // The one live beacon: a slow radar ring on the chosen pin.
                  <span
                    aria-hidden="true"
                    className="pointer-events-none absolute size-[26px] animate-ping rounded-[2px] border border-accent opacity-70 [animation-duration:2.4s] motion-reduce:hidden"
                  />
                )}
                <span className="map-signal">{count > 1 ? count : null}</span>
                {side && (
                  <span key={side + label} className="map-tag" data-side={side}>
                    {label}
                  </span>
                )}
              </button>
            )
          })}
          {tooltip && (
            <div
              className={`map-tip ${preview ? 'overflow-hidden p-0!' : ''}`}
              key={tooltip.camera.id}
              style={{
                width: Math.min(width - 16, tipWidth),
                left: Math.max(
                  8,
                  Math.min(width - tipWidth - 8, tooltip.x - tipWidth / 2),
                ),
                top: 0,
                transform: `translateY(clamp(8px, ${tipY}, calc(${width * ratio - 8}px - 100%)))`,
              }}
            >
              {preview ? (
                <Preview
                  key={tooltip.group.cameras[0].poster}
                  group={tooltip.group}
                />
              ) : tooltip.group.cameras.length > 1 ? (
                <>
                  <strong>{locationLabel(tooltip.group.cameras)}</strong>
                  <div>{tooltip.group.cameras.length} cameras · Zoom in</div>
                </>
              ) : (
                <>
                  <strong>{tooltip.camera.title}</strong>
                  <div>
                    {tooltip.camera.locationName} · {tooltip.camera.stateName}
                  </div>
                </>
              )}
            </div>
          )}
        </div>
        <div className="map-tools flex-wrap @max-[420px]/atlas:[&_button]:px-2!">
          {onSelectState && (
            <select
              aria-label="Select state"
              className="min-h-10 flex-1"
              value={selectedStateSlug ?? ''}
              onChange={(e) => onSelectState(e.target.value || null)}
            >
              <option value="">All states</option>
              {states.map((s) => (
                <option value={s.slug} key={s.slug}>
                  {s.name}
                </option>
              ))}
            </select>
          )}
          <MapReadout
            canvas={canvas}
            readout={readout}
            date={solar ? date : null}
          />
          <button
            type="button"
            aria-pressed={solar}
            title="Day and night across the contiguous US"
            className="min-h-8 aria-pressed:bg-surface2 aria-pressed:text-text! aria-pressed:shadow-[inset_0_-2px_var(--color-accent)]"
            onClick={() => setSolar((value) => !value)}
          >
            <Sun
              size={16}
              aria-hidden="true"
              className={solar ? 'text-accent-ink' : ''}
            />
            Solar
          </button>
          <button
            type="button"
            aria-label="Zoom in"
            disabled={target[2] <= minWidth}
            onClick={() => zoom(target[2] / 1.6)}
          >
            <Plus size={18} />
          </button>
          <button
            type="button"
            aria-label="Zoom out"
            disabled={target === usa}
            onClick={() => zoom(target[2] * 1.6)}
          >
            <Minus size={18} />
          </button>
          <button
            type="button"
            onClick={() => {
              setTarget(usa)
              setLocalId(null)
              onReset?.()
              if (selectedStateSlug) ownChange.current = true
              onSelectState?.(null)
            }}
          >
            <RotateCcw size={14} />
            Reset
          </button>
        </div>
      </div>
    </section>
  )
}

export default UsCameraMap
