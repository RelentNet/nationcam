import { mapPoint } from './mapping'
import { MAX_SENSORS } from './projection'
import type { DewarpParams } from './projection'

/**
 * Colour matching between the sensors of a multi-sensor camera: the browser
 * side of `api/internal/dewarp/colour.go`, which explains the method. Each
 * sensor exposes and white-balances on its own, so the panorama reads as
 * stripes; where two neighbours overlap they see the same thing, and the
 * ratio of their colours there is the correction. It is measured from the
 * live picture every fraction of a second, never stored.
 *
 * Change this and colour.go together.
 */

/** Bands a seam is measured in, top to bottom. Same as Go's GainBands. */
export const GAIN_BANDS = 4

const SEAM_ROWS = 40
const SEAM_COLS = 7
const SEAM_MIN_PAIRS = 10
const LUMA_LO = 48
const LUMA_HI = 240
const MAX_LOG = 0.35
const MAX_TINT = 0.06
const GAIN_MIN = 0.6
const GAIN_MAX = 1.6

/** Width of the gain map / texture: a left and a right value per sensor. */
export const GAIN_COLS = 2 * MAX_SENSORS

/**
 * The correction for one frame: gain per channel, indexed
 * `[(band * GAIN_COLS + 2 * sensor + side) * 3 + channel]`, side 0 = the
 * sensor's left seam, 1 = its right seam.
 */
export type GainMap = Float32Array

export function unitGainMap(): GainMap {
  return new Float32Array(GAIN_BANDS * GAIN_COLS * 3).fill(1)
}

/** One direction both sensors at seam `seam` (between seam-1 and seam) see. */
export interface SeamPair {
  seam: number
  lx: number
  ly: number
  rx: number
  ry: number
}

const rad = (d: number) => (d * Math.PI) / 180

/** The sample grid across the overlap at every seam. */
export function seamPairs(p: DewarpParams): Array<SeamPair> {
  const q: DewarpParams = {
    ...p,
    tilt: 0,
    roll: 0,
    vshift: 0,
    hfov: p.sensors * p.spacing,
    vfov: rad(84),
    blend: rad(8),
  }
  const out: Array<SeamPair> = []
  const half = Math.floor(SEAM_COLS / 2)
  for (let s = 1; s < q.sensors; s++) {
    const uSeam = s / q.sensors
    for (let r = 0; r < SEAM_ROWS; r++) {
      const v = 0.04 + (0.92 * r) / (SEAM_ROWS - 1)
      for (let c = 0; c < SEAM_COLS; c++) {
        const off = (c - half) / half
        const m = mapPoint(q, uSeam + off * (q.blend / 2 / q.hfov) * 0.9, v)
        if (!m.aok || !m.bok) continue
        out.push(
          m.bx < m.ax
            ? { seam: s, lx: m.bx, ly: m.by, rx: m.ax, ry: m.ay }
            : { seam: s, lx: m.ax, ly: m.ay, rx: m.bx, ry: m.by },
        )
      }
    }
  }
  return out
}

function median(v: Array<number>): number {
  const s = [...v].sort((a, b) => a - b)
  const n = s.length
  return n % 2 === 1 ? s[(n - 1) / 2] : (s[n / 2 - 1] + s[n / 2]) / 2
}

const clampGain = (g: number) => Math.min(Math.max(g, GAIN_MIN), GAIN_MAX)

/**
 * Turn colour samples into the correction. `sample` returns the colour
 * (0..255 per channel) of the source frame at a position 0..1.
 */
export function gainMapFromPairs(
  pairs: Array<SeamPair>,
  sensors: number,
  sample: (x: number, y: number) => [number, number, number],
): GainMap {
  const out = unitGainMap()
  if (sensors < 2 || sensors > MAX_SENSORS) return out
  // logs[seam][band][channel]; band GAIN_BANDS collects the whole seam.
  const logs: Array<Array<Array<Array<number>>>> = Array.from(
    { length: sensors },
    () =>
      Array.from({ length: GAIN_BANDS + 1 }, () => [[], [], []]) as Array<
        Array<Array<number>>
      >,
  )
  const luma = (c: [number, number, number]) =>
    0.299 * c[0] + 0.587 * c[1] + 0.114 * c[2]
  for (const p of pairs) {
    if (p.seam < 1 || p.seam >= sensors) continue
    const l = sample(p.lx, p.ly)
    const r = sample(p.rx, p.ry)
    const ll = luma(l)
    const lr = luma(r)
    if (ll < LUMA_LO || ll > LUMA_HI || lr < LUMA_LO || lr > LUMA_HI) continue
    const d = [0, 1, 2].map((c) => Math.log((l[c] + 1) / (r[c] + 1)))
    if (d.some((x) => Math.abs(x) > MAX_LOG)) continue
    const band = Math.min(
      Math.max(Math.floor(((p.ly + p.ry) / 2) * GAIN_BANDS), 0),
      GAIN_BANDS - 1,
    )
    for (let c = 0; c < 3; c++) {
      logs[p.seam][band][c].push(d[c])
      logs[p.seam][GAIN_BANDS][c].push(d[c])
    }
  }
  for (let s = 1; s < sensors; s++) {
    for (let b = 0; b < GAIN_BANDS; b++) {
      const src = logs[s][b][0].length < SEAM_MIN_PAIRS ? GAIN_BANDS : b
      const d =
        logs[s][src][0].length >= SEAM_MIN_PAIRS
          ? logs[s][src].map(median)
          : [0, 0, 0]
      const mean = (d[0] + d[1] + d[2]) / 3
      for (let c = 0; c < 3; c++) {
        const dc = mean + Math.min(Math.max(d[c] - mean, -MAX_TINT), MAX_TINT)
        out[(b * GAIN_COLS + 2 * (s - 1) + 1) * 3 + c] = clampGain(
          Math.exp(-dc / 2),
        )
        out[(b * GAIN_COLS + 2 * s) * 3 + c] = clampGain(Math.exp(dc / 2))
      }
    }
  }
  return out
}

/**
 * The gain for a sample of sensor `i`: `frac` is how far across the sensor
 * the output point is in yaw (0 at its left seam, 1 at its right), `y` how
 * far down the source frame the sample is. The shader gets the same answer
 * from one bilinear read of the gain texture.
 */
export function gainAt(
  g: GainMap,
  i: number,
  frac: number,
  y: number,
): [number, number, number] {
  const f = Math.min(Math.max(frac, 0), 1)
  const fb = Math.min(Math.max(y * GAIN_BANDS - 0.5, 0), GAIN_BANDS - 1)
  const b0 = Math.floor(fb)
  const b1 = Math.min(b0 + 1, GAIN_BANDS - 1)
  const tb = fb - b0
  const at = (b: number, side: number, c: number) =>
    g[(b * GAIN_COLS + 2 * i + side) * 3 + c]
  const out: [number, number, number] = [1, 1, 1]
  for (let c = 0; c < 3; c++) {
    const top = at(b0, 0, c) * (1 - f) + at(b0, 1, c) * f
    const bot = at(b1, 0, c) * (1 - f) + at(b1, 1, c) * f
    out[c] = top * (1 - tb) + bot * tb
  }
  return out
}

/** Move `prev` a fraction `k` of the way to `next` (steadies the picture). */
export function blendGainMaps(prev: GainMap, next: GainMap, k: number) {
  const out = new Float32Array(prev.length)
  for (let i = 0; i < prev.length; i++) {
    out[i] = prev[i] + (next[i] - prev[i]) * k
  }
  return out
}

/**
 * The gain map as RGBA bytes for a GAIN_COLS x GAIN_BANDS texture: a gain of
 * 0..2 stored in 0..255, so the shader multiplies what it reads by 2.
 */
export function gainTexture(g: GainMap): Uint8Array {
  const px = new Uint8Array(GAIN_COLS * GAIN_BANDS * 4)
  for (let i = 0; i < GAIN_COLS * GAIN_BANDS; i++) {
    for (let c = 0; c < 3; c++) {
      px[i * 4 + c] = Math.min(
        255,
        Math.max(0, Math.round(g[i * 3 + c] * 127.5)),
      )
    }
    px[i * 4 + 3] = 255
  }
  return px
}
