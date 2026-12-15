import { describe, expect, it } from 'vitest'
import {
  DEFAULT_ANALYTICS_URL,
  DEFAULT_COMMAND_URL,
  DEFAULT_ERRORS_URL,
  adIsRunning,
  authentikAdminUrl,
  fleetSnapshot,
  resolveOpsLinks,
  usesLogtoFallback,
} from './adminOps'
import { resolveAuthConfig } from './authConfig'

const AUTHENTIK = 'https://id.nationcam.com/application/o/nationcam/'

describe('authentikAdminUrl', () => {
  it('takes the issuer origin for Authentik issuers', () => {
    expect(authentikAdminUrl(AUTHENTIK)).toBe(
      'https://id.nationcam.com/if/admin/',
    )
    expect(
      authentikAdminUrl('https://sso.example.com:8443/application/o/nc/'),
    ).toBe('https://sso.example.com:8443/if/admin/')
  })

  it('is null for empty, invalid, non-http or non-Authentik issuers', () => {
    expect(authentikAdminUrl('')).toBeNull()
    expect(authentikAdminUrl(null)).toBeNull()
    expect(authentikAdminUrl(undefined)).toBeNull()
    expect(authentikAdminUrl('not a url')).toBeNull()
    expect(authentikAdminUrl('javascript:alert(1)')).toBeNull()
    expect(
      authentikAdminUrl('https:id.nationcam.com/application/o/nc/'),
    ).toBeNull()
    expect(authentikAdminUrl('https://accounts.google.com')).toBeNull()
  })
})

describe('resolveOpsLinks', () => {
  it('links Authentik when the build signs in through it', () => {
    const config = resolveAuthConfig({ VITE_AUTH_AUTHORITY: AUTHENTIK })
    expect(usesLogtoFallback(config)).toBe(false)
    expect(resolveOpsLinks(config, {})).toEqual({
      identityAdmin: 'https://id.nationcam.com/if/admin/',
      command: DEFAULT_COMMAND_URL,
      errors: DEFAULT_ERRORS_URL,
      analytics: DEFAULT_ANALYTICS_URL,
    })
  })

  it('has no identity link on the Logto fallback', () => {
    const config = resolveAuthConfig({
      VITE_LOGTO_ENDPOINT: 'https://auth.nationcam.com',
    })
    expect(usesLogtoFallback(config)).toBe(true)
    expect(resolveOpsLinks(config, {}).identityAdmin).toBeNull()
  })

  it('omits identityAdmin for unparseable or non-Authentik authorities', () => {
    const bad = resolveAuthConfig({ VITE_AUTH_AUTHORITY: 'nope' })
    expect(resolveOpsLinks(bad, {}).identityAdmin).toBeNull()
    const google = resolveAuthConfig({
      VITE_AUTH_AUTHORITY: 'https://accounts.google.com',
    })
    expect(resolveOpsLinks(google, {}).identityAdmin).toBeNull()
  })

  it('uses env overrides only when they are valid http(s):// URLs', () => {
    const config = resolveAuthConfig({ VITE_AUTH_AUTHORITY: AUTHENTIK })
    expect(
      resolveOpsLinks(config, {
        VITE_COMMAND_URL: ' https://cmd.example.com ',
        VITE_ERRORS_URL: 'https://glitch.example.com/org/1/',
      }),
    ).toMatchObject({
      command: 'https://cmd.example.com/',
      errors: 'https://glitch.example.com/org/1/',
    })
    expect(
      resolveOpsLinks(config, {
        VITE_COMMAND_URL: 'https:cmd.example.com',
        VITE_ERRORS_URL: 'x',
      }),
    ).toMatchObject({
      command: DEFAULT_COMMAND_URL,
      errors: DEFAULT_ERRORS_URL,
    })
  })
})

describe('fleetSnapshot', () => {
  const now = Date.parse('2026-12-14T12:00:00Z')

  it('counts cameras, streams and running ads', () => {
    const snap = fleetSnapshot(
      [
        { status: 'active' },
        { status: 'active' },
        { status: 'paused' },
        { status: 'inactive' },
        { status: 'pending' },
        { status: 'rejected' },
      ],
      [{ status: 'running' }, { status: 'failed' }],
      [
        { enabled: true, starts_at: null, ends_at: null },
        { enabled: false, starts_at: null, ends_at: null },
      ],
      now,
    )
    expect(snap).toEqual({
      camerasActive: 2,
      camerasDown: 2,
      camerasPending: 1,
      streamsRunning: 1,
      streamsTotal: 2,
      adsRunning: 1,
    })
  })

  it('respects an ad window', () => {
    const ad = (starts_at: string | null, ends_at: string | null) => ({
      enabled: true,
      starts_at,
      ends_at,
    })
    expect(adIsRunning(ad('2026-12-15T00:00:00Z', null), now)).toBe(false)
    expect(adIsRunning(ad(null, '2026-12-14T12:00:00Z'), now)).toBe(false)
    expect(
      adIsRunning(ad('2026-12-01T00:00:00Z', '2026-12-31T00:00:00Z'), now),
    ).toBe(true)
  })
})
