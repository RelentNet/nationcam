import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  GAIN_BANDS,
  GAIN_COLS,
  blendGainMaps,
  gainAt,
  gainMapFromPairs,
  gainTexture,
  seamPairs,
  unitGainMap,
} from './colour'
import { resolveProjection } from './projection'
import type { SeamPair } from './colour'
import type { Projection } from './projection'

/**
 * `colour.json` is written by the Go tests (`go test ./internal/dewarp
 * -update`): the seam sample grid and the gains measured from a picture
 * defined by a formula. The same sums here must give the same numbers.
 */
interface ColourFile {
  projection: Projection
  panel_gains: Array<[number, number, number]>
  pairs: number
  first_pair: SeamPair
  last_pair: SeamPair
  gains: Array<number>
}

const file = JSON.parse(
  readFileSync(
    fileURLToPath(
      new URL(
        '../../../../api/internal/dewarp/testdata/colour.json',
        import.meta.url,
      ),
    ),
    'utf8',
  ),
) as ColourFile

const params = resolveProjection(file.projection)!

function sample(x: number, y: number): [number, number, number] {
  const panel = Math.min(Math.max(Math.floor(x * 4), 0), 3)
  const base = 100 + 60 * y + 20 * Math.sin(40 * x)
  const k = file.panel_gains[panel]
  return [base * k[0], base * k[1], base * k[2]]
}

describe('colour matching matches the Go implementation', () => {
  const pairs = seamPairs(params)

  it('samples the same seam grid', () => {
    expect(pairs.length).toBe(file.pairs)
    for (const [got, want] of [
      [pairs[0], file.first_pair],
      [pairs[pairs.length - 1], file.last_pair],
    ] as const) {
      expect(got.seam).toBe(want.seam)
      expect(got.lx).toBeCloseTo(want.lx, 8)
      expect(got.ly).toBeCloseTo(want.ly, 8)
      expect(got.rx).toBeCloseTo(want.rx, 8)
      expect(got.ry).toBeCloseTo(want.ry, 8)
    }
  })

  it('measures the same gains', () => {
    const g = gainMapFromPairs(pairs, params.sensors, sample)
    let k = 0
    for (let b = 0; b < GAIN_BANDS; b++) {
      for (let i = 0; i < 2 * params.sensors; i++) {
        for (let c = 0; c < 3; c++) {
          expect(g[(b * GAIN_COLS + i) * 3 + c]).toBeCloseTo(file.gains[k], 6)
          k++
        }
      }
    }
    expect(k).toBe(file.gains.length)
  })
})

describe('gain map', () => {
  it('leaves sensors that agree alone', () => {
    const g = gainMapFromPairs(seamPairs(params), params.sensors, () => [
      128, 128, 128,
    ])
    expect(Array.from(g).every((v) => v === 1)).toBe(true)
  })

  it('ignores a seam it cannot measure', () => {
    // Black on one side: no usable pair, no correction.
    const g = gainMapFromPairs(seamPairs(params), params.sensors, (x) =>
      x < 0.25 ? [0, 0, 0] : [128, 128, 128],
    )
    expect(Array.from(g).every((v) => v === 1)).toBe(true)
  })

  it('ramps across a sensor and clamps outside it', () => {
    const g = unitGainMap()
    for (let b = 0; b < GAIN_BANDS; b++) {
      for (let c = 0; c < 3; c++) {
        g[(b * GAIN_COLS + 2) * 3 + c] = 1.2 // sensor 1, left seam
        g[(b * GAIN_COLS + 3) * 3 + c] = 0.8 // sensor 1, right seam
      }
    }
    expect(gainAt(g, 1, -1, 0.4)[0]).toBeCloseTo(1.2, 6)
    expect(gainAt(g, 1, 0.5, 0.4)[0]).toBeCloseTo(1.0, 6)
    expect(gainAt(g, 1, 2, 0.4)[0]).toBeCloseTo(0.8, 6)
    expect(gainAt(g, 0, 0.5, 0.4)).toEqual([1, 1, 1])
  })

  it('eases toward a new measurement', () => {
    const a = unitGainMap()
    const b = unitGainMap().fill(1.4)
    expect(blendGainMaps(a, b, 0.25)[0]).toBeCloseTo(1.1, 6)
  })

  it('packs gains of 0..2 into bytes', () => {
    const g = unitGainMap()
    g[0] = 0.6
    g[1] = 1.6
    g[2] = 5
    const px = gainTexture(g)
    expect(px.length).toBe(GAIN_COLS * GAIN_BANDS * 4)
    expect(Array.from(px.slice(0, 4))).toEqual([77, 204, 255, 255])
    expect(px[4]).toBe(128) // 1.0
  })
})
