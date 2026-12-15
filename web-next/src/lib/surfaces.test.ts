import { describe, expect, it } from 'vitest'
import {
  isAdFreeSurface,
  isAdminSurface,
  isAppSurface,
  isEmbedSurface,
  isWorkspaceSurface,
} from '@/routes/__root'

describe('root surfaces', () => {
  it.each([
    '/Pricing',
    '/CONSTRUCTION/',
    '/Free-Camera',
    '/contact',
    '/Contact',
    '/about',
    '/About',
    '/developers',
    '/Developers',
    '/privacy',
    '/Privacy',
    '/terms',
    '/Terms',
  ])('keeps %s ad-free', (pathname) => {
    expect(isAdFreeSurface(pathname)).toBe(true)
  })

  it.each([
    '/',
    '/locations',
    '/locations/louisiana',
    '/cameras/popular',
    '/events',
    '/notes',
  ])('keeps ads on %s', (pathname) => {
    expect(isAdFreeSurface(pathname)).toBe(false)
  })

  it('matches app and embed routes regardless of case', () => {
    expect(isAppSurface('/Dashboard/overwatch')).toBe(true)
    expect(isAdminSurface('/ADMIN')).toBe(true)
    expect(isWorkspaceSurface('/Dashboard')).toBe(true)
    expect(isWorkspaceSurface('/admin/')).toBe(true)
    expect(isEmbedSurface('/Embed/a/b/c')).toBe(true)
  })

  it('leave other pages alone', () => {
    expect(isAdFreeSurface('/pricingx')).toBe(false)
    expect(isWorkspaceSurface('/dashboards')).toBe(false)
    expect(isWorkspaceSurface('/about')).toBe(false)
  })
})
