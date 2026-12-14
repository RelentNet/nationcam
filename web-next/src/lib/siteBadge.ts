import type { LightningStatus, SiteConditionsLine } from '@/lib/types'

/**
 * The small conditions badge on a location heading of the Overwatch wall
 * (DAN-588), worked out from one line of `list-account-site-conditions`.
 * Pure, so the rules are tested without a browser.
 *
 * The rule that matters: what is not known is not shown. A reading that is
 * missing or too old, a lightning status that is missing, and an alert count
 * that is missing are each left out, never drawn as a dash, a grey dot or a
 * zero. With nothing to show there is no badge at all.
 */

/** How often the wall asks again while the tab is visible. */
export const SITE_CONDITIONS_POLL_MS = 5 * 60_000

/** A stored reading older than this is not "the temperature now". The
 *  recorder samples every 15 minutes; an NWS station reports about hourly. */
export const READING_MAX_AGE_MS = 90 * 60_000
/** A lightning status older than this says nothing about now. */
export const LIGHTNING_MAX_AGE_MS = 20 * 60_000

export interface SiteBadge {
  /** "68°F", or null when there is no recent reading with a temperature. */
  temp: string | null
  /** Where the temperature came from, for the tooltip. */
  tempSource: string | null
  /** True when the temperature is Open-Meteo's, which must be credited. */
  openMeteo: boolean
  lightning: LightningStatus | null
  /** Alerts in force; null when there are none or it is not known. */
  alerts: number | null
}

function fresh(iso: string, now: Date, maxAgeMs: number): boolean {
  const at = new Date(iso).getTime()
  if (Number.isNaN(at)) return false
  return now.getTime() - at <= maxAgeMs
}

/**
 * What a stored reading may honestly be called: a model value is never
 * "measured", and a station reading says how far away the station is.
 */
export function readingSourceLabel(source: string, distanceMi: number | null) {
  if (source === 'open-meteo') return 'Weather model for this location'
  if (source.startsWith('station:')) return 'Measured on site'
  if (source.startsWith('nws:')) {
    const station = source.slice('nws:'.length)
    return distanceMi === null
      ? `Measured at ${station}`
      : `Measured at ${station}, ${Math.round(distanceMi)} mi away`
  }
  return source
}

export function siteBadge(
  line: SiteConditionsLine | undefined,
  now: Date,
): SiteBadge | null {
  if (!line || line.service !== 'on') return null

  const reading =
    line.reading &&
    line.reading.temp_f !== null &&
    fresh(line.reading.observed_at, now, READING_MAX_AGE_MS)
      ? line.reading
      : null
  const lightning =
    line.lightning &&
    fresh(line.lightning.observed_at, now, LIGHTNING_MAX_AGE_MS)
      ? line.lightning.status
      : null
  const alerts =
    line.alerts_in_force !== null && line.alerts_in_force > 0
      ? line.alerts_in_force
      : null

  if (reading === null && lightning === null && alerts === null) return null
  return {
    temp: reading ? `${Math.round(reading.temp_f as number)}°F` : null,
    tempSource: reading
      ? readingSourceLabel(reading.source, reading.distance_mi)
      : null,
    openMeteo: reading !== null && reading.source === 'open-meteo',
    lightning,
    alerts,
  }
}

/** The lines of one account, by location id. */
export function byLocation(
  lines: Array<SiteConditionsLine>,
): Map<number, SiteConditionsLine> {
  return new Map(lines.map((l) => [l.location_id, l]))
}

/** "Lightning within 10 mi" etc., for the dot's label. Says satellite. */
export function lightningDotLabel(status: LightningStatus): string {
  if (status === 'alert')
    return 'Satellite-detected lightning within 10 mi in the last 30 min'
  if (status === 'caution')
    return 'Satellite-detected lightning within 30 mi in the last 30 min'
  return 'No satellite-detected lightning within 30 mi in the last 30 min'
}
