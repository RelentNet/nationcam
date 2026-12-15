import { Link, createFileRoute } from '@tanstack/react-router'
import { ExternalLink } from 'lucide-react'
import type { EventItem } from '@/lib/types'
import { fetchUpcomingEvents } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { seo } from '@/lib/seo'
import Reveal from '@/components/Reveal'
import PageHead, { caps, kicker, pageShell } from '@/components/PageHead'
import { EventWhen } from '@/components/SublocationPage'

/** The page this event's attachment links to: its camera when it has one,
 *  otherwise the sublocation hub. */
type ScopeTarget =
  | {
      to: '/locations/$slug/$sublocationSlug/$cameraSlug'
      params: { slug: string; sublocationSlug: string; cameraSlug: string }
    }
  | {
      to: '/locations/$slug/$sublocationSlug'
      params: { slug: string; sublocationSlug: string }
    }

function eventScopeTarget(e: EventItem): ScopeTarget {
  if (e.video_id != null && e.video_slug) {
    return {
      to: '/locations/$slug/$sublocationSlug/$cameraSlug',
      params: {
        slug: e.state_slug,
        sublocationSlug: e.sublocation_slug,
        cameraSlug: e.video_slug,
      },
    }
  }
  return {
    to: '/locations/$slug/$sublocationSlug',
    params: { slug: e.state_slug, sublocationSlug: e.sublocation_slug },
  }
}

/** "2026-09-27T18:00:00Z" -> "September 2026" — grouped in UTC so the month a
 *  server render puts an event in never disagrees with the client's. */
function monthKey(iso: string): string {
  return iso.slice(0, 7) // "YYYY-MM"
}

function monthLabel(iso: string): string {
  return new Date(`${monthKey(iso)}-01T00:00:00Z`).toLocaleDateString('en-US', {
    month: 'long',
    year: 'numeric',
    timeZone: 'UTC',
  })
}

/** Groups already-sorted (soonest-first) events into month buckets, in the
 *  order those months first appear. */
function groupByMonth(
  events: Array<EventItem>,
): Array<{ key: string; label: string; events: Array<EventItem> }> {
  const groups: Array<{
    key: string
    label: string
    events: Array<EventItem>
  }> = []
  for (const e of events) {
    const key = monthKey(e.starts_at)
    const last = groups.length > 0 ? groups[groups.length - 1] : undefined
    if (last?.key === key) {
      last.events.push(e)
    } else {
      groups.push({ key, label: monthLabel(e.starts_at), events: [e] })
    }
  }
  return groups
}

export const Route = createFileRoute('/events')({
  loader: async () => {
    const events = await pageData(fetchUpcomingEvents())
    return { groups: groupByMonth(events) }
  },
  head: () =>
    seo({
      title: 'Events | NationCam',
      description:
        'Upcoming tournaments, rodeos and festivals happening at the places NationCam watches — with a live camera on the ones you can watch.',
      path: '/events',
    }),
  component: EventsPage,
  pendingComponent: EventsSkeleton,
})

function EventsHeader() {
  return (
    <PageHead
      title="Upcoming events"
      lede="Tournaments, rodeos and festivals at the places NationCam watches, with a live camera on the ones you can watch. Times are in your local time."
    />
  )
}

function EventRow({ event: e }: { event: EventItem }) {
  const target = eventScopeTarget(e)
  const placeLabel = e.video_title || e.sublocation_name
  return (
    <li className="grid grid-cols-1 gap-x-6 gap-y-2 px-5 py-4 transition-colors duration-150 hover:bg-surface1 hover:shadow-[inset_3px_0_0_var(--color-accent)] md:grid-cols-[minmax(0,16rem)_minmax(0,1fr)_auto] md:items-center">
      <p className="mb-0 font-mono text-sm leading-snug text-accent-ink">
        <EventWhen iso={e.starts_at} />
      </p>
      <div className="min-w-0">
        <h3 className="mb-0.5 text-lg leading-snug">{e.title}</h3>
        <p className="mb-0 text-sm text-subtext1">
          {placeLabel}, {e.state_name}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 md:justify-end">
        <Link
          {...target}
          className="text-sm font-medium text-accent-ink hover:underline"
        >
          {e.video_id != null && e.video_slug ? 'Watch here' : 'View location'}{' '}
          &rarr;
        </Link>
        {e.url && (
          <a
            href={e.url}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-sm font-medium text-accent-ink hover:underline"
          >
            Event site <ExternalLink size={12} aria-hidden="true" />
            <span className="sr-only">(opens in a new tab)</span>
          </a>
        )}
      </div>
    </li>
  )
}

function EventsEmpty() {
  return (
    <div className="mt-10 rounded-[2px] border border-border bg-surface0">
      <p className={`mb-0 border-b border-border px-5 py-3 ${kicker}`}>
        Schedule · 0 events
      </p>
      <div className="px-5 py-12">
        <h2 className={`mb-2 text-xl ${caps}`}>No events scheduled</h2>
        <p className="mb-6 max-w-[52ch] text-subtext1">
          Tournaments, rodeos and festivals at our camera locations show up here
          when they are announced.
        </p>
        <Link
          to="/locations"
          className="text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
        >
          Watch a live camera meanwhile &rarr;
        </Link>
      </div>
    </div>
  )
}

function EventsSkeleton() {
  return (
    <div className={pageShell}>
      <EventsHeader />
      <ul className="m-0 mt-10 list-none divide-y divide-border border-y border-border p-0">
        {Array.from({ length: 6 }).map((_, i) => (
          <li
            key={i}
            className="h-20"
            style={{
              opacity: 0,
              animation: `fade-in 400ms var(--spring-ease-out) ${i * 60}ms forwards`,
            }}
          >
            <div
              className="h-full w-full bg-gradient-to-r from-surface0 via-mantle to-surface0 bg-[length:200%_100%]"
              style={{ animation: 'shimmer 1.5s ease-in-out infinite' }}
            />
          </li>
        ))}
      </ul>
    </div>
  )
}

function EventsPage() {
  const { groups } = Route.useLoaderData()

  return (
    <div className={pageShell}>
      <EventsHeader />
      {groups.length === 0 ? (
        <EventsEmpty />
      ) : (
        <Reveal stagger>
          <div className="mt-10 space-y-8">
            {groups.map((group) => (
              <section
                key={group.key}
                aria-label={group.label}
                className="overflow-hidden rounded-[2px] border border-border bg-surface0"
              >
                <div className="flex min-h-11 items-center justify-between gap-4 border-b border-border bg-surface1 px-5">
                  <h2 className={`mb-0 text-xl ${caps}`}>{group.label}</h2>
                  <span className={kicker}>
                    {String(group.events.length).padStart(2, '0')}{' '}
                    {group.events.length === 1 ? 'event' : 'events'}
                  </span>
                </div>
                <ul className="m-0 list-none divide-y divide-border p-0">
                  {group.events.map((e) => (
                    <EventRow key={e.event_id} event={e} />
                  ))}
                </ul>
              </section>
            ))}
          </div>
        </Reveal>
      )}
    </div>
  )
}
