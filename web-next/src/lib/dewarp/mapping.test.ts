import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { mapPoint, viewTransform } from './mapping'
import {
  BUILTIN_PROFILES,
  LIMITS,
  PROFILE_NUMBER_KEYS,
  dewarpAspect,
  exportProfile,
  parseProfile,
  profileTable,
  resolveProjection,
} from './projection'
import { shaderUniforms } from './shader'
import type { DewarpProfile, Projection } from './projection'

/**
 * The Go API corrects stills with the same mapping the player's shader runs.
 * Its tests write this file; reading it here is what keeps the two in step.
 *
 * Profiles are data, so each case carries its whole profile: the projection
 * is resolved against it here exactly as the player resolves a camera against
 * a profile fetched from the API. Some cases use profiles that exist nowhere
 * else, so nothing can pass by leaning on the built-in one.
 */
interface Vectors {
  limits: Record<string, { min: number; max: number }>
  builtins: Array<DewarpProfile>
  cases: Array<{
    name: string
    profile: DewarpProfile
    projection: Projection
    resolved: Record<string, number | string>
    aspect: number
    points: Array<{
      u: number
      v: number
      ax: number
      ay: number
      aok: boolean
      bx: number
      by: number
      bok: boolean
      wb: number
    }>
  }>
}

const vectors = JSON.parse(
  readFileSync(
    fileURLToPath(
      new URL(
        '../../../../api/internal/dewarp/testdata/vectors.json',
        import.meta.url,
      ),
    ),
    'utf8',
  ),
) as Vectors

const deg = (r: number) => (r * 180) / Math.PI

describe('dewarp mapping matches the Go implementation', () => {
  it('has cases to check, for more than the built-in profile', () => {
    expect(vectors.cases.length).toBeGreaterThanOrEqual(4)
    const slugs = new Set(vectors.cases.map((c) => c.profile.slug))
    expect(slugs.size).toBeGreaterThanOrEqual(3)
    expect(slugs.has('axis-p3807-pve')).toBe(true)
  })

  for (const c of vectors.cases) {
    describe(c.name, () => {
      const p = resolveProjection(c.projection, profileTable([c.profile]))

      it('accepts the profile as an import would', () => {
        expect(parseProfile(c.profile)).toEqual({ profile: c.profile })
      })

      it('resolves the profile to the same numbers', () => {
        expect(p).not.toBeNull()
        if (!p) return
        const r = c.resolved
        expect(p.sensors).toBe(r.sensors)
        expect(p.panelAspect).toBeCloseTo(r.panel_aspect as number, 9)
        expect(p.focal).toBeCloseTo(r.focal as number, 9)
        expect(p.k1).toBeCloseTo(r.k1 as number, 9)
        expect(p.k2).toBeCloseTo(r.k2 as number, 9)
        expect(p.centerY).toBeCloseTo(r.center_y as number, 9)
        expect(deg(p.spacing)).toBeCloseTo(r.spacing as number, 5)
        expect(deg(p.sensorPitch)).toBeCloseTo(r.sensor_pitch as number, 5)
        expect(deg(p.blend)).toBeCloseTo(r.blend as number, 5)
        expect(deg(p.tilt)).toBeCloseTo(r.tilt as number, 5)
        expect(deg(p.roll)).toBeCloseTo(r.roll as number, 5)
        expect(deg(p.hfov)).toBeCloseTo(r.hfov as number, 5)
        expect(deg(p.vfov)).toBeCloseTo(r.vfov as number, 5)
        expect(deg(p.vshift)).toBeCloseTo(r.vshift as number, 5)
        expect(dewarpAspect(p)).toBeCloseTo(c.aspect, 7)
      })

      it(`maps ${c.points.length} points to the same source positions`, () => {
        if (!p) throw new Error('unresolved')
        for (const pt of c.points) {
          let s = mapPoint(p, pt.u, pt.v)
          const at = `u=${pt.u} v=${pt.v}`
          // Exactly on a seam the two sensors share the point half and
          // half, and which one is called "a" turns on the last bit of
          // atan2. Either order is the same picture.
          if (
            pt.aok &&
            pt.bok &&
            Math.abs(pt.wb - 0.5) < 1e-7 &&
            Math.abs(s.ax - pt.bx) < 1e-7
          ) {
            s = { ...s, ax: s.bx, ay: s.by, bx: s.ax, by: s.ay }
          }
          expect(s.aok, at).toBe(pt.aok)
          expect(s.bok, at).toBe(pt.bok)
          expect(s.wb, at).toBeCloseTo(pt.wb, 7)
          if (pt.aok) {
            expect(s.ax, at).toBeCloseTo(pt.ax, 7)
            expect(s.ay, at).toBeCloseTo(pt.ay, 7)
          }
          if (pt.bok) {
            expect(s.bx, at).toBeCloseTo(pt.bx, 7)
            expect(s.by, at).toBeCloseTo(pt.by, 7)
          }
        }
      })
    })
  }
})

describe('tables copied from the Go package', () => {
  it('has the same built-in fallback profiles', () => {
    expect(BUILTIN_PROFILES).toEqual(vectors.builtins)
  })

  it('has the same range for every number', () => {
    expect(LIMITS).toEqual(vectors.limits)
  })
})

describe('resolveProjection', () => {
  const acme: DewarpProfile = {
    ...BUILTIN_PROFILES[0],
    slug: 'acme-quad',
    label: 'Acme',
    focal: 1.3,
    hfov: 120,
  }

  it('is null (plain video) without a known profile', () => {
    expect(resolveProjection(null)).toBeNull()
    expect(resolveProjection(undefined)).toBeNull()
    expect(resolveProjection({ profile: 'some-future-camera' })).toBeNull()
    expect(resolveProjection({ profile: 'toString' })).toBeNull()
    expect(resolveProjection({ profile: 'constructor' })).toBeNull()
    expect(resolveProjection({} as Projection)).toBeNull()
    // A profile that exists but is not in the table given.
    expect(resolveProjection({ profile: 'acme-quad' })).toBeNull()
    expect(
      resolveProjection({ profile: 'axis-p3807-pve' }, profileTable([acme])),
    ).toBeNull()
  })

  it('falls back to the built-in table when none is given', () => {
    const p = resolveProjection({ profile: 'axis-p3807-pve' })
    expect(p?.sensors).toBe(4)
    expect(p?.focal).toBe(1.08)
  })

  it('uses the numbers of the profile in the table, then the overrides', () => {
    const table = profileTable([...BUILTIN_PROFILES, acme])
    const p = resolveProjection({ profile: 'acme-quad', hfov: 90 }, table)
    expect(p?.focal).toBe(1.3)
    expect(p?.hfov).toBeCloseTo(Math.PI / 2, 12)
    // A stored row replaces the built-in of the same slug.
    const edited = { ...BUILTIN_PROFILES[0], focal: 1.2 }
    expect(
      resolveProjection(
        { profile: 'axis-p3807-pve' },
        profileTable([...BUILTIN_PROFILES, edited]),
      )?.focal,
    ).toBe(1.2)
  })

  it('ignores a non-numeric override rather than producing NaN', () => {
    const p = resolveProjection({
      profile: 'axis-p3807-pve',
      tilt: 'steep' as unknown as number,
    })
    expect(p?.tilt).toBe(0)
  })
})

describe('parseProfile (import and form validation)', () => {
  const good = BUILTIN_PROFILES[0]
  const without = (key: string) => {
    const o: Record<string, unknown> = { ...good }
    delete o[key]
    return o
  }

  it('round-trips an exported file', () => {
    const text = exportProfile({ ...good, builtin: true } as DewarpProfile)
    expect(Object.keys(JSON.parse(text))).toEqual([
      'slug',
      'label',
      ...PROFILE_NUMBER_KEYS,
    ])
    expect(parseProfile(JSON.parse(text))).toEqual({ profile: good })
  })

  it('rejects an unknown field', () => {
    expect(parseProfile({ ...good, tilt: 3 }).error).toMatch(
      /Unknown field: tilt/,
    )
    expect(parseProfile({ ...good, builtin: true }).error).toMatch(
      /Unknown field: builtin/,
    )
  })

  it('rejects a missing field', () => {
    for (const key of ['slug', 'label', ...PROFILE_NUMBER_KEYS]) {
      expect(parseProfile(without(key)).error, key).toMatch(
        new RegExp(`Missing ${key}`),
      )
    }
    expect(parseProfile({ ...good, k1: null }).error).toMatch(/Missing k1/)
  })

  it('rejects a value outside its range, and accepts both ends', () => {
    for (const key of PROFILE_NUMBER_KEYS) {
      const { min, max } = LIMITS[key]
      const below = key === 'sensors' ? min - 1 : min - 0.001
      const above = key === 'sensors' ? max + 1 : max + 0.001
      expect(parseProfile({ ...good, [key]: below }).error, key).toMatch(key)
      expect(parseProfile({ ...good, [key]: above }).error, key).toMatch(key)
      expect(parseProfile({ ...good, [key]: min }).error, key).toBeUndefined()
      expect(parseProfile({ ...good, [key]: max }).error, key).toBeUndefined()
      expect(parseProfile({ ...good, [key]: '1' }).error, key).toMatch(key)
    }
    expect(parseProfile({ ...good, sensors: 2.5 }).error).toMatch(
      /whole number/,
    )
  })

  it('rejects a bad slug or label', () => {
    for (const slug of [
      '',
      'Acme',
      'a b',
      'a/b',
      'a--b',
      '-a',
      'a'.repeat(65),
    ]) {
      expect(parseProfile({ ...good, slug }).error, slug).toMatch(/Slug/)
    }
    for (const label of ['', '  ', ' padded', 'x'.repeat(121), 5]) {
      expect(parseProfile({ ...good, label }).error, String(label)).toMatch(
        /Label/,
      )
    }
  })

  it('rejects anything that is not an object', () => {
    for (const v of [null, [], 'x', 3, [good]]) {
      expect(parseProfile(v).error).toMatch(/JSON object/)
    }
  })
})

describe('mapPoint geometry', () => {
  const p = resolveProjection({ profile: 'axis-p3807-pve' })!
  const n = BUILTIN_PROFILES[0].sensors

  it('reads each sensor head-on from the middle of its own panel', () => {
    for (let i = 0; i < n; i++) {
      // The yaw of sensor i's optical axis, as an output u.
      const u = 0.5 + ((i - (n - 1) / 2) * p.spacing) / p.hfov
      const s = mapPoint(p, u, 0.5)
      expect(s.aok).toBe(true)
      expect(s.ax).toBeCloseTo((i + 0.5) / n, 6)
      expect(s.wb).toBe(0)
    }
  })

  it('cross-fades half and half exactly on a seam', () => {
    const s = mapPoint(p, 0.5, 0.5)
    expect(s.aok && s.bok).toBe(true)
    expect(s.wb).toBeCloseTo(0.5, 9)
  })

  it('is mirror symmetric left to right', () => {
    for (const [u, v] of [
      [0.1, 0.3],
      [0.37, 0.8],
      [0.49, 0.5],
    ]) {
      const a = mapPoint(p, u, v)
      const b = mapPoint(p, 1 - u, v)
      expect(a.aok).toBe(b.aok)
      expect(a.ax).toBeCloseTo(1 - b.ax, 9)
      expect(a.ay).toBeCloseTo(b.ay, 9)
    }
  })

  it('never reads outside the source frame', () => {
    const tilted = resolveProjection({
      profile: 'axis-p3807-pve',
      tilt: -45,
      roll: 4,
    })!
    for (let u = 0; u <= 1; u += 0.05) {
      for (let v = 0; v <= 1; v += 0.05) {
        const s = mapPoint(tilted, u, v)
        if (s.aok) {
          expect(s.ax).toBeGreaterThanOrEqual(0)
          expect(s.ax).toBeLessThanOrEqual(1)
          expect(s.ay).toBeGreaterThanOrEqual(0)
          expect(s.ay).toBeLessThanOrEqual(1)
        }
      }
    }
  })
})

describe('viewTransform (fit, zoom, pan)', () => {
  const none = { zoom: 1, panX: 0, panY: 0 }

  it('is the identity when the picture has the box shape', () => {
    expect(viewTransform(800, 400, 2, 'cover', none)).toEqual({
      sx: 1,
      sy: 1,
      cx: 0.5,
      cy: 0.5,
    })
  })

  it('cover crops the long side of a wide picture', () => {
    // A 2:1 picture in a 16:9 box fills the height; the width overflows.
    const t = viewTransform(1600, 900, 2, 'cover', none)
    expect(t.sy).toBeCloseTo(1, 9)
    expect(t.sx).toBeCloseTo(1600 / 1800, 9)
  })

  it('contain letterboxes it instead (scale > 1 leaves the picture)', () => {
    const t = viewTransform(1600, 900, 2, 'contain', none)
    expect(t.sx).toBeCloseTo(1, 9)
    expect(t.sy).toBeCloseTo(900 / 800, 9)
  })

  it('zoom narrows the window about the centre', () => {
    const t = viewTransform(800, 400, 2, 'cover', { zoom: 4, panX: 0, panY: 0 })
    expect(t.sx).toBeCloseTo(0.25, 9)
    expect(t.cx).toBe(0.5)
  })

  it('pan moves the window the way the CSS transform moved the video', () => {
    // translate(+400px) at 2x in an 800px box is as far right as
    // StreamPlayer's clamp lets the picture go: the box centre then shows
    // the point 200 content px left of the picture centre...
    const t = viewTransform(800, 400, 2, 'cover', {
      zoom: 2,
      panX: 400,
      panY: 0,
    })
    expect(t.cx).toBeCloseTo(0.5 - 200 / 800, 9)
    // ...and the box's left edge sits exactly on the picture's left edge.
    expect((0 - 0.5) * t.sx + t.cx).toBeCloseTo(0, 9)
  })

  it('survives a box with no size', () => {
    expect(viewTransform(0, 0, 2, 'cover', none).sx).toBe(1)
  })
})

describe('shaderUniforms', () => {
  it('packs the params the shader reads', () => {
    const p = resolveProjection({ profile: 'axis-p3807-pve', tilt: 30 })!
    const u = shaderUniforms(p)
    expect(u.out[0]).toBeCloseTo(Math.PI, 9)
    expect(u.out[3]).toBe(4)
    expect(u.rot[2]).toBeCloseTo(0.5, 9)
    expect(u.lens[3]).toBeCloseTo(Math.PI / 4, 9)
    expect(u.panel[3]).toBeCloseTo(16 / 9, 9)
    for (const v of [...u.out, ...u.rot, ...u.lens, ...u.panel, u.blend]) {
      expect(Number.isFinite(v)).toBe(true)
    }
  })
})
