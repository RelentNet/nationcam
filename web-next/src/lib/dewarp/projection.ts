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
 * Profiles are data: rows of the API's `dewarp_profiles` table that admins
 * create, edit, import and export. The player fetches them
 * (`GET /dewarp-profiles`, see `profiles.ts`) and resolves a camera's
 * projection against the one it names, with the same rules the API uses for
 * stills. `mapping.test.ts` reads `api/internal/dewarp/testdata/vectors.json`,
 * which the Go tests generate, and fails if the two resolvers, the range
 * table or the built-in fallback drift apart.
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
}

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
}

/**
 * One camera model: its sensor layout, lens calibration and default window.
 * This is the wire form (`GET /dewarp-profiles`, the admin create/update
 * body) and the exported file. Angles in degrees.
 */
export interface DewarpProfile {
  /** What `Projection.profile` stores; never changes once created. */
  slug: string
  label: string
  /** Panels side by side in the source frame. */
  sensors: number
  /** Panel height / panel width. */
  panel_aspect: number
  /** Yaw between neighbouring sensors. */
  spacing: number
  /** Focal length in panel widths. */
  focal: number
  /** Radial terms: r = f(θ + k1 θ³ + k2 θ⁵). */
  k1: number
  k2: number
  /** Each sensor's pitch about its own axis. */
  sensor_pitch: number
  /** Optical centre, fraction of panel height from the top. */
  center_y: number
  /** Width of the cross-fade at each seam. */
  blend: number
  /** The window a camera gets when its projection sets none of its own. */
  hfov: number
  vfov: number
  vshift: number
}

export type ProfileNumberKey = Exclude<keyof DewarpProfile, 'slug' | 'label'>

/** Every key of a profile, in the order the API and the export file use. */
export const PROFILE_NUMBER_KEYS: Array<ProfileNumberKey> = [
  'sensors',
  'panel_aspect',
  'spacing',
  'focal',
  'k1',
  'k2',
  'sensor_pitch',
  'center_y',
  'blend',
  'hfov',
  'vfov',
  'vshift',
]

/**
 * Used while the profile list is loading and if it cannot be fetched, so a
 * camera on a built-in model never loses its dewarp. A copy of `builtins` in
 * `api/internal/dewarp/profile.go`; the vectors file pins it.
 */
export const BUILTIN_PROFILES: Array<DewarpProfile> = [
  {
    slug: 'axis-p3807-pve',
    label: 'AXIS P3807-PVE (client dewarp, 4 sensors)',
    sensors: 4,
    panel_aspect: 16 / 9,
    spacing: 45,
    focal: 1.08,
    k1: 0.079,
    k2: -0.086,
    sensor_pitch: 2.2,
    center_y: 0.5,
    blend: 2,
    hfov: 180,
    // The tallest window every sensor fills at tilt 0: no empty corners.
    vfov: 90,
    vshift: 2.2,
  },
]

/**
 * The accepted range of every number, shared by a profile's own fields and a
 * camera's overrides of them. A copy of `Limits` in the Go package (the API
 * is the one that enforces it); the vectors file pins it.
 */
export const LIMITS: Record<
  ProfileNumberKey | 'tilt' | 'roll',
  { min: number; max: number }
> = {
  sensors: { min: 1, max: 8 },
  panel_aspect: { min: 0.25, max: 4 },
  spacing: { min: 20, max: 90 },
  focal: { min: 0.3, max: 3 },
  k1: { min: -1, max: 1 },
  k2: { min: -1, max: 1 },
  sensor_pitch: { min: -60, max: 60 },
  center_y: { min: 0.2, max: 0.8 },
  blend: { min: 0, max: 15 },
  hfov: { min: 30, max: 200 },
  vfov: { min: 20, max: 120 },
  vshift: { min: -45, max: 45 },
  tilt: { min: -80, max: 80 },
  roll: { min: -30, max: 30 },
}

export const MAX_SLUG_LEN = 64
export const MAX_LABEL_LEN = 120
const SLUG_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/

/** The fields of the admin profile form, grouped as the form shows them. */
export const PROFILE_FIELDS: Array<{
  key: ProfileNumberKey
  group: 'layout' | 'calibration' | 'window'
  label: string
  hint: string
  step: number
}> = [
  {
    key: 'sensors',
    group: 'layout',
    label: 'Sensors',
    hint: 'How many sensor pictures sit side by side in the frame the camera sends.',
    step: 1,
  },
  {
    key: 'panel_aspect',
    group: 'layout',
    label: 'Panel aspect',
    hint: 'Height of one sensor picture divided by its width (a 1080x1920 portrait sensor is 1.7778).',
    step: 0.0001,
  },
  {
    key: 'focal',
    group: 'calibration',
    label: 'Focal',
    hint: 'Focal length in panel widths. Larger makes each sensor cover less of the scene.',
    step: 0.005,
  },
  {
    key: 'k1',
    group: 'calibration',
    label: 'k1',
    hint: 'First radial distortion term. Bends straight lines near the panel edges.',
    step: 0.001,
  },
  {
    key: 'k2',
    group: 'calibration',
    label: 'k2',
    hint: 'Second radial distortion term. Acts mostly in the panel corners.',
    step: 0.001,
  },
  {
    key: 'spacing',
    group: 'calibration',
    label: 'Spacing (°)',
    hint: 'Yaw between neighbouring sensors. Slides the pictures apart or together at the seams.',
    step: 0.1,
  },
  {
    key: 'sensor_pitch',
    group: 'calibration',
    label: 'Sensor pitch (°)',
    hint: 'How far each sensor is pitched about its own axis. Fixes seams that step up or down.',
    step: 0.1,
  },
  {
    key: 'center_y',
    group: 'calibration',
    label: 'Centre Y',
    hint: 'Where the optical centre sits in a panel, as a fraction of its height from the top.',
    step: 0.005,
  },
  {
    key: 'blend',
    group: 'calibration',
    label: 'Blend (°)',
    hint: 'Width of the cross-fade over each seam. 0 is a hard cut.',
    step: 0.5,
  },
  {
    key: 'hfov',
    group: 'window',
    label: 'Width of view (°)',
    hint: 'Degrees shown left to right when a camera sets none of its own.',
    step: 1,
  },
  {
    key: 'vfov',
    group: 'window',
    label: 'Height of view (°)',
    hint: 'Degrees shown top to bottom when a camera sets none of its own.',
    step: 1,
  },
  {
    key: 'vshift',
    group: 'window',
    label: 'Vertical shift (°)',
    hint: 'Moves the default window up (positive) or down.',
    step: 0.1,
  },
]

/** The tuning fields the per-camera form offers, with the API's range. */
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
    ...LIMITS.tilt,
    step: 1,
  },
  {
    key: 'roll',
    label: 'Roll',
    hint: 'Levels a horizon that slopes to one side.',
    ...LIMITS.roll,
    step: 0.5,
  },
  {
    key: 'vshift',
    label: 'Vertical shift',
    hint: 'Moves the picture window up (positive) or down.',
    ...LIMITS.vshift,
    step: 1,
  },
  {
    key: 'hfov',
    label: 'Width of view',
    hint: 'Degrees shown left to right.',
    ...LIMITS.hfov,
    step: 1,
  },
  {
    key: 'vfov',
    label: 'Height of view',
    hint: 'Degrees shown top to bottom.',
    ...LIMITS.vfov,
    step: 1,
  },
]

/** Profiles by slug. A Map, so a slug like `toString` finds nothing. */
export type ProfileTable = ReadonlyMap<string, DewarpProfile>

export function profileTable(list: Iterable<DewarpProfile>): ProfileTable {
  const m = new Map<string, DewarpProfile>()
  for (const p of list) m.set(p.slug, p)
  return m
}

/** The built-in profiles alone: the table before (or without) the API's. */
export const BUILTIN_TABLE: ProfileTable = profileTable(BUILTIN_PROFILES)

/**
 * Check a profile the way the API does (`dewarp.ParseProfile`): every field
 * present, no unknown field, every number in its range. Used on an imported
 * file and on the form before saving, so the admin gets the reason at once;
 * the API checks again and is the authority. Returns the profile with its
 * keys in canonical order, or the first problem.
 */
export function parseProfile(
  input: unknown,
): { profile: DewarpProfile; error?: undefined } | { error: string } {
  if (typeof input !== 'object' || input === null || Array.isArray(input)) {
    return { error: 'A profile is a JSON object.' }
  }
  const obj = input as Record<string, unknown>
  const known = new Set<string>(['slug', 'label', ...PROFILE_NUMBER_KEYS])
  const unknown = Object.keys(obj).filter((k) => !known.has(k))
  if (unknown.length > 0) {
    return { error: `Unknown field: ${unknown.sort().join(', ')}.` }
  }
  const missing = [...known].filter(
    (k) => !Object.prototype.hasOwnProperty.call(obj, k) || obj[k] === null,
  )
  if (missing.length > 0) {
    return { error: `Missing ${missing.sort().join(', ')}.` }
  }
  const { slug, label } = obj
  if (
    typeof slug !== 'string' ||
    slug.length > MAX_SLUG_LEN ||
    !SLUG_RE.test(slug)
  ) {
    return {
      error: `Slug must be 1-${MAX_SLUG_LEN} characters of a-z, 0-9 and single dashes.`,
    }
  }
  if (
    typeof label !== 'string' ||
    label.trim() === '' ||
    label !== label.trim() ||
    label.length > MAX_LABEL_LEN
  ) {
    return {
      error: `Label is required (at most ${MAX_LABEL_LEN} characters).`,
    }
  }
  const out = { slug, label } as DewarpProfile
  for (const key of PROFILE_NUMBER_KEYS) {
    const v = obj[key]
    const { min, max } = LIMITS[key]
    if (typeof v !== 'number' || !Number.isFinite(v) || v < min || v > max) {
      return { error: `${key} must be a number between ${min} and ${max}.` }
    }
    if (key === 'sensors' && !Number.isInteger(v)) {
      return { error: 'sensors must be a whole number.' }
    }
    out[key] = v
  }
  return { profile: out }
}

/** The text of an exported profile file: the profile and nothing else. */
export function exportProfile(p: DewarpProfile): string {
  const out: Record<string, unknown> = { slug: p.slug, label: p.label }
  for (const key of PROFILE_NUMBER_KEYS) out[key] = p[key]
  return JSON.stringify(out, null, 2) + '\n'
}

const rad = (d: number) => (d * Math.PI) / 180

function num(v: unknown, fallback: number): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback
}

/**
 * Resolve a stored projection against the profile it names. Returns null for
 * "no dewarp": a missing projection, or a profile that is not in the table
 * (deleted, or not loaded). Null always means "show the plain video".
 */
export function resolveProjection(
  p: Projection | null | undefined,
  profiles: ProfileTable = BUILTIN_TABLE,
): DewarpParams | null {
  if (!p || typeof p !== 'object' || typeof p.profile !== 'string') return null
  const pr = profiles.get(p.profile)
  if (!pr) return null
  return {
    sensors: pr.sensors,
    panelAspect: pr.panel_aspect,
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
