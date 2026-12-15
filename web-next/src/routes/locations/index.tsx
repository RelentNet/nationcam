import { useMemo, useState } from 'react'
import { Link, createFileRoute, useNavigate } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { MapCameraItem } from '@/lib/usMap'
import { fetchStates, fetchSublocationsByState, fetchVideos } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { seo, streamPoster } from '@/lib/seo'
import { mapCamera, networkStat } from '@/lib/homeWall'
import { UsCameraMap } from '@/components/map/UsCameraMap'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import { SearchInput } from '@/components/CameraToolbar'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import { buttonClasses } from '@/components/Button'
import { FilterPills, LiveDot, SectionTitle } from '@/components/viewing/Chrome'
import {
  countByState,
  filterCameras,
  plural,
} from '@/components/viewing/directory'

export const Route = createFileRoute('/locations/')({
  loader: async () => {
    const [states, videos] = await Promise.all([
      pageData(fetchStates()),
      pageData(fetchVideos()),
    ])

    // The bulk /videos payload has no sublocation slug (only the single-camera
    // endpoint resolves it), and a camera page URL requires one. Active states
    // are few compared to the full state list, so resolving their sublocation
    // slugs here — reusing the same fetchSublocationsByState() the state page
    // already calls — stays cheap while letting every camera tile link out.
    const statesWithVideos = states.filter((s) =>
      videos.some((v) => v.state_id === s.state_id),
    )
    const sublocationLists = await Promise.all(
      statesWithVideos.map((s) => pageData(fetchSublocationsByState(s.slug))),
    )
    const sublocationSlugs: Record<number, string> = {}
    // Where each location is, for the map: the same lists, no extra call.
    const sublocationPoints: Record<
      number,
      { slug: string; name: string; lat: number | null; lng: number | null }
    > = {}
    for (const list of sublocationLists) {
      for (const sub of list) {
        sublocationSlugs[sub.sublocation_id] = sub.slug
        sublocationPoints[sub.sublocation_id] = {
          slug: sub.slug,
          name: sub.name,
          lat: sub.lat,
          lng: sub.lng,
        }
      }
    }

    return { states, videos, sublocationSlugs, sublocationPoints }
  },
  head: () =>
    seo({
      title: 'Live Cameras by State | NationCam',
      description:
        'Browse live cameras across the United States. Select a state to see the cameras streaming there right now.',
      path: '/locations',
    }),
  component: LocationsPage,
  pendingComponent: LocationsSkeleton,
})

/** The masthead, shared by the page and its pending state. */
function LocationsHeader({ stats }: { stats?: React.ReactNode }) {
  return <LocationsHeroSection title="Locations" stats={stats} />
}

function LocationsSkeleton() {
  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeader />
      <div className="measure" role="status" aria-label="Loading cameras">
        <CameraGrid dense>
          {Array.from({ length: 8 }).map((_, i) => (
            <div
              key={i}
              className="aspect-video rounded-[2px] border border-border bg-surface0"
            />
          ))}
        </CameraGrid>
      </div>
    </div>
  )
}

function LocationsPage() {
  const { states, videos, sublocationSlugs, sublocationPoints } =
    Route.useLoaderData()
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<number | 'all'>('all')
  const tick = usePosterTick()
  const navigate = useNavigate()

  const counts = countByState(videos)
  const activeStates = states.filter((s) => counts.has(s.state_id))
  const planned = states.filter((s) => !counts.has(s.state_id))
  const shown = filterCameras(videos, query, selected)
  const groups = activeStates
    .map((state) => ({
      state,
      videos: shown.filter((v) => v.state_id === state.state_id),
    }))
    .filter((g) => g.videos.length > 0)
  const network = networkStat(videos)
  const selectedSlug =
    selected === 'all'
      ? null
      : (states.find((s) => s.state_id === selected)?.slug ?? null)

  // The map shows what the search finds, in every state, so picking a state
  // on it is always possible; the state filter is shown as the selection.
  const pins = useMemo(
    () =>
      filterCameras(videos, query, 'all').flatMap((v) => {
        const stateSlug = states.find((s) => s.state_id === v.state_id)?.slug
        const point = v.sublocation_id
          ? sublocationPoints[v.sublocation_id]
          : undefined
        const pin =
          stateSlug && point
            ? mapCamera({ video: v, stateSlug, sublocation: point })
            : null
        return pin ? [pin] : []
      }),
    [videos, query, states, sublocationPoints],
  )
  // Search wins over a state that has nothing matching it, so the pills, the
  // map's state and the results never disagree.
  const search = (q: string) => {
    setQuery(q)
    if (selected !== 'all' && filterCameras(videos, q, selected).length === 0)
      setSelected('all')
  }
  // Picking a state with nothing matching the search clears the search.
  const pick = (stateId: number | 'all') => {
    setSelected(stateId)
    if (stateId !== 'all' && filterCameras(videos, query, stateId).length === 0)
      setQuery('')
  }
  const openCamera = (pin: MapCameraItem) =>
    navigate({
      to: '/locations/$slug/$sublocationSlug/$cameraSlug',
      params: {
        slug: pin.stateSlug,
        sublocationSlug: pin.locationSlug,
        cameraSlug: pin.slug,
      },
    })

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeader
        stats={
          network.cameras > 0 && (
            <span className="inline-flex items-center gap-2">
              <LiveDot />
              <span>
                <span className="num">{network.cameras}</span> live{' '}
                {network.cameras === 1 ? 'camera' : 'cameras'} across{' '}
                <span className="num">{network.states}</span>{' '}
                {network.states === 1 ? 'state' : 'states'}
              </span>
            </span>
          )
        }
      />

      <div className="measure">
        {activeStates.length > 0 && (
          <section aria-label="Cameras by state">
            {/* The map beside its filters: both fit in one desktop screen, and
                a phone gets the filters first, then the map. */}
            <div className="mb-8 grid gap-6 lg:grid-cols-[minmax(0,640px)_minmax(0,1fr)] lg:items-start">
              <div className="flex min-w-0 flex-col gap-3 lg:order-2">
                <SearchInput
                  value={query}
                  onChange={search}
                  placeholder="Search cameras, places or states"
                  className="w-full"
                />
                <FilterPills
                  label="Filter by state"
                  options={activeStates.map((s) => ({
                    value: s.state_id,
                    name: s.name,
                    count: counts.get(s.state_id) ?? 0,
                  }))}
                  total={videos.length}
                  selected={selected}
                  onSelect={pick}
                />
              </div>
              {pins.length > 0 && (
                <div
                  className="min-w-0 lg:order-1"
                  aria-label="Camera map"
                  role="region"
                >
                  <p className="mb-0 flex h-9 items-center justify-between border border-b-0 border-border bg-surface0 px-4 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
                    Radar map
                    <span className="num">
                      {plural(pins.length, 'camera')} placed
                    </span>
                  </p>
                  <UsCameraMap
                    compact
                    cameras={pins}
                    selectedStateSlug={selectedSlug}
                    onSelectState={(slug) =>
                      setSelected(
                        states.find((s) => s.slug === slug)?.state_id ?? 'all',
                      )
                    }
                    onSelectCamera={openCamera}
                  />
                </div>
              )}
            </div>

            {groups.map(({ state, videos: stateVideos }) => (
              <div key={state.state_id} className="mb-10 last:mb-0">
                <SectionTitle
                  title={
                    <Link
                      to="/locations/$slug"
                      params={{ slug: state.slug }}
                      className="group inline-flex items-center gap-1.5 text-text no-underline transition-colors hover:text-accent-ink"
                    >
                      {state.name}
                      <ArrowRight
                        size={16}
                        aria-hidden="true"
                        className="text-subtext1 transition-transform group-hover:translate-x-0.5 group-hover:text-accent-ink"
                      />
                    </Link>
                  }
                  aside={
                    <span className="num">
                      {plural(stateVideos.length, 'camera')}
                    </span>
                  }
                />
                <CameraGrid dense>
                  {stateVideos.map((v) => {
                    const sublocationSlug = v.sublocation_id
                      ? sublocationSlugs[v.sublocation_id]
                      : undefined
                    return (
                      <PosterTile
                        key={v.video_id}
                        as="h3"
                        title={v.title}
                        meta={v.sublocation_name || undefined}
                        poster={streamPoster(
                          v.src,
                          v.status === 'active',
                          v.poster_url,
                        )}
                        live={v.status === 'active'}
                        paused={v.status === 'paused'}
                        tick={tick}
                        link={
                          sublocationSlug
                            ? {
                                to: '/locations/$slug/$sublocationSlug/$cameraSlug',
                                params: {
                                  slug: state.slug,
                                  sublocationSlug,
                                  cameraSlug: v.slug,
                                },
                              }
                            : undefined
                        }
                      />
                    )
                  })}
                </CameraGrid>
              </div>
            ))}

            {groups.length === 0 && (
              <p className="mb-0 rounded-[2px] border border-border bg-[repeating-linear-gradient(135deg,var(--color-surface0)_0_14px,var(--color-base)_14px_28px)] px-6 py-10 text-center text-subtext1">
                No cameras match that search.{' '}
                <button
                  type="button"
                  onClick={() => {
                    setQuery('')
                    setSelected('all')
                  }}
                  className="font-semibold text-accent-ink underline-offset-4 hover:underline"
                >
                  Show every camera
                </button>
              </p>
            )}
          </section>
        )}

        {/* Planned states: a compact strip, not a wall of empty cards. */}
        <section
          className="mt-10 rounded-[2px] border border-border bg-surface0 p-5 sm:p-6"
          aria-labelledby="locations-planned"
        >
          <div className="flex flex-wrap items-start justify-between gap-x-8 gap-y-4">
            <div className="min-w-0">
              <p className="mb-2 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
                Coming soon
              </p>
              <h2
                id="locations-planned"
                className="mb-1.5 font-display text-[26px] leading-none font-extrabold tracking-[0.02em] uppercase"
              >
                {planned.length > 0
                  ? `Planned: ${plural(planned.length, 'more state')}`
                  : 'Put your view on the map'}
              </h2>
              <p className="mb-0 max-w-[65ch] text-sm text-subtext1">
                We add cameras state by state. Run a marina, a waterfront or a
                landmark worth watching? You could host the first camera in your
                state. It costs nothing.
              </p>
            </div>
            <Link
              to="/free-camera"
              className={buttonClasses({ variant: 'primary' })}
            >
              Host a free camera &rarr;
            </Link>
          </div>
          {planned.length > 0 && (
            <ul className="mt-5 mb-0 grid list-none grid-cols-2 border-t border-l border-border p-0 text-sm sm:grid-cols-3 lg:grid-cols-6">
              {planned.map((state) => (
                <li
                  key={state.state_id}
                  className="m-0 border-r border-b border-border"
                >
                  <Link
                    to="/locations/$slug"
                    params={{ slug: state.slug }}
                    className="flex min-h-10 items-center px-3 py-2 text-subtext1 no-underline transition-colors hover:bg-surface1 hover:text-accent-ink"
                  >
                    {state.name}
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </div>
  )
}
