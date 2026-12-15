import { Link, useNavigate } from '@tanstack/react-router'
import {
  ArrowRight,
  Check,
  ChevronLeft,
  ChevronRight,
  CloudSun,
  Code,
  History,
  Share2,
  Video as VideoIcon,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import type {
  Alert,
  Camera,
  EventItem,
  Frame,
  LightningResult,
  RelatedPost,
  Sublocation,
  Video,
  Weather,
} from '@/lib/types'
import { SITE_URL, streamPoster } from '@/lib/seo'
import { hasPoster, isSponsorable } from '@/lib/homeWall'
import { routePlateFor } from '@/lib/usMap'
import { OnAirBadge, RouteSign } from '@/components/map/RouteSign'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import CameraPlayer from '@/components/CameraPlayer'
import CameraToolbar from '@/components/CameraToolbar'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import { buttonClasses } from '@/components/Button'
import RuledGrid, { RuledCell } from '@/components/ui/RuledGrid'
import NowPanel, { LocalClock, sinceLabel } from '@/components/NowPanel'
import SnapshotStrip from '@/components/SnapshotStrip'
import BannerSlot from '@/components/BannerSlot'
import EditorialText from '@/components/EditorialText'
import EmbedSnippet from '@/components/EmbedSnippet'
import OfferCard from '@/components/viewing/OfferCard'
import {
  LiveDot,
  LocationCrumbs,
  RAIL_GRID,
  SectionTitle,
  useCopy,
} from '@/components/viewing/Chrome'
import { plural } from '@/components/viewing/directory'
import { useCameraFilter } from '@/hooks/useCameraFilter'
import { useArrowKeyNav } from '@/hooks/useArrowKeyNav'
import { recordRecentCamera } from '@/hooks/useRecentCameras'

/** The search/sort toolbar only earns its space once the strip gets long. */
const TOOLBAR_MIN = 12

/** The primary button look, for a `<Link>`. */
export const CTA_CLASS = buttonClasses({ variant: 'primary' })

/** A tight surface: the card every block under the player sits in. */
export const CARD = 'rounded-[2px] border border-border bg-surface0'

/** The rail's banner: the `mobile` placement, from xl up only. Below xl the
 *  root layout shows that same placement under the page, and from xl up it
 *  shows `left` and `right` in the gutters, so no placement is ever asked for
 *  (or billed) twice on one page. Renders nothing until an ad is sold. */
export const RAIL_BANNER = 'hidden xl:flex xl:justify-center'

/** A link or button in the action bar under the player. */
const ACTION =
  'inline-flex h-10 items-center gap-1.5 font-mono text-xs font-semibold tracking-[0.08em] text-text uppercase transition-colors hover:text-accent-ink'

const MORE_LINK =
  'inline-flex items-center gap-1 font-semibold text-accent-ink underline-offset-4 hover:underline'

interface SublocationPageProps {
  stateSlug: string
  sublocation: Sublocation
  videos: Array<Video>
  /** The camera in the featured player; null when the sublocation has none. */
  featured: Video | null
  /** Set on the camera route — adds that camera's About and view count. */
  camera?: Camera
  /** Every sublocation in the state; this one is filtered out for "More in". */
  siblings: Array<Sublocation>
  weather: Weather | null
  /** Satellite lightning status from the route loader — the "Right now"
   *  panel's lightning card. `null`/omitted renders no card. */
  lightning?: LightningResult
  /** Active NWS watches/warnings from the route loader — the "Right now"
   *  panel's alert banners. Empty/omitted renders nothing. */
  alerts?: Array<Alert>
  /** Up to 3 published Field notes for this camera (or, on the hub page, this
   *  sublocation) — fetched by the route loader. Empty renders no block. */
  relatedPosts?: Array<RelatedPost>
  /** Today's archived stills for `camera` — fetched by the camera route's
   *  loader. Empty (or no camera) renders no "Today at" section. */
  frames?: Array<Frame>
  /** Up to 3 upcoming events for this camera (or, on the hub page, this
   *  sublocation) — fetched by the route loader. Empty renders no block. */
  events?: Array<EventItem>
}

/**
 * One view for the sublocation hub and the camera page, video first: a compact
 * masthead, then one two-column stage. Left: the live player with its action
 * bar, the cameras here, the day's stills, About, events and notes. Right: the
 * "Right now" rail with the offer and the visit card. The state's other spots
 * run full width under both.
 */
export default function SublocationPage({
  stateSlug,
  sublocation,
  videos,
  featured,
  camera,
  siblings,
  weather,
  lightning = null,
  alerts = [],
  relatedPosts = [],
  frames = [],
  events = [],
}: SublocationPageProps) {
  const tick = usePosterTick()
  const { search, setSearch, sort, setSort, filtered } = useCameraFilter(videos)
  const liveCount = videos.filter((v) => v.status === 'active').length
  // A camera's own page has its camera even if the list of the place's
  // cameras came back empty.
  const hasAnyCamera = Boolean(featured || videos.length > 0)
  const sponsorable = isSponsorable({ stateSlug, sublocation })
  const others = siblings.filter(
    (s) => s.sublocation_id !== sublocation.sublocation_id,
  )
  const hasVisit = Boolean(
    sublocation.address || sublocation.host_name || sublocation.lat != null,
  )
  const abouts = [
    { title: `About ${camera?.title}`, text: camera?.about ?? '' },
    { title: `About ${sublocation.name}`, text: sublocation.about },
  ].filter((a) => a.text.trim())

  // Previous/next camera within this sublocation, following the same order
  // as the poster strip below. Wraps at the ends. Hidden when there's only
  // one camera here, or when the current one has been filtered out of the
  // poster strip by the search box.
  const currentIndex = camera
    ? filtered.findIndex((v) => v.video_id === camera.video_id)
    : -1
  const hasCameraNav =
    Boolean(camera) &&
    videos.length >= 2 &&
    currentIndex !== -1 &&
    filtered.length >= 2
  const prevVideo = hasCameraNav
    ? filtered[(currentIndex - 1 + filtered.length) % filtered.length]
    : null
  const nextVideo = hasCameraNav
    ? filtered[(currentIndex + 1) % filtered.length]
    : null

  const navigate = useNavigate()
  const goToCamera = (target: Video | null) => {
    if (!target) return
    navigate({
      to: '/locations/$slug/$sublocationSlug/$cameraSlug',
      params: {
        slug: stateSlug,
        sublocationSlug: sublocation.slug,
        cameraSlug: target.slug,
      },
    })
  }
  useArrowKeyNav(
    () => goToCamera(prevVideo),
    () => goToCamera(nextVideo),
  )

  // Remember this camera as recently watched, for the home page's row.
  useEffect(() => {
    if (!camera) return
    recordRecentCamera({
      path: `/locations/${stateSlug}/${sublocation.slug}/${camera.slug}`,
      title: camera.title,
      subtitle: `${sublocation.name} · ${sublocation.state_name}`,
      poster: streamPoster(
        camera.src,
        camera.status === 'active',
        camera.poster_url,
      ),
    })
  }, [camera, stateSlug, sublocation])

  const views = camera?.view_count ?? 0
  // Only a real road gets a plate: the camera's title, or the place's name on
  // the hub. A venue or a marina view never gets a made-up route.
  const plate = routePlateFor(
    stateSlug,
    sublocation.slug,
    camera ? camera.title : sublocation.name,
  )
  const scope = camera
    ? { videoId: camera.video_id }
    : { sublocationId: sublocation.sublocation_id }

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeroSection
        title={camera ? camera.title : sublocation.name}
        // The location's wordmark stands for the location, not for one camera.
        branding={camera ? { ...sublocation, title_url: '' } : sublocation}
        allowSponsorBranding={sponsorable}
        fallbackTourism={
          sublocation.state_tourism_url
            ? {
                name: sublocation.state_tourism_name,
                url: sublocation.state_tourism_url,
              }
            : undefined
        }
        tagline={camera ? undefined : sublocation.description || undefined}
        breadcrumb={
          <LocationCrumbs
            state={{ slug: stateSlug, name: sublocation.state_name }}
            sublocation={sublocation}
            camera={camera}
          />
        }
        stats={
          <>
            {plate.route && (
              <RouteSign stateAbbr={plate.stateAbbr} route={plate.route} />
            )}
            {camera ? (
              camera.status === 'active' ? (
                <OnAirBadge />
              ) : (
                <span>Paused</span>
              )
            ) : (
              <span className="inline-flex items-center gap-2">
                {liveCount > 0 && <LiveDot />}
                <span>
                  <span className="num">{liveCount}</span> live{' '}
                  {liveCount === 1 ? 'camera' : 'cameras'}
                </span>
              </span>
            )}
            {views > 0 && (
              <span>
                <span className="num">{views.toLocaleString('en-US')}</span>{' '}
                {views === 1 ? 'view' : 'views'}
              </span>
            )}
            {weather && (
              <span className="inline-flex items-baseline gap-1.5">
                <LocalClock
                  timeZone={weather.timezone}
                  initial={weather.fetched_at}
                  className="num"
                />
                local time
              </span>
            )}
          </>
        }
        actions={
          prevVideo &&
          nextVideo && (
            <div className="flex gap-2">
              <CameraStep
                video={prevVideo}
                stateSlug={stateSlug}
                sublocationSlug={sublocation.slug}
                dir="prev"
              />
              <CameraStep
                video={nextVideo}
                stateSlug={stateSlug}
                sublocationSlug={sublocation.slug}
                dir="next"
              />
            </div>
          )
        }
      />

      <div className="measure">
        {/* Shown whenever the place has cameras: with every one paused there
            is no player, but the cameras and the reading stay. */}
        {hasAnyCamera && (
          <FeaturedBlock
            video={featured}
            sublocation={sublocation}
            stateSlug={stateSlug}
            camera={camera}
            weather={weather}
            lightning={lightning}
            alerts={alerts}
            hasArchive={
              frames.length > 0 || (featured !== null && hasPoster(featured))
            }
            below={
              <>
                {camera && frames.length > 0 && (
                  <SnapshotStrip
                    sublocationName={sublocation.name}
                    stateSlug={stateSlug}
                    sublocationSlug={sublocation.slug}
                    cameraSlug={camera.slug}
                    frames={frames}
                    sunrise={weather?.sunrise}
                    sunset={weather?.sunset}
                  />
                )}
                {abouts.map((a) => (
                  <AboutBlock key={a.title} title={a.title} text={a.text} />
                ))}
                <UpcomingSection
                  events={events}
                  stateSlug={stateSlug}
                  currentVideoId={camera?.video_id}
                />
                <FieldNotesSection posts={relatedPosts} />
              </>
            }
            rail={
              <>
                {hasVisit && <PlanVisitCard sublocation={sublocation} />}
                <BannerSlot
                  placement="mobile"
                  {...scope}
                  className={RAIL_BANNER}
                />
              </>
            }
          >
            {/* ── Camera strip — posters, not players ── */}
            {(videos.length > 1 || !featured) && (
              <section
                className="mt-8 first:mt-0"
                aria-labelledby="cameras-here"
              >
                <SectionTitle
                  id="cameras-here"
                  title={
                    camera
                      ? 'Other cameras here'
                      : `Cameras at ${sublocation.name}`
                  }
                  aside={
                    <>
                      <span className="num">{liveCount}</span> live
                    </>
                  }
                />
                {videos.length > TOOLBAR_MIN && (
                  <CameraToolbar
                    search={search}
                    onSearchChange={setSearch}
                    sort={sort}
                    onSortChange={setSort}
                    resultCount={filtered.length}
                  />
                )}
                {filtered.length > 0 ? (
                  <CameraGrid dense>
                    {filtered.map((v) => (
                      <PosterTile
                        key={v.video_id}
                        as="h3"
                        title={v.title}
                        poster={streamPoster(
                          v.src,
                          v.status === 'active',
                          v.poster_url,
                        )}
                        live={v.status === 'active'}
                        paused={v.status === 'paused'}
                        selected={v.video_id === featured?.video_id}
                        tick={tick}
                        link={{
                          to: '/locations/$slug/$sublocationSlug/$cameraSlug',
                          params: {
                            slug: stateSlug,
                            sublocationSlug: sublocation.slug,
                            cameraSlug: v.slug,
                          },
                        }}
                      />
                    ))}
                  </CameraGrid>
                ) : (
                  <p className="mb-0 text-sm text-subtext1">
                    No cameras matching &ldquo;{search}&rdquo;
                  </p>
                )}
              </section>
            )}
          </FeaturedBlock>
        )}

        {/* ── More in this state ── */}
        {others.length > 0 && (
          <section className="mt-10" aria-labelledby="more-in-state">
            <SectionTitle
              id="more-in-state"
              title={`More in ${sublocation.state_name}`}
              aside={
                <Link
                  to="/locations/$slug"
                  params={{ slug: stateSlug }}
                  className={MORE_LINK}
                >
                  All of {sublocation.state_name}
                  <ArrowRight size={14} aria-hidden="true" />
                </Link>
              }
            />
            <CameraGrid dense>
              {others.map((s) => (
                <PosterTile
                  key={s.sublocation_id}
                  as="h3"
                  title={s.name}
                  meta={sublocationMeta(s)}
                  poster={s.poster_url || undefined}
                  live={s.video_count > 0}
                  tick={tick}
                  link={{
                    to: '/locations/$slug/$sublocationSlug',
                    params: { slug: stateSlug, sublocationSlug: s.slug },
                  }}
                />
              ))}
            </CameraGrid>
          </section>
        )}

        {/* Empty state — framed as an invitation (the page is noindex'd). */}
        {!hasAnyCamera && (
          <ComingSoon title={`Coming to ${sublocation.name}`}>
            <p className="mx-auto max-w-[65ch] text-subtext1">
              We don&rsquo;t have a live camera at {sublocation.name} yet. Know
              a spot here worth watching? You could host the first one. It costs
              nothing.
            </p>
            <Link to="/free-camera" className={CTA_CLASS}>
              Host a camera here &rarr;
            </Link>
          </ComingSoon>
        )}
      </div>
    </div>
  )
}

/** The card a place with no camera yet shows in place of the stage. */
export function ComingSoon({
  title,
  children,
}: {
  title: string
  children: React.ReactNode
}) {
  return (
    <div className={`${CARD} mt-2 px-6 py-10 text-center`}>
      <VideoIcon
        size={32}
        className="mx-auto mb-4 text-overlay2"
        aria-hidden="true"
      />
      <h2 className="mb-2 font-display text-[26px] leading-none font-extrabold tracking-[0.02em] uppercase">
        {title}
      </h2>
      {children}
    </div>
  )
}

/** Previous / next camera here, in the masthead. The arrow keys do the same. */
function CameraStep({
  video,
  stateSlug,
  sublocationSlug,
  dir,
}: {
  video: Video
  stateSlug: string
  sublocationSlug: string
  dir: 'prev' | 'next'
}) {
  const label = `${dir === 'prev' ? 'Previous' : 'Next'} camera: ${video.title}`
  return (
    <Link
      to="/locations/$slug/$sublocationSlug/$cameraSlug"
      params={{ slug: stateSlug, sublocationSlug, cameraSlug: video.slug }}
      aria-label={label}
      title={label}
      className={buttonClasses({ variant: 'secondary', size: 'sm' })}
    >
      {dir === 'prev' && <ChevronLeft size={16} aria-hidden="true" />}
      {dir === 'prev' ? 'Prev' : 'Next'}
      {dir === 'next' && <ChevronRight size={16} aria-hidden="true" />}
    </Link>
  )
}

/**
 * The stage: the page's one live player (pre-roll gated) with its action bar
 * and `children` (the camera strip), then `below`, on the left, and the rail
 * on the right:
 * the "Right now" panel when there is weather, the offer for this camera
 * (sponsor a cleared location, host a free camera anywhere else), then `rail`.
 * The rail drops under the left column below 1024px. Shared with the state
 * page, which features a camera without being its page.
 */
export function FeaturedBlock({
  video,
  sublocation,
  stateSlug,
  camera,
  weather = null,
  lightning = null,
  alerts = [],
  hasArchive = false,
  rail,
  children,
  below,
}: {
  /** Null when every camera here is paused: no player, the rest stays. */
  video: Video | null
  /** The camera's sublocation — needed for its links, the panel and the offer. */
  sublocation?: Sublocation
  stateSlug: string
  /** Set on the camera's own page: the bar gets archive, embed and share. */
  camera?: Camera
  weather?: Weather | null
  lightning?: LightningResult
  alerts?: Array<Alert>
  /** Whether the camera has archived stills to link to. */
  hasArchive?: boolean
  /** More rail blocks, under the offer. */
  rail?: React.ReactNode
  /** The strip under the player's bar. */
  children?: React.ReactNode
  /** The rest of the left column. On a phone the rail comes before it, so
   *  the conditions are not pushed under the long reading. */
  below?: React.ReactNode
}) {
  return (
    // `auto 1fr`: the first row is exactly as tall as the player's block, so
    // a rail taller than it never opens a gap above `below`.
    <div className={`${RAIL_GRID} lg:grid-rows-[auto_1fr]`}>
      <div className="min-w-0 lg:col-start-1">
        {/* Keyed by camera, so the pre-roll starts fresh for each one. */}
        {video && <CameraPlayer key={video.video_id} camera={video} />}
        {!video ? null : camera && sublocation ? (
          <CameraActions
            camera={camera}
            sublocation={sublocation}
            stateSlug={stateSlug}
            hasArchive={hasArchive}
          />
        ) : (
          <div className="mt-2 flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-[2px] border border-border bg-surface0 px-4 py-3">
            <div className="min-w-0">
              <h2 className="mb-0 truncate font-display text-[22px] leading-none font-extrabold tracking-[0.02em] uppercase">
                {video.title}
              </h2>
              <p className="mt-0.5 mb-0 truncate text-sm leading-snug text-subtext1">
                {video.sublocation_name
                  ? `${video.sublocation_name}, ${video.state_name}`
                  : video.state_name}
              </p>
            </div>
            {sublocation && (
              <Link
                to="/locations/$slug/$sublocationSlug/$cameraSlug"
                params={{
                  slug: stateSlug,
                  sublocationSlug: sublocation.slug,
                  cameraSlug: video.slug,
                }}
                className={buttonClasses({ variant: 'secondary', size: 'sm' })}
              >
                Open camera page &rarr;
              </Link>
            )}
          </div>
        )}
        {children}
      </div>
      <aside className="flex min-w-0 flex-col gap-4 lg:col-start-2 lg:row-span-2 lg:row-start-1">
        {weather && sublocation && (
          <NowPanel
            weather={weather}
            sublocation={sublocation}
            lightning={lightning}
            alerts={alerts}
          />
        )}
        <OfferCard
          cam={video && sublocation ? { video, stateSlug, sublocation } : null}
        />
        {rail}
      </aside>
      <div className="flex min-w-0 flex-col gap-10 empty:hidden lg:col-start-1 lg:mt-4">
        {below}
      </div>
    </div>
  )
}

/**
 * The bar under the player on a camera's own page: its archive, the place's
 * conditions, the embed code (opens in place), a share link, and who hosts it.
 */
function CameraActions({
  camera,
  sublocation,
  stateSlug,
  hasArchive,
}: {
  camera: Camera
  sublocation: Sublocation
  stateSlug: string
  hasArchive: boolean
}) {
  const [embedOpen, setEmbedOpen] = useState(false)
  const [copied, copy] = useCopy()
  const params = { slug: stateSlug, sublocationSlug: sublocation.slug }
  return (
    <div className="mt-2 rounded-[2px] border border-border bg-surface0">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1 px-4 py-2">
        {hasArchive && (
          <Link
            to="/locations/$slug/$sublocationSlug/$cameraSlug/archive"
            params={{ ...params, cameraSlug: camera.slug }}
            className={ACTION}
          >
            <History size={16} aria-hidden="true" />
            Archive
          </Link>
        )}
        {sublocation.lat != null && sublocation.lng != null && (
          <Link
            to="/locations/$slug/$sublocationSlug/conditions"
            params={params}
            className={ACTION}
          >
            <CloudSun size={16} aria-hidden="true" />
            Conditions
          </Link>
        )}
        <button
          type="button"
          onClick={() => setEmbedOpen((open) => !open)}
          aria-expanded={embedOpen}
          aria-controls="embed-panel"
          className={`${ACTION} ${embedOpen ? 'text-accent-ink' : ''}`}
        >
          <Code size={16} aria-hidden="true" />
          Embed
        </button>
        <button
          type="button"
          onClick={() =>
            copy(
              `${SITE_URL}/locations/${stateSlug}/${sublocation.slug}/${camera.slug}`,
            )
          }
          // Fixed width: the label changes, the bar must not shift.
          className={`${ACTION} w-28`}
        >
          {copied ? (
            <Check size={16} aria-hidden="true" />
          ) : (
            <Share2 size={16} aria-hidden="true" />
          )}
          <span aria-live="polite">
            {copied ? 'Link copied' : 'Share link'}
          </span>
        </button>
        {sublocation.host_name && (
          <span className="text-sm text-subtext1 sm:ml-auto">
            Hosted by{' '}
            {sublocation.host_url ? (
              <a
                href={sublocation.host_url}
                target="_blank"
                rel="noopener noreferrer"
                className="font-medium text-accent-ink underline-offset-4 hover:underline"
              >
                {sublocation.host_name} ↗
              </a>
            ) : (
              <span className="font-medium text-text">
                {sublocation.host_name}
              </span>
            )}
          </span>
        )}
      </div>
      {embedOpen && (
        <div id="embed-panel" className="border-t border-border p-4">
          <EmbedSnippet
            stateSlug={stateSlug}
            sublocationSlug={sublocation.slug}
            cameraSlug={camera.slug}
            title={camera.title}
          />
        </div>
      )}
    </div>
  )
}

/** Editorial copy in a tight card, the prose capped at a readable measure. */
export function AboutBlock({ title, text }: { title: string; text: string }) {
  if (!text.trim()) return null
  return (
    <section className={`${CARD} p-5 sm:p-6`}>
      <h2 className="mb-3 font-display text-[22px] leading-none font-extrabold tracking-[0.02em] uppercase">
        {title}
      </h2>
      <div className="max-w-[65ch] [&_h2]:mt-6 [&_h2]:text-lg [&_p:last-child]:mb-0 [&_ul:last-child]:mb-0">
        <EditorialText text={text} />
      </div>
    </section>
  )
}

/** "2026-09-27T18:00:00Z" -> "Sep 27, 6:00 PM" in the given zone, or the
 *  viewer's own zone when none is passed. */
function eventWhenText(iso: string, timeZone?: string): string {
  return new Date(iso).toLocaleString('en-US', {
    timeZone,
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

/**
 * An event's date/time, in the viewer's own local time zone — not the
 * camera's. The server has no idea what zone the browser is in, so it renders
 * UTC first (deterministic, identical to the client's first paint) and a
 * post-mount effect swaps to the browser's real zone — the same
 * render-then-correct pattern `LocalClock` uses for the location's clock.
 */
export function EventWhen({ iso }: { iso: string }) {
  const [text, setText] = useState(() => eventWhenText(iso, 'UTC'))
  useEffect(() => setText(eventWhenText(iso)), [iso])
  return <span className="tabular-nums">{text}</span>
}

/**
 * Up to 3 upcoming events, shown on a camera or sublocation page. Renders
 * nothing when there are none.
 */
export function UpcomingSection({
  events,
  stateSlug,
  currentVideoId,
}: {
  events: Array<EventItem>
  stateSlug: string
  /** The camera already being watched — its own "Watch here" link is hidden. */
  currentVideoId?: number
}) {
  if (events.length === 0) return null
  return (
    <section aria-labelledby="upcoming-events">
      <SectionTitle id="upcoming-events" title="Upcoming" />
      <RuledGrid cols={3}>
        {events.map((e) => (
          <RuledCell key={e.event_id} className="p-5">
            <p className="mb-1.5 text-xs leading-none text-subtext1">
              <EventWhen iso={e.starts_at} />
            </p>
            <h3 className="mb-2 line-clamp-2 text-body leading-snug text-text">
              {e.title}
            </h3>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
              {e.video_id != null &&
                e.video_slug &&
                e.video_id !== currentVideoId && (
                  <Link
                    to="/locations/$slug/$sublocationSlug/$cameraSlug"
                    params={{
                      slug: stateSlug,
                      sublocationSlug: e.sublocation_slug,
                      cameraSlug: e.video_slug,
                    }}
                    className={`text-sm ${MORE_LINK}`}
                  >
                    Watch here &rarr;
                  </Link>
                )}
              {e.url && (
                <a
                  href={e.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={`text-sm ${MORE_LINK}`}
                >
                  Event site ↗
                </a>
              )}
            </div>
          </RuledCell>
        ))}
      </RuledGrid>
    </section>
  )
}

/** Up to 3 related published Field notes. Renders nothing when there are none. */
function FieldNotesSection({ posts }: { posts: Array<RelatedPost> }) {
  if (posts.length === 0) return null
  return (
    <section aria-labelledby="field-notes">
      <SectionTitle
        id="field-notes"
        title="Field notes"
        aside={
          <Link to="/notes" className={MORE_LINK}>
            All notes <ArrowRight size={14} aria-hidden="true" />
          </Link>
        }
      />
      <RuledGrid cols={3}>
        {posts.map((p) => (
          <RuledCell
            key={p.post_id}
            className="relative p-5 transition-colors hover:bg-surface1"
          >
            {p.published_at && (
              <p className="num mb-1.5 text-xs leading-none text-subtext1">
                {new Date(p.published_at).toLocaleDateString('en-US', {
                  month: 'short',
                  day: 'numeric',
                  year: 'numeric',
                })}
              </p>
            )}
            <h3 className="mb-1.5 line-clamp-2 text-body leading-snug text-text">
              <Link
                to="/notes/$slug"
                params={{ slug: p.slug }}
                className="no-underline after:absolute after:inset-0 after:content-[''] hover:text-accent-ink"
              >
                {p.title}
              </Link>
            </h3>
            {p.excerpt && (
              <p className="mb-0 line-clamp-2 text-sm text-subtext1">
                {p.excerpt}
              </p>
            )}
          </RuledCell>
        ))}
      </RuledGrid>
    </section>
  )
}

/** One-line tile meta for a sublocation: its tagline and/or camera count. */
export function sublocationMeta(s: Sublocation): string {
  const count = plural(s.video_count, 'camera')
  return s.description ? `${s.description} · ${count}` : count
}

function PlanVisitCard({ sublocation: s }: { sublocation: Sublocation }) {
  return (
    <section className={`${CARD} p-4`} aria-labelledby="plan-a-visit">
      <h2
        id="plan-a-visit"
        className="mb-3 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase"
      >
        Plan a visit
      </h2>
      <dl className="mb-0 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
        {s.address && (
          <>
            <dt className="font-mono text-xs tracking-[0.06em] text-subtext1 uppercase">
              Address
            </dt>
            <dd className="mb-0 whitespace-pre-line text-text">{s.address}</dd>
          </>
        )}
        {s.host_name && (
          <>
            <dt className="font-mono text-xs tracking-[0.06em] text-subtext1 uppercase">
              Host
            </dt>
            <dd className="mb-0 text-text">
              {s.host_url ? (
                <a
                  href={s.host_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-accent-ink underline-offset-4 hover:underline"
                >
                  {s.host_name}
                </a>
              ) : (
                s.host_name
              )}
            </dd>
          </>
        )}
        {s.host_since && (
          <>
            <dt className="font-mono text-xs tracking-[0.06em] text-subtext1 uppercase">
              Since
            </dt>
            <dd className="mb-0 text-text">{sinceLabel(s.host_since)}</dd>
          </>
        )}
      </dl>
      {/* Search by the street address when there is one: it lands on the
          business pin, where the coordinates only get within a block or so. */}
      {(s.address || (s.lat != null && s.lng != null)) && (
        <a
          href={`https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(s.address || `${s.lat},${s.lng}`)}`}
          target="_blank"
          rel="noopener noreferrer"
          className="mt-3 inline-block text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
        >
          Open in Maps ↗
        </a>
      )}
    </section>
  )
}
