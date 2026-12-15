import { Link, createFileRoute, notFound } from '@tanstack/react-router'
import { Sunrise, Sunset } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import type { ReactNode } from 'react'
import type { Conditions, HourlyPoint, TidePrediction } from '@/lib/types'
import {
  fetchAlerts,
  fetchConditions,
  fetchLightning,
  fetchSublocationBySlug,
  fetchWeather,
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

    // Weather is read only for the location's time zone (the tide chart's
    // "Now"); null on any failure, and the mark is then left out.
    const [conditions, lightning, alerts, weather] = await Promise.all([
      fetchConditions(params.sublocationSlug),
      fetchLightning(params.sublocationSlug),
      fetchAlerts(params.sublocationSlug),
      fetchWeather(params.sublocationSlug),
    ])
    return {
      sublocation,
      conditions,
      lightning,
      alerts,
      timeZone: weather?.timezone ?? null,
    }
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

/**
 * "2026-09-26 01:15" → that wall-clock time as UTC milliseconds. NOAA's
 * times are the station's clock with no zone; reading them as UTC on the
 * server and in every browser gives the same labels and the same chart, so
 * hydration never disagrees. Null for anything else.
 */
function wallMs(time: string): number | null {
  const m = time.match(/^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})/)
  return m ? Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5]) : null
}

/** Now on the location's own wall clock, in the same UTC-ms terms as
 *  `wallMs`. Null for a zone this browser does not know. */
function wallNow(timeZone: string): number | null {
  try {
    const parts = Object.fromEntries(
      new Intl.DateTimeFormat('en-US', {
        timeZone,
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hourCycle: 'h23',
      })
        .formatToParts(new Date())
        .map((p) => [p.type, p.value]),
    )
    const ms = Date.UTC(
      +parts.year,
      +parts.month - 1,
      +parts.day,
      +parts.hour,
      +parts.minute,
    )
    return Number.isNaN(ms) ? null : ms
  } catch {
    return null
  }
}

/** "2026-09-26 01:15" → "Sat 1:15 AM", the station's own clock. */
function tideTimeLabel(time: string): string {
  const ms = wallMs(time)
  if (ms === null) return time
  return new Date(ms).toLocaleString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
    weekday: 'short',
    timeZone: 'UTC',
  })
}

/** A path through hi/lo turns in the 0–100 box. Each turn is an extreme,
 *  so the curve leaves and meets every point level, like a real tide. */
function tidePath(points: Array<{ x: number; y: number }>): string {
  let path = `M ${points[0].x} ${points[0].y}`
  for (let i = 1; i < points.length; i++) {
    const prev = points[i - 1]
    const curr = points[i]
    const mid = (prev.x + curr.x) / 2
    path += ` C ${mid} ${prev.y}, ${mid} ${curr.y}, ${curr.x} ${curr.y}`
  }
  return path
}

/** "-0.04" → "0.0", never "-0.0". */
function feet(h: number): string {
  return (Math.round(h * 10) / 10 || 0).toFixed(1)
}

/** Chart layers share one 0–100 box. The SVG stretches to the box
 *  (`preserveAspectRatio="none"`, strokes that do not scale) and every label
 *  and dot is HTML placed by percent, so text stays crisp at any width. */
const STRETCH = {
  viewBox: '0 0 100 100',
  preserveAspectRatio: 'none',
  'aria-hidden': true,
  className: 'absolute inset-0 h-full w-full overflow-visible',
} as const

/** The next 48 hours of hi/lo tide predictions as a curve: a dashed 0 ft
 *  datum line, each turn labelled with its height, and a "Now" mark when
 *  the location's current time falls inside the plotted window. A glance at
 *  "is the tide coming in", not a navigational chart. */
function TideCurve({
  predictions,
  timeZone,
}: {
  predictions: Array<TidePrediction>
  /** The location's IANA zone; without one there is no "Now" mark. */
  timeZone: string | null
}) {
  const fillId = useId()
  // After mount only (the server cannot render a moment that stays true),
  // then every minute. On the location's clock, so every viewer sees the
  // mark in the same place against the station's times.
  const [now, setNow] = useState<number | null>(null)
  useEffect(() => {
    if (!timeZone) {
      setNow(null)
      return
    }
    const tick = () => setNow(wallNow(timeZone))
    tick()
    const id = setInterval(tick, 60_000)
    return () => clearInterval(id)
  }, [timeZone])

  const parsed = predictions.flatMap((p) => {
    const t = wallMs(p.time)
    return t === null ? [] : [{ p, t }]
  })
  if (parsed.length < 2) return null

  const padX = 6
  const top = 16
  const bottom = 80

  const times = parsed.map(({ t }) => t)
  const heights = parsed.map(({ p }) => p.height_ft)
  const minT = Math.min(...times)
  const maxT = Math.max(...times)
  // The datum (0 ft, MLLW) is always on the chart, so a low tide below it
  // reads as below it.
  const minH = Math.min(...heights, 0)
  const maxH = Math.max(...heights, 0)
  const spanT = maxT - minT || 1
  const spanH = maxH - minH || 1
  const xOf = (t: number) => padX + ((t - minT) / spanT) * (100 - padX * 2)
  const yOf = (h: number) => bottom - ((h - minH) / spanH) * (bottom - top)

  const points = parsed.map(({ p, t }) => ({
    x: xOf(t),
    y: yOf(p.height_ft),
    p,
  }))
  const path = tidePath(points)
  const zeroY = yOf(0)
  const nowX = now !== null && now >= minT && now <= maxT ? xOf(now) : null

  return (
    <div
      className="relative h-48 w-full"
      role="img"
      aria-label="Tide height over the next 48 hours"
    >
      <svg {...STRETCH}>
        <defs>
          <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
            <stop
              offset="0%"
              stopColor="var(--color-accent)"
              stopOpacity={0.28}
            />
            <stop
              offset="100%"
              stopColor="var(--color-accent)"
              stopOpacity={0}
            />
          </linearGradient>
        </defs>
        <path
          d={`${path} L ${points[points.length - 1].x} 100 L ${points[0].x} 100 Z`}
          fill={`url(#${fillId})`}
        />
        <line
          x1={0}
          x2={100}
          y1={zeroY}
          y2={zeroY}
          stroke="var(--color-subtext0)"
          strokeWidth={1}
          strokeDasharray="4 4"
          vectorEffect="non-scaling-stroke"
        />
        {nowX !== null && (
          <line
            x1={nowX}
            x2={nowX}
            y1={4}
            y2={100}
            stroke="var(--color-text)"
            strokeWidth={1}
            strokeDasharray="3 3"
            vectorEffect="non-scaling-stroke"
          />
        )}
        <path
          d={path}
          fill="none"
          stroke="var(--color-accent)"
          strokeWidth={2}
          vectorEffect="non-scaling-stroke"
        />
      </svg>
      {nowX !== null && (
        <span
          className="absolute top-0 -translate-x-1/2 rounded-[2px] bg-text px-1.5 py-0.5 font-mono text-[10px] leading-none font-semibold tracking-[0.1em] text-(--color-base) uppercase"
          style={{ left: `${nowX}%` }}
        >
          Now
        </span>
      )}
      {points.map(({ x, y, p }, i) => (
        <span key={i} aria-hidden="true">
          <span
            className="absolute size-2 -translate-1/2 rounded-full border-2 border-accent bg-surface0"
            style={{ left: `${x}%`, top: `${y}%` }}
          />
          <span
            className={`num absolute -translate-x-1/2 font-mono text-[11px] leading-none whitespace-nowrap ${
              p.type === 'high'
                ? '-translate-y-[calc(100%+8px)] text-text'
                : 'translate-y-2 text-subtext1'
            }`}
            style={{ left: `${x}%`, top: `${y}%` }}
          >
            {p.type === 'high' ? 'H' : 'L'} {feet(p.height_ft)}
          </span>
        </span>
      ))}
    </div>
  )
}

/** The next 12 hours as a temperature curve over rain-chance bars, one
 *  column per hour so it lines up with the strip under it. */
function HourlyChart({ hours }: { hours: Array<HourlyPoint> }) {
  const fillId = useId()
  if (hours.length < 2) return null
  const n = hours.length
  const temps = hours.map((h) => h.temp_f)
  const min = Math.min(...temps)
  const max = Math.max(...temps)
  const span = max - min || 1
  const xOf = (i: number) => ((i + 0.5) / n) * 100
  // The curve keeps to the upper two thirds; rain bars own the bottom.
  const yOf = (t: number) => 62 - ((t - min) / span) * 46
  const points = temps.map((t, i) => ({ x: xOf(i), y: yOf(t) }))
  const path = `M ${points.map((p) => `${p.x} ${p.y}`).join(' L ')}`
  const hi = temps.indexOf(max)
  const lo = temps.lastIndexOf(min)

  return (
    <div aria-hidden="true" className="relative h-28 border-b border-border">
      {hours.map((h, i) =>
        h.rain_pct > 0 ? (
          <span
            key={i}
            className="absolute bottom-0 max-w-6 -translate-x-1/2 bg-teal/45"
            style={{
              left: `${xOf(i)}%`,
              height: `${Math.max(2, (h.rain_pct / 100) * 30)}%`,
              width: `${40 / n}%`,
            }}
          />
        ) : null,
      )}
      <svg {...STRETCH}>
        <defs>
          <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
            <stop
              offset="0%"
              stopColor="var(--color-accent)"
              stopOpacity={0.22}
            />
            <stop
              offset="100%"
              stopColor="var(--color-accent)"
              stopOpacity={0}
            />
          </linearGradient>
        </defs>
        <path
          d={`${path} L ${points[n - 1].x} 70 L ${points[0].x} 70 Z`}
          fill={`url(#${fillId})`}
        />
        <path
          d={path}
          fill="none"
          stroke="var(--color-accent)"
          strokeWidth={2}
          vectorEffect="non-scaling-stroke"
        />
      </svg>
      {(max === min ? [hi] : [hi, lo]).map((i) => (
        <span key={i}>
          <span
            className="absolute size-2 -translate-1/2 rounded-full bg-accent"
            style={{ left: `${xOf(i)}%`, top: `${yOf(temps[i])}%` }}
          />
          <span
            className={`num absolute -translate-x-1/2 font-mono text-[11px] leading-none font-semibold whitespace-nowrap ${
              i === hi && max !== min
                ? '-translate-y-[calc(100%+7px)] text-text'
                : 'translate-y-[7px] text-subtext1'
            }`}
            style={{ left: `${xOf(i)}%`, top: `${yOf(temps[i])}%` }}
          >
            {i === hi && max !== min ? 'High' : 'Low'} {r(temps[i])}°
          </span>
        </span>
      ))}
    </div>
  )
}

/** One hour of the 12-hour strip: a ruled column, not a card of its own. */
function HourCell({ hour, temp_f, rain_pct, wind_mph, uv_index }: HourlyPoint) {
  return (
    <li className="m-0 flex min-w-0 flex-col items-center gap-1 border-l border-border px-1 py-3 whitespace-nowrap first:border-l-0">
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
  range,
}: Conditions['forecast'][number] & {
  /** The coldest low and warmest high of all the days shown. */
  range: [number, number]
}) {
  const span = range[1] - range[0] || 1
  const width = Math.min(Math.max(((high_f - low_f) / span) * 100, 2), 100)
  // A flat day at the top of the range keeps its sliver inside the track.
  const left = Math.min(
    Math.max(((low_f - range[0]) / span) * 100, 0),
    100 - width,
  )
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
      {/* Every day on one scale, so a warming or cooling run shows as the
          bar sliding right or left. */}
      <div aria-hidden="true" className="relative mt-3 h-1.5 bg-surface2">
        <span
          className="absolute inset-y-0 bg-linear-to-r from-teal to-accent"
          style={{ left: `${left}%`, width: `${width}%` }}
        />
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
  const { sublocation, conditions, lightning, alerts, timeZone } =
    Route.useLoaderData()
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
                {/* One scroll box, so the chart's columns stay over their
                    hours when a phone has to scroll the strip. */}
                <div className={`${CARD} overflow-x-auto`}>
                  <div
                    style={{ minWidth: `${conditions.hourly.length * 76}px` }}
                  >
                    <HourlyChart hours={conditions.hourly} />
                    <ul
                      className="m-0 grid list-none p-0"
                      style={{
                        gridTemplateColumns: `repeat(${conditions.hourly.length}, minmax(0, 1fr))`,
                      }}
                    >
                      {conditions.hourly.map((hour, i) => (
                        <HourCell key={i} {...hour} />
                      ))}
                    </ul>
                  </div>
                </div>
              </section>
            )}

            {conditions && conditions.forecast.length > 0 && (
              <section aria-labelledby="cond-forecast">
                <SectionTitle id="cond-forecast" title="3-day forecast" />
                <RuledGrid cols={3} className="rounded-[2px]!">
                  {conditions.forecast.map((day) => (
                    <ForecastCard
                      key={day.date}
                      {...day}
                      range={[
                        Math.min(...conditions.forecast.map((d) => d.low_f)),
                        Math.max(...conditions.forecast.map((d) => d.high_f)),
                      ]}
                    />
                  ))}
                </RuledGrid>
              </section>
            )}

            {conditions?.tides && (
              <section aria-labelledby="cond-tides">
                <SectionTitle
                  id="cond-tides"
                  title="Tides"
                  aside={
                    <span className="inline-flex flex-wrap items-center gap-x-4 gap-y-1">
                      <span>{conditions.tides.station_name}</span>
                      <span className="inline-flex items-center gap-1.5">
                        <span
                          aria-hidden="true"
                          className="w-4 border-t border-dashed border-subtext0"
                        />
                        0 ft · MLLW
                      </span>
                    </span>
                  }
                />
                <div
                  className={`${CARD} grid items-center gap-x-6 gap-y-4 p-5 md:grid-cols-[minmax(0,1fr)_260px]`}
                >
                  <TideCurve
                    predictions={conditions.tides.predictions}
                    timeZone={timeZone}
                  />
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
                            {feet(p.height_ft)} ft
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
