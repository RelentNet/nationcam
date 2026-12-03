import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { mapPoint, viewTransform } from './mapping'
import {
  MAX_SENSORS,
  PROFILES,
  dewarpAspect,
  resolveProjection,
} from './projection'
import { shaderUniforms } from './shader'
import type { Projection } from './projection'

/**
 * The Go API corrects stills with the same mapping the player's shader runs.
 * Its tests write this file; reading it here is what keeps the two in step.
 */
interface Vectors {
  cases: Array<{
    name: string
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
  it('has cases to check', () => {
    expect(vectors.cases.length).toBeGreaterThanOrEqual(4)
  })

  for (const c of vectors.cases) {
    describe(c.name, () => {
      const p = resolveProjection(c.projection)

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
        expect(p.matchColor).toBe(r.match_color)
        const cal = r.sensor_cal as unknown as Array<
          Record<string, number | undefined>
        >
        expect(p.cal.length).toBe(cal.length)
        cal.forEach((want, i) => {
          const got = p.cal[i]
          expect(deg(got.yaw)).toBeCloseTo(want.yaw ?? 0, 5)
          expect(deg(got.pitch)).toBeCloseTo(want.pitch ?? 0, 5)
          expect(deg(got.roll)).toBeCloseTo(want.roll ?? 0, 5)
          expect(got.cx).toBeCloseTo(want.cx ?? 0, 9)
          expect(got.cy).toBeCloseTo(want.cy ?? 0, 9)
          expect(got.scale).toBeCloseTo(want.scale ?? 0, 9)
        })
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

describe('resolveProjection', () => {
  it('is null (plain video) without a known profile', () => {
    expect(resolveProjection(null)).toBeNull()
    expect(resolveProjection(undefined)).toBeNull()
    expect(resolveProjection({ profile: 'some-future-camera' })).toBeNull()
    expect(resolveProjection({ profile: 'toString' })).toBeNull()
    expect(resolveProjection({} as Projection)).toBeNull()
  })

  it('ignores a non-numeric override rather than producing NaN', () => {
    const p = resolveProjection({
      profile: 'axis-p3807-pve',
      tilt: 'steep' as unknown as number,
    })
    expect(p?.tilt).toBe(0)
  })
})

describe('mapPoint geometry', () => {
  // Ideal sensors: the shared geometry without the unit's own calibration.
  const p = resolveProjection({
    profile: 'axis-p3807-pve',
    sensor_cal: [{}, {}, {}, {}],
  })!
  const n = PROFILES['axis-p3807-pve'].sensors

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
    expect(u.panel[0]).toBeCloseTo(p.sensorPitch, 9)
    // One vec4 per sensor slot, the profile's four filled in, the rest zero.
    expect(u.calA.length).toBe(MAX_SENSORS * 4)
    expect(u.calB.length).toBe(MAX_SENSORS * 4)
    expect(u.calA.slice(0, 4)).toEqual([
      p.cal[0].yaw,
      p.cal[0].pitch,
      p.cal[0].roll,
      p.cal[0].scale,
    ])
    expect(u.calA.slice(16).every((v) => v === 0)).toBe(true)
    for (const v of [
      ...u.out,
      ...u.rot,
      ...u.lens,
      ...u.panel,
      ...u.calA,
      ...u.calB,
      u.blend,
    ]) {
      expect(Number.isFinite(v)).toBe(true)
    }

    const own = resolveProjection({
      profile: 'axis-p3807-pve',
      sensor_cal: [{}, { cx: 0.01, cy: -0.02 }, {}, {}],
    })!
    expect(shaderUniforms(own).calB.slice(4, 6)).toEqual([0.01, -0.02])
    expect(shaderUniforms(own).calA.slice(0, 4)).toEqual([0, 0, 0, 0])
    // A list of the wrong length is ignored in favour of the profile's.
    const bad = resolveProjection({
      profile: 'axis-p3807-pve',
      sensor_cal: [{ yaw: 5 }],
    })!
    expect(bad.cal).toEqual(p.cal)
  })
})
