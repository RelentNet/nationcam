import { describe, expect, it } from 'vitest'
import type { WeatherDay } from '@/lib/types'
import {
  PLOT_MILES,
  compassPoint,
  coverageLow,
  coverageText,
  dayLabel,
  figure,
  flagLabel,
  flagTone,
  formFromRules,
  formatAt,
  primarySource,
  rainCoverageText,
  rulesFromForm,
  rulesLines,
  rulesOwner,
  sourceLabel,
  spanStart,
  strikeOpacity,
  strikePoint,
  strikeRing,
  todayIn,
  usableZone,
  usesOpenMeteo,
  zoneAbbrev,
  zoneCaption,
} from '@/lib/siteHistory'
import { toWeatherDays } from '@/lib/v1/mappers'

describe('times in the site zone', () => {
  it('writes every time in the zone and names it', () => {
    // 20:05 UTC is 14:05 in Chicago in December (CST) ...
    expect(formatAt('2026-12-14T20:05:00Z', 'America/Chicago')).toBe(
      'Dec 14, 2:05 PM CST',
    )
    // ... and 15:05 in July (CDT): the abbreviation follows the date.
    expect(formatAt('2026-07-14T20:05:00Z', 'America/Chicago')).toBe(
      'Jul 14, 3:05 PM CDT',
    )
    expect(formatAt('2026-12-14T20:05:00Z', 'UTC')).toBe('Dec 14, 8:05 PM UTC')
    expect(formatAt('not a time', 'UTC')).toBe('not a time')
  })

  it('falls back to UTC for a zone the browser does not know', () => {
    expect(usableZone('Mars/Olympus')).toBe('UTC')
    expect(zoneAbbrev('Mars/Olympus')).toBe('UTC')
    expect(usableZone('America/Denver')).toBe('America/Denver')
  })

  it('captions the page with the zone, or says the days are UTC', () => {
    const winter = new Date('2026-12-14T12:00:00Z')
    expect(zoneCaption('America/Chicago', true, winter)).toBe(
      'Times in America/Chicago (CST)',
    )
    expect(zoneCaption('UTC', false, winter)).toMatch(
      /^Times in UTC: .*not known/,
    )
  })

  it('reads local days as calendar dates', () => {
    expect(dayLabel('2026-11-01')).toBe('Sun, Nov 1')
    expect(spanStart('2026-12-14', 14)).toBe('2026-12-01')
    expect(spanStart('2026-03-02', 3)).toBe('2026-02-28')
    // 03:00 UTC on the 15th is still the 14th in Chicago.
    expect(todayIn('America/Chicago', new Date('2026-12-15T03:00:00Z'))).toBe(
      '2026-12-14',
    )
  })
})

describe('the lightning range plot', () => {
  const R = 100
  it('puts north up and east right, scaled to 30 miles', () => {
    expect(strikePoint({ distance_mi: 30, bearing_deg: 0 }, R)).toEqual({
      x: 0,
      y: -100,
    })
    expect(strikePoint({ distance_mi: 15, bearing_deg: 90 }, R)).toEqual({
      x: 50,
      y: 0,
    })
    expect(strikePoint({ distance_mi: 10, bearing_deg: 180 }, R)).toEqual({
      x: 0,
      y: 33.33,
    })
    const sw = strikePoint({ distance_mi: 30, bearing_deg: 225 }, R)!
    expect(sw.x).toBeCloseTo(-70.71, 1)
    expect(sw.y).toBeCloseTo(70.71, 1)
  })

  it('leaves out what is off the plot or not a number', () => {
    expect(
      strikePoint({ distance_mi: PLOT_MILES + 0.1, bearing_deg: 0 }, R),
    ).toBeNull()
    expect(strikePoint({ distance_mi: -1, bearing_deg: 0 }, R)).toBeNull()
    expect(
      strikePoint({ distance_mi: Number.NaN, bearing_deg: 0 }, R),
    ).toBeNull()
  })

  it('rings and fades by the policy', () => {
    expect(strikeRing(10)).toBe(10)
    expect(strikeRing(10.1)).toBe(30)
    expect(strikeRing(31)).toBeNull()
    const now = new Date('2026-12-14T20:00:00Z')
    expect(strikeOpacity('2026-12-14T20:00:00Z', now)).toBe(1)
    expect(strikeOpacity('2026-12-14T19:30:00Z', now)).toBe(0.65)
    expect(strikeOpacity('2026-12-14T18:00:00Z', now)).toBe(0.3)
    expect(compassPoint(0)).toBe('N')
    expect(compassPoint(359)).toBe('N')
    expect(compassPoint(-45)).toBe('NW')
    expect(compassPoint(135)).toBe('SE')
  })
})

function day(over: Partial<WeatherDay> = {}): WeatherDay {
  return {
    day: '2026-12-13',
    from: '2026-12-13T06:00:00Z',
    to: '2026-12-14T06:00:00Z',
    complete: true,
    closed: true,
    primary_source: 'open-meteo',
    sources: [
      {
        source: 'open-meteo',
        kind: 'model',
        rain_in: 0.42,
        rain_hours: 2.5,
        max_wind_mph: 12,
        max_gust_mph: 31,
        min_temp_f: 40,
        max_temp_f: 58,
        samples: 96,
        expected_samples: 96,
        rain_samples: 96,
        rain_expected: 96,
        rain_coverage: 1,
        coverage: 1,
        backfilled: false,
      },
      {
        source: 'nws:KMSY',
        kind: 'observed',
        rain_in: null,
        rain_hours: null,
        max_wind_mph: 9,
        max_gust_mph: null,
        min_temp_f: 41,
        max_temp_f: 57,
        samples: 20,
        expected_samples: 24,
        rain_samples: 0,
        rain_expected: 24,
        rain_coverage: 0,
        coverage: 0.83,
        backfilled: false,
      },
    ],
    lightning_alert_minutes: 0,
    lightning_caution_minutes: 0,
    lightning_samples: 96,
    lightning_expected_samples: 96,
    lightning_coverage: 1,
    alerts: [],
    weather_day: { flag: 'weather_day', reasons: [] },
    ...over,
  }
}

describe('a weather day', () => {
  it('never reads unknown as workable', () => {
    expect(flagLabel('weather_day')).toBe('Weather day')
    expect(flagLabel('none')).toBe('Not a weather day')
    expect(flagLabel('unknown')).toBe('Unknown')
    expect(flagTone('unknown')).toBe('muted')
    expect(flagTone('none')).toBe('calm')
  })

  it('states coverage, and calls it low below the threshold', () => {
    expect(coverageText(92, 96)).toBe('92 of 96 samples (96%)')
    expect(coverageText(100, 100)).toBe('100 of 100 samples (100%)') // the 25-hour day
    expect(coverageText(0, 0)).toBe('no samples expected')
    expect(coverageLow(71, 96, 0.75)).toBe(true)
    expect(coverageLow(72, 96, 0.75)).toBe(false)
    expect(coverageLow(0, 0, 0.75)).toBe(true)
  })

  it('finds the source the day was judged on', () => {
    expect(primarySource(day())?.source).toBe('open-meteo')
    expect(primarySource(day({ primary_source: null }))).toBeNull()
  })

  it('shows a missing figure as a dash, never zero', () => {
    expect(figure(null, ' in', 2)).toBe('—')
    expect(figure(0, ' in', 2)).toBe('0.00 in')
    expect(figure(31.4, ' mph')).toBe('31 mph')
  })

  it('labels sources honestly and credits Open-Meteo', () => {
    expect(sourceLabel('open-meteo')).toBe('Weather model (Open-Meteo)')
    expect(sourceLabel('nws:KMSY')).toBe('NWS station KMSY')
    expect(sourceLabel('backfill:open-meteo')).toBe(
      'Filled in later from Weather model (Open-Meteo)',
    )
    expect(sourceLabel('backfill:nws:KMSY')).toBe(
      'Filled in later from NWS station KMSY',
    )
    expect(usesOpenMeteo([day()])).toBe(true)
    const nwsOnly = day({ sources: [day().sources[1]] })
    expect(usesOpenMeteo([nwsOnly])).toBe(false)
  })

  it('maps the API answer with unknowns as null', () => {
    const w = toWeatherDays({
      location_id: 7,
      timezone: 'America/Chicago',
      timezone_known: true,
      rules: { rain_in: 0.1 },
      rules_default: true,
      coverage_threshold: 0.75,
      data: [
        {
          day: '2026-12-13',
          from: 'a',
          to: 'b',
          complete: false,
          closed: false,
          sources: [
            {
              source: 'open-meteo',
              kind: 'model',
              samples: 3,
              expected_samples: 96,
              coverage: 0.03,
            },
          ],
          lightning_samples: 0,
          lightning_expected_samples: 0,
          lightning_coverage: 0,
          alerts: null,
          weather_day: { flag: 'unknown', reasons: null },
        },
      ],
    })
    const d = w.data[0]
    expect(w.note).toBeNull()
    expect(d.primary_source).toBeNull()
    expect(d.sources[0].rain_in).toBeNull()
    expect(d.lightning_alert_minutes).toBeNull()
    expect(d.alerts).toEqual([])
    expect(d.weather_day.reasons).toEqual([])
    expect(d.sources[0].backfilled).toBe(false)
    // An API older than rain coverage: rain unknown, never covered.
    expect(d.sources[0].rain_expected).toBe(0)
    expect(w.rules_account_id).toBeNull()
  })

  it("maps whose rules, and a reason's source, kind and coverage", () => {
    const w = toWeatherDays({
      location_id: 7,
      timezone: 'America/Chicago',
      timezone_known: true,
      rules: { rain_in: 0.1 },
      rules_account_id: 2,
      rules_default: false,
      coverage_threshold: 0.75,
      data: [
        {
          day: '2026-12-13',
          from: 'a',
          to: 'b',
          complete: true,
          closed: true,
          primary_source: null,
          sources: [
            {
              source: 'nws:KMSY',
              kind: 'observed',
              samples: 24,
              expected_samples: 24,
              coverage: 1,
              rain_samples: 3,
              rain_expected: 24,
              rain_coverage: 0.13,
            },
          ],
          lightning_samples: 0,
          lightning_expected_samples: 0,
          lightning_coverage: 0,
          alerts: null,
          weather_day: {
            flag: 'weather_day',
            reasons: [
              {
                rule: 'rain',
                source: 'nws:KMSY',
                kind: 'observed',
                coverage: 0.13,
                detail: 'x',
              },
              { rule: 'coverage', source: '', detail: 'y' },
            ],
          },
        },
      ],
    })
    expect(w.rules_account_id).toBe(2)
    const r = w.data[0].weather_day.reasons
    expect(r[0]).toEqual({
      rule: 'rain',
      source: 'nws:KMSY',
      kind: 'observed',
      coverage: 0.13,
      detail: 'x',
    })
    expect(r[1].source).toBeNull()
    expect(r[1].kind).toBeNull()
    expect(rainCoverageText(w.data[0].sources[0])).toBe('3 of 24 hours (13%)')
  })

  it('marks a filled-in source, from the flag or, from an older API, its id', () => {
    const answer = (sources: Array<Record<string, unknown>>) =>
      toWeatherDays({
        location_id: 7,
        timezone: 'America/Chicago',
        timezone_known: true,
        rules: {},
        rules_default: true,
        coverage_threshold: 0.75,
        data: [
          {
            day: '2026-12-13',
            from: 'a',
            to: 'b',
            complete: true,
            closed: true,
            primary_source: 'backfill:open-meteo',
            sources: sources.map((s) => ({
              kind: 'model' as const,
              samples: 96,
              expected_samples: 96,
              coverage: 1,
              source: 'backfill:open-meteo',
              ...s,
            })),
            lightning_samples: 0,
            lightning_expected_samples: 0,
            lightning_coverage: 0,
            alerts: null,
            weather_day: { flag: 'unknown', reasons: null },
          },
        ],
      }).data[0]
    expect(answer([{ backfilled: true }]).sources[0].backfilled).toBe(true)
    expect(answer([{}]).sources[0].backfilled).toBe(true)
    expect(primarySource(answer([{ backfilled: true }]))?.backfilled).toBe(true)
  })
})

describe('whose rules', () => {
  const mine = [
    { account_id: 1, name: 'Personal', personal: true, role: 'admin' as const },
    { account_id: 2, name: 'Acme', personal: false, role: 'viewer' as const },
    { account_id: 3, name: 'Bay Co', personal: false, role: 'admin' as const },
  ]
  it('names the account the API judged by, never another', () => {
    const own = (id: number | null, def = false) => ({
      rules_account_id: id,
      rules_default: def,
    })
    expect(rulesOwner(own(1), mine, false)).toEqual({
      heading: "Your account's rules",
      editAccountId: 1,
    })
    // A viewer of Acme sees Acme's rules and cannot change them.
    expect(rulesOwner(own(2), mine, false)).toEqual({
      heading: "Acme's rules",
      editAccountId: null,
    })
    expect(rulesOwner(own(3, true), mine, false)).toEqual({
      heading: 'Default rules (Bay Co has none of its own)',
      editAccountId: 3,
    })
    // Staff reading a location of an account they are not in.
    expect(rulesOwner(own(9), mine, true)).toEqual({
      heading: "Account 9's rules",
      editAccountId: 9,
    })
    expect(rulesOwner(own(9), mine, false).editAccountId).toBeNull()
    expect(rulesOwner(own(null, true), mine, true)).toEqual({
      heading: 'Default rules',
      editAccountId: null,
    })
  })
})

describe('the rules', () => {
  const defaults = {
    rain_in: 0.1,
    gust_mph: 30,
    lightning_alert_minutes: 30,
    nws_severity: 'Severe' as const,
  }

  it('reads them in words', () => {
    expect(rulesLines(defaults)).toEqual([
      'Rain 0.10 in or more',
      'Gust 30 mph or more',
      'Lightning within 10 mi for 30 min or more',
      'NWS alert Severe or worse',
      'Judged over the whole day',
    ])
    expect(
      rulesLines({ max_temp_f: 100, hours: { from: '07:00', to: '17:00' } }),
    ).toEqual(['High 100°F or higher', 'Judged 07:00–17:00 site time'])
  })

  it('round-trips the form', () => {
    const rules = { ...defaults, hours: { from: '07:00', to: '24:00' } }
    expect(rulesFromForm(formFromRules(rules))).toEqual({ ok: true, rules })
    // A field left empty is a rule that is off.
    const f = { ...formFromRules(defaults), gust_mph: '' }
    const r = rulesFromForm(f)
    expect(r.ok && r.rules.gust_mph).toBe(undefined)
  })

  it('refuses what the API refuses, naming the field', () => {
    const base = formFromRules(defaults)
    const cases: Array<[Partial<typeof base>, string]> = [
      [{ rain_in: '0' }, 'rain_in'],
      [{ rain_in: '21' }, 'rain_in'],
      [{ rain_in: 'lots' }, 'rain_in'],
      [{ gust_mph: '4' }, 'gust_mph'],
      [{ gust_mph: '201' }, 'gust_mph'],
      [{ min_temp_f: '-81' }, 'min_temp_f'],
      [{ max_temp_f: '151' }, 'max_temp_f'],
      [{ min_temp_f: '90', max_temp_f: '40' }, 'min_temp_f'],
      [{ lightning_alert_minutes: '0' }, 'lightning_alert_minutes'],
      [{ lightning_alert_minutes: '1441' }, 'lightning_alert_minutes'],
      [{ lightning_alert_minutes: '2.5' }, 'lightning_alert_minutes'],
      [{ hours_from: '7am', hours_to: '17:00' }, 'hours_from'],
      [{ hours_from: '07:00', hours_to: '25:00' }, 'hours_to'],
      [{ hours_from: '17:00', hours_to: '07:00' }, 'hours_to'],
      [{ hours_from: '07:00', hours_to: '' }, 'hours_to'],
    ]
    for (const [change, field] of cases) {
      const r = rulesFromForm({ ...base, ...change })
      expect(r.ok, JSON.stringify(change)).toBe(false)
      if (!r.ok) expect(r.field).toBe(field)
    }
  })

  it('needs at least one rule besides the hours', () => {
    const empty = formFromRules({})
    expect(rulesFromForm(empty)).toMatchObject({ ok: false, field: 'rules' })
    expect(
      rulesFromForm({ ...empty, hours_from: '07:00', hours_to: '17:00' }),
    ).toMatchObject({ ok: false, field: 'rules' })
    expect(rulesFromForm({ ...empty, nws_severity: 'Extreme' })).toEqual({
      ok: true,
      rules: { nws_severity: 'Extreme' },
    })
  })
})
