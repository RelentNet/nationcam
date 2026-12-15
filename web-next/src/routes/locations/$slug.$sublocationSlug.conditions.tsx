import { Link, createFileRoute, notFound } from '@tanstack/react-router'
import { Sunrise, Sunset } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Conditions, HourlyPoint, TidePrediction } from '@/lib/types'
import {
  fetchAlerts,
  fetchConditions,
  fetchLightning,
  fetchSublocationBySlug,
} from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { SITE_URL, seo } from '@/lib/seo'
import { AlertsBanner, LightningCard } from '@/components/NowPanel'
import { buttonClasses } from '@/components/Button'
import RuledGrid, { RuledCell } from '@/components/ui/RuledGrid'
import LocationsHeroSection from '@/components/LocationsHeroSection'
import { CARD } from '@/components/SublocationPage'
import {
  LiveDot,
  LocationCrumbs,
  RAIL_GRID,
  SectionTitle,
  ViewingNotFound,
} from '@/components/viewing/Chrome'

export const Route = createFileRoute(
  '/locations/$slug/$sublocationSlug/conditions',
)({
  loader: async ({ params }) => {
    const sublocation = await pageData(
      fetchSublocationBySlug(params.sublocationSlug),
    )
    // Same coordinate gate as the API: no lat/lng, no page.
    if (sublocation.lat == null || sublocation.lng == null) throw notFound()

    const [conditions, lightning, alerts] = await Promise.all([
      fetchConditions(params.sublocationSlug),
      fetchLightning(params.sublocationSlug),
      fetchAlerts(params.sublocationSlug),
    ])
    return { sublocation, conditions, lightning, alerts }
  },
  head: ({ loaderData, params }) => {
    if (!loaderData) return {}
    const { sublocation, conditions } = loaderData
    const path = `/locations/${params.slug}/${params.sublocationSlug}/conditions`
    const url = `${SITE_URL}${path}`
    const bits = ['a 3-day forecast']
    if (conditions?.tides) bits.push('NOAA tide predictions')
    if (conditions?.river) bits.push('USGS river stage')
    const base = seo({
      title: `${sublocation.name} Conditions — Forecast, Tides & River Stage | NationCam`,
      description: `Is it worth going today? ${bits.join(', ')} for ${sublocation.name}, ${sublocation.state_name}.`,
      path,
    })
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
                name: sublocation.state_name,
                item: `${SITE_URL}/locations/${params.slug}`,
              },
              {
                name: sublocation.name,
                item: `${SITE_URL}/locations/${params.slug}/${params.sublocationSlug}`,
              },
              { name: 'Conditions', item: url },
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
  component: ConditionsRoute,
  notFoundComponent: ConditionsNotFound,
})

const r = Math.round

/** "2026-09-26" → "Sat, Sep 26" (UTC so the calendar date never shifts). */
function dayLabel(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  })
}

/** "2026-09-26 01:15" → "1:15 AM Sat" — NOAA's naive local timestamp. */
function tideTimeLabel(time: string): string {
  const d = new Date(time.replace(' ', 'T'))
  if (Number.isNaN(d.getTime())) return time
  return d.toLocaleString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
    weekday: 'short',
  })
}

/** A minimal inline SVG curve through the 48h hi/lo tide predictions. Smoothed
 *  with quadratic bezier segments through each midpoint — good enough for a
 *  "is the tide coming in" glance, not a navigational chart. */
function TideCurve({ predictions }: { predictions: Array<TidePrediction> }) {
  if (predictions.length < 2) return null

  const width = 600
  const height = 160
  const padX = 16
  const padY = 20

  const times = predictions.map((p) =>
    new Date(p.time.replace(' ', 'T')).getTime(),
  )
  const heights = predictions.map((p) => p.height_ft)
  const minT = Math.min(...times)
  const maxT = Math.max(...times)
  const minH = Math.min(...heights)
  const maxH = Math.max(...heights)
  const spanT = maxT - minT || 1
  const spanH = maxH - minH || 1

  const points = predictions.map((p, i) => {
    const x = padX + ((times[i] - minT) / spanT) * (width - padX * 2)
    const y =
      height - padY - ((p.height_ft - minH) / spanH) * (height - padY * 2)
    return { x, y, type: p.type }
  })

  let path = `M ${points[0].x} ${points[0].y}`
  for (let i = 1; i < points.length; i++) {
    const prev = points[i - 1]
    const curr = points[i]
    const midX = (prev.x + curr.x) / 2
    path += ` Q ${prev.x} ${prev.y}, ${midX} ${(prev.y + curr.y) / 2}`
    path += ` T ${curr.x} ${curr.y}`
  }

  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      className="h-40 w-full"
      role="img"
      aria-label="Tide height over the next 48 hours"
    >
      <path d={path} fill="none" stroke="var(--color-accent)" strokeWidth={2} />
      {points.map((p, i) => (
        <g key={i}>
          <circle cx={p.x} cy={p.y} r={3} className="fill-accent" />
          <text
            x={p.x}
            y={p.type === 'high' ? p.y - 8 : p.y + 16}
            textAnchor="middle"
            className="fill-subtext1 text-[11px]"
          >
            {p.type === 'high' ? 'H' : 'L'}
          </text>
        </g>
      ))}
    </svg>
  )
}

/** One hour of the 12-hour strip: a ruled column, not a card of its own. */
function HourCell({ hour, temp_f, rain_pct, wind_mph, uv_index }: HourlyPoint) {
  return (
    <li className="m-0 flex min-w-[72px] flex-1 flex-col items-center gap-1 border-l border-border px-2 py-3 first:border-l-0">
      <span className="text-xs text-subtext1">{hour}</span>
      <span className="num text-xl leading-tight font-medium text-text">
        {r(temp_f)}°
      </span>
      <span className="num text-xs text-subtext1">{r(rain_pct)}% rain</span>
      <span className="num text-xs text-subtext1">{r(wind_mph)} mph</span>
      <span className="num text-xs text-subtext1">UV {r(uv_index)}</span>
    </li>
  )
}

function ForecastCard({
  date,
  high_f,
  low_f,
  precip_chance,
  wind_max_mph,
  sunrise,
  sunset,
}: Conditions['forecast'][number]) {
  return (
    <RuledCell className="p-5">
      <h3 className="mb-2 text-sm leading-none font-semibold text-text">
        {dayLabel(date)}
      </h3>
      <div className="flex items-baseline gap-2">
        <span className="num text-display-xl leading-none font-medium text-text">
          {r(high_f)}°
        </span>
        <span className="num text-sm text-subtext1">{r(low_f)}° low</span>
      </div>
      <div className="num mt-3 grid grid-cols-2 gap-x-3 gap-y-1 text-xs text-subtext1">
        <span>Rain {r(precip_chance)}%</span>
        <span>Wind {r(wind_max_mph)} mph</span>
        <span className="inline-flex items-center gap-1.5">
          <Sunrise size={14} aria-label="Sunrise" /> {sunrise}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Sunset size={14} aria-label="Sunset" /> {sunset}
        </span>
      </div>
    </RuledCell>
  )
}

/** A rail card's heading. */
function RailHeading({ id, children }: { id: string; children: ReactNode }) {
  return (
    <h2
      id={id}
      className="mb-3 font-display text-body leading-tight font-semibold tracking-tight"
    >
      {children}
    </h2>
  )
}

function ConditionsRoute() {
  const { slug } = Route.useParams()
  const { sublocation, conditions, lightning, alerts } = Route.useLoaderData()
  const hubParams = { slug, sublocationSlug: sublocation.slug }

  return (
    <div className="wide pb-(--section-y)">
      <LocationsHeroSection
        title={`${sublocation.name} conditions`}
        breadcrumb={
          <LocationCrumbs
            state={{ slug, name: sublocation.state_name }}
            sublocation={sublocation}
            last="Conditions"
          />
        }
        stats={<span>Forecast, tides and river stage from public data</span>}
        actions={
          <Link
            to="/locations/$slug/$sublocationSlug"
            params={hubParams}
            className={buttonClasses({ variant: 'secondary', size: 'sm' })}
          >
            <LiveDot />
            Watch live
          </Link>
        }
      />

      <div className="measure">
        <AlertsBanner slug={sublocation.slug} initial={alerts} standalone />

        <div className={RAIL_GRID}>
          <div className="flex min-w-0 flex-col gap-8">
            {conditions && conditions.hourly.length > 0 && (
              <section aria-labelledby="cond-hourly">
                <SectionTitle id="cond-hourly" title="Next 12 hours" />
                <ul
                  className={`${CARD} m-0 flex list-none overflow-x-auto p-0`}
                >
                  {conditions.hourly.map((hour, i) => (
                    <HourCell key={i} {...hour} />
                  ))}
                </ul>
              </section>
            )}

            {conditions && conditions.forecast.length > 0 && (
              <section aria-labelledby="cond-forecast">
                <SectionTitle id="cond-forecast" title="3-day forecast" />
                <RuledGrid cols={3}>
                  {conditions.forecast.map((day) => (
                    <ForecastCard key={day.date} {...day} />
                  ))}
                </RuledGrid>
              </section>
            )}

            {conditions?.tides && (
              <section aria-labelledby="cond-tides">
                <SectionTitle
                  id="cond-tides"
                  title="Tides"
                  aside={conditions.tides.station_name}
                />
                <div
                  className={`${CARD} grid items-center gap-x-6 gap-y-4 p-5 md:grid-cols-[minmax(0,1fr)_260px]`}
                >
                  <TideCurve predictions={conditions.tides.predictions} />
                  <table className="w-full border-collapse text-sm">
                    <caption className="sr-only">
                      High and low tides over the next 48 hours
                    </caption>
                    <tbody>
                      {conditions.tides.predictions.map((p, i) => (
                        <tr
                          key={i}
                          className="border-b border-border last:border-b-0"
                        >
                          <th
                            scope="row"
                            className="num py-1.5 pr-3 text-left font-medium text-text"
                          >
                            {tideTimeLabel(p.time)}
                          </th>
                          <td className="py-1.5 pr-3 text-subtext1 capitalize">
                            {p.type}
                          </td>
                          <td className="num py-1.5 text-right text-text">
                            {p.height_ft.toFixed(1)} ft
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {!conditions && (
              <p
                className={`${CARD} mb-0 px-6 py-10 text-center text-subtext1`}
              >
                Conditions data is unavailable right now. Check back soon.
              </p>
            )}
          </div>

          <aside className="flex min-w-0 flex-col gap-4">
            {lightning !== null && (
              <section
                className={`${CARD} p-4`}
                aria-labelledby="cond-lightning"
              >
                <RailHeading id="cond-lightning">Lightning</RailHeading>
                <LightningCard
                  slug={sublocation.slug}
                  initial={lightning}
                  detail
                />
              </section>
            )}

            {conditions?.river && (
              <section className={`${CARD} p-4`} aria-labelledby="cond-river">
                <RailHeading id="cond-river">River stage</RailHeading>
                <p className="num mb-1 text-display-xl leading-none font-medium text-text">
                  {conditions.river.stage_ft.toFixed(2)} ft
                </p>
                <p className="mb-0 text-sm leading-snug text-subtext1">
                  {conditions.river.site_name}
                </p>
                <p className="num mt-1 mb-0 text-xs text-subtext1">
                  Observed {conditions.river.observed_at}
                </p>
              </section>
            )}

            {/* Windy's embed takes coordinates, not an address: a regional
                map, so the stored lat/lng is plenty precise. Lazy so it never
                delays the readings. */}
            <section
              className={`${CARD} overflow-hidden`}
              aria-labelledby="cond-wind"
            >
              <h2
                id="cond-wind"
                className="mb-0 border-b border-border px-4 py-3 font-display text-body leading-tight font-semibold tracking-tight"
              >
                Wind map
              </h2>
              <iframe
                title={`Weather map around ${sublocation.name}`}
                src={`https://embed.windy.com/embed.html?type=map&location=coordinates&lat=${sublocation.lat}&lon=${sublocation.lng}&zoom=9&overlay=wind&marker=true&metricWind=mph&metricTemp=%C2%B0F&metricRain=in`}
                loading="lazy"
                className="block h-72 w-full border-0"
              />
            </section>
          </aside>
        </div>
      </div>
    </div>
  )
}

function ConditionsNotFound() {
  return (
    <ViewingNotFound
      title="Conditions unavailable"
      text="This location does not have a conditions page."
    >
      <Link to="/locations" className={buttonClasses({ variant: 'primary' })}>
        Back to locations
      </Link>
    </ViewingNotFound>
  )
}
