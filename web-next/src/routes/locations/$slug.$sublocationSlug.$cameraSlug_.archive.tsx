import { Link, createFileRoute } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight, Download } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { Frame } from '@/lib/types'
import { buttonClasses } from '@/components/Button'
import { Select } from '@/components/ui/Field'
import { fetchCamera, fetchFrames, loadFrameDays, loadFrames } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { SITE_URL, seo } from '@/lib/seo'
import { archiveStill } from '@/lib/stills'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import SnapshotStrip from '@/components/SnapshotStrip'
import {
  LiveDot,
  LocationCrumbs,
  ViewingNotFound,
} from '@/components/viewing/Chrome'
import { plural } from '@/components/viewing/directory'

/** "2026-09-26" → "Sat, Sep 26" (UTC so the calendar date never shifts). */
function dayLabel(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  })
}

/** "14:15" → "2:15 PM". */
function timeLabel(time: string): string {
  const [h, m] = time.split(':').map(Number)
  const period = h >= 12 ? 'PM' : 'AM'
  const hour12 = h % 12 === 0 ? 12 : h % 12
  return `${hour12}:${String(m).padStart(2, '0')} ${period}`
}

/** "14:15" → minutes since midnight. */
function minutesOf(time: string): number {
  const [h, m] = time.split(':').map(Number)
  return h * 60 + m
}

/** The 24-hour axis under the deck: where in the day each tick sits. */
const DAY_TICKS: Array<[number, string]> = [
  [0, '12 AM'],
  [25, '6 AM'],
  [50, '12 PM'],
  [75, '6 PM'],
  [100, '12 AM'],
]

/**
 * Which still the strip has on screen. The strip keeps its own selection
 * (playback, scrubbing, the keys), so this reads it back from its scrubber
 * whenever the strip re-renders, rather than owning it. Starts where the
 * strip does: the newest still.
 */
function useOnScreen(frames: Array<Frame>) {
  const ref = useRef<HTMLDivElement>(null)
  const [index, setIndex] = useState(frames.length - 1)
  useEffect(() => {
    setIndex(frames.length - 1)
    const root = ref.current
    if (!root) return
    const read = () => {
      const range = root.querySelector<HTMLInputElement>('input[type=range]')
      const current = range
        ? Number(range.value)
        : Number(
            root
              .querySelector('[data-thumb][aria-current="true"]')
              ?.getAttribute('data-thumb') ?? NaN,
          )
      if (Number.isInteger(current) && current >= 0) setIndex(current)
    }
    // A thumbnail's aria-current flips on every change of selection,
    // playback included, so one observer catches them all.
    const observer = new MutationObserver(read)
    observer.observe(root, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['aria-current', 'value'],
    })
    root.addEventListener('input', read)
    return () => {
      observer.disconnect()
      root.removeEventListener('input', read)
    }
  }, [frames])
  return [ref, Math.min(index, frames.length - 1)] as const
}

/** The day at a glance over the player: the day, the time on screen, and a
 *  24-hour axis with a hairline per capture and the on-screen marker. */
function DeckHeader({
  day,
  frames,
  onScreen,
}: {
  day: string
  frames: Array<Frame>
  onScreen: number
}) {
  const current = frames[onScreen] as Frame | undefined
  const at = (time: string) => `${(minutesOf(time) / 1440) * 100}%`
  return (
    <div className="mb-2 rounded-[2px] border border-border bg-surface0 px-4 pt-3 pb-2">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <span className="font-mono text-[11px] tracking-[0.12em] text-subtext1 uppercase">
          {dayLabel(day)}
        </span>
        {current && (
          <span className="inline-flex items-baseline gap-2">
            <span className="font-mono text-[11px] tracking-[0.12em] text-accent-ink uppercase">
              On screen
            </span>
            <span className="num font-display text-[22px] leading-none font-extrabold tracking-[0.02em] text-text">
              {timeLabel(current.time)}
            </span>
          </span>
        )}
      </div>
      <div aria-hidden="true" className="mt-3">
        <div className="relative h-5 border-b border-border-strong">
          {/* The outer quarters (before 6 AM, after 6 PM) sit on a faint
              band so morning, midday and evening read at a glance. */}
          <span className="absolute inset-y-0 left-0 w-1/4 bg-surface1" />
          <span className="absolute inset-y-0 right-0 w-1/4 bg-surface1" />
          {frames.map((f) => (
            <span
              key={f.url}
              className="absolute bottom-0 h-2 w-px bg-overlay2"
              style={{ left: at(f.time) }}
            />
          ))}
          {DAY_TICKS.map(([pct]) => (
            <span
              key={pct}
              className="absolute bottom-0 h-full w-px bg-border-strong"
              style={{ left: `min(${pct}%, calc(100% - 1px))` }}
            />
          ))}
          {current && (
            <span
              className="absolute -bottom-px h-[calc(100%+4px)] w-0.5 -translate-x-1/2 bg-accent transition-[left] duration-150 ease-out"
              style={{ left: at(current.time) }}
            />
          )}
        </div>
        <div className="relative mt-1 h-4 font-mono text-[11px] leading-4 text-subtext1">
          {DAY_TICKS.map(([pct, label], i) => (
            <span
              key={pct}
              className={`num absolute top-0 whitespace-nowrap ${
                i === 0
                  ? ''
                  : i === DAY_TICKS.length - 1
                    ? '-translate-x-full'
                    : '-translate-x-1/2'
              }`}
              style={{ left: `${pct}%` }}
            >
              {label}
            </span>
          ))}
        </div>
      </div>
    </div>
  )
}

export const Route = createFileRoute(
  '/locations/$slug/$sublocationSlug/$cameraSlug_/archive',
)({
  loader: async ({ params }) => {
    const detail = await pageData(
      fetchCamera(params.slug, params.sublocationSlug, params.cameraSlug),
    )

    // The stills are what this page is, so a failed read fails the page
    // rather than rendering "no stills yet".
    const days = await pageData(
      loadFrameDays(params.slug, params.sublocationSlug, params.cameraSlug),
    )
    // The days endpoint only lists days that actually have stills, so the
    // newest entry — not necessarily "today" — is what gets server-rendered.
    const day = days[0] ?? null
    const frames = day
      ? (
          await pageData(
            loadFrames(
              params.slug,
              params.sublocationSlug,
              params.cameraSlug,
              day,
            ),
          )
        ).frames
      : []
    return { camera: detail.camera, days, day, frames }
  },
  head: ({ loaderData, params }) => {
    if (!loaderData) return {}
    const { camera } = loaderData
    const path = `/locations/${params.slug}/${params.sublocationSlug}/${params.cameraSlug}/archive`
    const url = `${SITE_URL}${path}`
    const title = `${camera.title} Snapshot Archive — ${camera.sublocation_name}, ${camera.state_name} | NationCam`
    const description = `Browse past stills captured every 15 minutes from ${camera.title} in ${camera.sublocation_name}, ${camera.state_name}.`
    const base = seo({ title, description, path })
    return {
      ...base,
      meta: [
        ...base.meta,
        {
          'script:ld+json': {
            '@context': 'https://schema.org',
            '@type': 'BreadcrumbList',
            itemListElement: [
              { name: 'Locations', item: `${SITE_URL}/locations` },
              {
                name: camera.state_name,
                item: `${SITE_URL}/locations/${params.slug}`,
              },
              {
                name: camera.sublocation_name,
                item: `${SITE_URL}/locations/${params.slug}/${params.sublocationSlug}`,
              },
              {
                name: camera.title,
                item: `${SITE_URL}/locations/${params.slug}/${params.sublocationSlug}/${params.cameraSlug}`,
              },
              { name: 'Archive', item: url },
            ].map((entry, i) => ({
              '@type': 'ListItem',
              position: i + 1,
              ...entry,
            })),
          },
        },
      ],
    }
  },
  component: ArchiveRoute,
  notFoundComponent: ArchiveNotFound,
})

function ArchiveRoute() {
  const { slug, sublocationSlug, cameraSlug } = Route.useParams()
  const {
    camera,
    days,
    day: initialDay,
    frames: initialFrames,
  } = Route.useLoaderData()
  const [selectedDay, setSelectedDay] = useState<string | null>(initialDay)
  const [frames, setFrames] = useState<Array<Frame>>(initialFrames)
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    // A fetch for another day may have been dropped mid-flight (its cleanup
    // skips `finally`), so every branch settles `loading` itself.
    if (selectedDay === initialDay) {
      setFrames(initialFrames)
      setLoading(false)
      return
    }
    // The day before's stills never sit under the new day's name.
    setFrames([])
    if (!selectedDay) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    fetchFrames(slug, sublocationSlug, cameraSlug, selectedDay)
      .then((res) => {
        if (!cancelled) setFrames(res.frames)
      })
      // Never leave another day's stills under this day's name.
      .catch(() => {
        if (!cancelled) setFrames([])
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [selectedDay])

  const cameraParams = { slug, sublocationSlug, cameraSlug }
  // `days` is newest first: the older day is the next one in the list.
  const dayIndex = selectedDay ? days.indexOf(selectedDay) : -1
  const older = dayIndex >= 0 ? days[dayIndex + 1] : undefined
  const newer = dayIndex > 0 ? days[dayIndex - 1] : undefined
  const stepClass = buttonClasses({ variant: 'secondary', size: 'md' })
  const [deckRef, onScreen] = useOnScreen(frames)

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeroSection
        title={`${camera.title} archive`}
        breadcrumb={
          <LocationCrumbs
            state={{ slug, name: camera.state_name }}
            sublocation={{
              slug: sublocationSlug,
              name: camera.sublocation_name,
            }}
            camera={{ slug: cameraSlug, title: camera.title }}
            last="Archive"
          />
        }
        stats={
          <>
            <span>
              Stills from {camera.sublocation_name}, {camera.state_name}
            </span>
            {days.length > 0 && (
              <span className="num">{plural(days.length, 'day')} archived</span>
            )}
          </>
        }
        actions={
          <Link
            to="/locations/$slug/$sublocationSlug/$cameraSlug"
            params={cameraParams}
            className={buttonClasses({ variant: 'secondary', size: 'sm' })}
          >
            <LiveDot />
            Watch live
          </Link>
        }
      />

      <div className="measure">
        {days.length === 0 || !selectedDay ? (
          <p className="mb-0 rounded-[2px] border border-border bg-surface0 px-6 py-10 text-center text-subtext1">
            No archived stills yet. Check back once the camera has been running
            a while.
          </p>
        ) : (
          <>
            <div className="mb-4 flex flex-wrap items-center gap-2">
              <button
                type="button"
                className={stepClass}
                disabled={!older}
                onClick={() => older && setSelectedDay(older)}
                aria-label="Older day"
              >
                <ChevronLeft size={16} aria-hidden="true" />
                <span className="max-sm:sr-only">Older</span>
              </button>
              {/* The control is full width by its own classes: size the box. */}
              <div className="w-44">
                <Select
                  aria-label="Day"
                  value={selectedDay}
                  onChange={(e) => setSelectedDay(e.target.value)}
                >
                  {days.map((d) => (
                    <option key={d} value={d}>
                      {dayLabel(d)}
                    </option>
                  ))}
                </Select>
              </div>
              <button
                type="button"
                className={stepClass}
                disabled={!newer}
                onClick={() => newer && setSelectedDay(newer)}
                aria-label="Newer day"
              >
                <span className="max-sm:sr-only">Newer</span>
                <ChevronRight size={16} aria-hidden="true" />
              </button>
              <span className="num ml-auto text-sm text-subtext1" role="status">
                {loading ? 'Loading…' : plural(frames.length, 'still')}
              </span>
            </div>

            {frames.length === 0 ? (
              <p className="mb-0 rounded-[2px] border border-border bg-surface0 px-6 py-10 text-center text-subtext1">
                {loading
                  ? 'Loading…'
                  : `No stills could be shown for ${dayLabel(selectedDay)}.`}
              </p>
            ) : (
              <div className="grid items-start gap-x-4 gap-y-6 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
                {/* Scrub and play the day on the left… */}
                <div className="min-w-0 lg:sticky lg:top-20" ref={deckRef}>
                  <DeckHeader
                    day={selectedDay}
                    frames={frames}
                    onScreen={onScreen}
                  />
                  <SnapshotStrip
                    key={frames[0].url}
                    sublocationName={camera.title}
                    stateSlug={slug}
                    sublocationSlug={sublocationSlug}
                    cameraSlug={cameraSlug}
                    dayLabel={dayLabel(selectedDay)}
                    frames={frames}
                  />
                </div>

                {/* …open or download any one still on the right. */}
                <ul className="m-0 grid list-none grid-cols-2 gap-2 p-0 sm:grid-cols-3 lg:grid-cols-2 xl:grid-cols-3">
                  {frames.map((frame, i) => (
                    <li
                      key={frame.url}
                      aria-current={i === onScreen ? 'true' : undefined}
                      className={`relative m-0 overflow-hidden rounded-[2px] border bg-surface0 transition-[border-color,box-shadow] duration-150 ${
                        i === onScreen
                          ? 'border-accent ring-2 ring-accent'
                          : 'border-border'
                      }`}
                    >
                      {i === onScreen && (
                        <span className="pointer-events-none absolute inset-x-0 top-0 z-10 flex">
                          <span className="h-0.5 flex-1 bg-accent" />
                          <span className="absolute top-0 left-0 rounded-br-[2px] bg-accent px-1.5 py-1 font-mono text-[10px] leading-none font-semibold tracking-[0.1em] text-on-accent uppercase">
                            On screen
                          </span>
                        </span>
                      )}
                      <a
                        href={frame.url}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="block bg-crust"
                      >
                        <img
                          src={archiveStill(frame.url, 320)}
                          alt={`${camera.title} still at ${timeLabel(frame.time)}`}
                          width={320}
                          height={180}
                          loading="lazy"
                          className="aspect-video w-full object-cover"
                        />
                      </a>
                      <div className="flex items-center justify-between gap-2 py-0.5 pr-1 pl-2.5">
                        <span className="num text-sm text-text">
                          {timeLabel(frame.time)}
                        </span>
                        <a
                          href={frame.url}
                          download
                          aria-label={`Download the ${timeLabel(frame.time)} still`}
                          title="Download"
                          className="inline-flex h-8 w-8 items-center justify-center rounded-[2px] text-subtext1 transition-colors hover:bg-surface1 hover:text-accent-ink"
                        >
                          <Download size={16} aria-hidden="true" />
                        </a>
                      </div>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}

function ArchiveNotFound() {
  const { slug, sublocationSlug } = Route.useParams()
  return (
    <ViewingNotFound
      title="Camera not found"
      text="The camera you are looking for does not exist."
    >
      <Link
        to="/locations/$slug/$sublocationSlug"
        params={{ slug, sublocationSlug }}
        className={buttonClasses({ variant: 'primary' })}
      >
        Back to location
      </Link>
    </ViewingNotFound>
  )
}
