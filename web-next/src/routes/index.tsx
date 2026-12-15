import { Link, createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { ArrowRight, ChevronDown } from 'lucide-react'
import type { State, Sublocation, Video } from '@/lib/types'
import {
  fetchAlerts,
  fetchLightning,
  fetchStates,
  fetchSublocationsByState,
  fetchVideos,
  fetchWeather,
} from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import NowPanel from '@/components/NowPanel'
import LiveWall from '@/components/home/LiveWall'
import RevenueLanes from '@/components/home/RevenueLanes'
import { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import { pickFeatured } from '@/lib/featured'
import { networkStat, pickWallCameras } from '@/lib/homeWall'
import { seo, streamPoster } from '@/lib/seo'

/** The ranked row shows a handful of tiles — /cameras/popular has the rest. */
const HOME_ROW_SIZE = 6

export const Route = createFileRoute('/')({
  loader: async () => {
    // Feature a real camera so the hero can run a targeted pre-roll, picked
    // server-side so the client hydrates the same one. The cameras and states
    // are what the homepage is: if they cannot be read the page fails with
    // that status (429/503) rather than rendering an empty 200. The popular
    // row is optional and is simply left out.
    const [videos, states, popularVideos] = await Promise.all([
      pageData(fetchVideos()),
      pageData(fetchStates()),
      fetchVideos({ sort: 'views' }).catch(() => []),
    ])
    // Sublocation slugs aren't on the video rows themselves, so fetch them for
    // every state with a live camera to build the same camera links as
    // routes/locations/$slug.index.tsx.
    const liveStateIds = new Set(
      videos.filter((v) => v.status === 'active').map((v) => v.state_id),
    )
    const sublocations = (
      await Promise.all(
        states
          .filter((s) => liveStateIds.has(s.state_id))
          .map((s) => pageData(fetchSublocationsByState(s.slug))),
      )
    ).flat()
    const featured = pickFeatured(videos)
    // Conditions for the featured camera's sublocation. A null weather (no
    // coordinates, or an upstream failure) omits the section.
    const featuredSub =
      sublocations.find((s) => featured?.sublocation_id === s.sublocation_id) ??
      null
    const [weather, lightning, alerts] = featuredSub
      ? await Promise.all([
          fetchWeather(featuredSub.slug),
          fetchLightning(featuredSub.slug),
          fetchAlerts(featuredSub.slug),
        ])
      : [null, null, []]
    return {
      featured,
      videos,
      states,
      sublocations,
      popularVideos,
      featuredSub,
      weather,
      lightning,
      alerts,
    }
  },
  head: () =>
    seo({
      title: 'NationCam — Live Cameras Across America',
      description:
        'Watch live camera feeds from cities, landmarks, and communities across the United States. Free, real-time streams from coast to coast.',
      path: '/',
    }),
  component: HomePage,
})

function HomePage() {
  const {
    featured,
    videos,
    states,
    sublocations,
    popularVideos,
    featuredSub,
    weather,
    lightning,
    alerts,
  } = Route.useLoaderData()
  // Most watched first; the plain list when that optional read failed.
  const ranked = popularVideos.length > 0 ? popularVideos : videos
  return (
    <div className="wide pb-(--section-y)">
      <LiveWall
        cameras={pickWallCameras(featured, ranked, states, sublocations)}
        stat={networkStat(videos)}
        states={liveStates(states)}
        conditions={
          featuredSub && {
            sublocationId: featuredSub.sublocation_id,
            weather,
            lightning,
          }
        }
      />
      <RevenueLanes />
      <MostWatchedSection
        videos={popularVideos}
        states={states}
        sublocations={sublocations}
      />
      <StateIndex states={states} />
      {featuredSub && weather && (
        <section className="measure section-y" aria-labelledby="home-cond">
          <h2 id="home-cond" className="mb-8">
            Right now at {featured?.title ?? featuredSub.name}
          </h2>
          <NowPanel
            weather={weather}
            sublocation={featuredSub}
            lightning={lightning}
            alerts={alerts}
          />
        </section>
      )}
      <FAQSection />
    </div>
  )
}

/* ──────────────────── Shared helpers ──────────────────── */

interface RowProps {
  states: Array<State>
  sublocations: Array<Sublocation>
}

/** Builds the camera page link, or undefined for a camera with no page of its own. */
function cameraLinkFor(video: Video, { states, sublocations }: RowProps) {
  const stateSlug = states.find((s) => s.state_id === video.state_id)?.slug
  const sublocationSlug = sublocations.find(
    (s) => s.sublocation_id === video.sublocation_id,
  )?.slug
  if (!stateSlug || !sublocationSlug) return undefined
  return {
    to: '/locations/$slug/$sublocationSlug/$cameraSlug' as const,
    params: { slug: stateSlug, sublocationSlug, cameraSlug: video.slug },
  }
}

/* ──────────────────── Most watched ──────────────────── */

function MostWatchedSection({
  videos,
  states,
  sublocations,
}: RowProps & { videos: Array<Video> }) {
  const tick = usePosterTick()
  if (videos.length === 0) return null
  const top = videos.slice(0, HOME_ROW_SIZE)

  return (
    <section className="measure section-y" aria-labelledby="home-popular">
      <h2 id="home-popular" className="mb-8">
        Most watched
      </h2>
      <CameraGrid>
        {top.map((video, index) => (
          <PosterTile
            key={video.video_id}
            title={video.title}
            meta={video.sublocation_name || video.state_name}
            poster={streamPoster(video.src, true, video.poster_url)}
            live
            rank={index + 1}
            tick={tick}
            link={cameraLinkFor(video, { states, sublocations })}
          />
        ))}
      </CameraGrid>
      <div className="mt-10">
        <Link
          to="/cameras/popular"
          className={buttonClasses({ variant: 'secondary' })}
        >
          See the full ranking
          <ArrowRight size={16} aria-hidden="true" />
        </Link>
      </div>
    </section>
  )
}

/* ──────────────────── Browse by state ──────────────────── */

/** States with a live camera, most cameras first. */
function liveStates(states: Array<State>) {
  return states
    .filter((s) => s.video_count > 0)
    .sort((a, b) => b.video_count - a.video_count)
}

function StateIndex({ states }: { states: Array<State> }) {
  const live = states.filter((s) => s.video_count > 0)
  if (live.length === 0) return null
  return (
    <section className="measure section-y" aria-labelledby="home-states">
      <h2 id="home-states" className="mb-8">
        Browse by state
      </h2>
      <ul className="m-0 grid list-none grid-cols-2 gap-x-6 border-t border-border p-0 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
        {live.map((s) => (
          <li key={s.state_id} className="border-b border-border">
            <Link
              to="/locations/$slug"
              params={{ slug: s.slug }}
              className="flex min-h-12 items-baseline justify-between gap-3 py-3 text-text no-underline transition-colors hover:text-accent-ink"
            >
              <span className="font-medium">{s.name}</span>
              <span className="num text-sm text-subtext1">
                {s.video_count}
                <span className="sr-only">
                  {s.video_count === 1 ? ' camera' : ' cameras'}
                </span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
      <div className="mt-8">
        <Link
          to="/locations"
          className={buttonClasses({ variant: 'secondary' })}
        >
          All locations
          <ArrowRight size={16} aria-hidden="true" />
        </Link>
      </div>
    </section>
  )
}

/* ──────────────────── FAQ ──────────────────── */

const faqItems = [
  {
    question: 'What is NationCam?',
    answer:
      'NationCam is a platform that provides live camera feeds from locations across the United States, allowing you to explore different cities and landmarks in real time.',
  },
  {
    question: 'How can I add my camera?',
    answer:
      'Visit our Contact page and fill out the form with your camera details. Our team will review your submission and get back to you.',
  },
  {
    question: 'Is NationCam free to use?',
    answer:
      'Yes, viewing live camera feeds on NationCam is completely free for all users.',
  },
  {
    question: 'What kind of cameras are supported?',
    answer:
      'We support a variety of camera types including IP cameras, HLS streams, and DASH streams. Contact us for specific compatibility questions.',
  },
]

function FAQSection() {
  const [openIndex, setOpenIndex] = useState<number | null>(null)

  return (
    <section className="measure section-y" aria-labelledby="home-faq">
      <h2 id="home-faq" className="mb-8">
        Questions people ask
      </h2>
      <Panel padding="none">
        {faqItems.map((item, index) => (
          <div key={index} className="border-t border-border first:border-t-0">
            <button
              onClick={() => setOpenIndex(openIndex === index ? null : index)}
              aria-expanded={openIndex === index}
              className="flex w-full items-center justify-between gap-4 px-5 py-5 text-left text-text transition-colors hover:bg-mantle sm:px-6"
            >
              <span className="font-sans font-medium">{item.question}</span>
              <ChevronDown
                size={18}
                className={`shrink-0 text-subtext0 transition-transform duration-350 ease-[var(--spring-snappy)] ${
                  openIndex === index ? 'rotate-180' : ''
                }`}
              />
            </button>
            <div
              className={`grid transition-[grid-template-rows,padding] duration-350 ease-[var(--spring-smooth)] ${
                openIndex === index ? 'grid-rows-[1fr] pb-5' : 'grid-rows-[0fr]'
              }`}
            >
              <div className="overflow-hidden px-5 sm:px-6">
                <p className="mb-0 max-w-[60ch] text-body text-subtext1">
                  {item.answer}
                </p>
              </div>
            </div>
          </div>
        ))}
      </Panel>
    </section>
  )
}
