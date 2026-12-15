import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import type { LightningResult, Weather } from '@/lib/types'
import type { WallCamera } from '@/lib/homeWall'
import type { MapCameraItem } from '@/lib/usMap'
import { formatCoords, hasPoster, mapCamera, wallOffer } from '@/lib/homeWall'
import { routePlateFor } from '@/lib/usMap'
import { trackEvent } from '@/lib/analytics'
import { cameraStill } from '@/lib/stills'
import StreamPlayer from '@/components/StreamPlayer'
import { READOUT, SignalSlate, usePosterTick } from '@/components/PosterTile'
import { UsCameraMap } from '@/components/map/UsCameraMap'
import { OnAirBadge, RouteSign } from '@/components/map/RouteSign'

interface LiveWallProps {
  /** The multiviewer's channels, program first, from `pickWallCameras`. */
  cameras: Array<WallCamera>
  /** Every live camera with a page: the map plots the ones it can place. */
  network: Array<WallCamera>
  /** Live cameras and the states they are in, from `networkStat`. */
  stat: { cameras: number; states: number }
  /** Conditions at one location (the featured camera's), shown while a
   *  camera there is on the program monitor. */
  conditions: {
    sublocationId: number
    weather: Weather | null
    lightning: LightningResult
  } | null
}

type Mode = 'map' | 'wall'

const cameraLink = (cam: WallCamera) => ({
  to: '/locations/$slug/$sublocationSlug/$cameraSlug' as const,
  params: {
    slug: cam.stateSlug,
    sublocationSlug: cam.sublocation.slug,
    cameraSlug: cam.video.slug,
  },
})

const still = (cam: WallCamera, width: 320 | 640, tick?: number) =>
  hasPoster(cam.video)
    ? cameraStill(
        cam.stateSlug,
        cam.sublocation.slug,
        cam.video.slug,
        width,
        tick,
      )
    : undefined

const plateOf = (cam: WallCamera) =>
  routePlateFor(cam.stateSlug, cam.sublocation.slug, cam.video.title)

const channel = (i: number) => String(i + 1).padStart(2, '0')

/** "72° Clear · Wind 8 mph SE", or '' with no reading. */
function weatherLine(weather: Weather | null) {
  return weather
    ? `${Math.round(weather.temp_f)}° ${weather.condition} · Wind ${Math.round(weather.wind_mph)} mph ${weather.wind_dir}`
    : ''
}

/** The lightning status on its own line, coloured by severity, never cut. */
function LightningLine({ lightning }: { lightning: LightningResult }) {
  if (!lightning || lightning === 'unavailable') return null
  const tone =
    lightning.status === 'alert'
      ? 'text-live'
      : lightning.status === 'caution'
        ? 'text-accent-ink'
        : 'text-subtext1'
  return (
    <span className={`mt-1 block text-sm font-semibold ${tone}`}>
      {lightning.status === 'clear'
        ? 'No lightning nearby'
        : `Lightning ${lightning.status}`}
    </span>
  )
}

const strip =
  'flex h-11 items-center gap-2 px-3 font-display text-[15px] font-bold tracking-[0.08em] uppercase transition-colors sm:px-4'
const label = 'font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase'
const brackets = [
  'top-3 left-3 border-t-[1.5px] border-l-[1.5px]',
  'top-3 right-3 border-t-[1.5px] border-r-[1.5px]',
  'bottom-3 left-3 border-b-[1.5px] border-l-[1.5px]',
  'right-3 bottom-3 border-r-[1.5px] border-b-[1.5px]',
]

/** The two ways on: the full directory and private cameras. */
function NextSteps({
  cameras,
  className,
}: {
  cameras: number
  className: string
}) {
  return (
    <nav aria-label="Next steps" className={`flex ${className}`}>
      <Link
        to="/locations"
        className={`${strip} grow justify-center border-border text-text no-underline hover:bg-surface1 hover:text-accent-ink sm:border-l`}
      >
        All <span className="num">{cameras}</span> cameras
        <ArrowRight size={16} aria-hidden="true" />
      </Link>
      <Link
        to="/pricing"
        className={`${strip} grow justify-center border-l border-border text-accent-ink no-underline hover:bg-surface1`}
      >
        Private Overwatch
        <ArrowRight size={16} aria-hidden="true" />
      </Link>
    </nav>
  )
}

/**
 * The home page's control room. RADAR MAP (default): every placeable camera
 * on the US map beside the program monitor. MASTER WALL: the program monitor
 * full width beside the program bus. Both share the multiviewer strip, and
 * the monitor stays mounted across the switch, so the stream never restarts.
 * Picking a pin, a state, a channel or a tile cuts the monitor to it.
 */
export default function LiveWall({
  cameras,
  network,
  stat,
  conditions,
}: LiveWallProps) {
  const [mode, setMode] = useState<Mode>('map')
  const [pgmId, setPgmId] = useState(cameras.at(0)?.video.video_id)
  // The map's highlighted state: undefined follows the program camera, null
  // is "no state" after the map's All USA / Reset.
  const [mapState, setMapState] = useState<string | null | undefined>()
  const tick = usePosterTick()
  const bus = useRef<HTMLOListElement>(null)
  // Cameras whose still would not load (a feed refusing or down right now),
  // for this refresh only: the next tick tries every camera again.
  const [failedAt, setFailedAt] = useState({ tick, ids: new Set<number>() })
  const failed = failedAt.tick === tick ? failedAt.ids : new Set<number>()
  const fail = (id: number) =>
    setFailedAt((prev) =>
      prev.tick === tick && prev.ids.has(id)
        ? prev
        : {
            tick,
            ids: new Set(prev.tick === tick ? prev.ids : []).add(id),
          },
    )

  const pins = useMemo(
    () => network.map(mapCamera).filter((c): c is MapCameraItem => c !== null),
    [network],
  )
  const program =
    cameras.find((c) => c.video.video_id === pgmId) ??
    network.find((c) => c.video.video_id === pgmId) ??
    cameras.at(0) ??
    null
  const offer = wallOffer(program)
  const plate = program ? plateOf(program) : null
  const coords = program
    ? formatCoords(program.sublocation.lat, program.sublocation.lng)
    : ''
  const atFeatured =
    !!program &&
    conditions?.sublocationId === program.sublocation.sublocation_id
  const here = atFeatured ? weatherLine(conditions.weather) : ''
  const lightning = atFeatured ? conditions.lightning : null
  const onBus = cameras.findIndex((c) => c.video.video_id === pgmId)
  const radar = mode === 'map'

  function cut(cam: WallCamera, from: string) {
    setMapState(undefined)
    if (cam.video.video_id === program?.video.video_id) return
    trackEvent('wall_tile_promoted', { camera: cam.video.slug, from })
    setPgmId(cam.video.video_id)
  }

  function cutToState(stateSlug: string | null) {
    if (!stateSlug || program?.stateSlug === stateSlug) {
      setMapState(stateSlug ?? null)
      return
    }
    const cam =
      cameras.find((c) => c.stateSlug === stateSlug) ??
      network.find((c) => c.stateSlug === stateSlug && hasPoster(c.video)) ??
      network.find((c) => c.stateSlug === stateSlug)
    if (cam) cut(cam, 'map-state')
  }

  // Arrow keys step through the channels, digits jump (0 is CH 10).
  function busKeys(e: KeyboardEvent) {
    // Never take a browser shortcut (Ctrl+0 zoom, Cmd+1 tab, Alt+arrow back).
    if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return
    const n = cameras.length
    let next = -1
    if (e.key === 'ArrowDown') next = (Math.max(onBus, -1) + 1) % n
    else if (e.key === 'ArrowUp') next = (Math.max(onBus, 0) - 1 + n) % n
    else if (/^[0-9]$/.test(e.key)) next = e.key === '0' ? 9 : +e.key - 1
    if (next < 0 || next >= n) return
    e.preventDefault()
    cut(cameras[next], 'bus')
    bus.current
      ?.querySelectorAll<HTMLButtonElement>('button')
      [next]?.focus({ preventScroll: true })
  }

  return (
    <section
      className="px-[clamp(12px,1.25vw,24px)] pt-5"
      aria-label="Live camera control room"
    >
      {/* Control strip */}
      <div className="flex items-stretch border border-border bg-surface0 sm:flex-wrap">
        <h1 className="mb-0 flex min-h-11 min-w-0 items-center gap-2.5 border-r border-border px-3 max-sm:flex-1 font-mono text-sm font-semibold tracking-[0.12em] whitespace-nowrap text-subtext1 uppercase sm:px-4">
          <span
            aria-hidden="true"
            className="size-2 rounded-full bg-live shadow-[0_0_8px_var(--color-live-glow)]"
          />
          <span className="sr-only">NationCam live cameras: </span>
          <span className="num">
            <b className="font-semibold text-text">{stat.cameras}</b> live ·{' '}
            <b className="font-semibold text-text">{stat.states}</b>{' '}
            {stat.states === 1 ? 'state' : 'states'}
          </span>
        </h1>
        <div
          role="group"
          aria-label="View"
          className="flex shrink-0 border-border sm:border-r"
        >
          {(
            [
              ['map', 'Radar', 'Radar map'],
              ['wall', 'Wall', 'Master wall'],
            ] as const
          ).map(([value, short, name]) => (
            <button
              key={value}
              type="button"
              aria-pressed={mode === value}
              onClick={() => setMode(value)}
              className={`${strip} ${
                mode === value
                  ? 'bg-surface2 text-text shadow-[inset_0_-3px_0_var(--color-accent)]'
                  : 'text-subtext1 hover:bg-surface1 hover:text-text'
              }`}
            >
              <span
                aria-hidden="true"
                className={`size-1.5 ${mode === value ? 'bg-accent shadow-[0_0_8px_var(--color-accent)]' : 'bg-overlay1'}`}
              />
              <span className="sm:hidden">{short}</span>
              <span className="max-sm:hidden">{name}</span>
            </button>
          ))}
        </div>
        {/* On a phone these sit under the program monitor instead, so the
            picture starts right under this one bar. */}
        <NextSteps cameras={stat.cameras} className="ml-auto max-sm:hidden" />
      </div>

      <div
        className={`grid grid-cols-1 border-x border-b border-border bg-surface0 ${
          radar
            ? 'lg:grid-cols-[minmax(0,1fr)_420px]'
            : 'lg:grid-cols-[minmax(0,1fr)_340px]'
        }`}
      >
        {/* Program monitor: first in the DOM, so a phone sees the picture
            first, and never remounted by the view switch. */}
        <div
          className={`min-w-0 lg:row-start-1 lg:border-border ${
            radar ? 'lg:col-start-2 lg:border-l' : 'lg:col-start-1 lg:border-r'
          }`}
        >
          <div
            className={`wall-stage relative aspect-video rounded-none! ${radar ? '' : 'lg:max-h-[max(360px,calc(100svh-300px))] lg:w-full'}`}
          >
            {program ? (
              // Straight to the live camera: the home page runs no pre-roll.
              // Sponsors play on the camera's own page (CameraPlayer).
              <StreamPlayer
                key={program.video.video_id}
                src={program.video.src}
                type={program.video.type}
                autoplay
                muted
                projection={program.video.projection}
                poster={still(program, 640)}
                audioChannels
              />
            ) : (
              // No public camera to show: an empty frame, never a hand-built
              // stream address (every stream is signed through the API).
              <div className="absolute inset-0 flex items-center justify-center bg-[repeating-linear-gradient(135deg,var(--color-crust)_0_14px,var(--color-mantle)_14px_28px)]">
                <p className="mb-0 font-display text-2xl font-extrabold tracking-[0.14em] text-subtext0 uppercase">
                  No signal
                </p>
              </div>
            )}
            {brackets.map((b) => (
              <span
                key={b}
                aria-hidden="true"
                className={`pointer-events-none absolute z-10 size-6 border-[rgba(243,242,236,0.55)] ${b}`}
              />
            ))}
            {program && (
              <div className="pointer-events-none absolute top-5 right-5 left-5 z-10 flex items-start justify-between gap-2">
                <OnAirBadge
                  channel={onBus >= 0 ? onBus + 1 : undefined}
                  className="border-[rgba(243,242,236,0.18)]! bg-[rgba(9,10,12,0.82)]! text-[#f3f2ec]!"
                />
                {plate?.route && (
                  <RouteSign stateAbbr={plate.stateAbbr} route={plate.route} />
                )}
              </div>
            )}
          </div>

          {program && (
            <div aria-live="polite">
              <div className="border-t border-border px-4 py-3">
                <p className={`mb-0 ${label}`}>
                  Program{plate?.stateAbbr && <> · {plate.stateAbbr}</>}
                </p>
                <p
                  className={`mt-1 mb-0 line-clamp-2 font-display leading-[0.95] font-extrabold tracking-[0.01em] text-text uppercase ${
                    radar
                      ? 'min-h-[1.9em] text-[28px]'
                      : 'min-h-[1.9em] text-[clamp(28px,3.2vw,44px)] lg:line-clamp-1 lg:min-h-0'
                  }`}
                >
                  {program.video.title}
                </p>
              </div>
              <dl
                className={`m-0 grid border-t border-border ${radar ? '' : 'sm:grid-cols-3'}`}
              >
                {(
                  [
                    [
                      'Location',
                      `${program.sublocation.name}, ${program.video.state_name}`,
                    ],
                    ['GPS', coords],
                    ['Right now', here],
                  ] as const
                ).map(([term, value], i) => (
                  <div
                    key={term}
                    className={`min-w-0 border-border px-4 py-2.5 ${
                      i === 0
                        ? ''
                        : radar
                          ? 'border-t'
                          : 'max-sm:border-t sm:border-l'
                    }`}
                  >
                    <dt className={label}>{term}</dt>
                    <dd className="m-0 mt-1">
                      <span
                        className={`block truncate text-sm text-text ${i ? 'num font-mono' : ''}`}
                      >
                        {value || (i === 2 && lightning ? '' : '—')}
                      </span>
                      {i === 2 && <LightningLine lightning={lightning} />}
                    </dd>
                  </div>
                ))}
              </dl>
              {/* Offer strip: sponsorship only at the cleared partner
                  locations (`wallOffer`), a free camera everywhere else. */}
              <div className="grid grid-cols-[minmax(0,1fr)_auto] border-t border-border">
                <Link
                  to={offer.to}
                  search={
                    offer.kind === 'sponsor'
                      ? { topic: 'sponsor', camera: program.video.title }
                      : undefined
                  }
                  className="group flex min-h-12 min-w-0 items-center gap-2.5 px-4 py-2 text-text no-underline hover:bg-surface1"
                >
                  <span
                    aria-hidden="true"
                    className="h-5 w-[3px] shrink-0 bg-accent"
                  />
                  <span className="min-w-0 font-display text-[16px] leading-tight font-bold tracking-[0.05em] uppercase group-hover:text-accent-ink">
                    {offer.title}
                  </span>
                </Link>
                <Link
                  {...cameraLink(program)}
                  className="flex min-h-12 items-center gap-2 bg-accent px-4 font-display text-[15px] font-bold tracking-[0.1em] text-on-accent uppercase no-underline transition-colors hover:bg-accent-hover"
                >
                  <span className="max-sm:sr-only">Watch page</span>
                  <ArrowRight size={16} aria-hidden="true" />
                </Link>
              </div>
            </div>
          )}
          <NextSteps
            cameras={stat.cameras}
            className="border-t border-border sm:hidden"
          />
        </div>

        {radar ? (
          <div className="min-w-0 border-t border-border lg:col-start-1 lg:row-start-1 lg:border-t-0 [&_.camera-map]:border-0">
            <UsCameraMap
              cameras={pins}
              selectedCameraId={program?.video.video_id ?? null}
              selectedStateSlug={
                mapState === undefined ? (program?.stateSlug ?? null) : mapState
              }
              onSelectCamera={(pin) => {
                const cam = network.find((c) => c.video.video_id === pin.id)
                if (cam) cut(cam, 'map')
              }}
              onSelectState={cutToState}
            />
          </div>
        ) : (
          <div className="hidden min-w-0 lg:col-start-2 lg:row-start-1 lg:block">
            <p
              className={`mb-0 flex h-9 items-center justify-between border-b border-border px-4 ${label}`}
            >
              Program bus
              <span>Keys 1–0</span>
            </p>
            <ol
              ref={bus}
              className="m-0 list-none p-0"
              aria-label="Program bus"
              onKeyDown={busKeys}
            >
              {cameras.map((cam, i) => {
                const on = cam.video.video_id === program?.video.video_id
                return (
                  <li key={cam.video.video_id}>
                    <button
                      type="button"
                      aria-pressed={on}
                      onClick={() => cut(cam, 'bus')}
                      className={`grid min-h-[52px] w-full grid-cols-[56px_minmax(0,1fr)] items-stretch border-b border-border text-left transition-colors hover:bg-surface1 ${
                        on
                          ? 'bg-surface2 shadow-[inset_3px_0_0_var(--color-accent)]'
                          : ''
                      }`}
                    >
                      <span
                        className={`num flex flex-col items-center justify-center gap-1.5 border-r border-border font-mono text-xs font-semibold ${on ? 'text-accent-ink' : 'text-subtext0'}`}
                      >
                        <span
                          aria-hidden="true"
                          className={`size-1.5 rounded-full ${on ? 'bg-live shadow-[0_0_8px_var(--color-live)]' : 'bg-overlay1'}`}
                        />
                        CH {channel(i)}
                      </span>
                      <span className="min-w-0 self-center px-3 py-2">
                        <span className="block truncate font-display text-[17px] leading-none font-bold tracking-[0.04em] text-text uppercase">
                          {cam.video.title}
                        </span>
                        <span className="mt-1.5 block truncate font-mono text-[11px] text-subtext0">
                          {cam.sublocation.name} · {plateOf(cam).stateAbbr}
                        </span>
                      </span>
                    </button>
                  </li>
                )
              })}
            </ol>
          </div>
        )}

        {/* Multiviewer */}
        {cameras.length > 1 && (
          <div className="min-w-0 border-t border-border lg:col-span-2">
            <p
              className={`mb-0 flex h-9 items-center justify-between border-b border-border px-4 ${label}`}
            >
              Multiviewer · coast to coast
              <span className="num">{cameras.length} feeds</span>
            </p>
            <ul className="m-0 flex list-none overflow-x-auto overscroll-x-contain p-0">
              {cameras.map((cam, i) => {
                const src = still(cam, 320, tick)
                const on = cam.video.video_id === program?.video.video_id
                return (
                  <li
                    key={cam.video.video_id}
                    className="w-44 shrink-0 border-r border-border last:border-r-0 lg:w-auto lg:min-w-0 lg:flex-1"
                  >
                    <button
                      type="button"
                      aria-pressed={on}
                      aria-label={`Cut to ${cam.video.title}`}
                      onClick={() => cut(cam, 'multiviewer')}
                      className="group relative block aspect-video w-full overflow-hidden bg-crust text-left"
                    >
                      {src && !failed.has(cam.video.video_id) ? (
                        <img
                          ref={(img) => {
                            // A still that failed before hydration fires no
                            // error event.
                            if (img?.complete && img.naturalWidth === 0)
                              fail(cam.video.video_id)
                          }}
                          onError={() => fail(cam.video.video_id)}
                          src={src}
                          width={320}
                          height={180}
                          alt=""
                          loading="lazy"
                          className={`absolute inset-0 size-full object-cover transition-opacity ${on ? 'opacity-100' : 'opacity-75 group-hover:opacity-100'}`}
                        />
                      ) : (
                        <>
                          <SignalSlate className="pb-5" />
                          {!on && (
                            <span
                              className={`absolute top-1.5 left-1.5 z-10 ${READOUT} text-[10px]!`}
                            >
                              {src ? 'Signal lost' : 'No still'}
                            </span>
                          )}
                        </>
                      )}
                      <span
                        aria-hidden="true"
                        className={`pointer-events-none absolute inset-0 z-10 ${
                          on
                            ? 'shadow-[inset_0_0_0_2px_var(--color-accent)]'
                            : 'group-hover:shadow-[inset_0_0_0_1px_var(--color-subtext1)]'
                        }`}
                      />
                      {on && (
                        <span className="absolute top-1.5 left-1.5 z-10 bg-accent px-1.5 py-0.5 font-mono text-[10px] leading-none font-bold tracking-[0.12em] text-on-accent">
                          PGM
                        </span>
                      )}
                      <span className="absolute inset-x-0 bottom-0 z-10 flex items-center gap-1.5 bg-[rgba(9,10,12,0.82)] px-2 py-1 font-mono text-[11px] leading-tight text-[#f3f2ec] uppercase">
                        <span
                          aria-hidden="true"
                          className="size-1.5 shrink-0 rounded-full bg-live"
                        />
                        <b className="shrink-0 font-semibold text-[#ff7426]">
                          {channel(i)} {plateOf(cam).stateAbbr}
                        </b>
                        <span className="truncate">{cam.video.title}</span>
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </div>
        )}
      </div>
    </section>
  )
}
