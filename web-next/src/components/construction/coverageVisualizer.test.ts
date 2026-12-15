import { describe, expect, it } from 'vitest'
import {
  DENSITY_SEGMENTS,
  DEPLOYMENT_BADGES,
  coverageSpec,
  densityFor,
} from './CoverageVisualizer'
import { styles } from '@/lib/constructionPricing'

/** Camera model numbers (a letter or two, then four digits) never reach the page. */
const MODEL_NUMBER = /\b[A-Z]{1,2}\d{4}\b|\baxis\b/i

describe('coverage blueprint spec', () => {
  const all = styles.flatMap((s) =>
    s.resolutions.map((r) => ({ s, r, spec: coverageSpec(s.id, r.id) })),
  )

  it('covers every style and resolution with valid figures', () => {
    expect(all.length).toBe(
      styles.reduce((n, s) => n + s.resolutions.length, 0),
    )
    for (const { r, spec } of all) {
      expect(spec.fov).toBeGreaterThan(0)
      expect(spec.fov).toBeLessThanOrEqual(360)
      expect(spec.reachFt).toBeGreaterThan(0)
      expect(spec.resolution).toBe(r.label)
      expect(spec.density).toBeGreaterThanOrEqual(1)
      expect(spec.density).toBeLessThanOrEqual(DENSITY_SEGMENTS)
      expect(spec.bestUse.length).toBeGreaterThan(0)
    }
  })

  it('gives each style its own field of view', () => {
    const fov = (id: (typeof styles)[number]['id']) =>
      coverageSpec(id, '').fovLabel
    expect(fov('fixed')).toBe('90° Fixed')
    expect(fov('panoramic')).toBe('180° Panoramic')
    expect(fov('ptz')).toBe('360° Pan-Tilt-Zoom')
    expect(fov('ultra')).toBe('110° Stills Detail')
  })

  it('falls back to the style default for an unknown resolution', () => {
    for (const s of styles) {
      expect(coverageSpec(s.id, 'nope').resolution).toBe(s.resolutions[0].label)
    }
  })

  it('lights the detail meter by megapixels', () => {
    expect(densityFor('2 MP (1080p)')).toBe(2)
    expect(densityFor('2 MP, 10x zoom')).toBe(2)
    expect(densityFor('4 MP')).toBe(3)
    expect(densityFor('7 MP')).toBe(3)
    expect(densityFor('8 MP (4K)')).toBe(4)
    expect(densityFor('13 MP')).toBe(4)
    expect(densityFor('41 MP')).toBe(5)
    expect(densityFor('61 MP')).toBe(5)
    // More pixels never lights fewer segments.
    for (const s of styles) {
      const d = s.resolutions.map((r) => densityFor(r.label))
      expect(d).toEqual([...d].sort((a, b) => a - b))
    }
  })

  it('never names a camera model', () => {
    for (const { spec } of all) {
      for (const text of [
        spec.fovLabel,
        spec.bestUse,
        spec.reachLabel,
        spec.resolution,
      ]) {
        expect(text).not.toMatch(MODEL_NUMBER)
      }
    }
    for (const b of DEPLOYMENT_BADGES) expect(b).not.toMatch(MODEL_NUMBER)
  })
})
