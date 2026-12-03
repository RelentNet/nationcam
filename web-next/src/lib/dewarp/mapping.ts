import { dewarpAspect } from './projection'
import type { DewarpParams } from './projection'

/**
 * The dewarp mapping in plain TypeScript. The player does not call this per
 * pixel (the fragment shader in `shader.ts` does the same sums on the GPU);
 * it exists so the maths can be unit tested and compared number for number
 * with the Go implementation that corrects stills (`Params.Map` in
 * api/internal/dewarp/mapping.go). Change one, change all three.
 */

/**
 * Where one output point reads the source frame. `a` and `b` are the two
 * sensors that can see it (`b` is the neighbour across the nearest seam),
 * each a position in the whole source frame, 0..1 on both axes; `wb` is b's
 * share of the mix.
 */
export interface DewarpSample {
  ax: number
  ay: number
  aok: boolean
  bx: number
  by: number
  bok: boolean
  wb: number
  /**
   * The output point's yaw as a real sensor index (1.5 = the middle of the
   * second sensor). The colour matching ramps across a sensor by it.
   */
  f: number
}

/** Keeps tan(pitch) finite for a window that reaches the zenith. */
const MAX_PITCH = 1.48

function smoothstep(t: number): number {
  if (t <= 0) return 0
  if (t >= 1) return 1
  return t * t * (3 - 2 * t)
}

/** Project a head-frame ray into sensor `i`'s panel. */
function sensor(
  p: DewarpParams,
  i: number,
  dx: number,
  dy: number,
  dz: number,
): [number, number, boolean] {
  const n = p.sensors
  const c = p.cal[i]
  const psi = (i - (n - 1) / 2) * p.spacing + c.yaw
  const sp = Math.sin(psi)
  const cp = Math.cos(psi)
  let x1 = cp * dx - sp * dz
  const z1 = sp * dx + cp * dz
  const st = Math.sin(p.sensorPitch + c.pitch)
  const ct = Math.cos(p.sensorPitch + c.pitch)
  let y1 = ct * dy - st * z1
  const z2 = st * dy + ct * z1
  const sr = Math.sin(c.roll)
  const cr = Math.cos(c.roll)
  ;[x1, y1] = [cr * x1 + sr * y1, cr * y1 - sr * x1]

  const rho = Math.hypot(x1, y1)
  const theta = Math.atan2(rho, z2)
  if (theta > 1.4) return [0, 0, false]
  const t2 = theta * theta
  const r = p.focal * (1 + c.scale) * theta * (1 + t2 * (p.k1 + t2 * p.k2))
  let px = 0
  let py = 0
  if (rho > 1e-9) {
    px = (r * x1) / rho
    py = (r * y1) / rho
  }
  px = 0.5 + c.cx + px
  py = p.centerY * p.panelAspect + c.cy - py
  if (px < 0 || px > 1 || py < 0 || py > p.panelAspect) return [0, 0, false]
  return [(i + px) / n, py / p.panelAspect, true]
}

/**
 * Source position(s) for output point (u, v), both 0..1 with v growing
 * downward. The output is an equirectangular panorama around the world
 * vertical: u is yaw and v is pitch, both linear in angle.
 */
export function mapPoint(p: DewarpParams, u: number, v: number): DewarpSample {
  const yaw = (u - 0.5) * p.hfov
  const pitch = Math.min(
    Math.max((0.5 - v) * p.vfov + p.vshift, -MAX_PITCH),
    MAX_PITCH,
  )
  const y = Math.tan(pitch)

  // World ray, then into the camera head's frame (undo roll, then tilt).
  let dx = Math.sin(yaw)
  let dy = y
  let dz = Math.cos(yaw)
  const sr = Math.sin(p.roll)
  const cr = Math.cos(p.roll)
  ;[dx, dy] = [cr * dx - sr * dy, sr * dx + cr * dy]
  const st = Math.sin(p.tilt)
  const ct = Math.cos(p.tilt)
  ;[dy, dz] = [ct * dy - st * dz, st * dy + ct * dz]

  const n = p.sensors
  const phi = Math.atan2(dx, dz)
  const f = phi / p.spacing + n / 2
  const i = Math.min(Math.max(Math.floor(f), 0), n - 1)

  const frac = f - i
  let j = i + 1
  let dist = (1 - frac) * p.spacing
  if (frac < 0.5) {
    j = i - 1
    dist = frac * p.spacing
  }

  const [ax, ay, aok] = sensor(p, i, dx, dy, dz)
  let bx = 0
  let by = 0
  let bok = false
  let wb = 0
  if (j >= 0 && j < n && p.blend > 0 && dist < p.blend / 2) {
    ;[bx, by, bok] = sensor(p, j, dx, dy, dz)
    wb = 0.5 * (1 - smoothstep(dist / (p.blend / 2)))
  }
  if (!aok && bok) wb = 1
  else if (!bok) wb = 0
  return { ax, ay, aok, bx, by, bok, wb, f }
}

/** The player's digital zoom state: CSS px pan, then scale about the centre. */
export interface ViewXform {
  zoom: number
  panX: number
  panY: number
}

/**
 * How the dewarped picture sits in the player box, as the affine map the
 * shader applies to each canvas point: `out = (canvas - 0.5) * scale + centre`
 * (all 0..1). It reproduces what CSS did for the plain `<video>`: the picture
 * is fitted to the box (`cover` in the page, `contain` in fullscreen), then
 * translated by the pan and scaled by the zoom about the box centre. Zoom
 * therefore narrows what the shader reads from the full-resolution source
 * rather than enlarging pixels already drawn.
 */
export function viewTransform(
  boxW: number,
  boxH: number,
  aspect: number,
  fit: 'cover' | 'contain',
  x: ViewXform,
): { sx: number; sy: number; cx: number; cy: number } {
  if (!(boxW > 0) || !(boxH > 0) || !(aspect > 0)) {
    return { sx: 1, sy: 1, cx: 0.5, cy: 0.5 }
  }
  const boxAspect = boxW / boxH
  const widthLimited = fit === 'cover' ? aspect < boxAspect : aspect > boxAspect
  const drawnW = widthLimited ? boxW : boxH * aspect
  const drawnH = widthLimited ? boxW / aspect : boxH
  const zoom = x.zoom > 0 ? x.zoom : 1
  return {
    sx: boxW / (zoom * drawnW),
    sy: boxH / (zoom * drawnH),
    cx: 0.5 - x.panX / (zoom * drawnW),
    cy: 0.5 - x.panY / (zoom * drawnH),
  }
}

/** Convenience for callers that only have the params. */
export function viewFor(
  p: DewarpParams,
  boxW: number,
  boxH: number,
  fit: 'cover' | 'contain',
  x: ViewXform,
) {
  return viewTransform(boxW, boxH, dewarpAspect(p), fit, x)
}
