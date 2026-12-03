import { MAX_SENSORS } from './projection'
import type { DewarpParams } from './projection'

/**
 * The dewarp as a WebGL 1 fragment shader: `mapPoint` in `mapping.ts`, line
 * for line, run once per output pixel on the GPU. One quad, one texture (the
 * current video frame), two texture reads at most (the second only inside
 * the narrow cross-fade at a seam).
 */

export const VERTEX_SHADER = `
attribute vec2 a_pos;
varying vec2 v_pos;
void main() {
  // Clip space to 0..1 with y growing downward, like the video frame.
  v_pos = vec2(a_pos.x * 0.5 + 0.5, 0.5 - a_pos.y * 0.5);
  gl_Position = vec4(a_pos, 0.0, 1.0);
}
`

export const FRAGMENT_SHADER = `
#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif

varying vec2 v_pos;
uniform sampler2D u_tex;
uniform vec4 u_view;   // scale.xy, centre.xy: canvas point -> output point
uniform vec4 u_out;    // hfov, vfov, vshift, sensors
uniform vec4 u_rot;    // sin roll, cos roll, sin tilt, cos tilt
uniform vec4 u_lens;   // focal, k1, k2, spacing
uniform vec4 u_panel;  // sensor pitch, unused, centreY*aspect, aspect
uniform float u_blend;
// Per-sensor calibration. WebGL 1 only indexes a uniform array with a loop
// counter, hence the loop in sensor().
uniform vec4 u_calA[${MAX_SENSORS}];  // yaw, pitch, roll, scale
uniform vec4 u_calB[${MAX_SENSORS}];  // centre shift x, y
// Colour matching: gain (0..2 stored as 0..1) at each sensor's left and
// right seam, in bands from top to bottom. See colour.ts.
uniform sampler2D u_gain;
uniform float u_match;  // 1 = apply u_gain

// The colour gain for a sample of sensor i at source height y. f is the
// output point's yaw as a real sensor index.
vec3 gain(float i, float f, float y) {
  if (u_match < 0.5) return vec3(1.0);
  float frac = clamp(f - i, 0.0, 1.0);
  float x = (i + 0.25 + 0.5 * frac) / ${MAX_SENSORS}.0;
  return texture2D(u_gain, vec2(x, y)).rgb * 2.0;
}

// Project a head-frame ray into sensor i's panel: xy in the whole frame,
// z = 1 when the sensor sees it.
vec3 sensor(float i, vec3 d) {
  float n = u_out.w;
  vec4 ca = vec4(0.0);
  vec2 cb = vec2(0.0);
  for (int k = 0; k < ${MAX_SENSORS}; k++) {
    if (float(k) == i) {
      ca = u_calA[k];
      cb = u_calB[k].xy;
    }
  }
  float psi = (i - (n - 1.0) * 0.5) * u_lens.w + ca.x;
  float sp = sin(psi);
  float cp = cos(psi);
  float x0 = cp * d.x - sp * d.z;
  float z1 = sp * d.x + cp * d.z;
  float st = sin(u_panel.x + ca.y);
  float ct = cos(u_panel.x + ca.y);
  float y0 = ct * d.y - st * z1;
  float z2 = st * d.y + ct * z1;
  float sr = sin(ca.z);
  float cr = cos(ca.z);
  float x1 = cr * x0 + sr * y0;
  float y1 = cr * y0 - sr * x0;

  float rho = length(vec2(x1, y1));
  float theta = atan(rho, z2);
  if (theta > 1.4) return vec3(0.0);
  float t2 = theta * theta;
  float r = u_lens.x * (1.0 + ca.w) * theta * (1.0 + t2 * (u_lens.y + t2 * u_lens.z));
  vec2 p = rho > 1e-6 ? vec2(x1, y1) * (r / rho) : vec2(0.0);
  p = vec2(0.5 + cb.x + p.x, u_panel.z + cb.y - p.y);
  if (p.x < 0.0 || p.x > 1.0 || p.y < 0.0 || p.y > u_panel.w) return vec3(0.0);
  return vec3((i + p.x) / n, p.y / u_panel.w, 1.0);
}

void main() {
  vec2 uv = (v_pos - 0.5) * u_view.xy + u_view.zw;
  if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0) {
    gl_FragColor = vec4(0.0);  // outside the picture: letterbox shows through
    return;
  }

  float yaw = (uv.x - 0.5) * u_out.x;
  float pitch = clamp((0.5 - uv.y) * u_out.y + u_out.z, -1.48, 1.48);
  vec3 d = vec3(sin(yaw), tan(pitch), cos(yaw));
  d = vec3(u_rot.y * d.x - u_rot.x * d.y, u_rot.x * d.x + u_rot.y * d.y, d.z);
  d = vec3(d.x, u_rot.w * d.y - u_rot.z * d.z, u_rot.z * d.y + u_rot.w * d.z);

  float n = u_out.w;
  float f = atan(d.x, d.z) / u_lens.w + n * 0.5;
  float i = clamp(floor(f), 0.0, n - 1.0);
  float frac = f - i;
  float j = frac < 0.5 ? i - 1.0 : i + 1.0;
  float dist = (frac < 0.5 ? frac : 1.0 - frac) * u_lens.w;

  vec3 a = sensor(i, d);
  vec3 b = vec3(0.0);
  float wb = 0.0;
  if (j >= 0.0 && j < n && u_blend > 0.0 && dist < u_blend * 0.5) {
    b = sensor(j, d);
    wb = 0.5 * (1.0 - smoothstep(0.0, 1.0, dist / (u_blend * 0.5)));
  }
  if (a.z < 0.5 && b.z > 0.5) wb = 1.0;
  else if (b.z < 0.5) wb = 0.0;

  if (a.z < 0.5 && b.z < 0.5) {
    gl_FragColor = vec4(0.0, 0.0, 0.0, 1.0);  // no sensor looks here
    return;
  }
  vec3 col = vec3(0.0);
  if (wb < 1.0) {
    col += texture2D(u_tex, a.xy).rgb * gain(i, f, a.y) * (1.0 - wb);
  }
  if (wb > 0.0) col += texture2D(u_tex, b.xy).rgb * gain(j, f, b.y) * wb;
  gl_FragColor = vec4(min(col, 1.0), 1.0);
}
`

/** Uniform values for a set of params, in the order the shader declares. */
export function shaderUniforms(p: DewarpParams) {
  // Flat vec4 arrays, zero beyond the sensors the profile has.
  const calA = new Array<number>(MAX_SENSORS * 4).fill(0)
  const calB = new Array<number>(MAX_SENSORS * 4).fill(0)
  p.cal.slice(0, MAX_SENSORS).forEach((c, i) => {
    calA.splice(i * 4, 4, c.yaw, c.pitch, c.roll, c.scale)
    calB.splice(i * 4, 2, c.cx, c.cy)
  })
  return {
    calA,
    calB,
    out: [p.hfov, p.vfov, p.vshift, p.sensors],
    rot: [
      Math.sin(p.roll),
      Math.cos(p.roll),
      Math.sin(p.tilt),
      Math.cos(p.tilt),
    ],
    lens: [p.focal, p.k1, p.k2, p.spacing],
    panel: [p.sensorPitch, 0, p.centerY * p.panelAspect, p.panelAspect],
    blend: p.blend,
  }
}
