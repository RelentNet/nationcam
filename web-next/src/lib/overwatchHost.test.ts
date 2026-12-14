import { describe, expect, it } from 'vitest'
import {
  OVERWATCH_PATH,
  afterSignInPath,
  isOverwatchHost,
  overwatchRedirect,
} from '@/lib/overwatchHost'

describe('isOverwatchHost', () => {
  it('matches the exact host, whatever the case, port or trailing dot', () => {
    expect(isOverwatchHost('overwatch.nationcam.com')).toBe(true)
    expect(isOverwatchHost('Overwatch.NationCam.COM')).toBe(true)
    expect(isOverwatchHost('overwatch.nationcam.com:443')).toBe(true)
    expect(isOverwatchHost('overwatch.nationcam.com.')).toBe(true)
    expect(isOverwatchHost(' overwatch.nationcam.com ')).toBe(true)
  })

  it('refuses every other host', () => {
    expect(isOverwatchHost('nationcam.com')).toBe(false)
    expect(isOverwatchHost('www.nationcam.com')).toBe(false)
    expect(isOverwatchHost('localhost')).toBe(false)
    expect(isOverwatchHost('localhost:3000')).toBe(false)
    expect(isOverwatchHost('overwatch.localhost')).toBe(false)
    expect(isOverwatchHost('overwatch.nationcam.com.evil.example')).toBe(false)
    expect(isOverwatchHost('evil-overwatch.nationcam.com')).toBe(false)
    expect(isOverwatchHost('x.overwatch.nationcam.com')).toBe(false)
    expect(isOverwatchHost('overwatch.nationcam.com@evil.example')).toBe(false)
    expect(isOverwatchHost('overwatch.nationcam.com/evil')).toBe(false)
    expect(isOverwatchHost('overwatch.nationcam.com, evil.example')).toBe(false)
    expect(isOverwatchHost('')).toBe(false)
    expect(isOverwatchHost(null)).toBe(false)
    expect(isOverwatchHost(undefined)).toBe(false)
  })
})

describe('afterSignInPath', () => {
  it('lands on the wall on the Overwatch address, the dashboard elsewhere', () => {
    expect(afterSignInPath('overwatch.nationcam.com', false)).toBe(
      OVERWATCH_PATH,
    )
    expect(afterSignInPath('nationcam.com', false)).toBe('/dashboard')
    expect(afterSignInPath('localhost', false)).toBe('/dashboard')
  })

  it('goes back to the setup checklist when a plan is parked', () => {
    expect(afterSignInPath('nationcam.com', false, true)).toBe(
      '/dashboard/start',
    )
    expect(afterSignInPath('overwatch.nationcam.com', false, true)).toBe(
      '/dashboard/start',
    )
    // An invite still wins.
    expect(afterSignInPath('nationcam.com', true, true)).toBe('/invite')
  })

  it('lets a parked invite win on either address', () => {
    expect(afterSignInPath('overwatch.nationcam.com', true)).toBe('/invite')
    expect(afterSignInPath('nationcam.com', true)).toBe('/invite')
  })
})

describe('overwatchRedirect', () => {
  it('redirects only GET or HEAD of / on the Overwatch address', () => {
    expect(overwatchRedirect('overwatch.nationcam.com', 'GET', '/')).toBe(
      OVERWATCH_PATH,
    )
    expect(overwatchRedirect('overwatch.nationcam.com:443', 'HEAD', '/')).toBe(
      OVERWATCH_PATH,
    )
    expect(overwatchRedirect('overwatch.nationcam.com', 'POST', '/')).toBeNull()
    expect(
      overwatchRedirect('overwatch.nationcam.com', 'GET', '/dashboard'),
    ).toBeNull()
    expect(
      overwatchRedirect('overwatch.nationcam.com', 'GET', '/api/v1/plans'),
    ).toBeNull()
    expect(overwatchRedirect('nationcam.com', 'GET', '/')).toBeNull()
    expect(
      overwatchRedirect('overwatch.nationcam.com.evil.example', 'GET', '/'),
    ).toBeNull()
  })
})
