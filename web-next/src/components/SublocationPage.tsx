import { Link, useNavigate } from '@tanstack/react-router'
import {
  ChevronLeft,
  ChevronRight,
  Code,
  Eye,
  MapPin,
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
import { streamPoster } from '@/lib/seo'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import CameraPlayer from '@/components/CameraPlayer'
import CameraToolbar from '@/components/CameraToolbar'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import { buttonClasses } from '@/components/Button'
import SectionHead from '@/components/ui/SectionHead'
import Panel from '@/components/ui/Panel'
import RuledGrid, { RuledCell } from '@/components/ui/RuledGrid'
import NowPanel, { LocalClock, sinceLabel } from '@/components/NowPanel'
import SnapshotStrip from '@/components/SnapshotStrip'
import BannerSlot from '@/components/BannerSlot'
import Reveal from '@/components/Reveal'
import { AboutSection } from '@/components/EditorialText'
import EmbedSnippet from '@/components/EmbedSnippet'
import { useCameraFilter } from '@/hooks/useCameraFilter'
import { useArrowKeyNav } from '@/hooks/useArrowKeyNav'
import { recordRecentCamera } from '@/hooks/useRecentCameras'

/** The search/sort toolbar only earns its space once the strip gets long. */
const TOOLBAR_MIN = 12

/** The primary button look, for a `<Link>`. */
export const CTA_CLASS = buttonClasses({ variant: 'primary' })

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
 * One view for the sublocation hub and the camera page: compact hero, the
 * single live player beside the "Right now" panel, a poster strip of every
 * camera here, About copy with a side column, then the state's other spots.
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
  const others = siblings.filter(
    (s) => s.sublocation_id !== sublocation.sublocation_id,
  )
  const hasVisit = Boolean(
    sublocation.address || sublocation.host_name || sublocation.lat != null,
  )
  const crumbLink = 'transition-colors hover:text-accent'
  const hasAbout = Boolean(
    (camera && camera.about.trim()) || sublocation.about.trim(),
  )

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

  return (
    <div>
      <LocationsHeroSection
        title={sublocation.name}
        branding={sublocation}
        fallbackTourism={
          sublocation.state_tourism_url
            ? {
                name: sublocation.state_tourism_name,
                url: sublocation.state_tourism_url,
              }
            : undefined
        }
        tagline={sublocation.description || undefined}
        breadcrumb={
          <>
            <Link
              to="/locations"
              activeOptions={{ exact: true }}
              className={crumbLink}
            >
              Locations
            </Link>
            <ChevronRight size={12} />
            <Link
              to="/locations/$slug"
              params={{ slug: stateSlug }}
              activeOptions={{ exact: true }}
              className={crumbLink}
            >
              {sublocation.state_name}
            </Link>
            <ChevronRight size={12} />
            {camera ? (
              <>
                <Link
                  to="/locations/$slug/$sublocationSlug"
                  params={{
                    slug: stateSlug,
                    sublocationSlug: sublocation.slug,
                  }}
                  activeOptions={{ exact: true }}
                  className={crumbLink}
                >
                  {sublocation.name}
                </Link>
                <ChevronRight size={12} />
                <span aria-current="page" className="text-text">
                  {camera.title}
                </span>
              </>
            ) : (
              <span aria-current="page" className="text-text">
                {sublocation.name}
              </span>
            )}
          </>
        }
        stats={
          <>
            <span className="inline-flex items-center gap-1.5">
              <span className="inline-block h-1.5 w-1.5 rounded-full bg-live shadow-[0_0_0_3px_rgba(220,38,38,0.25)]" />
              {liveCount} live camera{liveCount === 1 ? '' : 's'}
            </span>
            {weather && (
              <LocalClock
                timeZone={weather.timezone}
                initial={weather.fetched_at}
              />
            )}
          </>
        }
      />

      <div className="measure pb-[var(--section-y)]">
        {featured && (
          <FeaturedBlock
            video={featured}
            sublocation={sublocation}
            stateSlug={stateSlug}
            camera={camera}
            weather={weather}
            lightning={lightning}
            alerts={alerts}
            prevVideo={prevVideo}
            nextVideo={nextVideo}
          >
            {/* ── Camera strip — posters, not players ── */}
            {videos.length > 0 && (
              <section className="mt-12" aria-labelledby="cameras-here">
                <SectionHead
                  id="cameras-here"
                  stacked
                  title={`Cameras at ${sublocation.name}`}
                  body={`${liveCount} live · tap to switch`}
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
                  <CameraGrid>
                    {filtered.map((v) => (
                      <PosterTile
                        key={v.video_id}
                        title={v.title}
                        poster={streamPoster(
                          v.src,
                          v.status === 'active',
                          v.poster_url,
                        )}
                        live={v.status === 'active'}
                        selected={v.video_id === featured.video_id}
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
                  <p className="mb-0 text-subtext0">
                    No cameras matching &ldquo;{search}&rdquo;
                  </p>
                )}
              </section>
            )}
          </FeaturedBlock>
        )}

        {/* ── Today at <sublocation> — camera page only ── */}
        {camera && frames.length > 0 && (
          <div className="section-y">
            <SnapshotStrip
              sublocationName={sublocation.name}
              stateSlug={stateSlug}
              sublocationSlug={sublocation.slug}
              cameraSlug={camera.slug}
              frames={frames}
              sunrise={weather?.sunrise}
              sunset={weather?.sunset}
            />
          </div>
        )}

        {/* ── About + side column ── */}
        <div
          className={`grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_320px] ${
            hasAbout || hasVisit ? 'section-y' : 'pt-12'
          }`}
        >
          <div>
            {camera && (
              <AboutSection
                title={`About ${camera.title}`}
                text={camera.about}
              />
            )}
            <AboutSection
              title={`About ${sublocation.name}`}
              text={sublocation.about}
            />
          </div>
          <aside className="flex flex-col gap-4 lg:sticky lg:top-24">
            {hasVisit && <PlanVisitCard sublocation={sublocation} />}
            {/* Third distinct creative on desktop: the 320px column takes the
                mobile unit, so the right-rail ad is not repeated. Hidden below
                xl, where the root layout already shows the mobile slot. */}
            <BannerSlot
              placement="mobile"
              videoId={camera?.video_id}
              sublocationId={camera ? undefined : sublocation.sublocation_id}
              className="hidden xl:block"
            />
          </aside>
        </div>

        {/* ── Upcoming events ── */}
        {events.length > 0 && (
          <UpcomingSection
            events={events}
            stateSlug={stateSlug}
            currentVideoId={camera?.video_id}
          />
        )}

        {/* ── Field notes ── */}
        {relatedPosts.length > 0 && <FieldNotesSection posts={relatedPosts} />}

        {/* ── More in this state ── */}
        {others.length > 0 && (
          <section className="section-y" aria-labelledby="more-in-state">
            <SectionHead
              id="more-in-state"
              title={`More in ${sublocation.state_name}`}
            />
            <CameraGrid>
              {others.map((s) => (
                <PosterTile
                  key={s.sublocation_id}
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
        {videos.length === 0 && (
          <Reveal variant="scale">
            <Panel padding="lg" className="mt-12 py-12 text-center">
              <VideoIcon size={32} className="mx-auto mb-4 text-overlay1" />
              <h3>Coming to {sublocation.name}</h3>
              <p className="mx-auto max-w-lg">
                We don&rsquo;t have a live camera at {sublocation.name} yet.
                Know a spot here worth watching? You could host the first one
                &mdash; it costs nothing.
              </p>
              <Link to="/contact" className={CTA_CLASS}>
                Host a camera here &rarr;
              </Link>
            </Panel>
          </Reveal>
        )}
      </div>
    </div>
  )
}

/**
 * The page's one live player (pre-roll gated) with title and meta beneath, the
 * "Right now" panel beside it when there is weather, and a "Watch full page"
 * link on hub pages. `children` (the camera strip) render in the player's
 * column, so they sit under the picture on desktop and above the panel when
 * the two stack on mobile. Shared with the state page.
 */
export function FeaturedBlock({
  video,
  sublocation,
  stateSlug,
  camera,
  weather = null,
  lightning = null,
  alerts = [],
  prevVideo = null,
  nextVideo = null,
  children,
}: {
  video: Video
  /** The camera's sublocation — needed for the full-page link and the panel. */
  sublocation?: Sublocation
  stateSlug: string
  camera?: Camera
  weather?: Weather | null
  lightning?: LightningResult
  alerts?: Array<Alert>
  /** The previous/next camera in the sublocation's poster-strip order. */
  prevVideo?: Video | null
  nextVideo?: Video | null
  children?: React.ReactNode
}) {
  const panel = weather && sublocation
  const showCameraNav = Boolean(camera && sublocation && prevVideo && nextVideo)
  return (
    <div
      className={`pt-12 ${
        panel ? 'grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(300px,1fr)]' : ''
      }`}
    >
      <div>
        <CameraPlayer camera={video} />
        {showCameraNav && sublocation && prevVideo && nextVideo && (
          <div className="mt-3 flex items-center justify-between gap-3">
            <Link
              to="/locations/$slug/$sublocationSlug/$cameraSlug"
              params={{
                slug: stateSlug,
                sublocationSlug: sublocation.slug,
                cameraSlug: prevVideo.slug,
              }}
              aria-label={`Previous camera: ${prevVideo.title}`}
              title={`Previous camera: ${prevVideo.title}`}
              className="inline-flex min-w-0 items-center gap-1.5 rounded-lg border border-border-input px-3 py-1.5 text-sm text-label transition-colors hover:border-accent hover:text-accent-ink"
            >
              <ChevronLeft size={16} className="shrink-0" />
              <span className="truncate">{prevVideo.title}</span>
            </Link>
            <Link
              to="/locations/$slug/$sublocationSlug/$cameraSlug"
              params={{
                slug: stateSlug,
                sublocationSlug: sublocation.slug,
                cameraSlug: nextVideo.slug,
              }}
              aria-label={`Next camera: ${nextVideo.title}`}
              title={`Next camera: ${nextVideo.title}`}
              className="inline-flex min-w-0 items-center justify-end gap-1.5 rounded-lg border border-border-input px-3 py-1.5 text-sm text-label transition-colors hover:border-accent hover:text-accent-ink"
            >
              <span className="truncate">{nextVideo.title}</span>
              <ChevronRight size={16} className="shrink-0" />
            </Link>
          </div>
        )}
        <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0">
            <h2 className="mb-0 font-display text-h2">{video.title}</h2>
            <p className="mt-1 mb-0 flex flex-wrap items-center gap-3 font-mono text-xs text-label">
              <span className="inline-flex items-center gap-1">
                <MapPin size={11} className="text-overlay2" />
                {video.sublocation_name
                  ? `${video.sublocation_name}, ${video.state_name}`
                  : video.state_name}
              </span>
              {camera && (
                <span className="inline-flex items-center gap-1 tabular-nums">
                  <Eye size={12} className="text-overlay2" />
                  {(camera.view_count ?? 0).toLocaleString('en-US')} view
                  {camera.view_count === 1 ? '' : 's'}
                </span>
              )}
            </p>
          </div>
          {!camera && sublocation && (
            <Link
              to="/locations/$slug/$sublocationSlug/$cameraSlug"
              params={{
                slug: stateSlug,
                sublocationSlug: sublocation.slug,
                cameraSlug: video.slug,
              }}
              className={CTA_CLASS}
            >
              Watch full page &rarr;
            </Link>
          )}
        </div>
        {camera && sublocation && (
          <details className="group mt-2">
            <summary className="inline-flex cursor-pointer list-none items-center gap-1.5 font-mono text-xs text-label transition-colors hover:text-accent-ink">
              <Code size={13} />
              Embed this camera
            </summary>
            <EmbedSnippet
              className="mt-2"
              stateSlug={stateSlug}
              sublocationSlug={sublocation.slug}
              cameraSlug={camera.slug}
              title={camera.title}
            />
          </details>
        )}
        {children}
      </div>
      {panel && (
        <NowPanel
          weather={weather}
          sublocation={sublocation}
          lightning={lightning}
          alerts={alerts}
        />
      )}
    </div>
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
 * nothing when there are none — the caller already guards this, but the
 * guard lives here too since the component is exported nowhere else.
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
    <section className="section-y" aria-labelledby="upcoming-events">
      <SectionHead id="upcoming-events" title="Upcoming" />
      <RuledGrid cols={3}>
        {events.map((e) => (
          <RuledCell key={e.event_id}>
            <p className="mono-label mb-2 leading-none">
              <EventWhen iso={e.starts_at} />
            </p>
            <h3 className="mb-2 line-clamp-2 text-h3 text-text">{e.title}</h3>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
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
                    className="text-xs font-medium text-accent-ink hover:underline"
                  >
                    Watch here &rarr;
                  </Link>
                )}
              {e.url && (
                <a
                  href={e.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-xs font-medium text-accent-ink hover:underline"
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

/**
 * Up to 3 related published Field notes, shown on a camera or sublocation
 * page. Renders nothing when there are none — the caller already guards this,
 * but the guard lives here too since the component is exported nowhere else.
 */
function FieldNotesSection({ posts }: { posts: Array<RelatedPost> }) {
  if (posts.length === 0) return null
  return (
    <section className="section-y" aria-labelledby="field-notes">
      <SectionHead id="field-notes" title="Field notes" />
      <RuledGrid cols={3}>
        {posts.map((p) => (
          <RuledCell
            key={p.post_id}
            className="relative transition-colors hover:bg-surface1"
          >
            {p.published_at && (
              <p className="mono-label mb-2 leading-none">
                {new Date(p.published_at).toLocaleDateString('en-US', {
                  month: 'short',
                  day: 'numeric',
                  year: 'numeric',
                })}
              </p>
            )}
            <h3 className="mb-1.5 line-clamp-2 text-h3 text-text">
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
  const count = `${s.video_count} camera${s.video_count === 1 ? '' : 's'}`
  return s.description ? `${s.description} · ${count}` : count
}

function PlanVisitCard({ sublocation: s }: { sublocation: Sublocation }) {
  return (
    <Panel>
      <p className="mono-label mb-3 leading-none">Plan a visit</p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
        {s.address && (
          <>
            <dt className="text-label">Address</dt>
            <dd className="mb-0 whitespace-pre-line text-text">{s.address}</dd>
          </>
        )}
        {s.host_name && (
          <>
            <dt className="text-label">Host</dt>
            <dd className="mb-0 text-text">
              {s.host_url ? (
                <a
                  href={s.host_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-accent-ink hover:underline"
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
            <dt className="text-label">Since</dt>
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
          className="mt-3 inline-block text-sm font-medium text-accent-ink hover:underline"
        >
          Open in Maps ↗
        </a>
      )}
    </Panel>
  )
}
