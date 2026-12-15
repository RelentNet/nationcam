import { describe, expect, it } from 'vitest'
import {
  isAdFreeSurface,
  isAdminSurface,
  isAppSurface,
  isEmbedSurface,
  isWorkspaceSurface,
} from '@/routes/__root'

describe('root surfaces', () => {
  it('match whatever the case of the address', () => {
    expect(isAdFreeSurface('/Pricing')).toBe(true)
    expect(isAdFreeSurface('/CONSTRUCTION/')).toBe(true)
    expect(isAdFreeSurface('/Free-Camera')).toBe(true)
    expect(isAppSurface('/Dashboard/overwatch')).toBe(true)
    expect(isAdminSurface('/ADMIN')).toBe(true)
    expect(isWorkspaceSurface('/Dashboard')).toBe(true)
    expect(isWorkspaceSurface('/admin/')).toBe(true)
    expect(isEmbedSurface('/Embed/a/b/c')).toBe(true)
  })

  it('leave other pages alone', () => {
    expect(isAdFreeSurface('/pricingx')).toBe(false)
    expect(isAdFreeSurface('/locations')).toBe(false)
    expect(isWorkspaceSurface('/dashboards')).toBe(false)
    expect(isWorkspaceSurface('/about')).toBe(false)
  })
})
