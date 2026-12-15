import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  DEFAULT_UMAMI_WEBSITE_ID,
  formatCtr,
  formatSponsorReport,
  formatVisitDuration,
  injectUmami,
  nationCamBeforeSend,
  percentDelta,
  resolveUmamiConfig,
  trackEvent,
  trafficPillLabel,
} from './analytics'

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('resolveUmamiConfig', () => {
  it('uses the first-party proxy and NationCam site by default', () => {
    expect(resolveUmamiConfig({})).toEqual({
      url: '/_rn',
      websiteId: 'e9c3c99f-3186-479d-ae90-4540fc06e35b',
    })
  })

  it.each([
    ' ',
    'https://analytics.relentnet.dev',
    ' https://ANALYTICS.relentnet.dev:443/dashboard ',
    'https://',
    'http://stats.example.com',
    'javascript:alert(1)',
  ])('keeps the proxy for %s', (value) => {
    expect(resolveUmamiConfig({ VITE_ANALYTICS_URL: value }).url).toBe('/_rn')
  })

  it('uses only the custom HTTPS origin and trims the site ID', () => {
    expect(
      resolveUmamiConfig({
        VITE_ANALYTICS_URL: 'https://stats.example.com/extra/path',
        VITE_UMAMI_WEBSITE_ID: ' site-123 ',
      }),
    ).toEqual({
      url: 'https://stats.example.com',
      websiteId: 'site-123',
    })
  })
})

describe('injectUmami', () => {
  function stubBrowser() {
    const script = { dataset: {} }
    vi.stubGlobal('window', {})
    vi.stubGlobal('document', {
      querySelector: () => null,
      createElement: () => script,
      head: {
        appendChild: (node: unknown) => {
          expect(node).toBe(script)
          expect(window.nationCamBeforeSend).toBe(nationCamBeforeSend)
        },
      },
    })
    return script
  }

  it('installs the privacy hook before loading the first-party script', () => {
    const script = stubBrowser()
    injectUmami(resolveUmamiConfig({}))
    expect(script).toMatchObject({
      src: '/_rn/m.js',
      referrerPolicy: 'no-referrer',
      dataset: {
        hostUrl: '/_rn',
        websiteId: DEFAULT_UMAMI_WEBSITE_ID,
        domains: 'nationcam.com,www.nationcam.com',
        excludeSearch: 'true',
        excludeHash: 'true',
        beforeSend: 'nationCamBeforeSend',
      },
    })
  })

  it('uses the custom origin for both the script and event collection', () => {
    const script = stubBrowser()
    injectUmami(
      resolveUmamiConfig({
        VITE_ANALYTICS_URL: 'https://stats.example.com/dashboard',
        VITE_UMAMI_WEBSITE_ID: 'custom',
      }),
    )
    expect(script).toMatchObject({
      src: 'https://stats.example.com/script.js',
      dataset: { hostUrl: 'https://stats.example.com', websiteId: 'custom' },
    })
  })
})

describe('nationCamBeforeSend', () => {
  it.each([
    '/admin',
    '/Admin?tab=users#details',
    'https://nationcam.com/ADMIN/users',
    '/%61dmin/',
  ])('drops %s and clears it as a referrer synchronously', (url) => {
    expect(nationCamBeforeSend('event', { url })).toBeNull()
    expect(nationCamBeforeSend('event', { url: '/', referrer: url })).toEqual({
      url: '/',
      referrer: '',
    })
  })

  it('preserves public paths and event fields without query strings or hashes', () => {
    const event = { name: 'play', data: { camera: 123 } }
    expect(
      nationCamBeforeSend('event', {
        ...event,
        url: 'https://nationcam.com/administrator?key=secret#hash',
        referrer: '/locations#private?key=secret',
      }),
    ).toEqual({
      ...event,
      url: 'https://nationcam.com/administrator',
      referrer: '/locations',
    })
  })

  it('fails closed on malformed URLs and payloads without throwing', () => {
    for (const payload of [
      null,
      undefined,
      42,
      {},
      { url: 42 },
      { url: 'https://[' },
      {
        get url() {
          throw new Error('broken')
        },
      },
    ]) {
      expect(nationCamBeforeSend('event', payload)).toBeNull()
    }
    expect(nationCamBeforeSend('event', { url: '/', referrer: {} })).toEqual({
      url: '/',
      referrer: '',
    })
  })
})

describe('trackEvent', () => {
  it('tolerates SSR, missing or partial clients and synchronous failures', () => {
    expect(() => trackEvent('play')).not.toThrow()
    for (const umami of [
      undefined,
      {},
      { track: true },
      {
        track() {
          throw new Error('blocked')
        },
      },
    ]) {
      vi.stubGlobal('window', { umami })
      expect(() => trackEvent('play')).not.toThrow()
    }
  })

  it('forwards the event and handles rejection without returning a promise', () => {
    const track = vi.fn().mockRejectedValue(new Error('offline'))
    vi.stubGlobal('window', { umami: { track } })
    expect(trackEvent('play', { camera: 123 })).toBeUndefined()
    expect(track).toHaveBeenCalledWith('play', { camera: 123 })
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
