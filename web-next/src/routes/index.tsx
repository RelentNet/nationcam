import { Link, createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { ArrowRight, ChevronDown } from 'lucide-react'
import type { State, Sublocation, Video } from '@/lib/types'
import type { WallCamera } from '@/lib/homeWall'
import {
  fetchLightning,
  fetchStates,
  fetchSublocationsByState,
  fetchVideos,
  fetchWeather,
} from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import PosterTile, { usePosterTick } from '@/components/PosterTile'
import CameraGrid from '@/components/CameraGrid'
import LiveWall from '@/components/home/LiveWall'
import RevenueLanes from '@/components/home/RevenueLanes'
import { buttonClasses } from '@/components/Button'
import { pickFeatured } from '@/lib/featured'
import {
  FILMSTRIP_SIZE,
  networkStat,
  pickMostWatched,
  pickWallCameras,
  wallCamera,
} from '@/lib/homeWall'
import { seo, streamPoster } from '@/lib/seo'
import { routePlateFor } from '@/lib/usMap'

/** The ranked row shows a handful of tiles — /cameras/popular has the rest. */
const HOME_ROW_SIZE = 6

export const Route = createFileRoute('/')({
  loader: async () => {
    // Feature a real camera on the wall's main screen, picked server-side so
    // the client hydrates the same one. The cameras and states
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
    // Conditions for the featured camera's sublocation, for the one-line
    // readout on the wall's bar. Null (no coordinates, or an upstream
    // failure) leaves it out. The full panel is on the camera's own page.
    const featuredSub =
      sublocations.find((s) => featured?.sublocation_id === s.sublocation_id) ??
      null
    const [weather, lightning] = featuredSub
      ? await Promise.all([
          fetchWeather(featuredSub.slug),
          fetchLightning(featuredSub.slug),
        ])
      : [null, null]
    return {
      featured,
      videos,
      states,
      sublocations,
      popularVideos,
      featuredSub,
      weather,
      lightning,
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
  } = Route.useLoaderData()
  // Most watched first; the plain list when that optional read failed.
  const ranked = popularVideos.length > 0 ? popularVideos : videos
  return (
    <div className="wide pb-(--section-y)">
      <LiveWall
        cameras={pickWallCameras(
          featured,
          ranked,
          states,
          sublocations,
          FILMSTRIP_SIZE,
        )}
        network={videos
          .filter((v) => v.status === 'active')
          .map((v) => wallCamera(v, states, sublocations))
          .filter((c): c is WallCamera => c !== null)}
        stat={networkStat(videos)}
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

/* ──────────────────── Section head ──────────────────── */

/** A hairline-ruled section head: a mono kicker over a condensed title. */
function SectionHead({
  id,
  kicker,
  title,
}: {
  id: string
  kicker: string
  title: string
}) {
  return (
    <div className="mb-6 border-t border-border pt-4">
      <p className="mb-2 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
        {kicker}
      </p>
      <h2
        id={id}
        className="mb-0 font-display text-[clamp(28px,3.4vw,40px)] leading-none font-extrabold tracking-[0.01em] uppercase"
      >
        {title}
      </h2>
    </div>
  )
}

/* ──────────────────── Most watched ──────────────────── */

function MostWatchedSection({
  videos,
  states,
  sublocations,
}: RowProps & { videos: Array<Video> }) {
  const tick = usePosterTick()
  if (videos.length === 0) return null
  // Cameras with a still only, each keeping its true place in the ranking.
  const top = pickMostWatched(videos, HOME_ROW_SIZE)

  return (
    <section className="measure section-y" aria-labelledby="home-popular">
      <SectionHead id="home-popular" kicker="Ratings" title="Most watched" />
      <CameraGrid>
        {top.map(({ video, rank }) => (
          <PosterTile
            key={video.video_id}
            title={video.title}
            meta={video.sublocation_name || video.state_name}
            poster={streamPoster(video.src, true, video.poster_url)}
            live={video.status === 'active'}
            rank={rank}
            tick={tick}
            link={cameraLinkFor(video, { states, sublocations })}
          />
        ))}
      </CameraGrid>
      <div className="mt-8">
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

/* ──────────────────── State matrix ──────────────────── */

function StateIndex({ states }: { states: Array<State> }) {
  const live = states
    .filter((s) => s.video_count > 0)
    .sort((a, b) => b.video_count - a.video_count)
  if (live.length === 0) return null
  return (
    <section className="measure section-y" aria-labelledby="home-states">
      <SectionHead
        id="home-states"
        kicker="State matrix"
        title="Browse by state"
      />
      <ul className="m-0 grid list-none grid-cols-2 border-t border-l border-border p-0 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
        {live.map((s) => (
          <li key={s.state_id} className="border-r border-b border-border">
            <Link
              to="/locations/$slug"
              params={{ slug: s.slug }}
              className="group flex min-h-20 items-end justify-between gap-3 bg-surface0 px-4 py-3 text-text no-underline transition-colors hover:bg-surface1"
            >
              <span className="min-w-0">
                <span className="block font-display text-[32px] leading-[0.85] font-extrabold tracking-[-0.01em] group-hover:text-accent-ink">
                  {routePlateFor(s.slug, '', '').stateAbbr ||
                    s.name.slice(0, 2)}
                </span>
                <span className="mt-1.5 block truncate font-mono text-[11px] tracking-[0.08em] text-subtext1 uppercase">
                  {s.name}
                </span>
              </span>
              <span className="num shrink-0 font-mono text-sm text-subtext1">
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
      <SectionHead
        id="home-faq"
        kicker="Help desk"
        title="Questions people ask"
      />
      <div className="border border-border bg-surface0">
        {faqItems.map((item, index) => (
          <div key={index} className="border-t border-border first:border-t-0">
            <button
              onClick={() => setOpenIndex(openIndex === index ? null : index)}
              aria-expanded={openIndex === index}
              className={`flex w-full items-center gap-4 px-5 py-5 text-left text-text transition-colors hover:bg-surface1 sm:px-6 ${
                openIndex === index
                  ? 'shadow-[inset_3px_0_0_var(--color-accent)]'
                  : ''
              }`}
            >
              <span className="num w-7 shrink-0 font-mono text-xs text-subtext0">
                {String(index + 1).padStart(2, '0')}
              </span>
              <span className="min-w-0 flex-1 font-sans font-medium">
                {item.question}
              </span>
              <ChevronDown
                size={18}
                aria-hidden="true"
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
              <div className="overflow-hidden px-5 pl-16 sm:px-6 sm:pl-[68px]">
                <p className="mb-0 max-w-[60ch] text-body text-subtext1">
                  {item.answer}
                </p>
              </div>
            </div>
          </div>
        ))}
      </div>
    </section>
  )
}
