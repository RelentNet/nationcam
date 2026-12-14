import { Link, useParams } from '@tanstack/react-router'
import { AlertTriangle, ArrowRight, Zap } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type {
  Alert,
  HeatStressLevel,
  Lightning,
  LightningResult,
  StormPotentialLevel,
  Sublocation,
  Weather,
} from '@/lib/types'
import { fetchAlerts, fetchLightning } from '@/lib/api'
import { startPoll } from '@/lib/poll'

function clockText(date: Date, timeZone: string): string {
  try {
    return date.toLocaleTimeString('en-US', {
      timeZone,
      hour: 'numeric',
      minute: '2-digit',
      timeZoneName: 'short',
    })
  } catch {
    return ''
  }
}

/**
 * Local wall-clock at the location, ticking every 30s on the client. The
 * server-rendered text is `initial` (the weather's fetched_at) formatted in the
 * same zone, so hydration matches and the clock corrects itself on mount.
 */
export function LocalClock({
  timeZone,
  initial,
  className = '',
}: {
  timeZone: string
  initial: string
  className?: string
}) {
  const [text, setText] = useState(() => clockText(new Date(initial), timeZone))
  useEffect(() => {
    const tick = () => setText(clockText(new Date(), timeZone))
    tick()
    const timer = setInterval(tick, 30_000)
    return () => clearInterval(timer)
  }, [timeZone])
  return <span className={`tabular-nums ${className}`}>{text}</span>
}

/** "2026-02-01" → "Feb 2026" (UTC so the calendar date never shifts). */
export function sinceLabel(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString('en-US', {
    month: 'short',
    year: 'numeric',
    timeZone: 'UTC',
  })
}

function domain(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, '')
  } catch {
    return url
  }
}

/** What the panel needs of a place. A public page hands it the whole
 *  `Sublocation`; a member's page (DAN-588) has only a name and an id. */
export type NowPanelPlace = Pick<Sublocation, 'name' | 'slug'> &
  Partial<
    Pick<
      Sublocation,
      | 'lat'
      | 'lng'
      | 'host_name'
      | 'host_url'
      | 'host_since'
      | 'sponsor_url'
      | 'sponsor_link'
    >
  >

/**
 * How the panel refreshes itself on a member's page (DAN-588): the alerts
 * banner and the lightning card poll through these, which read the location
 * by id with the caller's bearer token, instead of the public catalogue by
 * slug. Without it the panel behaves exactly as on the public pages.
 */
export interface NowPanelMember {
  refetchAlerts: () => Promise<Array<Alert>>
  refetchLightning: () => Promise<LightningResult>
}

/** Who to credit in the hosted-by row: host fields first, sponsor as fallback. */
function hostRow(sub: NowPanelPlace) {
  if (sub.host_name) {
    return { name: sub.host_name, url: sub.host_url, logo: '' }
  }
  if (sub.sponsor_url && sub.sponsor_link) {
    return {
      name: domain(sub.sponsor_link),
      url: sub.sponsor_link,
      logo: sub.sponsor_url,
    }
  }
  return null
}

/** One ruled cell of a stats grid — wrap the cells in a `StatGrid`. */
function Stat({ value, label }: { value: string; label: string }) {
  return (
    <div className="rule-cell min-w-0 px-4 py-3">
      <b className="block font-mono text-lg leading-tight font-medium whitespace-nowrap tabular-nums">
        {value}
      </b>
      <span className="mt-1 block font-mono text-[11px] leading-snug tracking-[0.02em] text-label uppercase">
        {label}
      </span>
    </div>
  )
}

/** Clips the cells' hairlines to the grid's own edge. */
function StatGrid({
  children,
  className = 'grid-cols-2',
}: {
  children: React.ReactNode
  className?: string
}) {
  return <div className={`grid overflow-hidden ${className}`}>{children}</div>
}

const r = Math.round

/* ──── Outdoor-activity stats (DAN-32) ──── */

/**
 * Color-coding tone for a status tile, expressed as the three semantic
 * tokens the Observatory theme already defines (teal/accent/live) rather
 * than raw Tailwind palette colors, so the tiles stay correct in both
 * themes without any new CSS. Written as full literal class strings (not
 * built from a template) so Tailwind's scanner can see them.
 */
type Tone = 'calm' | 'caution' | 'alert'

const toneClasses: Record<Tone, string> = {
  calm: 'bg-surface1 shadow-[inset_2px_0_0_var(--color-slate)]',
  caution: 'bg-accent-glow shadow-[inset_2px_0_0_var(--color-accent)]',
  alert: 'bg-live-glow shadow-[inset_2px_0_0_var(--color-live)]',
}

/** Caption colour on a toned surface: muted when calm, full ink otherwise. */
const toneLabelClasses: Record<Tone, string> = {
  calm: 'text-label',
  caution: 'text-text',
  alert: 'text-text',
}

function StatusTile({
  value,
  label,
  tone,
}: {
  value: string
  label: string
  tone: Tone
}) {
  return (
    <div className={`min-w-0 rounded-md px-3 py-2.5 ${toneClasses[tone]}`}>
      <b className="block font-mono text-sm leading-tight font-medium tabular-nums">
        {value}
      </b>
      <span
        className={`mt-1 block font-mono text-[11px] leading-snug tracking-[0.02em] break-words uppercase ${toneLabelClasses[tone]}`}
      >
        {label}
      </span>
    </div>
  )
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1)
}

function heatStressTone(level: HeatStressLevel): Tone {
  if (level === 'low') return 'calm'
  if (level === 'moderate') return 'caution'
  return 'alert' // high | extreme
}

function stormTone(level: StormPotentialLevel): Tone {
  if (level === 'low') return 'calm'
  if (level === 'moderate') return 'caution'
  return 'alert' // high
}

function aqiTone(category: string): Tone {
  if (category === 'Good') return 'calm'
  if (
    category === 'Moderate' ||
    category === 'Unhealthy for Sensitive Groups'
  ) {
    return 'caution'
  }
  return 'alert' // Unhealthy | Very Unhealthy | Hazardous
}

/** Standard EPA UV Index category for a raw index value. */
function uvCategory(uv: number): string {
  if (uv < 3) return 'Low'
  if (uv < 6) return 'Moderate'
  if (uv < 8) return 'High'
  if (uv < 11) return 'Very high'
  return 'Extreme'
}

function uvTone(uv: number): Tone {
  if (uv < 3) return 'calm'
  if (uv < 8) return 'caution'
  return 'alert'
}

function rainNextHourTone(pct: number): Tone {
  if (pct < 20) return 'calm'
  if (pct < 50) return 'caution'
  return 'alert'
}

const pressureTrendArrow: Record<string, string> = {
  rising: '↑',
  falling: '↓',
  steady: '→',
}

/** Builds the five outdoor-activity status tiles, skipping any whose value
 *  is unavailable. */
function statusTiles(
  w: Weather,
): Array<{ id: string; value: string; label: string; tone: Tone }> {
  const tiles: Array<{
    id: string
    value: string
    label: string
    tone: Tone
  }> = []
  if (w.heat_stress) {
    tiles.push({
      id: 'heat',
      value: capitalize(w.heat_stress.level),
      label: 'Heat stress',
      tone: heatStressTone(w.heat_stress.level),
    })
  }
  if (w.uv_index != null) {
    tiles.push({
      id: 'uv',
      value: `${r(w.uv_index)} ${uvCategory(w.uv_index)}`,
      label: 'UV',
      tone: uvTone(w.uv_index),
    })
  }
  if (w.us_aqi) {
    tiles.push({
      id: 'aqi',
      value: `${w.us_aqi.value} ${w.us_aqi.category}`,
      label: 'Air quality',
      tone: aqiTone(w.us_aqi.category),
    })
  }
  if (w.rain_next_hour_pct != null) {
    tiles.push({
      id: 'rain-next-hour',
      value: `${r(w.rain_next_hour_pct)}%`,
      label: 'Rain next hour',
      tone: rainNextHourTone(w.rain_next_hour_pct),
    })
  }
  if (w.storm_potential) {
    tiles.push({
      id: 'storm',
      value: capitalize(w.storm_potential.level),
      label: 'Storm potential',
      tone: stormTone(w.storm_potential.level),
    })
  }
  return tiles
}

/* ──── NWS active alerts (DAN-35) ──── */

/** How often the banner re-asks the API while mounted — matches the API's
 *  own Redis TTL, so a poll is never wasted. */
const ALERTS_POLL_MS = 5 * 60_000

type AlertTone = 'alert' | 'caution' | 'neutral'

const alertToneClasses: Record<AlertTone, string> = {
  alert: toneClasses.alert,
  caution: toneClasses.caution,
  neutral: 'bg-surface1 shadow-[inset_2px_0_0_var(--color-overlay1)]',
}

/**
 * Red for a Warning, orange for a Watch/Advisory, grey for anything else.
 * Matched on the event name rather than NWS's `severity` field, since
 * severity doesn't line up 1:1 with these three — e.g. a Flood Watch and a
 * Flood Warning can both come back "Severe".
 */
function alertTone(event: string): AlertTone {
  if (/warning/i.test(event)) return 'alert'
  if (/watch|advisory/i.test(event)) return 'caution'
  return 'neutral'
}

/**
 * "3:42 PM" — UTC before mount so the server render and first client paint
 * agree, the viewer's real time zone once mounted. Same render-then-correct
 * pattern as `EventWhen` in SublocationPage.tsx.
 */
function alertUntilText(iso: string, mounted: boolean): string {
  return new Date(iso).toLocaleTimeString('en-US', {
    timeZone: mounted ? undefined : 'UTC',
    hour: 'numeric',
    minute: '2-digit',
  })
}

function AlertCard({ alert, mounted }: { alert: Alert; mounted: boolean }) {
  const [open, setOpen] = useState(false)
  const hasDetails = Boolean(alert.description || alert.instruction)
  return (
    <div
      className={`rounded-md px-3.5 py-3 text-text ${alertToneClasses[alertTone(alert.event)]}`}
      role="status"
    >
      <div className="flex items-center gap-2">
        <AlertTriangle size={14} aria-hidden="true" className="shrink-0" />
        <span className="font-mono text-[11px] tracking-[0.08em] text-text uppercase">
          {alert.event}
        </span>
        {alert.ends && (
          <span className="ml-auto shrink-0 font-mono text-[11px] text-text tabular-nums">
            until {alertUntilText(alert.ends, mounted)}
          </span>
        )}
      </div>
      <p className="mt-1 mb-0 text-[13px] font-medium">{alert.headline}</p>
      {hasDetails && (
        <>
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            aria-expanded={open}
            className="mt-1.5 font-mono text-[11px] font-medium text-accent-ink underline decoration-dotted underline-offset-2 hover:decoration-solid"
          >
            {open ? 'Hide details' : 'Details'}
          </button>
          {open && (
            <div className="mt-1.5 flex flex-col gap-1.5 text-[12px] opacity-90">
              {alert.description && (
                <p className="mb-0 whitespace-pre-line">{alert.description}</p>
              )}
              {alert.instruction && (
                <p className="mb-0 font-medium whitespace-pre-line">
                  {alert.instruction}
                </p>
              )}
            </div>
          )}
        </>
      )}
    </div>
  )
}

/**
 * Active NWS watches/warnings/advisories for the sublocation (DAN-35), one
 * banner per alert, most severe first (the API's own sort order). `initial`
 * is the route loader's fetch (server-rendered); the banner then refetches
 * every 5 minutes while mounted, matching the API's own Redis TTL. Always
 * mount this unconditionally (never gated on `initial.length` by the
 * caller) — a poll can bring the first alert in for a page that started
 * with none, and that only happens if the component is already mounted and
 * polling. It owns its full wrapper, including whether one renders at all,
 * so it — and the space it takes — disappears entirely once the list is
 * empty, whether that's true on first render or after a poll clears the
 * last active alert.
 */
export function AlertsBanner({
  slug,
  initial,
  standalone = false,
  refetch,
}: {
  slug: string
  initial: Array<Alert>
  /** How to ask again; the public catalogue by `slug` when left out. */
  refetch?: () => Promise<Array<Alert>>
  /** true for a top-of-page placement (the conditions page) with its own
   *  bordered card; false (default) for a section inside NowPanel's
   *  stacked card, matching its border-bottom/padding rhythm. */
  standalone?: boolean
}) {
  const [alerts, setAlerts] = useState<Array<Alert>>(initial)
  const [mounted, setMounted] = useState(false)
  // A navigation to another sublocation hands the banner a fresh `initial`.
  useEffect(() => setAlerts(initial), [initial, slug])
  useEffect(() => setMounted(true), [])
  // Read at call time, so a new function identity never restarts the poll.
  const refetchRef = useRef(refetch)
  refetchRef.current = refetch

  // On a member's page (`refetch` given) a hidden tab asks for nothing and
  // asks once when it is shown again; a public page polls as it always has.
  useEffect(() => {
    let cancelled = false
    const stop = startPoll(
      () => {
        const load = refetchRef.current ?? (() => fetchAlerts(slug))
        void load().then((next) => {
          if (!cancelled) setAlerts(next)
        })
      },
      ALERTS_POLL_MS,
      refetch !== undefined,
    )
    return () => {
      cancelled = true
      stop()
    }
  }, [slug, refetch !== undefined])

  if (alerts.length === 0) return null

  const list = (
    <div className="flex flex-col gap-2">
      {alerts.map((a) => (
        <AlertCard key={a.id} alert={a} mounted={mounted} />
      ))}
    </div>
  )

  if (standalone) {
    return (
      <div className="mb-8 overflow-hidden rounded-xl border border-border bg-surface0 p-3">
        {list}
      </div>
    )
  }

  return <div className="border-b border-border px-5 py-4">{list}</div>
}

/* ──── Lightning (DAN-34) ──── */

/** How often the card re-asks the API while mounted. */
const LIGHTNING_POLL_MS = 60_000

const lightningTone: Record<Lightning['status'], Tone> = {
  clear: 'calm',
  caution: 'caution',
  alert: 'alert',
}

/** "4 min ago" — whole minutes, floored; under a minute is "just now". */
function minutesAgo(iso: string, now: Date): string {
  const mins = Math.floor((now.getTime() - new Date(iso).getTime()) / 60_000)
  if (mins < 1) return 'just now'
  return `${mins} min ago`
}

/** "3:42 PM" in the viewer's own time zone — only ever called after mount,
 *  since the server has no idea what zone the viewer is in. */
function localClock(iso: string): string {
  return new Date(iso).toLocaleTimeString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
  })
}

/** "mm:ss" until `iso`, floored at 00:00. */
function countdown(iso: string, now: Date): string {
  const left = Math.max(0, new Date(iso).getTime() - now.getTime())
  const total = Math.floor(left / 1000)
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

/**
 * Satellite lightning status for the sublocation from NOAA GOES-19 GLM.
 * `initial` is what the route loader got (server-rendered); the card then
 * refetches every minute while mounted. Renders nothing for `null` (the
 * sublocation has no coordinates — the API 404s) and a muted "unavailable"
 * card for `'unavailable'` (the feed is stale — the API 503s).
 *
 * Hydration: relative times ("4 min ago") are computed against the API's
 * `updated_at` until the component mounts, so the server and first client
 * render agree; the viewer-local clock time and the live countdown only
 * appear once mounted, since neither is knowable on the server.
 *
 * The wording is deliberate — this is satellite detection, informational
 * only. Never call it ground-based, and never call it a safety system.
 */
export function LightningCard({
  slug,
  initial,
  detail = false,
  refetch,
}: {
  slug: string
  initial: LightningResult
  /** How to ask again; the public catalogue by `slug` when left out. */
  refetch?: () => Promise<LightningResult>
  /** Also show the two strike counts (the conditions page). */
  detail?: boolean
}) {
  const [result, setResult] = useState<LightningResult>(initial)
  const [now, setNow] = useState<Date | null>(null)
  // A navigation to another sublocation hands the card a fresh `initial`.
  useEffect(() => setResult(initial), [initial, slug])
  // Read at call time, so a new function identity never restarts the poll.
  const refetchRef = useRef(refetch)
  refetchRef.current = refetch
  const load = () => (refetchRef.current ?? (() => fetchLightning(slug)))()

  // Poll every minute while mounted; stop once the API says 404. On a
  // member's page (`refetch` given) a hidden tab asks for nothing and asks
  // once when it is shown again; a public page polls as it always has.
  useEffect(() => {
    if (result === null) return
    let cancelled = false
    const stop = startPoll(
      () => {
        void load().then((next) => {
          if (!cancelled) setResult(next)
        })
      },
      LIGHTNING_POLL_MS,
      refetch !== undefined,
    )
    return () => {
      cancelled = true
      stop()
    }
  }, [slug, result === null, refetch !== undefined])

  // Clock: every second while an all-clear countdown is running, every 30s
  // otherwise (the "N min ago" text only changes that often).
  const alerting =
    result !== null &&
    result !== 'unavailable' &&
    result.status === 'alert' &&
    result.all_clear_at !== null
  useEffect(() => {
    const tick = () => setNow(new Date())
    tick()
    const timer = setInterval(tick, alerting ? 1000 : 30_000)
    return () => clearInterval(timer)
  }, [alerting])

  // When the countdown hits zero, ask the API once right away rather than
  // showing 00:00 until the next poll.
  const refetchedFor = useRef<string | null>(null)
  useEffect(() => {
    if (!alerting || now === null) return
    // `alerting` is a const alias of the narrowing checks, so TypeScript
    // knows `result` is a Lightning here; the property needs its own check.
    const allClear = result.all_clear_at
    if (allClear === null) return
    if (now.getTime() < new Date(allClear).getTime()) return
    if (refetchedFor.current === allClear) return
    refetchedFor.current = allClear
    void load().then(setResult)
  }, [alerting, now, result, slug])

  if (result === null) return null

  const footnote = (
    <p className="mt-2 mb-0 font-mono text-[11px] leading-normal text-label">
      Satellite-detected (NOAA GOES). Informational only — not a certified
      safety system.
    </p>
  )

  if (result === 'unavailable') {
    return (
      <div>
        <div className="rounded-md bg-surface1 px-3.5 py-3 text-label shadow-[inset_2px_0_0_var(--color-overlay1)]">
          <div className="flex items-center gap-2">
            <Zap size={14} aria-hidden="true" />
            <span className="font-mono text-[11px] tracking-[0.08em] uppercase">
              Lightning
            </span>
          </div>
          <p className="mt-1.5 mb-0 text-[13px]">Lightning data unavailable</p>
        </div>
        {footnote}
      </div>
    )
  }

  const data = result
  const asOf = now ?? new Date(data.updated_at)
  const tone = lightningTone[data.status]

  let headline = 'No lightning within 30 mi in the last 30 min'
  if (data.status !== 'clear' && data.nearest_mi !== null) {
    const nearest = Math.round(data.nearest_mi)
    const ago = data.last_strike_at
      ? `, ${minutesAgo(data.last_strike_at, asOf)}`
      : ''
    headline = `Lightning ${nearest} mi away${ago}`
    if (data.status === 'alert' && data.all_clear_at && now !== null) {
      headline += ` — all clear at ${localClock(data.all_clear_at)}`
    }
  }

  return (
    <div>
      <div
        className={`rounded-md px-3.5 py-3 ${toneClasses[tone]}`}
        role="status"
        aria-live="polite"
      >
        <div className="flex items-center gap-2">
          <Zap
            size={14}
            aria-hidden="true"
            className={toneLabelClasses[tone]}
          />
          <span
            className={`font-mono text-[11px] tracking-[0.08em] uppercase ${toneLabelClasses[tone]}`}
          >
            Lightning
          </span>
          {alerting && now !== null && data.all_clear_at && (
            <span
              className="ml-auto font-mono text-[13px] font-semibold text-text tabular-nums"
              aria-label="Time until all clear"
            >
              {countdown(data.all_clear_at, now)}
            </span>
          )}
        </div>
        <p className="mt-1.5 mb-0 text-[13px] font-medium text-text">
          {headline}
        </p>
        {detail && (
          <p
            className={`mt-1 mb-0 font-mono text-[11px] tabular-nums ${toneLabelClasses[tone]}`}
          >
            {data.strikes_10mi_30min} within 10 mi · {data.strikes_30mi_30min}{' '}
            within 30 mi, last 30 min
          </p>
        )}
      </div>
      {footnote}
    </div>
  )
}

/**
 * "Right now at {place}": current conditions from Open-Meteo, the local clock,
 * and who hosts the camera. Rendered only when the loader got weather back.
 */
export default function NowPanel({
  weather: w,
  sublocation,
  lightning = null,
  alerts = [],
  member,
}: {
  weather: Weather
  sublocation: NowPanelPlace
  /** Set on a member's page: see `NowPanelMember`. */
  member?: NowPanelMember
  /** The route loader's lightning fetch; `null`/omitted renders no card. */
  lightning?: LightningResult
  /** The route loader's alerts fetch; empty/omitted renders no banner. */
  alerts?: Array<Alert>
}) {
  // A member's page shows the site's conditions only: no public "hosted by"
  // row, no link to the public conditions page, and no third-party map, which
  // would hand a private site's coordinates to another company.
  const host = member ? null : hostRow(sublocation)
  // NowPanel is only ever rendered inside a /locations/$slug/$sublocationSlug
  // route, but it isn't handed the state slug as a prop — reading it off the
  // matched route avoids threading it through every caller.
  const { slug: stateSlug } = useParams({ strict: false })
  const hasCoords = sublocation.lat != null && sublocation.lng != null
  const tiles = statusTiles(w)
  return (
    <aside
      aria-label={`Current conditions at ${sublocation.name}`}
      className="min-w-0 self-start overflow-hidden rounded-xl border border-border bg-surface0"
    >
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 border-b border-border px-5 py-4">
        <span className="font-display text-lg leading-tight font-bold tracking-tight text-text">
          Right now at {sublocation.name}
        </span>
        <LocalClock
          timeZone={w.timezone}
          initial={w.fetched_at}
          className="shrink-0 font-mono text-xs text-label"
        />
      </div>

      <div className="border-b border-border">
        <div className="px-5 pt-5 pb-4">
          <div className="font-display text-6xl leading-none font-extrabold tracking-tight text-accent-fg tabular-nums">
            {r(w.temp_f)}
            <sup className="ml-0.5 align-top text-xl font-semibold">°F</sup>
          </div>
          <div className="mt-2 text-[15px] text-label">
            {w.condition}
            <span className="block text-[13px]">
              Feels like {r(w.feels_f)}° · Humidity {r(w.humidity)}%
            </span>
          </div>
        </div>
        <div className="border-t border-border">
          <StatGrid className="grid-cols-2">
            <Stat value={`${r(w.wind_mph)} mph`} label={`Wind ${w.wind_dir}`} />
            <Stat value={`${r(w.gust_mph)} mph`} label="Gusts" />
            <Stat value={`${r(w.high_f)}°`} label="High" />
            <Stat value={`${r(w.rain_pct)}%`} label="Rain" />
            {w.dew_point_f != null && (
              <Stat value={`${r(w.dew_point_f)}°`} label="Dew point" />
            )}
            {w.pressure_inhg != null && (
              <Stat
                value={`${w.pressure_inhg.toFixed(2)}${w.pressure_trend ? ` ${pressureTrendArrow[w.pressure_trend]}` : ''}`}
                label="Pressure"
              />
            )}
            {w.visibility_mi != null && (
              <Stat
                value={`${w.visibility_mi.toFixed(1)} mi`}
                label="Visibility"
              />
            )}
            {w.cloud_cover_pct != null && (
              <Stat value={`${r(w.cloud_cover_pct)}%`} label="Cloud cover" />
            )}
          </StatGrid>
        </div>
        <div className="flex items-center border-t border-border px-5 py-3 font-mono text-xs text-label">
          <span>↑ {w.sunrise}</span>
          <span className="mx-3 h-px flex-1 bg-border" />
          <span>↓ {w.sunset}</span>
        </div>
      </div>

      <AlertsBanner
        slug={sublocation.slug}
        initial={alerts}
        refetch={member?.refetchAlerts}
      />

      {lightning !== null && (
        <div className="border-b border-border px-5 py-4">
          <LightningCard
            slug={sublocation.slug}
            initial={lightning}
            refetch={member?.refetchLightning}
          />
        </div>
      )}

      {tiles.length > 0 && (
        <div className="border-b border-border px-5 py-4">
          <p className="mono-label mb-2.5 leading-none">Outdoor conditions</p>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-2">
            {tiles.map(({ id, ...tile }) => (
              <StatusTile key={id} {...tile} />
            ))}
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-x-3.5 gap-y-1 font-mono text-[11px] leading-normal text-label">
            <span className="inline-flex items-center">
              <i className="mr-1.5 inline-block h-2 w-2 bg-slate" />
              Calm
            </span>
            <span className="inline-flex items-center">
              <i className="mr-1.5 inline-block h-2 w-2 bg-accent" />
              Caution
            </span>
            <span className="inline-flex items-center">
              <i className="mr-1.5 inline-block h-2 w-2 bg-live" />
              Alert
            </span>
          </div>
          <p className="mt-1.5 mb-0 font-mono text-[11px] leading-normal text-label">
            Estimates from forecast models, not on-site sensors
          </p>
        </div>
      )}

      {!member && hasCoords && stateSlug && (
        <div className="border-b border-border px-5 py-3">
          <Link
            to="/locations/$slug/$sublocationSlug/conditions"
            params={{ slug: stateSlug, sublocationSlug: sublocation.slug }}
            className="inline-flex items-center gap-1 font-mono text-xs font-medium text-accent-ink hover:underline"
          >
            Full conditions <ArrowRight size={12} />
          </Link>
        </div>
      )}

      {w.marine && (
        <div className="border-b border-border">
          <p className="mono-label px-5 pt-4 pb-2.5 leading-none">
            On the water
          </p>
          <div className="border-t border-border">
            <StatGrid className="grid-cols-3">
              <Stat value={`${w.marine.wave_ft.toFixed(1)} ft`} label="Waves" />
              <Stat value={`${r(w.marine.period_s)} s`} label="Period" />
              <Stat value={`${r(w.marine.water_f)}°F`} label="Water" />
            </StatGrid>
          </div>
        </div>
      )}

      {/* Windy's embed takes coordinates, not an address — a regional map,
          so the stored lat/lng is plenty precise. Lazy so it never delays
          the live player. */}
      {!member && sublocation.lat != null && sublocation.lng != null && (
        <iframe
          title={`Weather map around ${sublocation.name}`}
          src={`https://embed.windy.com/embed.html?type=map&location=coordinates&lat=${sublocation.lat}&lon=${sublocation.lng}&zoom=9&overlay=wind&marker=true&metricWind=mph&metricTemp=%C2%B0F&metricRain=in`}
          loading="lazy"
          className="block h-60 w-full border-0 border-b border-border"
        />
      )}

      {host && (
        <div className="flex items-center gap-3 px-5 py-3.5">
          {host.logo && (
            <img
              src={host.logo}
              alt=""
              className="h-11 w-11 shrink-0 rounded-lg bg-white object-contain"
            />
          )}
          <div className="min-w-0">
            <p className="mono-label mb-1 leading-none">Hosted by</p>
            <p className="mb-0 font-semibold text-text">{host.name}</p>
            {sublocation.host_since && (
              <p className="mb-0 text-[13px] text-subtext1">
                On NationCam since {sinceLabel(sublocation.host_since)}
              </p>
            )}
          </div>
          {host.url && (
            <a
              href={host.url}
              target="_blank"
              rel="noopener noreferrer"
              className="ml-auto shrink-0 text-sm font-medium text-accent-ink hover:underline"
            >
              {domain(host.url)} ↗
            </a>
          )}
        </div>
      )}

      {member ? (
        <p className="mb-0 px-5 pt-3 pb-4 font-mono text-[11px] text-label">
          <a
            href="https://open-meteo.com/"
            target="_blank"
            rel="noopener noreferrer"
            className="hover:text-accent-ink"
          >
            Weather data by Open-Meteo.com
          </a>
        </p>
      ) : (
        <p className="mb-0 px-5 pb-4 font-mono text-[11px] text-label">
          Weather via{' '}
          <a
            href="https://open-meteo.com/"
            target="_blank"
            rel="noopener noreferrer"
            className="hover:text-accent-ink"
          >
            Open-Meteo
          </a>
        </p>
      )}
    </aside>
  )
}
