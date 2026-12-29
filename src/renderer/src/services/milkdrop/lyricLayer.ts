import type { Strokes } from './lyricDrawings'
import type { MilkdropVisualizer } from 'butterchurn'
import type { BeatNow } from './beatSignal'

/** The line being sung, as a part of the picture rather than a caption on
 * it. It swells up out of the middle, and while it is there
 *
 * - its letters shine in the colours of the picture behind them,
 * - it brightens and swells a little on the beat,
 * - a trace of it goes into the preset's own image with every frame, so a
 *   preset that works on from its last frame draws trails out of it. One
 *   that draws every frame afresh, as Strange Attractors does, does not.
 *
 * Once its time is over it is burned into that image in full, as Milkdrop
 * does with a song title, and left to the preset.
 *
 * Not through Butterchurn's own title animation, which is 1.7 seconds long,
 * in Times, and cuts off with "..." what is too wide. */

export interface LyricNow {
  /** Tells a repeated line from the one before it. */
  key: string
  text: string
  /** The next line, and the seconds until it is sung, from this one to it
   * and from it to the one after; absent where none follows. */
  next?: {
    text: string
    in: number
    after: number
    lasts?: number
    drawings?: ReadonlySet<Strokes>
  }
  /** What to draw beside its words (lyricDrawings.ts); absent for whatever
   * there is a drawing for. */
  drawings?: ReadonlySet<Strokes>
  /** Seconds since it began. */
  into?: number
  /** Whether it belongs to the chorus (lyricChorus.ts). */
  chorus?: boolean
  /** For the song's title instead of a line (lyricTitle.ts): the artist. */
  by?: string
  /** The song's title. */
  title?: string
  /** The song's beats in this many seconds from the line's start, counted
   * from there. */
  beats?: (seconds: number) => number[]
}

// How fast a line arrives: most of the way there after twice this.
const ARRIVE_MS = 220
// A line with nothing after it (a solo the sheet does not mark) goes.
export const MAX_HOLD_MS = 10_000
// How much of the line goes into the preset's image per frame. It adds up
// over the frames a preset keeps: much more, and bright ones wash out.
const TRACE = 0.05
const PULSE_MS = 180
// The picture made small, for its colours only.
const COLOURS_WIDTH = 128
const COLOURS_HEIGHT = 72
const MAX_ROWS = 3
const TEXT_WIDTH = 0.82

/** The text in as few rows as fit `maxWidth`, of about the same length each
 * rather than one full and one with a single word. */
export function balancedRows(
  text: string,
  maxWidth: number,
  measure: (text: string) => number,
): string[] {
  const words = text.split(/\s+/).filter(Boolean)
  const wrap = (width: number): string[] => {
    const rows: string[] = []
    for (const word of words) {
      const last = rows[rows.length - 1]
      if (last !== undefined && measure(`${last} ${word}`) <= width) {
        rows[rows.length - 1] = `${last} ${word}`
      } else {
        rows.push(word)
      }
    }
    return rows
  }
  const widest = wrap(maxWidth)
  let best = widest
  for (let share = 0.95; share >= 0.4; share -= 0.05) {
    const rows = wrap(maxWidth * share)
    if (rows.length > widest.length) break
    best = rows
  }
  return best
}

/** The part of Butterchurn's renderer this reaches into, as textures.ts
 * does (pinned to 2.6.7; lyricLayer.browser.test.ts fails if it moves). */
interface RendererInternals {
  renderer?: {
    gl?: WebGL2RenderingContext
    /** The preset's image, which its next frame starts from. */
    targetFrameBuffer?: WebGLFramebuffer
    texsizeX?: number
    texsizeY?: number
  }
}

const VERTEX = `#version 300 es
uniform float upsideDown;
out vec2 uv;
void main() {
  vec2 corner = vec2(gl_VertexID & 1, gl_VertexID >> 1);
  uv = vec2(corner.x, mix(1.0 - corner.y, corner.y, upsideDown));
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}`

// In `words` red is the letters, alpha the letters with the shade around
// them (premultiplied, and black).
const FRAGMENT = `#version 300 es
precision highp float;
in vec2 uv;
out vec4 color;
uniform sampler2D words;
uniform sampler2D colours;
uniform float arrived; // 0 to 1
uniform float seed;
uniform float pulse;   // 0 to 1, falling off after a beat
uniform float trace;   // above 0: into the preset's image, this strong

void main() {
  float away = 1.0 - arrived;
  vec2 at = (uv - 0.5) / ((1.0 - 0.45 * away) * (1.0 + 0.025 * pulse)) + 0.5;
  at += away * 0.05 * vec2(sin(at.y * 9.0 + seed), sin(at.x * 7.0 + seed * 1.7));
  vec4 word = texture(words, at);

  vec2 behind = vec2(uv.x, 1.0 - uv.y);
  vec3 near = textureLod(colours, behind, 1.5).rgb;
  vec3 wide = textureLod(colours, behind, 4.0).rgb;
  vec3 hue = mix(wide, near, 0.5);
  float most = max(hue.r, max(hue.g, hue.b));
  // The picture's colour at full brightness; white where it has none.
  vec3 tint = mix(vec3(1.0), hue / max(most, 0.001), smoothstep(0.03, 0.25, most));
  // Kept light enough to read, a little less so off the beat.
  vec3 light = mix(tint, vec3(1.0), 0.42 + 0.28 * pulse);

  if (trace > 0.0) {
    float share = word.r * arrived * trace;
    color = vec4(light * share, share);
    return;
  }
  // Shade only as far as the picture is bright: on a dark one it would
  // show as a box around the text.
  float bright = dot(wide, vec3(0.299, 0.587, 0.114));
  float lit = smoothstep(0.08, 0.5, bright);
  float around = min(1.0, textureLod(words, at, 3.5).r * 1.3 + textureLod(words, at, 5.0).r * 1.2);
  float shade = max((word.a - word.r) * mix(0.35, 1.0, lit), around * 0.72 * lit * (1.0 - word.r));
  float glow = textureLod(words, at, 4.5).r * (0.18 + 0.4 * pulse) * (1.0 - bright);
  color = vec4(light * word.r + tint * glow * (1.0 - word.r), word.r + shade) * arrived;
}`

/** What text is set in. */
export interface Face {
  weight: number
  family: string
}

export function appFace(): Face {
  return { weight: 700, family: getComputedStyle(document.body).fontFamily || 'sans-serif' }
}

/** The text in rows no wider than `maxWidth`, set in the app's font or `face`: at
 * `size`, or smaller for a long line and for one without spaces to break
 * at. Leaves the context ready to draw each row around its middle. */
export function fitRows(
  context: CanvasRenderingContext2D,
  text: string,
  maxWidth: number,
  size: number,
  maxRows = MAX_ROWS,
  face = appFace(),
): { rows: string[]; size: number; rowHeight: number } {
  const measure = (part: string) => context.measureText(part).width
  const lay = () => {
    context.font = `${face.weight} ${size}px ${face.family}`
    return balancedRows(text, maxWidth, measure)
  }
  let rows = lay()
  for (let i = 0; i < 12; i++) {
    if (rows.length <= maxRows && rows.every((row) => measure(row) <= maxWidth)) break
    size *= 0.9
    rows = lay()
  }
  context.textAlign = 'center'
  context.textBaseline = 'middle'
  return { rows, size, rowHeight: size * 1.2 }
}

function drawText(canvas: HTMLCanvasElement, text: string, portrait: boolean): boolean {
  const context = canvas.getContext('2d')
  if (!context) return false
  const { width, height } = canvas
  const { rows, size, rowHeight } = fitRows(
    context,
    text,
    width * TEXT_WIDTH,
    width * (portrait ? 0.085 : 0.052),
  )
  context.clearRect(0, 0, width, height)
  context.lineJoin = 'round'
  rows.forEach((row, i) => {
    const y = height / 2 + (i - (rows.length - 1) / 2) * rowHeight
    // Presets go from black to white within a beat: the shade keeps the
    // text readable on either. Twice, as one is too faint this soft.
    context.shadowColor = 'rgba(0, 0, 0, 0.8)'
    context.strokeStyle = 'rgba(0, 0, 0, 0.3)'
    context.lineWidth = size * 0.05
    for (const blur of [0.7, 0.25]) {
      context.shadowBlur = size * blur
      context.strokeText(row, width / 2, y)
    }
    context.shadowColor = 'transparent'
    context.fillStyle = '#fff'
    context.fillText(row, width / 2, y)
  })
  return true
}

interface ShownLine {
  key: string
  texture: WebGLTexture
  seed: number
  since: number
  arrived: number
}

interface Program {
  gl: WebGL2RenderingContext
  program: WebGLProgram
  /** Empty, and its own: Butterchurn leaves its attributes switched on. */
  vertices: WebGLVertexArrayObject
  uniform: (name: string) => WebGLUniformLocation | null
  colours: WebGLTexture
  coloursTarget: WebGLFramebuffer
}

function buildProgram(gl: WebGL2RenderingContext): Program | null {
  const program = gl.createProgram()
  const vertices = gl.createVertexArray()
  const colours = gl.createTexture()
  const coloursTarget = gl.createFramebuffer()
  if (!program || !vertices || !colours || !coloursTarget) return null
  for (const [type, source] of [
    [gl.VERTEX_SHADER, VERTEX],
    [gl.FRAGMENT_SHADER, FRAGMENT],
  ] as const) {
    const shader = gl.createShader(type)
    if (!shader) return null
    gl.shaderSource(shader, source)
    gl.compileShader(shader)
    gl.attachShader(program, shader)
    gl.deleteShader(shader)
  }
  gl.linkProgram(program)
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    console.error('[milkdrop] Lyrics shader failed:', gl.getProgramInfoLog(program))
    return null
  }
  gl.activeTexture(gl.TEXTURE0)
  gl.bindTexture(gl.TEXTURE_2D, colours)
  gl.texStorage2D(gl.TEXTURE_2D, 6, gl.RGBA8, COLOURS_WIDTH, COLOURS_HEIGHT)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  gl.bindTexture(gl.TEXTURE_2D, null)
  gl.bindFramebuffer(gl.FRAMEBUFFER, coloursTarget)
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, colours, 0)
  gl.bindFramebuffer(gl.FRAMEBUFFER, null)
  const locations = new Map<string, WebGLUniformLocation | null>()
  const uniform = (name: string) => {
    if (!locations.has(name)) locations.set(name, gl.getUniformLocation(program, name))
    return locations.get(name)!
  }
  return { gl, program, vertices, uniform, colours, coloursTarget }
}

export class LyricLayer {
  private canvas: HTMLCanvasElement | null = null
  /** Undefined until the first line; null where it could not be built. */
  private program: Program | null | undefined
  private current: ShownLine | null = null
  /** Its hold is over; the same line must not come back. */
  private spent: string | null = null
  private beatIndex: number | null = null
  private beatAt = 0
  private beatStrength = 0

  /** After each frame Butterchurn has drawn, onto it. */
  draw(
    visualizer: MilkdropVisualizer,
    line: LyricNow | null,
    now: number,
    beat: BeatNow | null = null,
  ): void {
    const renderer = (visualizer as unknown as RendererInternals).renderer
    const gl = renderer?.gl
    if (!gl) return
    if (beat && beat.index !== this.beatIndex) {
      this.beatIndex = beat.index
      this.beatAt = now
      this.beatStrength = beat.strength
    }
    const wanted = line?.text ? line.key : null
    if (wanted !== this.spent) this.spent = null
    if (this.current) {
      const held = now - this.current.since
      this.current.arrived = 1 - Math.exp(-held / ARRIVE_MS)
      const pulse = this.beatStrength * Math.exp(-(now - this.beatAt) / PULSE_MS)
      const over = wanted !== this.current.key || held >= MAX_HOLD_MS
      this.takeColours()
      const { targetFrameBuffer, texsizeX, texsizeY } = renderer
      if (targetFrameBuffer && texsizeX && texsizeY) {
        // On screen from the next frame on.
        const image = { buffer: targetFrameBuffer, width: texsizeX, height: texsizeY }
        this.paint(this.current, pulse, image, over ? 1 : TRACE)
      }
      this.paint(this.current, pulse)
      if (!over) return
      if (wanted === this.current.key) this.spent = wanted
      gl.deleteTexture(this.current.texture)
      this.current = null
    }
    if (wanted === null || wanted === this.spent) return
    if (this.program === undefined) this.program = buildProgram(gl)
    const texture = this.program && this.upload(gl, line!.text)
    if (!texture) return
    this.current = { key: wanted, texture, seed: Math.random() * 100, since: now, arrived: 0 }
  }

  /** Takes the line off and frees what it used: the visualizer is kept for
   * later (see parking.ts). */
  clear(): void {
    if (this.program) {
      const { gl, program, vertices, colours, coloursTarget } = this.program
      if (this.current) gl.deleteTexture(this.current.texture)
      gl.deleteProgram(program)
      gl.deleteVertexArray(vertices)
      gl.deleteFramebuffer(coloursTarget)
      gl.deleteTexture(colours)
    }
    this.program = undefined
    this.current = null
    this.spent = null
  }

  /** The finished frame, before the line is on it, made small. */
  private takeColours(): void {
    if (!this.program) return
    const { gl, colours, coloursTarget } = this.program
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null)
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, coloursTarget)
    gl.blitFramebuffer(
      0,
      0,
      gl.drawingBufferWidth,
      gl.drawingBufferHeight,
      0,
      0,
      COLOURS_WIDTH,
      COLOURS_HEIGHT,
      gl.COLOR_BUFFER_BIT,
      gl.LINEAR,
    )
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.activeTexture(gl.TEXTURE0)
    gl.bindTexture(gl.TEXTURE_2D, colours)
    gl.generateMipmap(gl.TEXTURE_2D)
    gl.bindTexture(gl.TEXTURE_2D, null)
  }

  /** Onto the screen, or `trace` strong into the preset's image, which
   * Butterchurn keeps upside down. */
  private paint(
    line: ShownLine,
    pulse: number,
    image: { buffer: WebGLFramebuffer; width: number; height: number } | null = null,
    trace = 0,
  ): void {
    if (!this.program) return
    const { gl, program, vertices, uniform, colours } = this.program
    gl.bindFramebuffer(gl.FRAMEBUFFER, image?.buffer ?? null)
    if (image) gl.viewport(0, 0, image.width, image.height)
    else gl.viewport(0, 0, gl.drawingBufferWidth, gl.drawingBufferHeight)
    gl.useProgram(program)
    gl.bindVertexArray(vertices)
    gl.enable(gl.BLEND)
    gl.blendEquation(gl.FUNC_ADD)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    const textures = [line.texture, colours]
    textures.forEach((texture, unit) => {
      gl.activeTexture(gl.TEXTURE0 + unit)
      gl.bindTexture(gl.TEXTURE_2D, texture)
      // Butterchurn leaves samplers of its own bound, which would override
      // the texture's filtering; it binds them anew before it draws.
      gl.bindSampler(unit, null)
    })
    gl.uniform1i(uniform('words'), 0)
    gl.uniform1i(uniform('colours'), 1)
    gl.uniform1f(uniform('upsideDown'), image ? 1 : 0)
    gl.uniform1f(uniform('arrived'), line.arrived)
    gl.uniform1f(uniform('seed'), line.seed)
    gl.uniform1f(uniform('pulse'), pulse)
    gl.uniform1f(uniform('trace'), trace)
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4)
    textures.forEach((_, unit) => {
      gl.activeTexture(gl.TEXTURE0 + unit)
      gl.bindTexture(gl.TEXTURE_2D, null)
    })
    gl.activeTexture(gl.TEXTURE0)
    gl.bindVertexArray(null)
  }

  private upload(gl: WebGL2RenderingContext, text: string): WebGLTexture | null {
    const portrait = gl.drawingBufferHeight > gl.drawingBufferWidth
    this.canvas ??= document.createElement('canvas')
    // In the picture's proportions, but its own size: a demanding preset's
    // picture can be a small one.
    this.canvas.width = portrait ? 1080 : 1920
    this.canvas.height = Math.round(
      (this.canvas.width * gl.drawingBufferHeight) / gl.drawingBufferWidth,
    )
    if (!drawText(this.canvas, text, portrait)) return null
    const texture = gl.createTexture()
    if (!texture) return null
    // Butterchurn sets these once and counts on them staying.
    const flipped = gl.getParameter(gl.UNPACK_FLIP_Y_WEBGL) as boolean
    const premultiplied = gl.getParameter(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL) as boolean
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, false)
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true)
    gl.activeTexture(gl.TEXTURE0)
    gl.bindTexture(gl.TEXTURE_2D, texture)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, this.canvas)
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, flipped)
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, premultiplied)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
    gl.generateMipmap(gl.TEXTURE_2D)
    return texture
  }
}
