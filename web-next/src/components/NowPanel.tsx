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
import { daylightProgress, windDirectionDegrees } from '@/lib/solar'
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
function useLocalClock(initial: string, timeZone: string) {
  const [text, setText] = useState(() => clockText(new Date(initial), timeZone))
  useEffect(() => {
    const tick = () => setText(clockText(new Date(), timeZone))
    tick()
    const timer = setInterval(tick, 30_000)
    return () => clearInterval(timer)
  }, [timeZone])
  return text
}

export function LocalClock({
  timeZone,
  initial,
  className = '',
}: {
  timeZone: string
  initial: string
  className?: string
}) {
  const text = useLocalClock(initial, timeZone)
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

/** What the panel needs of a place. A public page hands it the whole
 *  `Sublocation`; a member's page (DAN-588) has only a name and an id. */
export type NowPanelPlace = Pick<Sublocation, 'name' | 'slug'> &
  Partial<Pick<Sublocation, 'lat' | 'lng'>>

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

/**
 * One ruled cell of a stats grid — wrap the cells in a `StatGrid`. A row by
 * default (label left, value right), so eight readings take four short lines;
 * `stacked` puts the value over its label for a narrow three-column grid.
 */
function Stat({
  value,
  label,
  stacked = false,
}: {
  value: string
  label: string
  stacked?: boolean
}) {
  return (
    <div
      className={`rule-cell flex min-w-0 flex-wrap px-4 py-2 ${
        stacked
          ? 'flex-col-reverse gap-0.5'
          : 'items-baseline justify-between gap-x-2 gap-y-0.5'
      }`}
    >
      <span className="text-xs leading-snug text-subtext1">{label}</span>
      <b className="font-mono text-sm leading-snug font-medium whitespace-nowrap text-text">
        {value}
      </b>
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

function WindDial({ weather: w }: { weather: Weather }) {
  const bearing =
    windDirectionDegrees(String(w.wind_dir_deg)) ??
    windDirectionDegrees(w.wind_dir)
  return (
    <div className="flex items-center gap-4 border-t border-border px-4 py-2">
      <svg
        width="56"
        height="56"
        viewBox="0 0 56 56"
        aria-hidden="true"
        className="shrink-0 text-subtext1"
      >
        <g fill="none" stroke="currentColor">
          <circle cx="28" cy="28" r="19" opacity=".45" />
          <circle cx="28" cy="28" r="12" opacity=".2" />
          {Array.from({ length: 32 }, (_, i) => (
            <path
              key={i}
              transform={`rotate(${i * 11.25} 28 28)`}
              d={
                i % 8 === 0 ? 'M28 9v5' : i % 4 === 0 ? 'M28 9v3' : 'M28 9v1.5'
              }
              opacity={i % 4 ? 0.5 : 1}
            />
          ))}
        </g>
        <g
          fill="currentColor"
          className="font-mono font-bold"
          fontSize="9"
          textAnchor="middle"
        >
          <text x="28" y="7">
            N
          </text>
          <text x="52" y="31">
            E
          </text>
          <text x="28" y="56">
            S
          </text>
          <text x="4" y="31">
            W
          </text>
        </g>
        {bearing != null && (
          <g transform={`rotate(${bearing} 28 28)`}>
            <path d="M28 42L23 28H33Z" fill="currentColor" opacity=".6" />
            <path d="M28 12L34 30L28 27L22 30Z" fill="var(--color-accent)" />
            <circle
              cx="28"
              cy="28"
              r="2"
              className="fill-surface0 stroke-text"
            />
          </g>
        )}
      </svg>
      <div className="min-w-0 flex-1">
        <div className="text-xs text-subtext1">Wind {w.wind_dir}</div>
        <b className="font-mono text-body font-semibold text-text tabular-nums">
          {r(w.wind_mph)} mph
        </b>
      </div>
      <div className="min-w-0 flex-1 border-l border-border pl-3">
        <div className="text-xs text-subtext1">Gusts</div>
        <b className="font-mono text-body font-semibold text-text tabular-nums">
          {r(w.gust_mph)} mph
        </b>
      </div>
    </div>
  )
}

function SolarArc({
  rise,
  set,
  clock,
}: {
  rise: string
  set: string
  clock: string
}) {
  // The header clock includes the zone abbreviation. All three times
  // must be compared on the camera's local clock, never the viewer's.
  const progress = daylightProgress(
    rise,
    set,
    clock.replace(/(AM|PM).*$/, '$1'),
  )
  const angle = (progress?.pct ?? 0) * Math.PI
  const x = 48 - 40 * Math.cos(angle),
    y = 48 - 40 * Math.sin(angle)
  return (
    <div className="flex items-end justify-between gap-2 border-y border-border px-4 py-3 font-mono text-xs text-subtext1 tabular-nums">
      <div>
        SUNRISE
        <span className="mt-1 block font-semibold whitespace-nowrap text-text">
          {rise}
        </span>
      </div>
      <svg
        viewBox="0 0 96 56"
        width="96"
        height="56"
        className="min-w-0"
        aria-hidden="true"
      >
        <path d="M0 48H96M48 45v6" className="stroke-subtext0" />
        <path
          d="M8 48A40 40 0 0 1 88 48"
          fill="none"
          className="stroke-subtext0"
          strokeDasharray="2 3"
        />
        {progress && (
          <>
            <path
              d="M8 48A40 40 0 0 1 88 48"
              fill="none"
              stroke="var(--color-accent)"
              strokeWidth="2"
              pathLength="1"
              strokeDasharray={`${progress.pct} 1`}
            />
            <circle
              cx={x}
              cy={y}
              r="5"
              className={
                progress.isDay
                  ? 'fill-accent stroke-surface0'
                  : 'fill-surface0 stroke-subtext1'
              }
              strokeWidth="2"
            />
          </>
        )}
      </svg>
      <div className="text-right">
        SUNSET
        <span className="mt-1 block font-semibold whitespace-nowrap text-text">
          {set}
        </span>
      </div>
    </div>
  )
}

/* ──── Outdoor-activity stats (DAN-32) ──── */

/**
 * Color-coding tone for a status tile: neutral grey when calm, the accent for
 * caution and live red for an alert, all theme tokens, so the tiles stay
 * correct in both themes and nothing on the page is a third colour. Written as full literal class strings (not
 * built from a template) so Tailwind's scanner can see them.
 */
type Tone = 'calm' | 'caution' | 'alert'

const toneClasses: Record<Tone, string> = {
  calm: 'bg-surface1 shadow-[inset_2px_0_0_var(--color-overlay2)]',
  caution: 'bg-accent-glow shadow-[inset_2px_0_0_var(--color-accent)]',
  alert: 'bg-live-glow shadow-[inset_2px_0_0_var(--color-live)]',
}

/** Caption colour on a toned surface: muted when calm, full ink otherwise. */
const toneLabelClasses: Record<Tone, string> = {
  calm: 'text-subtext1',
  caution: 'text-text',
  alert: 'text-text',
}

const gauge = {
  calm: { segments: 2, color: 'bg-overlay2' },
  caution: { segments: 4, color: 'bg-accent' },
  alert: { segments: 6, color: 'bg-live' },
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
    <div
      className={`flex min-w-0 flex-col rounded-[2px] px-3 py-2 ${toneClasses[tone]}`}
    >
      <b className="block text-sm leading-tight font-semibold tabular-nums">
        {value}
      </b>
      <span
        className={`mt-0.5 mb-2 block text-xs leading-snug break-words ${toneLabelClasses[tone]}`}
      >
        {label}
      </span>
      <span className="sr-only">{tone}</span>
      <div
        aria-hidden="true"
        className="mt-auto grid h-[2px] grid-cols-6 gap-0.5"
      >
        {Array.from({ length: 6 }, (_, i) => (
          <i
            key={i}
            className={
              i < gauge[tone].segments ? gauge[tone].color : 'bg-border-strong'
            }
          />
        ))}
      </div>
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
      className={`rounded-[2px] px-3.5 py-3 text-text ${alertToneClasses[alertTone(alert.event)]}`}
      role="status"
    >
      <div className="flex items-center gap-2">
        <AlertTriangle size={14} aria-hidden="true" className="shrink-0" />
        <span className="text-sm leading-tight font-semibold text-text">
          {alert.event}
        </span>
        {alert.ends && (
          <span className="num ml-auto shrink-0 text-xs text-text">
            until {alertUntilText(alert.ends, mounted)}
          </span>
        )}
      </div>
      <p className="mt-1 mb-0 text-sm leading-snug text-text">
        {alert.headline}
      </p>
      {hasDetails && (
        <>
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            aria-expanded={open}
            className="mt-1.5 text-xs font-semibold text-accent-ink underline-offset-4 hover:underline"
          >
            {open ? 'Hide details' : 'Details'}
          </button>
          {open && (
            <div className="mt-1.5 flex flex-col gap-1.5 text-xs [&_p]:text-xs [&_p]:leading-normal [&_p]:text-text">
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
      <div className="mb-4 overflow-hidden rounded-[2px] border border-border bg-surface0 p-3">
        {list}
      </div>
    )
  }

  return <div className="border-b border-border px-4 py-3">{list}</div>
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
    <p className="mt-2 mb-0 text-xs leading-normal text-subtext1">
      Satellite-detected (NOAA GOES). Informational only — not a certified
      safety system.
    </p>
  )

  if (result === 'unavailable') {
    return (
      <div>
        <div className="rounded-[2px] bg-surface1 px-3.5 py-3 text-subtext1 shadow-[inset_2px_0_0_var(--color-overlay1)]">
          <div className="flex items-center gap-2">
            <Zap size={14} aria-hidden="true" />
            <span className="text-xs leading-none font-semibold">
              Lightning
            </span>
          </div>
          <p className="mt-1.5 mb-0 text-sm leading-snug text-subtext1">
            Lightning data unavailable
          </p>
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
        className={`rounded-[2px] px-3.5 py-3 ${toneClasses[tone]}`}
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
            className={`text-xs leading-none font-semibold ${toneLabelClasses[tone]}`}
          >
            Lightning
          </span>
          {alerting && now !== null && data.all_clear_at && (
            <span
              className="num ml-auto text-sm leading-none font-semibold text-text"
              aria-label="Time until all clear"
            >
              {countdown(data.all_clear_at, now)}
            </span>
          )}
        </div>
        <p className="mt-1.5 mb-0 text-sm leading-snug font-medium text-text">
          {headline}
        </p>
        {detail && (
          <p
            className={`num mt-1 mb-0 text-xs leading-snug ${toneLabelClasses[tone]}`}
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
 * "Right now": current conditions from Open-Meteo beside the player, tight
 * enough for a 340px rail. Top to bottom, most urgent first: the local clock,
 * active NWS alerts, the temperature and sky, the readings, satellite
 * lightning, the outdoor estimates, then the water when the place has any.
 * Rendered only when the loader got weather back. The wind map and the
 * hosted-by row that used to sit here are on the conditions page and in the
 * player's action bar.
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
  // NowPanel is only ever rendered inside a /locations/$slug/$sublocationSlug
  // route, but it isn't handed the state slug as a prop — reading it off the
  // matched route avoids threading it through every caller.
  const { slug: stateSlug } = useParams({ strict: false })
  const hasCoords = sublocation.lat != null && sublocation.lng != null
  const clock = useLocalClock(w.fetched_at, w.timezone)
  const tiles = statusTiles(w)
  return (
    <aside
      aria-label={`Current conditions at ${sublocation.name}`}
      className="w-full min-w-0 self-start overflow-hidden rounded-[2px] border border-border bg-surface0"
    >
      <div className="flex items-baseline justify-between gap-3 border-b border-border px-4 py-3">
        {/* A member's page names the site; a public page already has, in its
            title. */}
        <span className="min-w-0 text-body leading-tight font-semibold tracking-tight text-text">
          {member ? `Right now at ${sublocation.name}` : 'Right now'}
        </span>
        <span className="shrink-0 font-mono text-xs text-subtext1 tabular-nums">
          {clock}
        </span>
      </div>

      <AlertsBanner
        slug={sublocation.slug}
        initial={alerts}
        refetch={member?.refetchAlerts}
      />

      <div className="flex items-end gap-4 px-4 pt-4 pb-3">
        <div className="text-5xl leading-none font-semibold tracking-tight tabular-nums text-text">
          {r(w.temp_f)}
          <sup className="ml-0.5 align-top text-lg font-medium text-subtext1">
            °F
          </sup>
        </div>
        <div className="min-w-0 pb-0.5 text-sm leading-snug">
          <span className="block font-medium text-text">{w.condition}</span>
          <span className="block text-subtext1 tabular-nums">
            Feels like {r(w.feels_f)}° · Humidity {r(w.humidity)}%
          </span>
        </div>
      </div>
      <WindDial weather={w} />
      <div className="border-t border-border">
        <StatGrid className="grid-cols-2">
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
      <SolarArc rise={w.sunrise} set={w.sunset} clock={clock} />

      {lightning !== null && (
        <div className="border-b border-border px-4 py-3">
          <LightningCard
            slug={sublocation.slug}
            initial={lightning}
            refetch={member?.refetchLightning}
          />
        </div>
      )}

      {tiles.length > 0 && (
        <div className="border-b border-border px-4 py-3">
          <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
            <p className="mb-0 text-sm leading-tight font-semibold text-text">
              Outdoors
            </p>
            <div className="flex items-center gap-3 text-xs leading-none text-subtext1">
              <span className="inline-flex items-center">
                <i className="mr-1.5 inline-block h-2 w-2 bg-overlay2" />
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
          </div>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-2">
            {tiles.map(({ id, ...tile }) => (
              <StatusTile key={id} {...tile} />
            ))}
          </div>
          <p className="mt-2 mb-0 text-xs leading-normal text-subtext1">
            Estimates from forecast models, not on-site sensors
          </p>
        </div>
      )}

      {w.marine && (
        <div className="border-b border-border">
          <p className="mb-0 px-4 pt-3 pb-2 text-sm leading-tight font-semibold text-text">
            On the water
          </p>
          <div className="border-t border-border">
            <StatGrid className="grid-cols-3">
              <Stat
                stacked
                value={`${w.marine.wave_ft.toFixed(1)} ft`}
                label="Waves"
              />
              <Stat
                stacked
                value={`${r(w.marine.period_s)} s`}
                label="Period"
              />
              <Stat stacked value={`${r(w.marine.water_f)}°F`} label="Water" />
            </StatGrid>
          </div>
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-3 text-xs text-subtext1">
        {!member && hasCoords && stateSlug && (
          <Link
            to="/locations/$slug/$sublocationSlug/conditions"
            params={{ slug: stateSlug, sublocationSlug: sublocation.slug }}
            className="inline-flex min-h-6 items-center gap-1 text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
          >
            Forecast, tides and wind map
            <ArrowRight size={14} aria-hidden="true" />
          </Link>
        )}
        <a
          href="https://open-meteo.com/"
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex min-h-6 items-center hover:text-accent-ink"
        >
          {member ? 'Weather data by Open-Meteo.com' : 'Weather via Open-Meteo'}
        </a>
      </div>
    </aside>
  )
}
