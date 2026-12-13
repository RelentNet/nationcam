import { describe, expect, it } from 'vitest'
import {
  claimHasValue,
  needsRenewal,
  resolveAuthConfig,
  tokenClaims,
  tokenIsAdmin,
} from './authConfig'

function jwt(claims: Record<string, unknown>): string {
  const part = (v: unknown) =>
    Buffer.from(JSON.stringify(v)).toString('base64url')
  return `${part({ alg: 'RS256' })}.${part(claims)}.sig`
}

describe('resolveAuthConfig', () => {
  it('targets Logto from the old variables when no authority is set', () => {
    expect(
      resolveAuthConfig({
        VITE_LOGTO_ENDPOINT: 'https://auth.nationcam.com',
        VITE_LOGTO_APP_ID: 'app123',
        VITE_LOGTO_API_RESOURCE: 'https://api.nationcam.com',
      }),
    ).toEqual({
      authority: 'https://auth.nationcam.com/oidc',
      clientId: 'app123',
      scopes: 'openid profile email offline_access admin',
      resource: 'https://api.nationcam.com',
      prompt: 'consent',
      adminClaim: 'scope',
      adminValue: 'admin',
      accountUrl: 'https://auth.nationcam.com/account',
    })
  })

  it('keeps the old defaults when nothing is set, and trims a slash', () => {
    const bare = resolveAuthConfig({})
    expect(bare.authority).toBe('http://localhost:3301/oidc')
    expect(bare.clientId).toBe('')
    expect(bare.resource).toBe('https://api.nationcam.com')
    expect(
      resolveAuthConfig({ VITE_LOGTO_ENDPOINT: 'https://a.example/' })
        .authority,
    ).toBe('https://a.example/oidc')
  })

  it('treats an empty authority as unset (docker build args default to "")', () => {
    const cfg = resolveAuthConfig({
      VITE_AUTH_AUTHORITY: '',
      VITE_AUTH_CLIENT_ID: '',
      VITE_AUTH_SCOPES: '',
      VITE_AUTH_RESOURCE: '',
      VITE_AUTH_ADMIN_CLAIM: '',
      VITE_AUTH_ADMIN_VALUE: '',
      VITE_LOGTO_ENDPOINT: 'https://auth.nationcam.com',
      VITE_LOGTO_APP_ID: 'app123',
    })
    expect(cfg.authority).toBe('https://auth.nationcam.com/oidc')
    expect(cfg.clientId).toBe('app123')
    expect(cfg.scopes).toBe('openid profile email offline_access admin')
    expect(cfg.adminClaim).toBe('scope')
    expect(cfg.adminValue).toBe('admin')
  })

  it('uses the VITE_AUTH_* variables for any other provider', () => {
    expect(
      resolveAuthConfig({
        VITE_AUTH_AUTHORITY:
          'https://id.nationcam.com/application/o/nationcam/',
        VITE_AUTH_CLIENT_ID: 'client-abc',
        VITE_AUTH_SCOPES: 'openid profile email offline_access nationcam',
        VITE_AUTH_ADMIN_CLAIM: 'groups',
        VITE_AUTH_ADMIN_VALUE: 'nationcam-staff',
        // Ignored once an authority is set.
        VITE_LOGTO_ENDPOINT: 'https://auth.nationcam.com',
        VITE_LOGTO_APP_ID: 'app123',
        VITE_LOGTO_API_RESOURCE: 'https://api.nationcam.com',
      }),
    ).toEqual({
      authority: 'https://id.nationcam.com/application/o/nationcam/',
      clientId: 'client-abc',
      scopes: 'openid profile email offline_access nationcam',
      resource: null,
      prompt: null,
      adminClaim: 'groups',
      adminValue: 'nationcam-staff',
      accountUrl: null,
    })
  })

  it('defaults scopes and the admin claim, and passes a resource through', () => {
    const cfg = resolveAuthConfig({
      VITE_AUTH_AUTHORITY: 'https://id.example.com',
      VITE_AUTH_CLIENT_ID: 'c',
      VITE_AUTH_RESOURCE: 'https://api.example.com',
      VITE_AUTH_ACCOUNT_URL: 'https://id.example.com/me',
    })
    expect(cfg.scopes).toBe('openid profile email offline_access')
    expect(cfg.resource).toBe('https://api.example.com')
    expect(cfg.adminClaim).toBe('scope')
    expect(cfg.adminValue).toBe('admin')
    expect(cfg.accountUrl).toBe('https://id.example.com/me')
  })
})

describe('admin claim', () => {
  const scope = { adminClaim: 'scope', adminValue: 'admin' }
  const groups = { adminClaim: 'groups', adminValue: 'nationcam-staff' }

  it('reads a space-delimited string claim', () => {
    expect(tokenIsAdmin(jwt({ scope: 'openid admin' }), scope)).toBe(true)
    expect(tokenIsAdmin(jwt({ scope: 'openid administrator' }), scope)).toBe(
      false,
    )
    expect(tokenIsAdmin(jwt({ scope: '' }), scope)).toBe(false)
  })

  it('reads an array claim', () => {
    expect(
      tokenIsAdmin(jwt({ groups: ['customers', 'nationcam-staff'] }), groups),
    ).toBe(true)
    expect(tokenIsAdmin(jwt({ groups: ['customers'] }), groups)).toBe(false)
    expect(tokenIsAdmin(jwt({ groups: [] }), groups)).toBe(false)
  })

  it('only looks at the configured claim', () => {
    expect(tokenIsAdmin(jwt({ scope: 'nationcam-staff' }), groups)).toBe(false)
    expect(tokenIsAdmin(jwt({ groups: ['admin'] }), scope)).toBe(false)
  })

  it('fails closed on a missing, opaque or malformed token or claim', () => {
    expect(tokenIsAdmin(null, scope)).toBe(false)
    expect(tokenIsAdmin('', scope)).toBe(false)
    expect(tokenIsAdmin('opaque-token', scope)).toBe(false)
    expect(tokenIsAdmin('a.!!!.c', scope)).toBe(false)
    expect(tokenIsAdmin(jwt({}), scope)).toBe(false)
    expect(tokenIsAdmin(jwt({ scope: 7 }), scope)).toBe(false)
    expect(tokenIsAdmin(jwt({ scope: { admin: true } }), scope)).toBe(false)
  })

  it('matches a value with spaces as the API does', () => {
    expect(claimHasValue(['NationCam Staff'], 'NationCam Staff')).toBe(true)
    expect(claimHasValue('NationCam Staff', 'NationCam Staff')).toBe(true)
    expect(claimHasValue(['NationCam', 'Staff'], 'NationCam Staff')).toBe(false)
    expect(claimHasValue('a  b ', 'b')).toBe(true)
    expect(claimHasValue(['a', 1, null], 'b')).toBe(false)
    expect(claimHasValue('admin', '')).toBe(false)
    expect(claimHasValue(undefined, 'admin')).toBe(false)
  })

  it('tokenClaims decodes UTF-8 and rejects non-objects', () => {
    expect(tokenClaims(jwt({ name: 'Zoë' }))).toEqual({ name: 'Zoë' })
    expect(tokenClaims('x.bnVsbA.y')).toBeNull()
  })
})

describe('needsRenewal', () => {
  const now = 1_700_000_000_000
  const at = (s: number) => now / 1000 + s

  it('renews within 60 seconds of expiry and after it', () => {
    expect(needsRenewal(at(600), now)).toBe(false)
    expect(needsRenewal(at(61), now)).toBe(false)
    expect(needsRenewal(at(60), now)).toBe(true)
    expect(needsRenewal(at(-5), now)).toBe(true)
  })

  it('uses a token with no known expiry as it is', () => {
    expect(needsRenewal(undefined, now)).toBe(false)
    expect(needsRenewal(null, now)).toBe(false)
  })
})
