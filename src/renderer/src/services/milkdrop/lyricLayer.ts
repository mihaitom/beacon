import type { LogoDrawing } from './lyricLogo'
import type { SungFrom } from '@/services/lyrics/parseLrc'
import type { LineLook } from './lyricLooks'
import type { MilkdropVisualizer } from 'butterchurn'
import type { BeatNow } from './beatSignal'

/** The line being sung, as a part of the picture rather than a caption on
 * it, whichever preset draws it. It swells up out of the middle, and while
 * it is there
 *
 * - its letters are glass, with the picture bent and brighter in them,
 * - it brightens and swells a little on the beat,
 * - a trace of it goes into the preset's own image with every frame, so a
 *   preset that works on from its last frame draws trails out of it. One
 *   that draws every frame afresh, as Strange Attractors does, does not.
 *
 * Once its time is over it is burned into that image in full, as Milkdrop
 * does with a song title, and left to the preset. Not every preset shows
 * what is in there, so the line on screen comes apart by itself as well: it
 * drifts the way the preset moves its image, and towards the light.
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
    look?: LineLook
    words?: SungFrom[]
  }
  /** When its words are sung, in seconds from its start; absent where only
   * the line has a time. */
  words?: SungFrom[]
  /** What sets it apart when lettered (lyricLooks.ts). */
  look?: LineLook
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
  /** For the last picture of a song (lyricTitle.ts): seconds until it is
   * over. It stays until then. */
  ends?: number
  /** For the title: seconds from its start until the singing takes over. */
  room?: number
  /** For the title at the start of a song: there is time to draw the artist's
   * logo with it. */
  opens?: boolean
  /** The artist's logo, to go with either. */
  logo?: LogoDrawing | null
  /** For the title: what the singing is at meanwhile, to prepare its next
   * line. */
  sung?: LyricNow | null
}

// How fast a line arrives: most of the way there after twice this.
const ARRIVE_MS = 220
// A line with nothing after it (a solo the sheet does not mark) goes.
export const MAX_HOLD_MS = 10_000
// How much of the line goes into the preset's image per frame. It adds up
// over the frames a preset keeps: much more, and bright ones wash out.
const TRACE = 0.05
const PULSE_MS = 180
/** How long a line takes to come apart. */
export const LEAVE_MS = 1000
// The picture as the letters show it; its small copies are its colours.
const PICTURE_WIDTH = 1024
const PICTURE_HEIGHT = 576
const PICTURE_LEVELS = 9
// How far the preset's motion may carry a line that comes apart, in
// pictures a second: some stand still, some would have it gone in a frame.
const MOST_DRIFT = 0.45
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
    /** Where each point of a grid over the image takes its next colour from,
     * u and v in turn, the rows from v 1 to 0. */
    warpUVs?: Float32Array
    mesh_width?: number
    mesh_height?: number
  }
}

/** How a preset moves its image: `drift` in the middle, and how that changes
 * from there along x (`turn` 0 and 1) and along y (2 and 3). In pictures a
 * second, y downwards. */
export interface Motion {
  drift: [number, number]
  turn: [number, number, number, number]
}

/** The motion in Butterchurn's grid, evened out over the picture's middle,
 * where the words are. */
export function motionOf(warp: ArrayLike<number>, columns: number, rows: number): Motion {
  const sums = [0, 0, 0, 0, 0, 0]
  let count = 0
  let across = 0
  let down = 0
  for (let row = Math.ceil(rows / 4); row <= rows * 0.75; row++) {
    for (let column = Math.ceil(columns / 4); column <= columns * 0.75; column++) {
      const x = column / columns - 0.5
      const y = 0.5 - row / rows
      const at = (row * (columns + 1) + column) * 2
      const u = x + 0.5 - (warp[at] ?? x + 0.5)
      const v = y + 0.5 - (warp[at + 1] ?? y + 0.5)
      if (!Number.isFinite(u) || !Number.isFinite(v)) continue
      const parts = [u, v, u * x, v * x, u * y, v * y]
      parts.forEach((part, i) => (sums[i]! += part))
      across += x * x
      down += y * y
      count++
    }
  }
  if (!count) return { drift: [0, 0], turn: [0, 0, 0, 0] }
  const motion = [
    sums[0]! / count,
    sums[1]! / count,
    sums[2]! / (across || 1),
    sums[3]! / (across || 1),
    sums[4]! / (down || 1),
    sums[5]! / (down || 1),
  ].map((part) => part * 60)
  // The fastest a word can get, at the ends of a row.
  const most = Math.hypot(motion[0]!, motion[1]!) + Math.hypot(...motion.slice(2)) / 2
  const share = most > MOST_DRIFT ? MOST_DRIFT / most : 1
  const [a, b, c, d, e, f] = motion.map((part) => part * share) as [
    number,
    number,
    number,
    number,
    number,
    number,
  ]
  return { drift: [a, b], turn: [c, d, e, f] }
}

const VERTEX = `#version 300 es
uniform float upsideDown;
out vec2 uv;
void main() {
  vec2 corner = vec2(gl_VertexID & 1, gl_VertexID >> 1);
  uv = vec2(corner.x, mix(1.0 - corner.y, corner.y, upsideDown));
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}`

// In `words` red is the letters, green the same blurred, which makes their
// edges slopes, and alpha the letters with the shade around them.
const FRAGMENT = `#version 300 es
precision highp float;
in vec2 uv;
out vec4 color;
uniform sampler2D words;
uniform sampler2D picture;
uniform float arrived; // 0 to 1
uniform float seed;
uniform float pulse;   // 0 to 1, falling off after a beat
uniform float trace;   // above 0: into the preset's image, this strong
uniform float gone;    // 0 to 1, while it comes apart
uniform vec2 drift;
uniform mat2 turn;

const vec3 LUMA = vec3(0.299, 0.587, 0.114);

float hash(vec2 p) {
  return fract(sin(dot(p, vec2(127.1, 311.7)) + seed) * 43758.5453);
}
float noise(vec2 p) {
  vec2 i = floor(p), f = fract(p);
  f = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x),
             mix(hash(i + vec2(0, 1)), hash(i + vec2(1, 1)), f.x), f.y);
}
vec3 seen(vec2 at, float level) {
  return textureLod(picture, vec2(at.x, 1.0 - at.y), level).rgb;
}
float lightAt(vec2 at) { return dot(seen(at, 5.0), LUMA); }

// Where what is at this spot by now has come from.
vec2 before(vec2 at) {
  float stretch = gone * gone / 5.0;
  for (int i = 0; i < 5; i++) {
    vec2 rise = vec2(lightAt(at + vec2(0.03, 0.0)) - lightAt(at - vec2(0.03, 0.0)),
                     lightAt(at + vec2(0.0, 0.03)) - lightAt(at - vec2(0.0, 0.03)));
    vec2 stray = vec2(noise(at * 7.0), noise(at * 7.0 + 40.0)) - 0.5;
    at -= (drift + turn * (at - 0.5) + rise * 0.22 + stray * 0.16) * stretch;
  }
  return at;
}

void main() {
  float away = 1.0 - arrived;
  vec2 at = gone > 0.0 ? before(uv) : uv;
  at = (at - 0.5) / ((1.0 - 0.45 * away) * (1.0 + 0.025 * pulse)) + 0.5;
  at += away * 0.05 * vec2(sin(at.y * 9.0 + seed), sin(at.x * 7.0 + seed * 1.7));
  vec4 word = texture(words, at);

  vec3 wide = seen(uv, 7.0);
  vec3 hue = mix(wide, seen(uv, 4.5), 0.5);
  float most = max(hue.r, max(hue.g, hue.b));
  // The picture's colour at full brightness; white where it has none.
  vec3 tint = mix(vec3(1.0), hue / max(most, 0.001), smoothstep(0.03, 0.25, most));

  if (trace > 0.0) {
    float share = word.r * arrived * trace;
    color = vec4(mix(tint, vec3(1.0), 0.42 + 0.28 * pulse) * share, share);
    return;
  }

  vec2 step = 2.0 / vec2(textureSize(words, 0));
  vec2 slope = vec2(texture(words, at + vec2(step.x, 0.0)).g - texture(words, at - vec2(step.x, 0.0)).g,
                    texture(words, at + vec2(0.0, step.y)).g - texture(words, at - vec2(0.0, step.y)).g);
  // Bent at the edges as by a lens; more while it settles.
  vec2 through = uv + slope * (0.3 + 0.5 * away);
  vec3 sharp = seen(through, 1.0);
  vec3 near = mix(seen(through, 3.5), hue, 0.35);
  float nearMost = max(near.r, max(near.g, near.b));
  // Lit from within in the colour right there, with the picture's own
  // lights and lines in it.
  vec3 lamp = mix(tint, near / max(nearMost, 0.001), smoothstep(0.05, 0.3, nearMost));
  // Further from grey than the picture is.
  lamp = clamp(mix(vec3(dot(lamp, LUMA)), lamp, 1.35), 0.0, 1.0);
  vec3 glass = lamp * (0.8 + 0.2 * pulse) + sharp * 0.45;
  // Whatever is behind them, letters stay light enough to read: deep blue
  // is the darkest colour there is.
  float light = dot(min(glass, 1.0), LUMA);
  float enough = 0.6 + 0.15 * pulse;
  glass = mix(min(glass, 1.0), vec3(1.0), clamp((enough - light) / max(1.0 - light, 0.001), 0.0, 1.0));
  // The edge catches the light, most of it from above left.
  float edge = 1.0 - smoothstep(0.55, 0.95, word.g);
  float facing = 0.5 + 0.5 * dot(slope / max(length(slope), 0.001), vec2(0.6, 0.8));
  glass = mix(glass, vec3(1.0), edge * (0.25 + 0.65 * facing));

  // It goes in patches, the thin edges first.
  float left = gone > 0.0
    ? smoothstep(0.0, 0.22, noise(at * vec2(34.0, 20.0)) * 0.6 + word.g * 0.4 + 0.12 - gone * 1.2)
    : 1.0;
  float body = word.r * left;

  // Behind the words the picture is calmer and darker, only as far as it is
  // bright: on a dark one that would show as a box.
  float bright = dot(wide, LUMA);
  float lit = smoothstep(0.08, 0.5, bright);
  float around = min(1.0, textureLod(words, at, 3.5).r * 1.3 + textureLod(words, at, 5.0).r * 1.2);
  float shade = max((word.a - word.r) * mix(0.5, 1.0, lit), around * 0.8 * lit * (1.0 - word.r));
  shade *= (1.0 - gone) * (1.0 - gone);
  float glow = textureLod(words, at, 4.5).r * (0.16 + 0.4 * pulse) * (1.0 - bright) * left;
  color = vec4(glass * body + (tint * glow + wide * 0.22 * shade) * (1.0 - body),
               body + shade * (1.0 - body)) * arrived;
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
    width * (portrait ? 0.095 : 0.066),
    MAX_ROWS,
    // Broad strokes, so that there is something to see through.
    { ...appFace(), weight: 800 },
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
    context.fillStyle = '#f00'
    context.fillText(row, width / 2, y)
  })
  // The blurred letters, as the shadow of a text beside the canvas: Safari
  // has no blur filter for one.
  context.globalCompositeOperation = 'lighter'
  context.shadowColor = '#0f0'
  context.shadowBlur = size * 0.09
  context.shadowOffsetX = width * 2
  context.fillStyle = '#000'
  rows.forEach((row, i) => {
    context.fillText(
      row,
      width / 2 - width * 2,
      height / 2 + (i - (rows.length - 1) / 2) * rowHeight,
    )
  })
  context.shadowColor = 'transparent'
  context.shadowOffsetX = 0
  context.globalCompositeOperation = 'source-over'
  return true
}

interface ShownLine {
  key: string
  texture: WebGLTexture
  seed: number
  since: number
  arrived: number
  /** When it began to come apart, and how the preset moved then. */
  left?: number
  motion?: Motion
}

interface Program {
  gl: WebGL2RenderingContext
  program: WebGLProgram
  /** Empty, and its own: Butterchurn leaves its attributes switched on. */
  vertices: WebGLVertexArrayObject
  uniform: (name: string) => WebGLUniformLocation | null
  picture: WebGLTexture
  pictureTarget: WebGLFramebuffer
}

function buildProgram(gl: WebGL2RenderingContext): Program | null {
  const program = gl.createProgram()
  const vertices = gl.createVertexArray()
  const picture = gl.createTexture()
  const pictureTarget = gl.createFramebuffer()
  if (!program || !vertices || !picture || !pictureTarget) return null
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
  gl.bindTexture(gl.TEXTURE_2D, picture)
  gl.texStorage2D(gl.TEXTURE_2D, PICTURE_LEVELS, gl.RGBA8, PICTURE_WIDTH, PICTURE_HEIGHT)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  gl.bindTexture(gl.TEXTURE_2D, null)
  gl.bindFramebuffer(gl.FRAMEBUFFER, pictureTarget)
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, picture, 0)
  gl.bindFramebuffer(gl.FRAMEBUFFER, null)
  const locations = new Map<string, WebGLUniformLocation | null>()
  const uniform = (name: string) => {
    if (!locations.has(name)) locations.set(name, gl.getUniformLocation(program, name))
    return locations.get(name)!
  }
  return { gl, program, vertices, uniform, picture, pictureTarget }
}

export class LyricLayer {
  private canvas: HTMLCanvasElement | null = null
  /** Undefined until the first line; null where it could not be built. */
  private program: Program | null | undefined
  private current: ShownLine | null = null
  /** The line before, coming apart. */
  private leaving: ShownLine | null = null
  /** Its hold is over; the same line must not come back. */
  private spent: string | null = null
  private beatIndex: number | null = null
  private beatAt = 0
  private beatStrength = 0

  /** After each frame Butterchurn has drawn, onto it. `now` must stand still
   * while the picture does. */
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
    if (this.leaving && now - this.leaving.left! >= LEAVE_MS) {
      gl.deleteTexture(this.leaving.texture)
      this.leaving = null
    }
    if (this.current || this.leaving) this.takePicture()
    const pulse = this.beatStrength * Math.exp(-(now - this.beatAt) / PULSE_MS)
    if (this.leaving) this.paint(this.leaving, pulse, now)
    if (this.current) {
      const held = now - this.current.since
      this.current.arrived = 1 - Math.exp(-held / ARRIVE_MS)
      const over = wanted !== this.current.key || held >= MAX_HOLD_MS
      const { targetFrameBuffer, texsizeX, texsizeY } = renderer
      if (targetFrameBuffer && texsizeX && texsizeY) {
        // On screen from the next frame on.
        const image = { buffer: targetFrameBuffer, width: texsizeX, height: texsizeY }
        this.paint(this.current, pulse, now, image, over ? 1 : TRACE)
      }
      this.paint(this.current, pulse, now)
      if (!over) return
      if (wanted === this.current.key) this.spent = wanted
      const { warpUVs, mesh_width, mesh_height } = renderer
      if (this.leaving) gl.deleteTexture(this.leaving.texture)
      this.leaving = this.current
      this.leaving.left = now
      if (warpUVs && mesh_width && mesh_height) {
        this.leaving.motion = motionOf(warpUVs, mesh_width, mesh_height)
      }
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
      const { gl, program, vertices, picture, pictureTarget } = this.program
      if (this.current) gl.deleteTexture(this.current.texture)
      if (this.leaving) gl.deleteTexture(this.leaving.texture)
      gl.deleteProgram(program)
      gl.deleteVertexArray(vertices)
      gl.deleteFramebuffer(pictureTarget)
      gl.deleteTexture(picture)
    }
    this.program = undefined
    this.current = null
    this.leaving = null
    this.spent = null
  }

  /** The finished frame, before any line is on it. */
  private takePicture(): void {
    if (!this.program) return
    const { gl, picture, pictureTarget } = this.program
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null)
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, pictureTarget)
    gl.blitFramebuffer(
      0,
      0,
      gl.drawingBufferWidth,
      gl.drawingBufferHeight,
      0,
      0,
      PICTURE_WIDTH,
      PICTURE_HEIGHT,
      gl.COLOR_BUFFER_BIT,
      gl.LINEAR,
    )
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.activeTexture(gl.TEXTURE0)
    gl.bindTexture(gl.TEXTURE_2D, picture)
    gl.generateMipmap(gl.TEXTURE_2D)
    gl.bindTexture(gl.TEXTURE_2D, null)
  }

  /** Onto the screen, or `trace` strong into the preset's image, which
   * Butterchurn keeps upside down. */
  private paint(
    line: ShownLine,
    pulse: number,
    now: number,
    image: { buffer: WebGLFramebuffer; width: number; height: number } | null = null,
    trace = 0,
  ): void {
    if (!this.program) return
    const { gl, program, vertices, uniform, picture } = this.program
    gl.bindFramebuffer(gl.FRAMEBUFFER, image?.buffer ?? null)
    if (image) gl.viewport(0, 0, image.width, image.height)
    else gl.viewport(0, 0, gl.drawingBufferWidth, gl.drawingBufferHeight)
    gl.useProgram(program)
    gl.bindVertexArray(vertices)
    gl.enable(gl.BLEND)
    gl.blendEquation(gl.FUNC_ADD)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    const textures = [line.texture, picture]
    textures.forEach((texture, unit) => {
      gl.activeTexture(gl.TEXTURE0 + unit)
      gl.bindTexture(gl.TEXTURE_2D, texture)
      // Butterchurn leaves samplers of its own bound, which would override
      // the texture's filtering; it binds them anew before it draws.
      gl.bindSampler(unit, null)
    })
    gl.uniform1i(uniform('words'), 0)
    gl.uniform1i(uniform('picture'), 1)
    gl.uniform1f(uniform('upsideDown'), image ? 1 : 0)
    gl.uniform1f(uniform('arrived'), line.arrived)
    gl.uniform1f(uniform('seed'), line.seed)
    gl.uniform1f(uniform('pulse'), pulse)
    gl.uniform1f(uniform('trace'), trace)
    // Above zero from its first frame on.
    gl.uniform1f(
      uniform('gone'),
      line.left === undefined ? 0 : Math.max(0.001, (now - line.left) / LEAVE_MS),
    )
    gl.uniform2fv(uniform('drift'), line.motion?.drift ?? [0, 0])
    gl.uniformMatrix2fv(uniform('turn'), false, line.motion?.turn ?? [0, 0, 0, 0])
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
