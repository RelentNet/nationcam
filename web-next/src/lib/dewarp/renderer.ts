import {
  GAIN_BANDS,
  GAIN_COLS,
  blendGainMaps,
  gainMapFromPairs,
  gainTexture,
  seamPairs,
} from './colour'
import { FRAGMENT_SHADER, VERTEX_SHADER, shaderUniforms } from './shader'
import type { GainMap } from './colour'
import type { DewarpParams } from './projection'

/**
 * Draws a `<video>` through the dewarp shader onto a canvas, one draw per
 * decoded frame. Raw WebGL 1: one program, one quad, one texture.
 *
 * Every failure is quiet: `createDewarpRenderer` returns null when WebGL is
 * not available, and `onFail` fires if the context is lost or the browser
 * refuses to hand over the video's pixels. The caller then shows the plain
 * video instead; a viewer never sees an error because of the dewarp.
 */

export interface DewarpView {
  sx: number
  sy: number
  cx: number
  cy: number
}

export interface DewarpRenderer {
  /** New pan/zoom/fit. Redraws at once, so it also works while paused. */
  setView: (v: DewarpView) => void
  /** The canvas's CSS box changed. */
  resize: (cssW: number, cssH: number) => void
  /** Frames drawn and texture uploads so far (for measurement). */
  stats: () => {
    draws: number
    uploads: number
    drawMs: number
    matches: number
  }
  destroy: () => void
}

/** Backing-store cap: enough for a 1440p-wide player at full sharpness. */
const MAX_BACKING_WIDTH = 2560
const MAX_DPR = 2

/**
 * Colour matching looks at a small copy of the frame: the overlap between
 * sensors is wide, and a downscale averages noise away for free.
 */
const MATCH_WIDTH = 480
/** How often the sensors are compared (ms). Exposure drifts slowly. */
const MATCH_INTERVAL = 400
/** How far the correction moves toward each new measurement. */
const MATCH_EASE = 0.3

/** Not every browser has the per-frame callback (Firefox ESR, old Safari). */
interface FrameCallbacks {
  requestVideoFrameCallback?: (cb: () => void) => number
  cancelVideoFrameCallback?: (id: number) => void
}

function compile(gl: WebGLRenderingContext, type: number, src: string) {
  const s = gl.createShader(type)
  if (!s) return null
  gl.shaderSource(s, src)
  gl.compileShader(s)
  if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) {
    gl.deleteShader(s)
    return null
  }
  return s
}

export function createDewarpRenderer(
  canvas: HTMLCanvasElement,
  video: HTMLVideoElement,
  params: DewarpParams,
  callbacks: { onFirstFrame?: () => void; onFail?: () => void } = {},
): DewarpRenderer | null {
  const attrs: WebGLContextAttributes = {
    alpha: true,
    antialias: false,
    depth: false,
    stencil: false,
    premultipliedAlpha: true,
    preserveDrawingBuffer: false,
  }
  let gl: WebGLRenderingContext | null = null
  try {
    gl =
      canvas.getContext('webgl', attrs) ??
      (canvas.getContext(
        'experimental-webgl',
        attrs,
      ) as WebGLRenderingContext | null)
  } catch {
    gl = null
  }
  if (!gl) return null
  const g = gl

  const vs = compile(g, g.VERTEX_SHADER, VERTEX_SHADER)
  const fs = compile(g, g.FRAGMENT_SHADER, FRAGMENT_SHADER)
  const program = g.createProgram()
  if (!vs || !fs) return null
  g.attachShader(program, vs)
  g.attachShader(program, fs)
  g.linkProgram(program)
  if (!g.getProgramParameter(program, g.LINK_STATUS)) return null
  g.useProgram(program)

  // One full-canvas quad as a triangle strip.
  const quad = g.createBuffer()
  g.bindBuffer(g.ARRAY_BUFFER, quad)
  g.bufferData(
    g.ARRAY_BUFFER,
    new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]),
    g.STATIC_DRAW,
  )
  const aPos = g.getAttribLocation(program, 'a_pos')
  g.enableVertexAttribArray(aPos)
  g.vertexAttribPointer(aPos, 2, g.FLOAT, false, 0, 0)

  // The video frame. Not a power of two, so no mipmaps and clamped edges.
  const tex = g.createTexture()
  g.bindTexture(g.TEXTURE_2D, tex)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MIN_FILTER, g.LINEAR)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MAG_FILTER, g.LINEAR)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_S, g.CLAMP_TO_EDGE)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_T, g.CLAMP_TO_EDGE)

  const u = shaderUniforms(params)
  g.uniform1i(g.getUniformLocation(program, 'u_tex'), 0)
  g.uniform4fv(g.getUniformLocation(program, 'u_out'), u.out)
  g.uniform4fv(g.getUniformLocation(program, 'u_rot'), u.rot)
  g.uniform4fv(g.getUniformLocation(program, 'u_lens'), u.lens)
  g.uniform4fv(g.getUniformLocation(program, 'u_panel'), u.panel)
  g.uniform1f(g.getUniformLocation(program, 'u_blend'), u.blend)
  g.uniform4fv(g.getUniformLocation(program, 'u_calA'), u.calA)
  g.uniform4fv(g.getUniformLocation(program, 'u_calB'), u.calB)
  const uView = g.getUniformLocation(program, 'u_view')
  g.uniform4f(uView, 1, 1, 0.5, 0.5)
  g.clearColor(0, 0, 0, 0)

  // Colour matching between the sensors: a tiny gain texture on unit 1,
  // re-measured from the picture a few times a second. Anything going wrong
  // here just leaves the colours as the camera sent them.
  const uMatch = g.getUniformLocation(program, 'u_match')
  g.uniform1i(g.getUniformLocation(program, 'u_gain'), 1)
  g.uniform1f(uMatch, 0)
  const gainTex = g.createTexture()
  g.activeTexture(g.TEXTURE1)
  g.bindTexture(g.TEXTURE_2D, gainTex)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MIN_FILTER, g.LINEAR)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MAG_FILTER, g.LINEAR)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_S, g.CLAMP_TO_EDGE)
  g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_T, g.CLAMP_TO_EDGE)
  g.activeTexture(g.TEXTURE0)

  let matching = params.matchColor && params.sensors > 1
  const pairs = matching ? seamPairs(params) : []
  let probe: CanvasRenderingContext2D | null = null
  let gains: GainMap | null = null
  let lastMatch = -Infinity
  let matches = 0

  /** Compare the sensors on the current frame and update the gain texture. */
  const matchColours = () => {
    if (!matching) return
    const now = performance.now()
    if (now - lastMatch < MATCH_INTERVAL) return
    lastMatch = now
    try {
      const w = MATCH_WIDTH
      const h = Math.max(
        2,
        Math.round((w * video.videoHeight) / video.videoWidth),
      )
      if (!probe) {
        const c = document.createElement('canvas')
        c.width = w
        c.height = h
        probe = c.getContext('2d', { willReadFrequently: true })
        if (!probe) throw new Error('no 2d context')
      }
      probe.drawImage(video, 0, 0, w, h)
      const px = probe.getImageData(0, 0, w, h).data
      const measured = gainMapFromPairs(pairs, params.sensors, (x, y) => {
        const ix = Math.min(Math.max(Math.floor(x * w), 0), w - 1)
        const iy = Math.min(Math.max(Math.floor(y * h), 0), h - 1)
        const o = (iy * w + ix) * 4
        return [px[o], px[o + 1], px[o + 2]]
      })
      gains = gains ? blendGainMaps(gains, measured, MATCH_EASE) : measured
      g.activeTexture(g.TEXTURE1)
      g.texImage2D(
        g.TEXTURE_2D,
        0,
        g.RGBA,
        GAIN_COLS,
        GAIN_BANDS,
        0,
        g.RGBA,
        g.UNSIGNED_BYTE,
        gainTexture(gains),
      )
      g.activeTexture(g.TEXTURE0)
      g.uniform1f(uMatch, 1)
      matches++
    } catch {
      matching = false
      g.activeTexture(g.TEXTURE0)
      g.uniform1f(uMatch, 0)
    }
  }

  const maxTexture = g.getParameter(g.MAX_TEXTURE_SIZE) as number
  let dead = false
  let hasFrame = false
  let draws = 0
  let uploads = 0
  let drawMs = 0

  const fail = () => {
    if (dead) return
    stop()
    callbacks.onFail?.()
  }

  const draw = () => {
    if (dead || !hasFrame) return
    const t0 = performance.now()
    g.drawArrays(g.TRIANGLE_STRIP, 0, 4)
    drawMs += performance.now() - t0
    draws++
  }

  /** Copy the current video frame into the texture, then draw it. */
  const present = () => {
    if (dead) return
    if (video.readyState < 2 || video.videoWidth === 0) return
    // A frame larger than the GPU's texture limit (4096 on older phones;
    // the P3807's full 4320-wide stream exceeds that) cannot be uploaded.
    if (Math.max(video.videoWidth, video.videoHeight) > maxTexture) {
      fail()
      return
    }
    const t0 = performance.now()
    try {
      g.texImage2D(g.TEXTURE_2D, 0, g.RGB, g.RGB, g.UNSIGNED_BYTE, video)
    } catch {
      // A cross-origin video without CORS cannot be read back.
      fail()
      return
    }
    drawMs += performance.now() - t0
    uploads++
    matchColours()
    const first = !hasFrame
    hasFrame = true
    draw()
    if (first) callbacks.onFirstFrame?.()
  }

  // One draw per decoded frame where the browser can tell us about them;
  // otherwise once per display refresh, skipping refreshes with no new frame.
  const v = video as unknown as FrameCallbacks
  let frameId = 0
  let rafId = 0
  let lastTime = -1
  if (typeof v.requestVideoFrameCallback === 'function') {
    const request = v.requestVideoFrameCallback.bind(video)
    const onFrame = () => {
      present()
      if (!dead) frameId = request(onFrame)
    }
    frameId = request(onFrame)
  } else {
    const onRaf = () => {
      if (video.currentTime !== lastTime) {
        lastTime = video.currentTime
        present()
      }
      if (!dead) rafId = requestAnimationFrame(onRaf)
    }
    rafId = requestAnimationFrame(onRaf)
  }
  // A frame that is already on screen (paused, or between callbacks).
  const onSeeked = () => present()
  video.addEventListener('loadeddata', onSeeked)
  video.addEventListener('seeked', onSeeked)
  present()

  const onLost = (e: Event) => {
    e.preventDefault()
    fail()
  }
  canvas.addEventListener('webglcontextlost', onLost)

  function stop() {
    if (dead) return
    dead = true
    if (frameId && v.cancelVideoFrameCallback) {
      v.cancelVideoFrameCallback(frameId)
    }
    if (rafId) cancelAnimationFrame(rafId)
    video.removeEventListener('loadeddata', onSeeked)
    video.removeEventListener('seeked', onSeeked)
    canvas.removeEventListener('webglcontextlost', onLost)
  }

  return {
    setView(view) {
      if (dead) return
      g.uniform4f(uView, view.sx, view.sy, view.cx, view.cy)
      draw()
    },
    resize(cssW, cssH) {
      if (dead) return
      const dpr = Math.min(window.devicePixelRatio || 1, MAX_DPR)
      let w = Math.max(1, Math.round(cssW * dpr))
      let h = Math.max(1, Math.round(cssH * dpr))
      if (w > MAX_BACKING_WIDTH) {
        h = Math.max(1, Math.round((h * MAX_BACKING_WIDTH) / w))
        w = MAX_BACKING_WIDTH
      }
      if (canvas.width !== w || canvas.height !== h) {
        canvas.width = w
        canvas.height = h
        g.viewport(0, 0, w, h)
        draw()
      }
    },
    stats: () => ({ draws, uploads, drawMs, matches }),
    destroy() {
      const wasDead = dead
      stop()
      if (wasDead) return
      // Hand the GPU memory back now rather than at garbage collection: a
      // wall page creates and drops players as tiles go live and idle, and
      // browsers cap the number of live contexts per page.
      g.deleteTexture(tex)
      g.deleteTexture(gainTex)
      g.deleteBuffer(quad)
      g.deleteProgram(program)
      g.deleteShader(vs)
      g.deleteShader(fs)
      g.getExtension('WEBGL_lose_context')?.loseContext()
    },
  }
}
