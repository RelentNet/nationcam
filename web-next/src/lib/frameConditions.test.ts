import { describe, expect, it } from 'vitest'
import {
  LIGHTNING_FOOTNOTE,
  NOT_RECORDED_YET,
  OPEN_METEO_CREDIT,
  SERVICE_UNAVAILABLE,
  frameConditionsLine,
  lightningLine,
  readingSourceLine,
  readingTime,
} from './frameConditions'
import type { FrameConditions, FrameReading } from '@/lib/types'

// 2026-07-01 is in daylight time: Chicago is five hours behind UTC.
const model: FrameReading = {
  source: 'open-meteo',
  kind: 'model',
  observed_at: '2026-07-01T19:00:00Z',
  offset_seconds: 420,
  backfilled: false,
  distance_mi: null,
  temp_f: 88.4,
  wind_mph: 9.5,
  gust_mph: 18.2,
  precip_in: 0.05,
  precip_rate_in_hr: 0.2,
  condition: 'Partly cloudy',
}

const station: FrameReading = {
  source: 'nws:KMSY',
  kind: 'observed',
  observed_at: '2026-07-01T18:53:00Z',
  offset_seconds: 840,
  backfilled: false,
  distance_mi: 6.2,
  temp_f: 87,
  wind_mph: 8,
  gust_mph: null,
  precip_in: null,
  precip_rate_in_hr: null,
  condition: null,
}

function conditions(over: Partial<FrameConditions>): FrameConditions {
  return {
    location_id: 7,
    primary: null,
    readings: [],
    lightning: null,
    alerts: [],
    unavailable: [],
    ...over,
  }
}

describe('the conditions line under a still', () => {
  it('draws nothing for a frame that carries no conditions', () => {
    // A public frame list, or an API older than the field.
    expect(frameConditionsLine({})).toBeNull()
  })

  it('labels a model reading as a model reading, for its own time', () => {
    const line = frameConditionsLine({
      conditions: conditions({ primary: model, readings: [model, station] }),
    })
    expect(line).toEqual({
      parts: [
        '88°F',
        'Wind 10 mph, gusts 18',
        'Rain 0.2 in/hr',
        'Partly cloudy',
      ],
      source: 'Model reading for 2:00 PM CDT · Open-Meteo',
      note: null,
      alertNames: [],
      lightningFootnote: false,
      openMeteoCredit: true,
    })
    expect(line?.source).not.toMatch(/measured/i)
  })

  it('labels a station reading as measured, with the station and its distance', () => {
    const line = frameConditionsLine({
      conditions: conditions({ primary: station, readings: [station] }),
    })
    expect(line?.source).toBe('Measured at KMSY, 6 mi away, 1:53 PM CDT')
    // The station gave no precipitation: nothing is said about rain.
    expect(line?.parts).toEqual(['87°F', 'Wind 8 mph'])
    expect(line?.openMeteoCredit).toBe(false)
    expect(line?.source).not.toMatch(/model/i)
  })

  it('says a stated zero is no rain, and never says gusts below the wind', () => {
    const calm = { ...model, precip_in: 0, precip_rate_in_hr: 0, gust_mph: 9 }
    expect(
      frameConditionsLine({ conditions: conditions({ primary: calm }) })?.parts,
    ).toEqual(['88°F', 'Wind 10 mph', 'No rain', 'Partly cloudy'])
  })

  it('says weather was not being recorded yet', () => {
    for (const frame of [
      {
        conditions: null,
        conditions_note: 'weather was not being recorded yet',
      },
      { conditions: null },
    ]) {
      expect(frameConditionsLine(frame)).toEqual({
        parts: [],
        source: null,
        note: NOT_RECORDED_YET,
        alertNames: [],
        lightningFootnote: false,
        openMeteoCredit: false,
      })
    }
    expect(NOT_RECORDED_YET).toBe('Weather was not being recorded yet')
  })

  it('gives the API reason for any other frame with nothing recorded', () => {
    expect(
      frameConditionsLine({
        conditions: null,
        conditions_note: 'location has no coordinates',
      })?.note,
    ).toBe('Location has no coordinates')
    expect(
      frameConditionsLine({
        conditions: null,
        conditions_note: 'weather was not being recorded at this time',
      })?.note,
    ).toBe('Weather was not being recorded at this time')
  })

  it('says the weather service was unavailable for a gap, and shows no value', () => {
    const line = frameConditionsLine({
      conditions: conditions({
        unavailable: [
          { source: 'open-meteo', reason: 'timeout' },
          { source: 'goes-glm', reason: 'feed stale' },
        ],
      }),
      conditions_note: 'weather service unavailable at this time',
    })
    expect(line).toEqual({
      parts: [],
      source: null,
      note: SERVICE_UNAVAILABLE,
      alertNames: [],
      lightningFootnote: false,
      openMeteoCredit: false,
    })
    expect(SERVICE_UNAVAILABLE).toBe('Weather service unavailable at this time')
  })

  it('shows the other source when one did not answer', () => {
    const line = frameConditionsLine({
      conditions: conditions({
        primary: station,
        readings: [station],
        unavailable: [{ source: 'open-meteo', reason: 'timeout' }],
      }),
    })
    expect(line?.note).toBeNull()
    expect(line?.source).toBe('Measured at KMSY, 6 mi away, 1:53 PM CDT')
  })

  it('shows lightning with its footnote, and never calls a missing status clear', () => {
    const withLightning = frameConditionsLine({
      conditions: conditions({
        primary: model,
        lightning: { status: 'caution', observed_at: '2026-07-01T19:00:00Z' },
      }),
    })
    expect(withLightning?.parts).toContain(
      'Lightning detected within 30 mi as of 2:00 PM CDT',
    )
    expect(withLightning?.lightningFootnote).toBe(true)

    const without = frameConditionsLine({
      conditions: conditions({ primary: model }),
    })
    expect(without?.lightningFootnote).toBe(false)
    expect(without?.parts.join(' ')).not.toMatch(/lightning/i)

    const words = (status: 'clear' | 'caution' | 'alert') =>
      frameConditionsLine({
        conditions: conditions({
          lightning: { status, observed_at: '2026-07-01T19:00:00Z' },
        }),
      })
    expect(words('clear')?.parts).toEqual([
      'No lightning detected within 30 mi as of 2:00 PM CDT',
    ])
    expect(words('alert')?.parts).toEqual([
      'Lightning detected within 10 mi as of 2:00 PM CDT',
    ])
    // Lightning alone: no weather reading, and nothing was asked and failed.
    expect(words('alert')?.note).toBeNull()
    expect(LIGHTNING_FOOTNOTE).toContain('Satellite-detected (NOAA GOES)')
    expect(LIGHTNING_FOOTNOTE).toContain('not a certified safety system')
  })

  it('counts the alerts in force', () => {
    const one = frameConditionsLine({
      conditions: conditions({
        primary: model,
        alerts: [{ event: 'Heat Advisory', severity: 'Moderate' }],
      }),
    })
    expect(one?.parts.at(-1)).toBe('1 alert')
    const two = frameConditionsLine({
      conditions: conditions({
        primary: model,
        alerts: [
          { event: 'Severe Thunderstorm Warning', severity: 'Severe' },
          { event: 'Heat Advisory', severity: 'Moderate' },
        ],
      }),
    })
    expect(two?.parts.at(-1)).toBe('2 alerts')
    expect(two?.alertNames).toEqual([
      'Severe Thunderstorm Warning',
      'Heat Advisory',
    ])
    expect(
      frameConditionsLine({
        conditions: conditions({ primary: model }),
      })?.parts.join(' '),
    ).not.toMatch(/alert/)
  })

  it('labels a reading filled in later, and credits Open-Meteo for it', () => {
    const filled = { ...model, source: 'backfill:open-meteo', backfilled: true }
    const line = frameConditionsLine({
      conditions: conditions({ primary: null, readings: [filled] }),
    })
    expect(line?.source).toBe(
      'Filled in later from Open-Meteo · Model reading for 2:00 PM CDT · Open-Meteo',
    )
    expect(line?.openMeteoCredit).toBe(true)
    expect(line?.note).toBeNull()
    expect(OPEN_METEO_CREDIT).toBe('Weather data by Open-Meteo.com')
  })

  it('names the other kinds of source honestly', () => {
    expect(
      readingSourceLine({
        ...station,
        source: 'station:44',
        distance_mi: null,
      }),
    ).toBe('Measured on site, 1:53 PM CDT')
    expect(readingSourceLine({ ...station, distance_mi: null })).toBe(
      'Measured at KMSY, 1:53 PM CDT',
    )
    expect(
      readingSourceLine({
        ...station,
        source: 'backfill:nws:KMSY',
        backfilled: true,
      }),
    ).toBe(
      'Filled in later from KMSY · Measured at KMSY, 6 mi away, 1:53 PM CDT',
    )
  })

  it('shows reading times on the archive clock with its zone, across the clock changes', () => {
    expect(readingTime('2026-07-01T19:00:00Z')).toBe('2:00 PM CDT')
    expect(readingTime('2026-12-10T20:00:00Z')).toBe('2:00 PM CST')
    // 2026-11-01: 01:30 happens twice in Chicago; the zone tells them apart.
    expect(readingTime('2026-11-01T06:30:00Z')).toBe('1:30 AM CDT')
    expect(readingTime('2026-11-01T07:30:00Z')).toBe('1:30 AM CST')
    expect(readingTime('2026-11-01T08:00:00Z')).toBe('2:00 AM CST')
    expect(readingTime('2026-07-01T19:00:00Z', 'UTC')).toBe('7:00 PM UTC')
    expect(readingTime('nonsense')).toBe('')
  })

  it('says when every lightning status and reading time is for, with the zone', () => {
    expect(
      lightningLine({ status: 'clear', observed_at: '2026-12-10T20:00:00Z' }),
    ).toBe('No lightning detected within 30 mi as of 2:00 PM CST')
    const line = frameConditionsLine({
      conditions: conditions({
        primary: model,
        readings: [model, station],
        lightning: { status: 'clear', observed_at: '2026-07-01T19:00:00Z' },
      }),
    })
    for (const text of [line?.source ?? '', ...(line?.parts ?? [])]) {
      if (/\d:\d\d/.test(text)) expect(text).toMatch(/\d:\d\d [AP]M C[DS]T/)
    }
    expect(line?.parts.join(' ')).toMatch(/lightning.*as of 2:00 PM CDT/i)
  })
})
