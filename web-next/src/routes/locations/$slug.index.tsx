import { Link, createFileRoute } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { Sublocation } from '@/lib/types'
import {
  fetchStateBySlug,
  fetchSublocationsByState,
  fetchVideosByState,
} from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { pickFeatured } from '@/lib/featured'
import { seo, streamPoster } from '@/lib/seo'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import CameraToolbar from '@/components/CameraToolbar'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import BannerSlot from '@/components/BannerSlot'
import OfferCard from '@/components/viewing/OfferCard'
import {
  AboutBlock,
  CARD,
  CTA_CLASS,
  ComingSoon,
  FeaturedBlock,
  RAIL_BANNER,
} from '@/components/SublocationPage'
import {
  LiveDot,
  LocationCrumbs,
  SectionTitle,
  ViewingNotFound,
  ViewingPending,
} from '@/components/viewing/Chrome'
import { plural } from '@/components/viewing/directory'
import { useCameraFilter } from '@/hooks/useCameraFilter'

/** The search/sort toolbar only earns its space once the page gets long. */
const TOOLBAR_MIN = 12

export const Route = createFileRoute('/locations/$slug/')({
  loader: async ({ params }) => {
    // An unknown state is a real 404; a rate-limited or failing API is not
    // (pageData answers 429/503 for those).
    const state = await pageData(fetchStateBySlug(params.slug))

    const [videos, sublocations] = await Promise.all([
      pageData(fetchVideosByState(state.state_id)),
      pageData(fetchSublocationsByState(params.slug)),
    ])
    // Pick the featured camera server-side so the client hydrates the same one.
    return { state, videos, sublocations, featured: pickFeatured(videos) }
  },
  head: ({ loaderData, params }) => {
    if (!loaderData) return {}
    const { state, videos, featured } = loaderData
    const base = seo({
      title: `${state.name} Live Cameras | NationCam`,
      description:
        videos.length > 0
          ? `Watch ${videos.length} live camera${videos.length === 1 ? '' : 's'} streaming from ${state.name} — ${state.description}. Free, real-time views from across the state.`
          : `Live cameras from ${state.name} — ${state.description}. New feeds are planned for NationCam.`,
      path: `/locations/${params.slug}`,
      image: featured
        ? streamPoster(
            featured.src,
            featured.status === 'active',
            featured.poster_url,
          )
        : undefined,
    })
    // A state with no cameras yet is a placeholder — keep it out of the index
    // so crawlers (and AdSense review) don't read the site as unfinished.
    if (videos.length === 0) {
      return {
        ...base,
        meta: [...base.meta, { name: 'robots', content: 'noindex, follow' }],
      }
    }
    return base
  },
  component: StatePage,
  pendingComponent: ViewingPending,
  notFoundComponent: StateNotFound,
})

function StateNotFound() {
  return (
    <ViewingNotFound
      title="State not found"
      text="The location you are looking for does not exist."
    >
      <Link to="/locations" className={CTA_CLASS}>
        Back to locations
      </Link>
    </ViewingNotFound>
  )
}

function StatePage() {
  const { slug } = Route.useParams()
  const { state, videos, sublocations, featured } = Route.useLoaderData()
  const tick = usePosterTick()

  // Search + sort across every camera on the page; tiles stay grouped.
  const { search, setSearch, sort, setSort, filtered } = useCameraFilter(videos)

  const liveCount = videos.filter((v) => v.status === 'active').length
  const featuredSub = sublocations.find(
    (s) => s.sublocation_id === featured?.sublocation_id,
  )
  const sections = sublocations
    .map((sub) => ({
      sublocation: sub,
      videos: filtered.filter((v) => v.sublocation_id === sub.sublocation_id),
    }))
    .filter(({ videos: subVideos }) => subVideos.length > 0)
  const uncategorized = filtered.filter((v) => !v.sublocation_id)
  const locationsList = sublocations.length > 0 && (
    <LocationsList name={state.name} slug={slug} sublocations={sublocations} />
  )

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeroSection
        title={state.name}
        // The state's name in the display face, as every other viewing
        // page sets its title: a state's uploaded wordmark is often dark
        // ink that disappears on the dark page. The seal and hero stay.
        branding={{ ...state, title_url: '' }}
        tagline={state.description || undefined}
        breadcrumb={<LocationCrumbs state={state} />}
        stats={
          <>
            <span className="inline-flex items-center gap-2">
              {liveCount > 0 && <LiveDot />}
              <span>
                <span className="num">{liveCount}</span> live{' '}
                {liveCount === 1 ? 'camera' : 'cameras'}
              </span>
            </span>
            <span className="num">
              {plural(sublocations.length, 'location')}
            </span>
          </>
        }
      />

      <div className="measure">
        {videos.length > 0 ? (
          <FeaturedBlock
            video={featured}
            sublocation={featuredSub}
            stateSlug={slug}
            below={
              <AboutBlock title={`About ${state.name}`} text={state.about} />
            }
            rail={
              <>
                {locationsList}
                <BannerSlot
                  placement="mobile"
                  stateId={state.state_id}
                  className={RAIL_BANNER}
                />
              </>
            }
          >
            {/* ── Every camera in the state, grouped by location ── */}
            <section
              className="mt-8 first:mt-0"
              aria-labelledby="cameras-in-state"
            >
              <SectionTitle
                id="cameras-in-state"
                title={`Cameras in ${state.name}`}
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

              {sections.map(({ sublocation, videos: subVideos }) => (
                <div
                  key={sublocation.sublocation_id}
                  className="mb-8 last:mb-0"
                >
                  <SectionTitle
                    as="h3"
                    title={
                      <Link
                        to="/locations/$slug/$sublocationSlug"
                        params={{ slug, sublocationSlug: sublocation.slug }}
                        className="group inline-flex items-center gap-1.5 text-lg text-text no-underline transition-colors hover:text-accent-ink"
                      >
                        {sublocation.name}
                        <ArrowRight
                          size={16}
                          aria-hidden="true"
                          className="text-subtext1 transition-transform group-hover:translate-x-0.5 group-hover:text-accent-ink"
                        />
                      </Link>
                    }
                    aside={
                      <span className="num">
                        {plural(subVideos.length, 'camera')}
                      </span>
                    }
                  />
                  <CameraGrid dense>
                    {subVideos.map((v) => (
                      <PosterTile
                        key={v.video_id}
                        as="h4"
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
                            slug,
                            sublocationSlug: sublocation.slug,
                            cameraSlug: v.slug,
                          },
                        }}
                      />
                    ))}
                  </CameraGrid>
                </div>
              ))}

              {uncategorized.length > 0 && (
                <div className="mb-8 last:mb-0">
                  <SectionTitle as="h3" title="Other cameras" />
                  <CameraGrid dense>
                    {uncategorized.map((v) => (
                      <PosterTile
                        key={v.video_id}
                        as="h4"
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
                      />
                    ))}
                  </CameraGrid>
                </div>
              )}

              {filtered.length === 0 && (
                <p className="mb-0 text-sm text-subtext1">
                  No cameras matching &ldquo;{search}&rdquo;
                </p>
              )}
            </section>
          </FeaturedBlock>
        ) : (
          /* No cameras yet. Framed as an invitation, not a placeholder: the
             page is noindex'd (see head), and for humans it should read as
             "we're coming here", not "this is broken". */
          <div className="flex flex-col gap-4">
            <ComingSoon
              title={`${state.upcoming ? 'Planned for' : 'Coming to'} ${state.name}`}
            >
              <p className="mx-auto max-w-[65ch] text-subtext1">
                {state.upcoming ? (
                  <>
                    A camera is planned for {state.name}. Know another spot here
                    worth watching? You could host it. It costs nothing.
                  </>
                ) : (
                  <>
                    We don&rsquo;t have a live camera in {state.name} yet. If
                    you run a marina, a waterfront restaurant, a hotel with a
                    view, or any place worth watching, you could host the first
                    one. It costs nothing.
                  </>
                )}
              </p>
              <Link to="/free-camera" className={CTA_CLASS}>
                Host a camera in {state.name} &rarr;
              </Link>
            </ComingSoon>
            {locationsList}
            <OfferCard cam={null} />
            <AboutBlock title={`About ${state.name}`} text={state.about} />
          </div>
        )}
      </div>
    </div>
  )
}

/** The rail's list of the state's locations, each with its camera count. */
function LocationsList({
  name,
  slug,
  sublocations,
}: {
  name: string
  slug: string
  sublocations: Array<Sublocation>
}) {
  return (
    <section className={CARD} aria-labelledby="locations-in-state">
      <div className="flex items-baseline justify-between gap-3 border-b border-border px-4 py-3">
        <h2
          id="locations-in-state"
          className="mb-0 font-mono text-[11px] leading-none tracking-[0.12em] text-subtext1 uppercase"
        >
          Locations in {name}
        </h2>
        <span className="num font-mono text-[11px] leading-none text-subtext1">
          {sublocations.length}
        </span>
      </div>
      <ul className="m-0 list-none p-0">
        {sublocations.map((s) => (
          <li
            key={s.sublocation_id}
            className="m-0 border-b border-border last:border-b-0"
          >
            <Link
              to="/locations/$slug/$sublocationSlug"
              params={{ slug, sublocationSlug: s.slug }}
              className="group flex min-h-11 items-center justify-between gap-3 px-4 py-2.5 text-sm text-text no-underline transition-[color,background-color,box-shadow] hover:bg-surface1 hover:text-accent-ink hover:shadow-[inset_3px_0_0_var(--color-accent)]"
            >
              <span className="min-w-0 truncate font-medium">{s.name}</span>
              <span className="inline-flex shrink-0 items-center gap-1.5 text-xs text-subtext1">
                <span className="num">
                  {s.video_count > 0
                    ? plural(s.video_count, 'camera')
                    : 'Coming soon'}
                </span>
                <ArrowRight
                  size={14}
                  aria-hidden="true"
                  className="transition-transform group-hover:translate-x-0.5 group-hover:text-accent-ink"
                />
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  )
}
