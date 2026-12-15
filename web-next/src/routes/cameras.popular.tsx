import { useState } from 'react'
import { Link, createFileRoute } from '@tanstack/react-router'
import { fetchStates, fetchSublocationsByState, fetchVideos } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { seo, streamPoster } from '@/lib/seo'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import { SearchInput } from '@/components/CameraToolbar'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import { FilterPills, LiveDot } from '@/components/viewing/Chrome'
import {
  countByState,
  filterCameras,
  plural,
} from '@/components/viewing/directory'

export const Route = createFileRoute('/cameras/popular')({
  loader: async () => {
    const videos = await pageData(fetchVideos({ sort: 'views' }))
    // Videos are already active-only (the API's view-sorted query filters that
    // way), so the state/sublocation universe here matches the home loader's
    // approach in routes/index.tsx: only fetch sublocations for states that
    // actually have a video, to build the same camera links LiveNowSection does.
    const stateIds = new Set(videos.map((v) => v.state_id))
    const states = (await pageData(fetchStates())).filter((s) =>
      stateIds.has(s.state_id),
    )
    const sublocations = (
      await Promise.all(
        states.map((s) => pageData(fetchSublocationsByState(s.slug))),
      )
    ).flat()
    return { videos, states, sublocations }
  },
  head: () =>
    seo({
      title: 'Most Watched Cameras — NationCam',
      description:
        'The most-watched live cameras on NationCam, ranked by total views.',
      path: '/cameras/popular',
    }),
  component: PopularCamerasPage,
})

function PopularCamerasPage() {
  const { videos, states, sublocations } = Route.useLoaderData()
  const tick = usePosterTick()
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<number | 'all'>('all')

  const stateSlugById = new Map(states.map((s) => [s.state_id, s.slug]))
  const sublocationSlugById = new Map(
    sublocations.map((s) => [s.sublocation_id, s.slug]),
  )
  const counts = countByState(videos)
  // A camera keeps its place in the whole ranking when the list is filtered.
  const rankById = new Map(videos.map((v, i) => [v.video_id, i + 1]))
  const shown = filterCameras(videos, query, selected)
  const liveCount = videos.filter((v) => v.status === 'active').length

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeroSection
        title="Most watched cameras"
        breadcrumb={
          <>
            <Link
              to="/locations"
              className="transition-colors hover:text-accent-ink"
            >
              Locations
            </Link>
            <span aria-hidden="true" className="text-overlay2">
              /
            </span>
            <span aria-current="page" className="text-text">
              Most watched
            </span>
          </>
        }
        stats={
          videos.length > 0 && (
            <>
              <span>
                <span className="num">{videos.length}</span>{' '}
                {videos.length === 1 ? 'camera' : 'cameras'} ranked by total
                views
              </span>
              {liveCount > 0 && (
                <span className="inline-flex items-center gap-2">
                  <LiveDot />
                  <span>
                    <span className="num">{liveCount}</span> live now
                  </span>
                </span>
              )}
            </>
          )
        }
      />

      <div className="measure">
        {videos.length === 0 ? (
          <p className="mb-0 rounded-[2px] border border-border bg-surface0 px-6 py-16 text-center text-subtext1">
            No cameras yet. Check back soon.
          </p>
        ) : (
          <>
            <div className="mb-6 flex flex-col gap-3 lg:flex-row lg:items-start">
              <SearchInput
                value={query}
                onChange={setQuery}
                placeholder="Search cameras, places or states"
                className="w-full shrink-0 lg:w-80"
              />
              <FilterPills
                label="Filter by state"
                options={states.map((s) => ({
                  value: s.state_id,
                  name: s.name,
                  count: counts.get(s.state_id) ?? 0,
                }))}
                total={videos.length}
                selected={selected}
                onSelect={setSelected}
              />
            </div>

            {shown.length === 0 ? (
              <p className="mb-0 rounded-[2px] border border-border bg-surface0 px-6 py-10 text-center text-subtext1">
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
            ) : (
              <CameraGrid dense>
                {shown.map((video) => {
                  const stateSlug = stateSlugById.get(video.state_id)
                  const sublocationSlug = video.sublocation_id
                    ? sublocationSlugById.get(video.sublocation_id)
                    : undefined
                  const place = video.sublocation_name
                    ? `${video.sublocation_name}, ${video.state_name}`
                    : video.state_name
                  const views = video.view_count ?? 0
                  return (
                    <PosterTile
                      key={video.video_id}
                      as="h2"
                      rank={rankById.get(video.video_id)}
                      title={video.title}
                      meta={
                        views > 0
                          ? `${place} · ${plural(views, 'view')}`
                          : place
                      }
                      poster={streamPoster(
                        video.src,
                        video.status === 'active',
                        video.poster_url,
                      )}
                      live={video.status === 'active'}
                      paused={video.status === 'paused'}
                      tick={tick}
                      link={
                        stateSlug && sublocationSlug
                          ? {
                              to: '/locations/$slug/$sublocationSlug/$cameraSlug',
                              params: {
                                slug: stateSlug,
                                sublocationSlug,
                                cameraSlug: video.slug,
                              },
                            }
                          : undefined
                      }
                    />
                  )
                })}
              </CameraGrid>
            )}
          </>
        )}
      </div>
    </div>
  )
}
