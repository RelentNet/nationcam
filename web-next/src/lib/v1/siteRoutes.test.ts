import { describe, expect, it } from 'vitest'
import { isSitePath } from '@/lib/v1/siteRoutes'

describe('isSitePath', () => {
  it('forwards the catalogue reads', () => {
    for (const path of [
      '/catalogue/states',
      '/catalogue/states/louisiana',
      '/catalogue/states/louisiana/locations',
      '/catalogue/locations/lake-charles',
      '/catalogue/locations/lake-charles/weather',
      '/catalogue/locations/lake-charles/conditions',
      '/catalogue/locations/lake-charles/lightning',
      '/catalogue/locations/lake-charles/alerts',
      '/catalogue/cameras',
      '/catalogue/cameras/louisiana/lake-charles/marina-cam-2',
      '/catalogue/cameras/louisiana/lake-charles/marina-cam-2/frames',
      '/catalogue/cameras/louisiana/lake-charles/marina-cam-2/frames/days',
      '/catalogue/posts',
      '/catalogue/posts/a-note',
      '/catalogue/events',
      '/catalogue/audio-stations',
      '/catalogue/ads/next',
      '/catalogue/ads/banner',
    ]) {
      expect(isSitePath('GET', path), path).toBe(true)
    }
  })

  it('forwards the billing config and nothing else of billing', () => {
    expect(isSitePath('GET', '/billing/config')).toBe(true)
    expect(isSitePath('POST', '/billing/config')).toBe(false)
    expect(isSitePath('POST', '/billing/stripe/webhook')).toBe(false)
    expect(isSitePath('GET', '/billing/stripe/webhook')).toBe(false)
    expect(isSitePath('GET', '/billing/config/x')).toBe(false)
    expect(isSitePath('GET', '/accounts/1/billing')).toBe(false)
    expect(isSitePath('POST', '/accounts/1/billing/checkout')).toBe(false)
    expect(isSitePath('POST', '/accounts/1/billing/portal')).toBe(false)
    expect(isSitePath('POST', '/accounts/1/billing/sync')).toBe(false)
  })

  it('forwards only the two public writes', () => {
    expect(isSitePath('POST', '/catalogue/ads/12/impression')).toBe(true)
    expect(isSitePath('POST', '/catalogue/submissions')).toBe(true)
    expect(isSitePath('POST', '/catalogue/ads/abc/impression')).toBe(false)
    expect(isSitePath('POST', '/catalogue/states')).toBe(false)
    expect(isSitePath('GET', '/catalogue/submissions')).toBe(false)
    expect(isSitePath('PUT', '/catalogue/submissions')).toBe(false)
    expect(isSitePath('DELETE', '/catalogue/posts/a-note')).toBe(false)
  })

  it('refuses everything outside the catalogue', () => {
    for (const path of [
      '',
      '/',
      '/credential',
      '/accounts',
      '/accounts/1/cameras',
      '/cameras/1',
      '/staff/cameras',
      '/states',
      '/openapi.json',
      '/mcp',
      '/catalogue',
      '/catalogue/',
      '/catalogue/unknown',
      '/catalogue/states/',
      '/catalogue/states/a/b/c',
    ]) {
      expect(isSitePath('GET', path), path).toBe(false)
    }
  })

  it('never matches a path that could leave the catalogue', () => {
    for (const path of [
      '/catalogue/states/..',
      '/catalogue/states/../../staff/cameras',
      '/catalogue/posts/..%2f..%2fstaff',
      '/catalogue/posts/a%2Fb',
      '/catalogue/locations/a\\b',
      '/catalogue/locations/.hidden',
      '/catalogue//states',
      '/catalogue/posts/a?b',
    ]) {
      expect(isSitePath('GET', path), path).toBe(false)
    }
  })
})
