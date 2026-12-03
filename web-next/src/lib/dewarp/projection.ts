/**
 * Camera projection (DAN-567): the per-camera dewarp setting stored in
 * `videos.projection` and the per-model profiles it names.
 *
 * Some cameras send a picture the viewer is expected to correct. The AXIS
 * P3807-PVE in its 25/30 fps "client dewarp" capture mode sends its four
 * portrait sensors side by side, each with its own lens distortion and
 * overlapping its neighbour. `StreamPlayer` corrects that in a fragment
 * shader; the API corrects stills with the same maths
 * (`api/internal/dewarp`).
 *
 * The profile numbers below are a copy of the Go table. The copy is pinned:
 * `mapping.test.ts` reads `api/internal/dewarp/testdata/vectors.json`, which
 * the Go tests generate, and fails if either side drifts.
 */

/** The JSON stored per camera. Angles in degrees; every override optional. */
export interface Projection {
  profile: string
  /** Camera aimed above (+) or below (-) the horizon; straightens it. */
  tilt?: number
  /** Camera rolled clockwise (+). */
  roll?: number
  /** Output field of view. */
  hfov?: number
  vfov?: number
  /** Moves the output window up (+) or down (-). */
  vshift?: number
  /** Model calibration, to correct a profile for one unit. */
  focal?: number
  k1?: number
  k2?: number
  spacing?: number
  sensor_pitch?: number
  center_y?: number
  blend?: number
  /**
   * Per-sensor corrections for this unit, left to right, one per sensor.
   * Replaces the profile's own per-sensor calibration.
   */
  sensor_cal?: Array<SensorCal>
  /**
   * Even out brightness and tint between the sensors, measured live where
   * neighbours overlap. Unset = the profile's default.
   */
  match_color?: boolean
}

/**
 * One sensor's departure from the profile's shared geometry. Every field is
 * optional and defaults to 0 ("exactly as the profile says"). Angles in
 * degrees here, radians in `DewarpParams`.
 */
export interface SensorCal {
  /** Extra yaw, + to the right. */
  yaw?: number
  /** Extra pitch, + up. */
  pitch?: number
  /** Rotation about the optical axis, + clockwise. */
  roll?: number
  /** Optical-centre shift in panel widths: + right / + down. */
  cx?: number
  cy?: number
  /** Focal-length offset: focal × (1 + scale). */
  scale?: number
}

/** Size of the shader's per-sensor uniform arrays. Same as Go's MaxSensors. */
export const MAX_SENSORS = 8

/** A projection resolved against its profile. Angles in radians. */
export interface DewarpParams {
  sensors: number
  /** Panel height / panel width in the source frame. */
  panelAspect: number
  spacing: number
  focal: number
  k1: number
  k2: number
  sensorPitch: number
  centerY: number
  blend: number
  tilt: number
  roll: number
  hfov: number
  vfov: number
  vshift: number
  /** One entry per sensor, every field set. */
  cal: Array<Required<SensorCal>>
  matchColor: boolean
}

interface Profile {
  label: string
  sensors: number
  panelAspect: number
  /** Degrees, same units as `Projection`. */
  spacing: number
  focal: number
  k1: number
  k2: number
  sensor_pitch: number
  center_y: number
  blend: number
  hfov: number
  vfov: number
  vshift: number
  /** Per-sensor calibration, degrees; omitted = all sensors alike. */
  cal?: Array<SensorCal>
  /** The sensors expose and white-balance on their own. */
  match_color: boolean
}

/** Known camera models. Keep in step with `profiles` in projection.go. */
export const PROFILES: Record<string, Profile> = {
  'axis-p3807-pve': {
    label: 'AXIS P3807-PVE (client dewarp, 4 sensors)',
    sensors: 4,
    panelAspect: 16 / 9,
    spacing: 45,
    focal: 1.08,
    k1: 0.079,
    k2: -0.086,
    sensor_pitch: 0.48,
    center_y: 0.5,
    blend: 2,
    hfov: 180,
    // The tallest window every sensor fills at tilt 0: no empty corners.
    vfov: 90,
    vshift: 0.48,
    match_color: true,
    // Fitted to the one unit we have; see projection.go.
    cal: [
      { yaw: -0.434, pitch: -0.609, roll: -0.568, scale: -0.0028 },
      { yaw: 0.891, pitch: 0.573, roll: 0.143, scale: -0.0003 },
      { yaw: 0.716, roll: -0.098 },
      { yaw: -0.21 },
    ],
  },
}

/** The tuning fields the admin form offers, with the API's accepted range. */
export const TUNING_FIELDS: Array<{
  key: 'tilt' | 'roll' | 'vshift' | 'hfov' | 'vfov'
  label: string
  hint: string
  min: number
  max: number
  step: number
}> = [
  {
    key: 'tilt',
    label: 'Tilt',
    hint: 'Straightens a bowed horizon: how far the camera is aimed below (negative) or above (positive) it. Any tilt leaves empty corners unless the view is also made smaller.',
    min: -80,
    max: 80,
    step: 1,
  },
  {
    key: 'roll',
    label: 'Roll',
    hint: 'Levels a horizon that slopes to one side.',
    min: -30,
    max: 30,
    step: 0.5,
  },
  {
    key: 'vshift',
    label: 'Vertical shift',
    hint: 'Moves the picture window up (positive) or down.',
    min: -45,
    max: 45,
    step: 1,
  },
  {
    key: 'hfov',
    label: 'Width of view',
    hint: 'Degrees shown left to right.',
    min: 30,
    max: 200,
    step: 1,
  },
  {
    key: 'vfov',
    label: 'Height of view',
    hint: 'Degrees shown top to bottom.',
    min: 20,
    max: 120,
    step: 1,
  },
]

const rad = (d: number) => (d * Math.PI) / 180

function num(v: unknown, fallback: number): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback
}

/**
 * Resolve a stored projection. Returns null for "no dewarp": a missing
 * projection, or a profile this build does not know (an API newer than the
 * page). Null always means "show the plain video".
 */
export function resolveProjection(
  p: Projection | null | undefined,
): DewarpParams | null {
  if (!p || typeof p !== 'object' || typeof p.profile !== 'string') return null
  if (!Object.prototype.hasOwnProperty.call(PROFILES, p.profile)) return null
  const pr = PROFILES[p.profile]
  // A per-camera calibration only counts if it has one entry per sensor;
  // the API rejects anything else, so this is just a guard.
  const src =
    Array.isArray(p.sensor_cal) && p.sensor_cal.length === pr.sensors
      ? p.sensor_cal
      : (pr.cal ?? [])
  const cal = Array.from({ length: pr.sensors }, (_, i) => {
    const c: SensorCal = src[i] ?? {}
    return {
      yaw: rad(num(c.yaw, 0)),
      pitch: rad(num(c.pitch, 0)),
      roll: rad(num(c.roll, 0)),
      cx: num(c.cx, 0),
      cy: num(c.cy, 0),
      scale: num(c.scale, 0),
    }
  })
  return {
    cal,
    matchColor:
      typeof p.match_color === 'boolean' ? p.match_color : pr.match_color,
    sensors: pr.sensors,
    panelAspect: pr.panelAspect,
    spacing: rad(num(p.spacing, pr.spacing)),
    focal: num(p.focal, pr.focal),
    k1: num(p.k1, pr.k1),
    k2: num(p.k2, pr.k2),
    sensorPitch: rad(num(p.sensor_pitch, pr.sensor_pitch)),
    centerY: num(p.center_y, pr.center_y),
    blend: rad(num(p.blend, pr.blend)),
    tilt: rad(num(p.tilt, 0)),
    roll: rad(num(p.roll, 0)),
    hfov: rad(num(p.hfov, pr.hfov)),
    vfov: rad(num(p.vfov, pr.vfov)),
    vshift: rad(num(p.vshift, pr.vshift)),
  }
}

/**
 * Natural width/height of the dewarped picture: yaw span over pitch span,
 * since both axes are linear in angle.
 */
export function dewarpAspect(p: DewarpParams): number {
  return p.hfov / p.vfov
}
