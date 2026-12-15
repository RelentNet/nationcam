import { describe, expect, it } from 'vitest'
import {
  DEFAULT_UMAMI_URL,
  DEFAULT_UMAMI_WEBSITE_ID,
  formatCtr,
  formatSponsorReport,
  formatVisitDuration,
  percentDelta,
  resolveUmamiConfig,
  trafficPillLabel,
} from './analytics'

describe('resolveUmamiConfig', () => {
  it('falls back to RelentNet Umami defaults when env is empty', () => {
    expect(resolveUmamiConfig({})).toEqual({
      url: DEFAULT_UMAMI_URL,
      websiteId: DEFAULT_UMAMI_WEBSITE_ID,
    })
  })

  it('normalizes valid custom URLs and rejects invalid schemes', () => {
    expect(
      resolveUmamiConfig({
        VITE_ANALYTICS_URL: 'https://stats.example.com/extra/path',
        VITE_UMAMI_WEBSITE_ID: 'site-123',
      }),
    ).toEqual({
      url: 'https://stats.example.com',
      websiteId: 'site-123',
    })

    expect(
      resolveUmamiConfig({ VITE_ANALYTICS_URL: 'javascript:alert(1)' }).url,
    ).toBe(DEFAULT_UMAMI_URL)
  })
})

describe('analytics formatting helpers', () => {
  it('computes CTR safely including zero impressions', () => {
    expect(formatCtr(0, 0)).toBe('0.0%')
    expect(formatCtr(250, 6)).toBe('2.4%')
  })

  it('computes period percent deltas', () => {
    expect(percentDelta(150, 100)).toBe(50)
    expect(percentDelta(50, 100)).toBe(-50)
    expect(percentDelta(10, 0)).toBe(100)
    expect(percentDelta(0, 0)).toBeNull()
  })

  it('formats average visit duration', () => {
    expect(formatVisitDuration(0, 0)).toBe('0s')
    expect(formatVisitDuration(90, 2)).toBe('45s')
    expect(formatVisitDuration(250, 2)).toBe('2m 5s')
  })

  it('builds a clean plain-English sponsor report', () => {
    const text = formatSponsorReport(
      {
        name: 'Venice Waypoint Lodge',
        scope: 'Venice Marina',
        impressions: 1420,
        clicks: 43,
      },
      30,
      '2026-12-15T09:00:00Z',
    )
    expect(text).toContain('NationCam Sponsor Report — Venice Waypoint Lodge')
    expect(text).toContain('Placement: Venice Marina')
    expect(text).toContain('Period: Last 30 days (as of 2026-12-15 UTC)')
    expect(text).toContain('Plays (impressions): 1,420')
    expect(text).toContain('Tracked clicks: 43')
    expect(text).toContain('Click-through rate: 3.0%')
  })

  it('labels lifetime totals as lifetime, never as a window', () => {
    const text = formatSponsorReport(
      { name: 'Relentnet', scope: 'House', impressions: 17521, clicks: 184 },
      null,
      '2026-12-15T09:00:00Z',
    )
    expect(text).toContain('Period: Lifetime (as of 2026-12-15 UTC)')
    expect(text).not.toContain('Last')
    expect(text).toContain('Click-through rate: 1.1%')
  })
})

describe('trafficPillLabel', () => {
  const traffic = { active_visitors: 12 } as never

  it('waits while loading and gives up when the report failed', () => {
    expect(trafficPillLabel(null, false)).toBe('Loading')
    expect(trafficPillLabel(null, true)).toBe('Unavailable')
  })

  it('tells failed traffic apart from traffic that is not set up', () => {
    expect(trafficPillLabel({ traffic, traffic_status: 'ok' }, false)).toBe(
      '12 online now',
    )
    expect(
      trafficPillLabel({ traffic: null, traffic_status: 'error' }, false),
    ).toBe('Traffic unavailable')
    expect(
      trafficPillLabel(
        { traffic: null, traffic_status: 'unconfigured' },
        false,
      ),
    ).toBe('Traffic off')
  })
})
