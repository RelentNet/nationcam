import { afterEach, describe, expect, it, vi } from 'vitest'
import { initSentry, scrubEvent, scrubText } from './sentry'

vi.mock('@sentry/browser', () => ({
  init: vi.fn(),
  captureException: vi.fn(),
  eventFiltersIntegration: vi.fn(),
  globalHandlersIntegration: vi.fn(),
  linkedErrorsIntegration: vi.fn(),
  dedupeIntegration: vi.fn(),
}))

describe('scrubText', () => {
  it('cuts query strings and fragments from URLs and paths', () => {
    expect(
      scrubText('GET https://nationcam.com/callback?code=abc&state=xyz failed'),
    ).toBe('GET https://nationcam.com/callback failed')
    expect(scrubText('/api/hls/5/index.m3u8?exp=1&sig=deadbeef')).toBe(
      '/api/hls/5/index.m3u8',
    )
    expect(scrubText('https://nationcam.com/invite#t=secret')).toBe(
      'https://nationcam.com/invite',
    )
    expect(scrubText('/?code=abc')).toBe('/')
    expect(scrubText('/callback?state=a)b&code=secret')).toBe('/callback')
  })

  it('removes camera credentials before stripping the query', () => {
    expect(scrubText('rtsp://admin:secret@camera:554/live')).toBe(
      'rtsp://[redacted]@camera:554/live',
    )
    expect(scrubText('rtsps://user:p%40ss@192.0.2.1/live?key=abc')).toBe(
      'rtsps://[redacted]@192.0.2.1/live',
    )
  })

  it('redacts tokens and email addresses', () => {
    expect(scrubText('Authorization: Bearer abc.def-123')).toBe(
      'Authorization: Bearer [redacted]',
    )
    expect(scrubText('token eyJhbGci.eyJzdWIi.sig-1 expired')).toBe(
      'token [redacted] expired',
    )
    expect(scrubText('key nc_live_abc123 and nc_site_xyz')).toBe(
      'key [redacted] and [redacted]',
    )
    expect(scrubText('invite sent to jo.doe+x@example.com')).toBe(
      'invite sent to [redacted]',
    )
  })

  it('leaves ordinary messages alone', () => {
    const msg = 'Minified React error #418; camera 42 not found. Why?'
    expect(scrubText(msg)).toBe(msg)
  })
})

describe('scrubEvent', () => {
  it('drops user, request, extra and breadcrumbs and redacts the error', () => {
    const event = scrubEvent({
      user: { id: 'u1', email: 'a@b.co' },
      request: {
        url: 'https://nationcam.com/callback?code=abc',
        headers: { Referer: 'https://nationcam.com/invite#t=secret' },
      },
      extra: { token: 'nc_live_abc' },
      breadcrumbs: [{ category: 'fetch', data: { url: '/x?sig=1' } }],
      message: 'at /invite#t=secret',
      exception: {
        values: [
          {
            type: 'TypeError',
            value: 'fetch /api/hls/5/seg.ts?exp=1&sig=2 failed',
            stacktrace: {
              frames: [
                {
                  filename: 'https://nationcam.com/callback?code=abc',
                  abs_path: 'https://nationcam.com/callback?code=abc',
                  lineno: 3,
                },
              ],
            },
          },
        ],
      },
    })
    expect(event).toEqual({
      message: 'at /invite',
      exception: {
        values: [
          {
            type: 'TypeError',
            value: 'fetch /api/hls/5/seg.ts failed',
            stacktrace: {
              frames: [
                {
                  filename: 'https://nationcam.com/callback',
                  abs_path: 'https://nationcam.com/callback',
                  lineno: 3,
                },
              ],
            },
          },
        ],
      },
    })
  })
})

describe('initSentry', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.clearAllMocks()
  })

  it('loads nothing without a DSN', async () => {
    expect(await initSentry()).toBeNull()
  })

  it.each([
    [' stable ', 'abc123', 'stable'],
    ['  ', ' abc123 ', 'abc123'],
    ['', '', undefined],
  ])('uses release %j and commit %j', async (release, commit, expected) => {
    vi.resetModules()
    vi.stubEnv('SSR', false)
    vi.stubEnv('VITE_SENTRY_DSN', 'mock')
    vi.stubEnv('VITE_SENTRY_RELEASE', release)
    vi.stubEnv('VITE_SOURCE_COMMIT', commit)
    const { initSentry } = await import('./sentry')
    const { init } = await import('@sentry/browser')
    await initSentry()
    expect(init).toHaveBeenCalledOnce()
    const options = vi.mocked(init).mock.calls[0][0]
    if (expected) expect(options).toHaveProperty('release', expected)
    else expect(options).not.toHaveProperty('release')
  })
})
