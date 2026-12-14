import type {
  LightningStrike,
  MyAccount,
  RuleSeverity,
  WeatherDay,
  WeatherDayFlag,
  WeatherDayRules,
  WeatherDaySource,
  WeatherDays,
} from '@/lib/types'

/**
 * The site page's logic (DAN-577 step 4), kept out of the components so it
 * is tested without a browser: times in the site's own zone, the lightning
 * range plot's geometry, how a weather day and its coverage read, and the
 * rules form, which checks the same ranges the API does.
 *
 * Two rules every function here keeps:
 * - Unknown is never shown as zero or "none". A missing figure is a dash
 *   with the reason nearby; an `unknown` day says why.
 * - A time is always written in the site's zone, and says which.
 */

/* ──── Time in the site's zone ──── */

/** A zone this browser can format in, else UTC (a zone name the API sent
 *  that the browser does not know must not throw). */
export function usableZone(timeZone: string): string {
  try {
    new Intl.DateTimeFormat('en-US', { timeZone }).format(new Date(0))
    return timeZone
  } catch {
    return 'UTC'
  }
}

/** The zone's short name at a moment: "CST", "CDT", "UTC", or an offset
 *  like "GMT-5" where the browser has no abbreviation. */
export function zoneAbbrev(timeZone: string, at: Date = new Date()): string {
  const zone = usableZone(timeZone)
  const part = new Intl.DateTimeFormat('en-US', {
    timeZone: zone,
    timeZoneName: 'short',
  })
    .formatToParts(at)
    .find((p) => p.type === 'timeZoneName')
  return part?.value ?? zone
}

/** "Times in America/Chicago (CST)" — the label every time on the page
 *  sits under. */
export function zoneCaption(
  timeZone: string,
  known: boolean,
  at: Date = new Date(),
): string {
  if (!known)
    return "Times in UTC: this location's own timezone is not known yet"
  const zone = usableZone(timeZone)
  return `Times in ${zone} (${zoneAbbrev(zone, at)})`
}

/** "Dec 14, 2:05 PM CST" in the site's zone; the input as given when it
 *  is not a time. */
export function formatAt(iso: string, timeZone: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const zone = usableZone(timeZone)
  const text = d.toLocaleString('en-US', {
    timeZone: zone,
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
  return `${text} ${zoneAbbrev(zone, d)}`
}

/** "2:05 PM" in the site's zone. */
export function clockAt(iso: string, timeZone: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString('en-US', {
    timeZone: usableZone(timeZone),
    hour: 'numeric',
    minute: '2-digit',
  })
}

/** "2026-12-14" → "Mon, Dec 14". A local day is a calendar date: formatted
 *  in UTC so it never shifts. */
export function dayLabel(day: string): string {
  const d = new Date(`${day}T00:00:00Z`)
  if (Number.isNaN(d.getTime())) return day
  return d.toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  })
}

/** The day `days - 1` before a `YYYY-MM-DD` day: the first of a span of
 *  `days` ending on it. */
export function spanStart(lastDay: string, days: number): string {
  const d = new Date(`${lastDay}T00:00:00Z`)
  if (Number.isNaN(d.getTime())) return lastDay
  d.setUTCDate(d.getUTCDate() - (days - 1))
  return d.toISOString().slice(0, 10)
}

/** Today's date in a zone, `YYYY-MM-DD`. */
export function todayIn(timeZone: string, now: Date = new Date()): string {
  // en-CA formats as YYYY-MM-DD.
  return now.toLocaleDateString('en-CA', { timeZone: usableZone(timeZone) })
}

/* ──── The lightning range plot ──── */

/** The two rings the API's lightning policy uses. */
export const RING_MILES = [10, 30] as const
/** The plot's edge, in miles: the strikes list covers 30 miles. */
export const PLOT_MILES = 30

/**
 * Where a strike sits on the range plot, relative to the centre, in the
 * plot's own units (`radius` = PLOT_MILES). Bearing is degrees clockwise
 * from north, so north is up and east is right. Null for a strike beyond
 * the plot or with figures that are not numbers.
 */
export function strikePoint(
  strike: Pick<LightningStrike, 'distance_mi' | 'bearing_deg'>,
  radius: number,
  maxMiles: number = PLOT_MILES,
): { x: number; y: number } | null {
  const { distance_mi: d, bearing_deg: b } = strike
  if (!Number.isFinite(d) || !Number.isFinite(b) || d < 0 || d > maxMiles)
    return null
  const r = (d / maxMiles) * radius
  const rad = (b * Math.PI) / 180
  // `+ 0` turns -0 into 0.
  return {
    x: Math.round(r * Math.sin(rad) * 100) / 100 + 0,
    y: Math.round(-r * Math.cos(rad) * 100) / 100 + 0,
  }
}

/** How strongly to draw a strike: 1 when fresh, fading to 0.3 at an hour. */
export function strikeOpacity(at: string, now: Date): number {
  const t = new Date(at).getTime()
  if (Number.isNaN(t)) return 0.3
  const minutes = Math.max(0, (now.getTime() - t) / 60_000)
  return Math.round(Math.max(0.3, 1 - (minutes / 60) * 0.7) * 100) / 100
}

/** Which ring a strike is inside: 10, 30, or null beyond. */
export function strikeRing(distanceMi: number): 10 | 30 | null {
  if (distanceMi <= 10) return 10
  if (distanceMi <= 30) return 30
  return null
}

/** "N" "NE" ... for a bearing. */
export function compassPoint(bearing: number): string {
  const points = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW']
  const i = Math.round((((bearing % 360) + 360) % 360) / 45) % 8
  return points[i]
}

/* ──── A weather day ──── */

export function flagLabel(flag: WeatherDayFlag): string {
  if (flag === 'weather_day') return 'Weather day'
  if (flag === 'none') return 'Not a weather day'
  return 'Unknown'
}

export type FlagTone = 'alert' | 'calm' | 'muted'

export function flagTone(flag: WeatherDayFlag): FlagTone {
  if (flag === 'weather_day') return 'alert'
  if (flag === 'none') return 'calm'
  return 'muted'
}

/** "92 of 96 samples (96%)". A source with nothing expected (a span of
 *  no length) says so rather than dividing by zero. */
export function coverageText(samples: number, expected: number): string {
  if (expected <= 0) return 'no samples expected'
  const pct = Math.round(Math.min(1, samples / expected) * 100)
  return `${samples} of ${expected} samples (${pct}%)`
}

/** "21 of 24 hours (88%)" for a station's rain, "90 of 96 steps (94%)" for
 *  a model's: rain is judged on its own coverage. */
export function rainCoverageText(
  s: Pick<WeatherDaySource, 'kind' | 'rain_samples' | 'rain_expected'>,
): string {
  if (s.rain_expected <= 0) return 'no rain figures expected'
  const unit = s.kind === 'observed' ? 'hours' : 'steps'
  const pct = Math.round(Math.min(1, s.rain_samples / s.rain_expected) * 100)
  return `${s.rain_samples} of ${s.rain_expected} ${unit} (${pct}%)`
}

/** Below the API's threshold the figures cannot say a day was dry. */
export function coverageLow(
  samples: number,
  expected: number,
  threshold: number,
): boolean {
  return expected <= 0 || samples / expected < threshold
}

/** The source whose figures a row shows: the best-ranked source with
 *  enough of its samples, or null when none has (every source is still
 *  judged on its own, and listed under Coverage). */
export function primarySource(day: WeatherDay): WeatherDaySource | null {
  if (!day.primary_source) return null
  return day.sources.find((s) => s.source === day.primary_source) ?? null
}

/** What a source id is, in words: a model is never "measured", and one
 *  fetched after the fact says so first: "Filled in later from NWS station
 *  KMSY". */
export function sourceLabel(source: string): string {
  const s = source.startsWith('backfill:')
    ? source.slice('backfill:'.length)
    : source
  let label = s
  if (s === 'open-meteo') label = 'Weather model (Open-Meteo)'
  else if (s.startsWith('open-meteo-era5')) label = 'Reanalysis (Open-Meteo)'
  else if (s.startsWith('nws:')) label = `NWS station ${s.slice(4)}`
  else if (s.startsWith('station:')) label = 'Station on site'
  else if (s === 'goes-glm') label = 'Satellite lightning'
  return source.startsWith('backfill:')
    ? `Filled in later from ${label}`
    : label
}

/** True when any figure on screen came from Open-Meteo, which must be
 *  credited. */
export function usesOpenMeteo(days: Array<WeatherDay>): boolean {
  return days.some((d) =>
    d.sources.some((s) => s.source.includes('open-meteo') && s.samples > 0),
  )
}

/** A figure with its unit, or a dash for unknown (never 0). */
export function figure(
  v: number | null,
  unit: string,
  digits: number = 0,
): string {
  if (v === null || !Number.isFinite(v)) return '—'
  return `${v.toFixed(digits)}${unit}`
}

/* ──── Rules ──── */

export const SEVERITIES: Array<RuleSeverity> = [
  'Minor',
  'Moderate',
  'Severe',
  'Extreme',
]

/** The rules, one line each, in the words the page shows. */
export function rulesLines(r: WeatherDayRules): Array<string> {
  const out: Array<string> = []
  if (r.rain_in !== undefined)
    out.push(`Rain ${r.rain_in.toFixed(2)} in or more`)
  if (r.gust_mph !== undefined) out.push(`Gust ${r.gust_mph} mph or more`)
  if (r.min_temp_f !== undefined) out.push(`Low ${r.min_temp_f}°F or lower`)
  if (r.max_temp_f !== undefined) out.push(`High ${r.max_temp_f}°F or higher`)
  if (r.lightning_alert_minutes !== undefined)
    out.push(
      `Lightning within 10 mi for ${r.lightning_alert_minutes} min or more`,
    )
  if (r.nws_severity) out.push(`NWS alert ${r.nws_severity} or worse`)
  out.push(
    r.hours
      ? `Judged ${r.hours.from}–${r.hours.to} site time`
      : 'Judged over the whole day',
  )
  return out
}

/** The rules dialog's fields, as typed: '' is a rule that is off. */
export interface RulesForm {
  rain_in: string
  gust_mph: string
  min_temp_f: string
  max_temp_f: string
  lightning_alert_minutes: string
  nws_severity: '' | RuleSeverity
  hours_from: string
  hours_to: string
}

export function formFromRules(r: WeatherDayRules): RulesForm {
  const s = (v: number | undefined) => (v === undefined ? '' : String(v))
  return {
    rain_in: s(r.rain_in),
    gust_mph: s(r.gust_mph),
    min_temp_f: s(r.min_temp_f),
    max_temp_f: s(r.max_temp_f),
    lightning_alert_minutes: s(r.lightning_alert_minutes),
    nws_severity: r.nws_severity ?? '',
    hours_from: r.hours?.from ?? '',
    hours_to: r.hours?.to ?? '',
  }
}

export type RulesCheck =
  | { ok: true; rules: WeatherDayRules }
  | { ok: false; field: keyof RulesForm | 'rules'; message: string }

const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/

function clockMinutes(v: string): number {
  if (v === '24:00') return 24 * 60
  const [h, m] = v.split(':').map(Number)
  return h * 60 + m
}

/**
 * The form as rules, checked against the ranges the API enforces (it checks
 * them again; this only spares a round trip and names the field).
 */
export function rulesFromForm(f: RulesForm): RulesCheck {
  const rules: WeatherDayRules = {}
  const num = (
    field: keyof RulesForm,
    lo: number,
    hi: number,
    what: string,
    integer = false,
  ): number | undefined | { field: keyof RulesForm; message: string } => {
    const raw = String(f[field]).trim()
    if (raw === '') return undefined
    const v = Number(raw)
    if (
      !Number.isFinite(v) ||
      v < lo ||
      v > hi ||
      (integer && !Number.isInteger(v))
    )
      return { field, message: `${what} must be from ${lo} to ${hi}` }
    return v
  }
  const checks: Array<
    [keyof RulesForm, number, number, string, boolean, (v: number) => void]
  > = [
    ['rain_in', 0.01, 20, 'Rain (in)', false, (v) => (rules.rain_in = v)],
    ['gust_mph', 5, 200, 'Gust (mph)', false, (v) => (rules.gust_mph = v)],
    ['min_temp_f', -80, 130, 'Low (°F)', false, (v) => (rules.min_temp_f = v)],
    ['max_temp_f', -80, 150, 'High (°F)', false, (v) => (rules.max_temp_f = v)],
    [
      'lightning_alert_minutes',
      1,
      1440,
      'Lightning minutes',
      true,
      (v) => (rules.lightning_alert_minutes = v),
    ],
  ]
  for (const [field, lo, hi, what, integer, set] of checks) {
    const v = num(field, lo, hi, what, integer)
    if (typeof v === 'object') return { ok: false, ...v }
    if (v !== undefined) set(v)
  }
  if (
    rules.min_temp_f !== undefined &&
    rules.max_temp_f !== undefined &&
    rules.min_temp_f >= rules.max_temp_f
  )
    return { ok: false, field: 'min_temp_f', message: 'Low must be below High' }
  if (f.nws_severity) rules.nws_severity = f.nws_severity

  const from = f.hours_from.trim()
  const to = f.hours_to.trim()
  if (from || to) {
    if (!CLOCK.test(from))
      return { ok: false, field: 'hours_from', message: 'Start must be HH:MM' }
    if (!CLOCK.test(to) && to !== '24:00')
      return {
        ok: false,
        field: 'hours_to',
        message: 'End must be HH:MM, or 24:00',
      }
    if (clockMinutes(to) <= clockMinutes(from))
      return {
        ok: false,
        field: 'hours_to',
        message: 'End must be after start',
      }
    rules.hours = { from, to }
  }
  const { hours: _hours, ...weather } = rules
  if (Object.keys(weather).length === 0)
    return {
      ok: false,
      field: 'rules',
      message: 'Set at least one rule, or go back to the defaults',
    }
  return { ok: true, rules }
}

/* ──── Whose rules ──── */

/**
 * Whose rules judged a page of weather days, and whether this caller may
 * change them. The API judges by the caller's own account that gives them
 * access (`rules_account_id`), never by another account's rules, so the
 * page edits that account only: its admins may, and NationCam staff.
 */
export function rulesOwner(
  days: Pick<WeatherDays, 'rules_account_id' | 'rules_default'>,
  accounts: Array<Pick<MyAccount, 'account_id' | 'name' | 'personal' | 'role'>>,
  isStaff: boolean,
): { heading: string; editAccountId: number | null } {
  const id = days.rules_account_id
  if (id === null) return { heading: 'Default rules', editAccountId: null }
  const mine = accounts.find((a) => a.account_id === id)
  const who = mine
    ? mine.personal
      ? 'Your account'
      : `${mine.name}`
    : `Account ${id}`
  const heading = days.rules_default
    ? `Default rules (${who} has none of its own)`
    : mine
      ? mine.personal
        ? "Your account's rules"
        : `${who}'s rules`
      : `${who}'s rules`
  const canEdit = mine?.role === 'admin' || isStaff
  return { heading, editAccountId: canEdit ? id : null }
}
