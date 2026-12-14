import { describe, expect, it } from 'vitest'
import type { SiteConditionsLine } from '@/lib/types'
import {
  LIGHTNING_MAX_AGE_MS,
  READING_MAX_AGE_MS,
  byLocation,
  lightningDotLabel,
  readingSourceLabel,
  siteBadge,
} from '@/lib/siteBadge'

const now = new Date('2026-12-10T20:00:00Z')
const ago = (ms: number) => new Date(now.getTime() - ms).toISOString()

function line(over: Partial<SiteConditionsLine> = {}): SiteConditionsLine {
  return {
    location_id: 7,
    name: 'Pier',
    service: 'on',
    has_coordinates: true,
    reading: {
      source: 'open-meteo',
      kind: 'model',
      observed_at: ago(10 * 60_000),
      distance_mi: null,
      temp_f: 68.4,
      wind_mph: 11,
      gust_mph: 19,
    },
    lightning: {
      status: 'caution',
      nearest_mi: 18.5,
      observed_at: ago(5 * 60_000),
    },
    alerts_in_force: 2,
    ...over,
  }
}

describe('siteBadge', () => {
  it('shows temperature, lightning and alerts when all are stored', () => {
    expect(siteBadge(line(), now)).toEqual({
      temp: '68°F',
      tempSource: 'Weather model for this location',
      openMeteo: true,
      lightning: 'caution',
      alerts: 2,
    })
  })

  it('is nothing at all when nothing is stored', () => {
    expect(
      siteBadge(
        line({ reading: null, lightning: null, alerts_in_force: null }),
        now,
      ),
    ).toBeNull()
    expect(siteBadge(undefined, now)).toBeNull()
  })

  it('never turns a known zero of alerts into a badge of its own', () => {
    expect(
      siteBadge(
        line({ reading: null, lightning: null, alerts_in_force: 0 }),
        now,
      ),
    ).toBeNull()
    expect(siteBadge(line({ alerts_in_force: 0 }), now)?.alerts).toBeNull()
  })

  it('shows no alert count when the count is not known', () => {
    // The API leaves alerts_in_force out unless the recorder fetched the
    // location's alerts lately; a fresh reading beside it changes nothing.
    const badge = siteBadge(line({ alerts_in_force: null }), now)
    expect(badge).toMatchObject({ temp: '68°F', lightning: 'caution' })
    expect(badge?.alerts).toBeNull()
  })

  it('shows nothing for a frozen location, whatever came with it', () => {
    expect(siteBadge(line({ service: 'frozen' }), now)).toBeNull()
  })

  it('leaves out a reading that is too old instead of showing it', () => {
    const old = line({
      reading: {
        ...line().reading!,
        observed_at: ago(READING_MAX_AGE_MS + 1000),
      },
    })
    const badge = siteBadge(old, now)
    expect(badge?.temp).toBeNull()
    expect(badge?.openMeteo).toBe(false)
    expect(badge?.lightning).toBe('caution')
  })

  it('leaves out an old lightning status: unknown, not clear', () => {
    const old = line({
      lightning: {
        status: 'clear',
        nearest_mi: null,
        observed_at: ago(LIGHTNING_MAX_AGE_MS + 1000),
      },
    })
    expect(siteBadge(old, now)?.lightning).toBeNull()
  })

  it('leaves out a reading with no temperature or an unreadable time', () => {
    expect(
      siteBadge(line({ reading: { ...line().reading!, temp_f: null } }), now)
        ?.temp,
    ).toBeNull()
    expect(
      siteBadge(
        line({ reading: { ...line().reading!, observed_at: 'not a time' } }),
        now,
      )?.temp,
    ).toBeNull()
  })

  it('rounds the temperature and keeps a clear status', () => {
    const badge = siteBadge(
      line({
        reading: { ...line().reading!, temp_f: -0.4 },
        lightning: {
          status: 'clear',
          nearest_mi: null,
          observed_at: ago(60_000),
        },
      }),
      now,
    )
    expect(badge?.temp).toBe('0°F')
    expect(badge?.lightning).toBe('clear')
  })

  it('credits Open-Meteo only for an Open-Meteo reading', () => {
    const station = line({
      reading: {
        ...line().reading!,
        source: 'nws:KMSY',
        kind: 'observed',
        distance_mi: 6.2,
      },
    })
    const badge = siteBadge(station, now)
    expect(badge?.openMeteo).toBe(false)
    expect(badge?.tempSource).toBe('Measured at KMSY, 6 mi away')
  })
})

describe('readingSourceLabel', () => {
  it('never calls a model value measured', () => {
    expect(readingSourceLabel('open-meteo', null)).not.toMatch(/measured/i)
  })
  it('names the station and its distance', () => {
    expect(readingSourceLabel('nws:KNEW', null)).toBe('Measured at KNEW')
    expect(readingSourceLabel('station:12', null)).toBe('Measured on site')
    expect(readingSourceLabel('something-else', null)).toBe('something-else')
  })
})

describe('lightningDotLabel', () => {
  it('always says the detection is by satellite', () => {
    for (const s of ['clear', 'caution', 'alert'] as const)
      expect(lightningDotLabel(s)).toMatch(/satellite-detected/i)
  })
})

describe('byLocation', () => {
  it('indexes lines by location id', () => {
    const m = byLocation([line(), line({ location_id: 70, name: 'Marina' })])
    expect(m.get(70)?.name).toBe('Marina')
    expect(m.get(8)).toBeUndefined()
  })
})
