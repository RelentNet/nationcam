import { describe, expect, it } from 'vitest'
import type { V1SiteConditions } from '@/lib/v1/shapes'
import { toSiteConditionsLine } from '@/lib/v1/mappers'

describe('toSiteConditionsLine', () => {
  it('keeps what the API stored', () => {
    const full: V1SiteConditions = {
      location_id: 7,
      name: 'Pier',
      service: 'on',
      has_coordinates: true,
      reading: {
        source: 'nws:KMSY',
        kind: 'observed',
        observed_at: '2026-12-10T19:20:00Z',
        distance_mi: 6.2,
        temp_f: 66,
        wind_mph: 8.5,
        humidity_pct: 70,
      },
      lightning: {
        status: 'alert',
        nearest_mi: 7.25,
        strikes_10mi: 3,
        strikes_30mi: 5,
        observed_at: '2026-12-10T19:55:00Z',
        source: 'GOES-19 GLM',
      },
      alerts_in_force: 2,
    }
    expect(toSiteConditionsLine(full)).toEqual({
      location_id: 7,
      name: 'Pier',
      service: 'on',
      has_coordinates: true,
      reading: {
        source: 'nws:KMSY',
        kind: 'observed',
        observed_at: '2026-12-10T19:20:00Z',
        distance_mi: 6.2,
        temp_f: 66,
        wind_mph: 8.5,
        gust_mph: null,
      },
      lightning: {
        status: 'alert',
        nearest_mi: 7.25,
        observed_at: '2026-12-10T19:55:00Z',
      },
      alerts_in_force: 2,
    })
  })

  it('turns every part the API left out into null, not zero or clear', () => {
    const bare = toSiteConditionsLine({
      location_id: 71,
      name: 'Dock',
      service: 'on',
      has_coordinates: false,
    })
    expect(bare.reading).toBeNull()
    expect(bare.lightning).toBeNull()
    expect(bare.alerts_in_force).toBeNull()
  })

  it('keeps a known zero of alerts apart from an unknown count', () => {
    const zero = toSiteConditionsLine({
      location_id: 70,
      name: 'Marina',
      service: 'on',
      has_coordinates: true,
      alerts_in_force: 0,
    })
    expect(zero.alerts_in_force).toBe(0)
  })

  it('carries a frozen location through', () => {
    expect(
      toSiteConditionsLine({
        location_id: 7,
        name: 'Pier',
        service: 'frozen',
        has_coordinates: true,
      }).service,
    ).toBe('frozen')
  })
})
