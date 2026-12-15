import { Link } from '@tanstack/react-router'
import { Pause } from 'lucide-react'
import { useEffect, useState } from 'react'
import { cameraStill, cameraStillSrcSet } from '@/lib/stills'
import { routePlateFor } from '@/lib/usMap'
import { RouteSign } from '@/components/map/RouteSign'

/** How often poster frames are re-fetched while the tab is visible. */
const POSTER_REFRESH_MS = 30_000

/**
 * A cache-busting timestamp that advances every 30s while the tab is visible
 * (and once more when it becomes visible again). 0 on the server and first
 * client render, so hydration is stable and the first paint uses the plain
 * poster URL. Call it once per page and hand the value to every PosterTile.
 */
export function usePosterTick(): number {
  const [tick, setTick] = useState(0)
  useEffect(() => {
    const bump = () => {
      if (document.visibilityState === 'visible') setTick(Date.now())
    }
    const timer = setInterval(bump, POSTER_REFRESH_MS)
    document.addEventListener('visibilitychange', bump)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', bump)
    }
  }, [])
  return tick
}

/**
 * What a camera with no still shows instead of an empty black box: a test
 * slate with a hairline grid, a centre reticule and an optional cue, in the theme's own
 * colours so it reads in light and dark. The caller puts its own readout
 * ("Live · no still") where its tile has room.
 */
export function SignalSlate({
  cue,
  className = '',
}: {
  cue?: string
  className?: string
}) {
  return (
    <span
      aria-hidden="true"
      className={`absolute inset-0 flex flex-col items-center justify-center gap-2 bg-crust bg-[linear-gradient(var(--color-border)_1px,transparent_1px),linear-gradient(90deg,var(--color-border)_1px,transparent_1px)] bg-size-[24px_24px] bg-center text-subtext1 ${className}`}
    >
      <span className="relative grid size-9 place-items-center rounded-full border border-current">
        <span className="absolute inset-x-[-6px] top-1/2 h-px bg-current" />
        <span className="absolute inset-y-[-6px] left-1/2 w-px bg-current" />
        <span className="size-1.5 rounded-full bg-live" />
      </span>
      {cue && (
        <span className="font-mono text-[11px] tracking-[0.12em] uppercase">
          {cue}
        </span>
      )}
    </span>
  )
}

/** A monospace readout chip for a tile, such as "Live · no still". */
export const READOUT =
  'rounded-[2px] bg-black/75 px-1.5 py-1 font-mono text-[11px] leading-none font-semibold tracking-[0.1em] whitespace-nowrap text-white uppercase'

/** A status chip in the tile's top right corner. */
const CHIP =
  'absolute top-2 right-2 inline-flex items-center gap-1 rounded-[2px] px-1.5 py-1 font-mono text-[11px] leading-none font-semibold tracking-[0.08em] uppercase'

/** The two pages a tile can lead to, with their params kept in step. */
type LinkTarget =
  | {
      to: '/locations/$slug/$sublocationSlug'
      params: { slug: string; sublocationSlug: string }
    }
  | {
      to: '/locations/$slug/$sublocationSlug/$cameraSlug'
      params: { slug: string; sublocationSlug: string; cameraSlug: string }
    }

interface PosterTileProps {
  title: string
  /** One short line under the title (location, camera count, views, …). */
  meta?: string
  /** Poster JPEG from `streamPoster`; undefined draws a placeholder. */
  poster?: string
  live?: boolean
  /** Owner has paused this camera — shows a "Paused" chip instead of
   *  the live dot, while the tile stays clickable (DAN-40). Takes priority
   *  over `live` when both are set. */
  paused?: boolean
  /** Highlighted as the camera currently in the featured player. */
  selected?: boolean
  /** From `usePosterTick` — appended as `?t=` to bust the poster cache. */
  tick?: number
  /** Where the tile goes; omit for a camera with no page of its own. */
  link?: LinkTarget
  /** Popularity rank: draws the "#n" chip in the top left corner. */
  rank?: number
  /** Heading level of the title; h3 by default, h2 directly under the page
   *  h1 (no section heading between), h4 beneath an h3. */
  as?: 'h2' | 'h3' | 'h4'
}

/**
 * A poster-frame tile (never a player) linking to a camera or sublocation
 * page: a 16:9 still with the title on a scrim along its bottom edge and a red
 * dot when the camera is live, the Live Wall's tile. Restreamer refreshes the
 * JPEG beside each HLS manifest, so re-requesting it with a new `?t=` every
 * 30s keeps the strip roughly live.
 */
export default function PosterTile({
  title,
  meta,
  poster,
  live = false,
  paused = false,
  selected = false,
  tick = 0,
  link,
  rank,
  as: Title = 'h3',
}: PosterTileProps) {
  // A camera tile resizes its still through the API (320/640 wide, DAN-244)
  // instead of pulling the full-size Restreamer JPEG. A sublocation tile has
  // no camera slug, so it keeps the poster URL it was handed.
  const cam =
    link && 'cameraSlug' in link.params
      ? { ...link.params, cameraSlug: link.params.cameraSlug }
      : undefined
  const resized = poster && cam
  const src = resized
    ? cameraStill(cam.slug, cam.sublocationSlug, cam.cameraSlug, 640, tick)
    : poster && tick
      ? `${poster}?t=${tick}`
      : poster
  // A route plate only where the camera's own title names a real road.
  const plate = cam
    ? routePlateFor(cam.slug, cam.sublocationSlug, title)
    : undefined
  const showPlate = plate?.route && !paused && !selected ? plate : null
  const srcSet = resized
    ? cameraStillSrcSet(cam.slug, cam.sublocationSlug, cam.cameraSlug, tick)
    : undefined
  // A still that will not load (a camera whose source has none right now)
  // falls back to the icon, never an empty black tile. The ref catches one
  // that already failed before the page hydrated, which fires no event. It is
  // the failed address that is remembered, so the next refresh tries again.
  const [failedSrc, setFailedSrc] = useState<string>()
  const failed = failedSrc === src
  const slate = !src || failed
  const frame = `group relative block aspect-video overflow-hidden rounded-[2px] bg-crust text-white no-underline outline-2 -outline-offset-2 transition-[transform,outline-color] duration-200 ${
    selected ? 'outline-accent' : 'outline-transparent'
  }`
  const className = `${frame} hover:outline-accent`
  const body = (
    <>
      {src && !failed ? (
        <img
          ref={(img) => {
            if (img?.complete && img.naturalWidth === 0) setFailedSrc(src)
          }}
          onError={() => setFailedSrc(src)}
          src={src}
          srcSet={srcSet}
          sizes="(min-width: 960px) 33vw, (min-width: 560px) 50vw, 100vw"
          width={640}
          height={360}
          alt={`${title} live view`}
          loading="lazy"
          className="absolute inset-0 h-full w-full object-cover transition-transform duration-200 ease-(--spring-ease-out) group-hover:scale-[1.03]"
        />
      ) : (
        // Lifted above centre: the title scrim covers the bottom.
        <SignalSlate className="pb-[18%]" />
      )}
      {/* The scrim the title sits on. Heavier than the Live Wall's: on a
          180px phone tile the title and meta reach 45% up, and white text
          must hold 4.5:1 there over a white sky. */}
      <span
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 bg-linear-to-t from-black/90 via-black/65 via-50% to-transparent to-80%"
      />
      {(rank !== undefined || showPlate || slate) && (
        <span className="absolute top-2 right-2 left-2 flex flex-wrap items-center gap-1.5">
          {rank !== undefined && (
            <span className="num rounded-[2px] bg-black/75 px-1.5 py-1 font-mono text-xs leading-none font-semibold">
              #{rank}
            </span>
          )}
          {/* Off on a phone tile and beside a right-hand chip, so the
              badges never meet. */}
          {showPlate && (
            <RouteSign
              stateAbbr={showPlate.stateAbbr}
              route={showPlate.route}
              className="max-sm:hidden"
            />
          )}
          {slate && (
            <span className={READOUT}>
              {paused ? 'Paused' : live ? 'Live · no still' : 'No still'}
            </span>
          )}
        </span>
      )}
      {/* A slate says "Paused" in its own readout. */}
      {paused
        ? !slate && (
            <span className={`${CHIP} bg-black/75`}>
              <Pause size={12} aria-hidden="true" />
              Paused
            </span>
          )
        : selected && (
            <span className={`${CHIP} bg-accent text-on-accent`}>
              On screen
            </span>
          )}
      <span className="absolute inset-x-3 bottom-2 block">
        <Title className="mb-0 flex items-center gap-2 font-display text-[17px] leading-tight font-bold tracking-[0.03em] text-white uppercase">
          {live && !paused && (
            <>
              <span className="wall-live-dot" aria-hidden="true" />
              <span className="sr-only">Live:</span>
            </>
          )}
          <span className="line-clamp-1">{title}</span>
        </Title>
        {meta && (
          <span className="line-clamp-1 font-mono text-[11px] leading-snug tracking-[0.04em] text-white/80">
            {meta}
          </span>
        )}
      </span>
    </>
  )
  if (!link) return <div className={frame}>{body}</div>
  return (
    <Link
      {...link}
      aria-current={selected ? 'true' : undefined}
      title={title}
      className={className}
    >
      {body}
    </Link>
  )
}
