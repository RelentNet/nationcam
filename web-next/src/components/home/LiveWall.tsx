import { Link } from '@tanstack/react-router'
import { ArrowRight, Maximize2, Video as VideoIcon } from 'lucide-react'
import { useState } from 'react'
import type { LightningResult, State, Weather } from '@/lib/types'
import type { WallCamera } from '@/lib/homeWall'
import { hasPoster, promote, wallOffer } from '@/lib/homeWall'
import { getPlan } from '@/lib/constructionPricing'
import { trackEvent } from '@/lib/analytics'
import { cameraStill, cameraStillSrcSet } from '@/lib/stills'
import StreamPlayer from '@/components/StreamPlayer'
import { usePosterTick } from '@/components/PosterTile'
import { buttonClasses } from '@/components/Button'

interface LiveWallProps {
  /** Main screen first, from `pickWallCameras`. */
  cameras: Array<WallCamera>
  /** Live cameras and the states they are in, from `networkStat`. */
  stat: { cameras: number; states: number }
  /** States with a live camera, most cameras first. */
  states: Array<State>
  /** Conditions at one location (the featured camera's), shown while a
   *  camera there is on the main screen. */
  conditions: {
    sublocationId: number
    weather: Weather | null
    lightning: LightningResult
  } | null
}

const cameraLink = (cam: WallCamera) => ({
  to: '/locations/$slug/$sublocationSlug/$cameraSlug' as const,
  params: {
    slug: cam.stateSlug,
    sublocationSlug: cam.sublocation.slug,
    cameraSlug: cam.video.slug,
  },
})

const still = (cam: WallCamera, tick?: number) =>
  hasPoster(cam.video)
    ? cameraStill(
        cam.stateSlug,
        cam.sublocation.slug,
        cam.video.slug,
        640,
        tick,
      )
    : undefined

const plural = (n: number, one: string, many: string) => (n === 1 ? one : many)

/** "72° Clear · Wind 8 mph SE · No lightning nearby", from what is known. */
function readout(weather: Weather | null, lightning: LightningResult) {
  const parts: Array<string> = []
  if (weather) {
    parts.push(`${Math.round(weather.temp_f)}° ${weather.condition}`)
    parts.push(`Wind ${Math.round(weather.wind_mph)} mph ${weather.wind_dir}`)
  }
  if (lightning && lightning !== 'unavailable') {
    parts.push(
      lightning.status === 'clear'
        ? 'No lightning nearby'
        : `Lightning ${lightning.status}`,
    )
  }
  return parts.join(' · ')
}

/**
 * The home page's wall: one live main screen, five stills around it and the
 * action rail. Clicking a still swaps it with the main screen; every cell
 * keeps its size, so nothing on the page moves.
 */
export default function LiveWall({
  cameras,
  stat,
  states,
  conditions,
}: LiveWallProps) {
  const [wall, setWall] = useState(cameras)
  const tick = usePosterTick()
  const main = wall.length > 0 ? wall[0] : null
  const offer = wallOffer(main)
  const here =
    main && conditions?.sublocationId === main.sublocation.sublocation_id
      ? readout(conditions.weather, conditions.lightning)
      : ''

  return (
    <section className="wall" aria-label="Live camera wall">
      <div className="wall-screen">
        <div className="wall-mosaic">
          <div className="wall-stage">
            {main ? (
              // Straight to the live camera: the home page runs no pre-roll.
              // Sponsors play on the camera's own page (CameraPlayer).
              <StreamPlayer
                key={main.video.video_id}
                src={main.video.src}
                type={main.video.type}
                autoplay
                muted
                live
                projection={main.video.projection}
                poster={still(main)}
                audioChannels
              />
            ) : (
              // No public camera to show: an empty frame, never a hand-built
              // stream address (every stream is signed through the API).
              <div className="absolute inset-0 flex items-center justify-center">
                <p className="mb-0 text-sm text-subtext1">
                  No live camera right now
                </p>
              </div>
            )}
          </div>

          {wall.slice(1).map((cam, i) => {
            const src = still(cam, tick)
            return (
              // Keyed by slot, not camera: the button stays put (and keeps
              // focus) while what it shows changes.
              <button
                key={i}
                type="button"
                className="wall-tile"
                aria-label={`Put ${cam.video.title} on the main screen`}
                onClick={() => {
                  trackEvent('wall_tile_promoted', { camera: cam.video.slug })
                  setWall((w) => promote(w, i + 1))
                }}
              >
                {src ? (
                  <img
                    src={src}
                    srcSet={cameraStillSrcSet(
                      cam.stateSlug,
                      cam.sublocation.slug,
                      cam.video.slug,
                      tick,
                    )}
                    sizes="(min-width: 1024px) 26vw, (min-width: 640px) 33vw, 50vw"
                    width={640}
                    height={360}
                    alt=""
                    loading="lazy"
                  />
                ) : (
                  <span className="absolute inset-0 flex items-center justify-center text-overlay2">
                    <VideoIcon size={28} aria-hidden="true" />
                  </span>
                )}
                <span className="wall-tile-swap" aria-hidden="true">
                  <Maximize2 size={16} />
                </span>
                <span className="wall-tile-label">
                  <span className="wall-live-dot" aria-hidden="true" />
                  <span className="line-clamp-1">{cam.video.title}</span>
                </span>
              </button>
            )
          })}
        </div>

        {main && (
          <div className="wall-bar" aria-live="polite">
            <div className="min-w-0 flex-1">
              <p className="mb-0 truncate font-display text-lg leading-tight font-semibold tracking-tight text-text">
                {main.video.title}
              </p>
              <p className="mb-0 truncate text-sm leading-snug text-subtext1">
                {main.sublocation.name}, {main.video.state_name}
              </p>
              {conditions && (
                <p className="num mb-0 min-h-[1lh] truncate text-xs leading-snug text-subtext1 lg:hidden">
                  {here || '\u00A0'}
                </p>
              )}
            </div>
            {here && (
              <p className="num mb-0 hidden shrink-0 text-sm font-medium text-text lg:block">
                {here}
              </p>
            )}
            <Link
              {...cameraLink(main)}
              className={buttonClasses({
                variant: 'secondary',
                className: 'shrink-0',
              })}
            >
              <span className="max-sm:sr-only">Open camera page</span>
              <ArrowRight size={16} aria-hidden="true" />
            </Link>
          </div>
        )}
      </div>

      <aside className="wall-rail" aria-label="NationCam">
        <div className="wall-card wall-stat">
          <h1 className="mb-0 flex items-end gap-3 font-sans text-lg leading-tight font-medium tracking-normal text-subtext1">
            <span className="num text-[clamp(64px,5vw,96px)] leading-[0.8] font-medium text-text">
              {stat.cameras}
            </span>
            <span>
              live {plural(stat.cameras, 'camera', 'cameras')}
              <br />
              in {stat.states} {plural(stat.states, 'state', 'states')}
            </span>
          </h1>
          <p className="mt-4 mb-0 text-sm text-subtext1">
            Free to watch. Pick a tile to switch cameras.
          </p>
          {/* Top eight states in two columns of four rows; the full index sits
              lower on the page so no hidden links are clipped in the DOM. */}
          <ul className="wall-states">
            {states.slice(0, 8).map((s) => (
              <li key={s.state_id}>
                <Link to="/locations/$slug" params={{ slug: s.slug }}>
                  {s.name}
                  <span className="num">{s.video_count}</span>
                </Link>
              </li>
            ))}
          </ul>
          <Link
            to="/locations"
            className="inline-flex items-center gap-1.5 pt-4 text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
          >
            Browse every location
            <ArrowRight size={16} aria-hidden="true" />
          </Link>
        </div>

        <Link
          to={offer.to}
          search={
            offer.kind === 'sponsor'
              ? { topic: 'sponsor', camera: main?.video.title }
              : undefined
          }
          className="wall-card group"
        >
          <strong className="block min-h-[2lh] font-display text-lg leading-tight font-semibold">
            {offer.title}
          </strong>
          <span className="mt-1 block min-h-[2lh] text-sm leading-snug text-subtext1">
            {offer.text}
          </span>
          <span className="mt-3 inline-flex items-center gap-1.5 text-sm font-semibold text-accent-ink underline-offset-4 group-hover:underline">
            {offer.kind === 'sponsor'
              ? 'Advertise on this feed'
              : 'Apply for a free camera'}
            <ArrowRight size={16} aria-hidden="true" />
          </span>
        </Link>

        <Link to="/construction" className="wall-card primary group">
          <strong className="block font-display text-lg leading-tight font-semibold">
            Private jobsite wall, from ${getPlan('essential').monthly}/mo
          </strong>
          <span className="mt-1 block text-sm leading-snug text-subtext1">
            Your own cameras on a wall like this one, for your team only, with
            time-lapse and site weather.
          </span>
          {/* The card is the link; this is its button face. */}
          <span className="mt-4 flex h-10 items-center justify-center gap-2 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent transition-colors group-hover:bg-accent-hover">
            Get private cameras
            <ArrowRight size={16} aria-hidden="true" />
          </span>
        </Link>
      </aside>
    </section>
  )
}
