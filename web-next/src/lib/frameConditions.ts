import type { Frame, FrameReading } from '@/lib/types'

/**
 * The conditions line under a still in the member's photo viewer (DAN-577
 * step 3), worked out from the `conditions` the frame list gives each frame.
 * Pure, so the wording is tested without a browser.
 *
 * The rules that matter:
 * - Every reading says what it is and when it is for. A model value is never
 *   called a measurement; a station reading says how far away the station is.
 *   The reading's own time is shown, never the photo's.
 * - What was not recorded is said to be not recorded, never shown as a dash
 *   or a zero. A source that did not answer is "unavailable", never a value.
 * - A reading filled in later says so.
 */

/** The clock the archive names its stills by; reading times are shown on the
 *  same one so they sit beside the still's own time. */
export const ARCHIVE_TIME_ZONE = 'America/Chicago'

export const NOT_RECORDED_YET = 'Weather was not being recorded yet'
export const SERVICE_UNAVAILABLE = 'Weather service unavailable at this time'
export const LIGHTNING_FOOTNOTE =
  'Lightning: Satellite-detected (NOAA GOES). Informational only — not a certified safety system.'
export const OPEN_METEO_CREDIT = 'Weather data by Open-Meteo.com'

/** The API's `conditions_note` for a time before recording began. */
const NOTE_NOT_YET = 'weather was not being recorded yet'

export interface FrameConditionsLine {
  /** The values, in reading order: temperature, wind, rain, the condition in
   *  words, lightning, alerts. Empty when there is nothing recorded to show. */
  parts: Array<string>
  /** What the values are and when they are for. null with no reading. */
  source: string | null
  /** Said in place of, or beside, the values: not recorded, unavailable. */
  note: string | null
  /** The alerts in force, for a tooltip. */
  alertNames: Array<string>
  /** Lightning is shown, so its footnote must be too. */
  lightningFootnote: boolean
  /** An Open-Meteo reading is shown, so it must be credited. */
  openMeteoCredit: boolean
}

/** "2026-07-01T19:00:00Z" → "2:00 PM CDT" on the archive's clock. The zone
 *  is always said: the hour the clocks go back has every time twice, and a
 *  site's own day may be in another zone. */
export function readingTime(
  iso: string,
  timeZone: string = ARCHIVE_TIME_ZONE,
): string {
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  return new Intl.DateTimeFormat('en-US', {
    hour: 'numeric',
    minute: '2-digit',
    hour12: true,
    timeZone,
    timeZoneName: 'short',
  }).format(at)
}

function isOpenMeteo(source: string): boolean {
  return source === 'open-meteo' || source.endsWith(':open-meteo')
}

/** The source of a reading, without a `backfill:` prefix. */
function plainSource(source: string): string {
  return source.startsWith('backfill:')
    ? source.slice('backfill:'.length)
    : source
}

function sourceName(source: string): string {
  const s = plainSource(source)
  if (s.startsWith('open-meteo')) return 'Open-Meteo'
  if (s.startsWith('nws:')) return s.slice('nws:'.length)
  if (s.startsWith('station:')) return 'the site station'
  return s
}

/**
 * What a reading is and when it is for: "Model reading for 2:00 PM CDT ·
 * Open-Meteo", "Measured at KMSY, 6 mi away, 1:53 PM CDT", "Measured on
 * site, 1:53 PM CDT". One filled in later says that first.
 */
export function readingSourceLine(
  r: FrameReading,
  timeZone: string = ARCHIVE_TIME_ZONE,
): string {
  const time = readingTime(r.observed_at, timeZone)
  const s = plainSource(r.source)
  let line: string
  if (s.startsWith('nws:')) {
    const station = s.slice('nws:'.length)
    line =
      r.distance_mi === null
        ? `Measured at ${station}, ${time}`
        : `Measured at ${station}, ${Math.round(r.distance_mi)} mi away, ${time}`
  } else if (s.startsWith('station:')) {
    line = `Measured on site, ${time}`
  } else if (r.kind === 'observed') {
    line = `Measured, ${time} · ${sourceName(r.source)}`
  } else {
    line = `Model reading for ${time} · ${sourceName(r.source)}`
  }
  return r.backfilled
    ? `Filled in later from ${sourceName(r.source)} · ${line}`
    : line
}

function trimmed(n: number, digits: number): string {
  return String(Number(n.toFixed(digits)))
}

/** The values of one reading, in words. */
function readingParts(r: FrameReading): Array<string> {
  const parts: Array<string> = []
  if (r.temp_f !== null) parts.push(`${Math.round(r.temp_f)}°F`)
  if (r.wind_mph !== null) {
    const wind = `Wind ${Math.round(r.wind_mph)} mph`
    parts.push(
      r.gust_mph !== null && Math.round(r.gust_mph) > Math.round(r.wind_mph)
        ? `${wind}, gusts ${Math.round(r.gust_mph)}`
        : wind,
    )
  }
  // A source that reports no precipitation (many stations) says nothing
  // about rain; only a stated zero is "No rain".
  if (r.precip_rate_in_hr !== null && r.precip_rate_in_hr > 0) {
    parts.push(`Rain ${trimmed(r.precip_rate_in_hr, 2)} in/hr`)
  } else if (r.precip_in !== null && r.precip_in > 0) {
    parts.push(`Rain ${trimmed(r.precip_in, 2)} in`)
  } else if (r.precip_in !== null) {
    parts.push('No rain')
  }
  if (r.condition) parts.push(r.condition)
  return parts
}

const LIGHTNING_WORDS = {
  clear: 'No lightning detected within 30 mi',
  caution: 'Lightning detected within 30 mi',
  alert: 'Lightning detected within 10 mi',
} as const

/** The lightning status in words, with when it was worked out: "No
 *  lightning detected within 30 mi as of 2:00 PM CST". Without a time it
 *  would read as a statement about the photo's own moment. */
export function lightningLine(
  l: { status: keyof typeof LIGHTNING_WORDS; observed_at: string },
  timeZone: string = ARCHIVE_TIME_ZONE,
): string {
  const when = readingTime(l.observed_at, timeZone)
  return when
    ? `${LIGHTNING_WORDS[l.status]} as of ${when}`
    : LIGHTNING_WORDS[l.status]
}

/** A note from the API, as a sentence. */
function sentence(note: string): string {
  return note.charAt(0).toUpperCase() + note.slice(1)
}

/**
 * The line for one frame, or null when the frame carries no conditions at
 * all (a public frame list, or an API that does not send them): nothing is
 * drawn then.
 */
export function frameConditionsLine(
  frame: Pick<Frame, 'conditions' | 'conditions_note'>,
  timeZone: string = ARCHIVE_TIME_ZONE,
): FrameConditionsLine | null {
  if (frame.conditions === undefined) return null
  const none: FrameConditionsLine = {
    parts: [],
    source: null,
    note: null,
    alertNames: [],
    lightningFootnote: false,
    openMeteoCredit: false,
  }
  const c = frame.conditions
  if (c === null) {
    const note = frame.conditions_note ?? ''
    return {
      ...none,
      note:
        note === '' || note === NOTE_NOT_YET
          ? NOT_RECORDED_YET
          : sentence(note),
    }
  }

  // The reading shown: the primary one, else one filled in later (labelled).
  const reading: FrameReading | null =
    c.primary ?? c.readings.find((r) => r.backfilled) ?? null
  const line: FrameConditionsLine = { ...none }
  if (reading) {
    line.parts = readingParts(reading)
    line.source = readingSourceLine(reading, timeZone)
    line.openMeteoCredit = isOpenMeteo(reading.source)
  } else if (c.unavailable.length > 0 || !c.lightning) {
    // Asked at the time and no answer (or nothing usable at all).
    line.note = SERVICE_UNAVAILABLE
  }
  if (c.lightning) {
    line.parts.push(lightningLine(c.lightning, timeZone))
    line.lightningFootnote = true
  }
  if (c.alerts.length > 0) {
    line.parts.push(
      c.alerts.length === 1 ? '1 alert' : `${c.alerts.length} alerts`,
    )
    line.alertNames = c.alerts.map((a) => a.event)
  }
  return line
}
