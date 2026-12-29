import { join } from 'path'
import {
  createWriteStream,
  existsSync,
  mkdirSync,
  readFileSync,
  renameSync,
  writeFileSync,
} from 'fs'
import { type ChildProcess, spawn } from 'child_process'
import { randomBytes } from 'crypto'
import { createConnection, createServer } from 'net'
import { open as openFile } from 'fs/promises'
import { format } from 'util'
import {
  BrowserWindow,
  type Rectangle,
  app,
  ipcMain,
  nativeImage,
  safeStorage,
  screen,
  shell,
} from 'electron'
import { electronApp, is, optimizer } from '@electron-toolkit/utils'
import { config as loadDotenv } from 'dotenv'
// Not `import { autoUpdater } from 'electron-updater'` — electron-updater is
// CommonJS, and Node's static named-export detection for it doesn't hold up
// once this runs as real ESM in a packaged build (works fine unpackaged/in
// dev, then throws "Named export 'autoUpdater' not found" at startup from
// inside an AppImage/asar). Default import + destructure is the reliable
// form across both.
import electronUpdaterPkg from 'electron-updater'
import type { TaskbarCommand, TaskbarState } from '../preload/index.d'

import previousIcon from '../../resources/taskbar/previous.png?asset&asarUnpack'
import previousIcon2x from '../../resources/taskbar/previous@2x.png?asset&asarUnpack'
import playIcon from '../../resources/taskbar/play.png?asset&asarUnpack'
import playIcon2x from '../../resources/taskbar/play@2x.png?asset&asarUnpack'
import pauseIcon from '../../resources/taskbar/pause.png?asset&asarUnpack'
import pauseIcon2x from '../../resources/taskbar/pause@2x.png?asset&asarUnpack'
import nextIcon from '../../resources/taskbar/next.png?asset&asarUnpack'
import nextIcon2x from '../../resources/taskbar/next@2x.png?asset&asarUnpack'

const { autoUpdater } = electronUpdaterPkg

// A second launch hands over to the window already open instead of opening
// another next to it - which also started a second connect backend. Before
// anything else, the log file included: setupFileLogging() rotates it, and
// a second instance would have moved the running one's log aside.
const isPrimaryInstance = app.requestSingleInstanceLock()
if (!isPrimaryInstance) app.exit(0)

// Without this, a packaged/installed build has nowhere for console.log/
// error to go at all — there's no terminal attached, so it's silently
// discarded (the reason a real support session ends up needing this file
// instead of just asking someone to run it from a terminal). Wraps
// console.* rather than replacing every call site with a dedicated logger,
// so this also captures startConnectServer()'s piped connect-server
// stdout/stderr below for free — that's the backend's own log output,
// exactly what's most useful for diagnosing a live playback/casting issue.
// Keeps exactly one previous session's file instead of growing forever —
// good enough for "what happened last time" without needing real rotation
// for an app this size.
function setupFileLogging(): void {
  const logDir = join(app.getPath('userData'), 'logs')
  mkdirSync(logDir, { recursive: true })
  const logFile = join(logDir, 'main.log')
  if (existsSync(logFile)) {
    try {
      renameSync(logFile, join(logDir, 'main.log.old'))
    } catch (error) {
      console.error('[logging] Failed to rotate previous log file:', error)
    }
  }
  const stream = createWriteStream(logFile, { flags: 'a' })
  for (const method of ['log', 'warn', 'error'] as const) {
    const original = console[method].bind(console)
    console[method] = (...args: unknown[]) => {
      original(...args)
      stream.write(`${new Date().toISOString()} [${method}] ${format(...args)}\n`)
    }
  }
  console.log(`[logging] Writing to ${logFile}`)
}
if (isPrimaryInstance) setupFileLogging()

// The log view in Settings reads this window's own log through here; it is
// this machine's file whichever connect the window talks to. Only bytes:
// reading them into entries and filtering is the renderer's
// (services/appLog.ts), where it can be tested.
const APP_LOG_FILES = { current: 'main.log', previous: 'main.log.old' } as const
/** The most one answer reads: a log of a start that ran for weeks is not
 * worth all of its first days. */
const APP_LOG_READ_MAX = 16 * 1024 * 1024

ipcMain.handle('app-log:sizes', async () => {
  const sizes: Partial<Record<keyof typeof APP_LOG_FILES, number>> = {}
  for (const [which, name] of Object.entries(APP_LOG_FILES)) {
    try {
      const file = await openFile(join(app.getPath('userData'), 'logs', name))
      sizes[which as keyof typeof APP_LOG_FILES] = (await file.stat()).size
      await file.close()
    } catch {
      // No such file yet.
    }
  }
  return sizes
})

ipcMain.handle('app-log:read', async (_event, which: unknown, from: unknown) => {
  if (which !== 'current' && which !== 'previous') throw new Error('Unknown log')
  const offset = typeof from === 'number' && from >= 0 ? Math.floor(from) : 0
  const file = await openFile(join(app.getPath('userData'), 'logs', APP_LOG_FILES[which]))
  try {
    const size = (await file.stat()).size
    const start = Math.max(Math.min(offset, size), size - APP_LOG_READ_MAX)
    const buffer = Buffer.alloc(size - start)
    await file.read(buffer, 0, buffer.length, start)
    return { start, size, bytes: new Uint8Array(buffer) }
  } finally {
    await file.close()
  }
})

// Without this, Chromium's OSCrypt backend auto-detection on Linux only
// tries libsecret/kwallet when it recognizes the desktop environment (GNOME/
// KDE via $XDG_CURRENT_DESKTOP etc.) — on anything else (Hyprland, sway, i3,
// ...) it silently falls back to no encryption at all even if a Secret
// Service daemon is running and reachable. Forcing the switch explicitly
// makes safeStorage try libsecret regardless of desktop environment. Must
// run before app.whenReady().
if (
  process.platform === 'linux' &&
  !process.argv.some((arg) => arg.startsWith('--password-store='))
) {
  app.commandLine.appendSwitch('password-store', 'gnome-libsecret')
}

// ── Window state ────────────────────────────────────────────────────────────

const DEFAULT_WINDOW_SIZE = { width: 1200, height: 800 }

interface WindowState extends Rectangle {
  maximized: boolean
}

/** Where the window was last time, as long as that is still on a screen -
 * a monitor unplugged since would otherwise open it out of reach. Its size
 * is kept either way, shrunk to fit the screen it opens on. */
function restoredBounds(saved: WindowState | undefined): Partial<Rectangle> {
  if (!saved) return DEFAULT_WINDOW_SIZE
  const { workArea } = screen.getDisplayMatching(saved)
  const size = {
    width: Math.min(saved.width, workArea.width),
    height: Math.min(saved.height, workArea.height),
  }
  const onScreen =
    saved.x < workArea.x + workArea.width &&
    saved.x + saved.width > workArea.x &&
    saved.y < workArea.y + workArea.height &&
    saved.y + saved.height > workArea.y
  return onScreen ? { ...size, x: saved.x, y: saved.y } : size
}

/** The size it had before it was maximized, so un-maximizing after the
 * next start lands where the person left it. */
function saveWindowState(window: BrowserWindow): void {
  writeAppSettings({
    ...readAppSettings(),
    window: { ...window.getNormalBounds(), maximized: window.isMaximized() },
  })
}

// ── Windows taskbar ─────────────────────────────────────────────────────────
//
// The playback buttons in the window's taskbar preview, and the song's
// progress over its icon. Windows only: setThumbarButtons exists nowhere
// else, and a progress bar on the macOS dock or a Linux launcher reads as a
// download that never finishes.

function taskbarIcon(path1x: string, path2x: string): Electron.NativeImage {
  const image = nativeImage.createFromPath(path1x)
  image.addRepresentation({ scaleFactor: 2, buffer: nativeImage.createFromPath(path2x).toPNG() })
  return image
}

let taskbarIcons: Record<'previous' | 'play' | 'pause' | 'next', Electron.NativeImage> | null = null
// The buttons are only set again when one of them changes: setting them
// redraws the preview, and the progress arrives every few seconds.
let lastThumbarKey = ''

function updateTaskbar(window: BrowserWindow, state: TaskbarState): void {
  if (process.platform !== 'win32') return
  window.setProgressBar(state.progress ?? -1, { mode: state.playing ? 'normal' : 'paused' })

  const key = JSON.stringify([
    state.playing,
    state.canPlay,
    state.canPrevious,
    state.canNext,
    state.labels,
  ])
  if (key === lastThumbarKey) return
  lastThumbarKey = key
  taskbarIcons ??= {
    previous: taskbarIcon(previousIcon, previousIcon2x),
    play: taskbarIcon(playIcon, playIcon2x),
    pause: taskbarIcon(pauseIcon, pauseIcon2x),
    next: taskbarIcon(nextIcon, nextIcon2x),
  }
  const send = (command: TaskbarCommand) => () =>
    window.webContents.send('taskbar:command', command)
  window.setThumbarButtons([
    {
      tooltip: state.labels.previous,
      icon: taskbarIcons.previous,
      flags: state.canPrevious ? [] : ['disabled'],
      click: send('previous'),
    },
    {
      tooltip: state.labels.play,
      icon: state.playing ? taskbarIcons.pause : taskbarIcons.play,
      flags: state.canPlay ? [] : ['disabled'],
      click: send('toggle-play'),
    },
    {
      tooltip: state.labels.next,
      icon: taskbarIcons.next,
      flags: state.canNext ? [] : ['disabled'],
      click: send('next'),
    },
  ])
}

ipcMain.on('taskbar:update', (event, state: TaskbarState) => {
  const window = BrowserWindow.fromWebContents(event.sender)
  if (window) updateTaskbar(window, state)
})

function createWindow(): void {
  const saved = readAppSettings().window
  const mainWindow = new BrowserWindow({
    ...restoredBounds(saved),
    autoHideMenuBar: true,
    show: false,
    webPreferences: {
      preload: join(__dirname, '../preload/index.mjs'),
      // Electron's sandboxed preload loader can't run an ES module
      // preload script (this one is .mjs — package.json's "type":
      // "module" makes electron-vite build it that way) — contextBridge
      // never fires, window.api/window.electron end up undefined, and
      // nothing throws or logs anywhere visible. Standard electron-vite/
      // electron-toolkit fix: disable the sandbox for this window so the
      // preload's synchronous ESM import graph can actually execute.
      sandbox: false,
    },
  })

  mainWindow.on('ready-to-show', () => {
    if (saved?.maximized) mainWindow.maximize()
    mainWindow.show()
  })
  mainWindow.on('close', (event) => {
    saveWindowState(mainWindow)
    // Closing the window is quitting everywhere but macOS - and by the time
    // window-all-closed fires, the renderer is gone and can't finish its
    // part of requestQuit() any more (stop casting, save the play queue).
    // So the close waits for it here instead; finishQuit()'s own close
    // goes through.
    if (process.platform === 'darwin' || quitting) return
    event.preventDefault()
    requestQuit()
  })

  mainWindow.webContents.setWindowOpenHandler((details) => {
    // Only hand http(s) URLs to the OS's default handler. `details.url`
    // can originate from data served by a user-configured (and
    // potentially compromised) Navidrome/Subsonic/Jellyfin server — e.g.
    // a radio station's homePageUrl — so a crafted non-http scheme
    // (file:, or a third-party protocol handler) must not reach
    // shell.openExternal, which is the exact pattern behind several
    // real Electron protocol-handler-exploitation CVEs.
    try {
      const url = new URL(details.url)
      if (url.protocol === 'http:' || url.protocol === 'https:') {
        shell.openExternal(details.url)
      }
    } catch {
      // Not a parseable URL — do nothing rather than risk handing a
      // malformed string to the OS shell.
    }
    return { action: 'deny' }
  })

  // The preload hands window.api to whatever page is in this window, so no
  // other page may get in: a dropped file, or a link without a new window.
  // Loading the app itself again has to work.
  mainWindow.webContents.on('will-navigate', (event) => {
    const page = (url: string) => url.replace(/[?#].*$/, '')
    if (page(event.url) !== page(mainWindow.webContents.getURL())) event.preventDefault()
  })

  if (is.dev && process.env['ELECTRON_RENDERER_URL']) {
    mainWindow.loadURL(process.env['ELECTRON_RENDERER_URL'])
  } else {
    mainWindow.loadFile(join(__dirname, '../renderer/index.html'))
  }
}

// Backs the renderer's secure-storage IPC calls (see preload/index.ts and
// renderer stores/auth.ts). One JSON file in userData, each value encrypted
// via Electron's safeStorage (OS keychain/DPAPI/libsecret) when available.
// Falls back to a clearly-marked base64 encoding (not real protection, just
// avoids raw plaintext) on setups without a usable OS credential store —
// encrypting would throw in that case rather than failing softly.
interface StoredEntry {
  mode: 'enc' | 'plain'
  data: string
}

function secureStorageFilePath(): string {
  return join(app.getPath('userData'), 'secure-storage.json')
}

function readSecureStore(): Record<string, StoredEntry> {
  try {
    return JSON.parse(readFileSync(secureStorageFilePath(), 'utf-8'))
  } catch {
    return {}
  }
}

function writeSecureStore(store: Record<string, StoredEntry>): void {
  writeFileSync(secureStorageFilePath(), JSON.stringify(store))
}

async function encodeEntry(value: string): Promise<StoredEntry> {
  return (await safeStorage.isAsyncEncryptionAvailable())
    ? { mode: 'enc', data: (await safeStorage.encryptStringAsync(value)).toString('base64') }
    : { mode: 'plain', data: Buffer.from(value, 'utf-8').toString('base64') }
}

ipcMain.handle('secure-storage:get', async (_event, key: string): Promise<string | null> => {
  const entry = readSecureStore()[key]
  if (!entry) return null
  const buffer = Buffer.from(entry.data, 'base64')
  if (entry.mode === 'plain') return buffer.toString('utf-8')

  const { result, shouldReEncrypt } = await safeStorage.decryptStringAsync(buffer)
  // The OS key was rotated (or a stronger one became available) - store the
  // value under the current key so it stays readable.
  if (shouldReEncrypt) {
    const reEncrypted = await encodeEntry(result)
    const store = readSecureStore()
    store[key] = reEncrypted
    writeSecureStore(store)
  }
  return result
})

ipcMain.handle('secure-storage:set', async (_event, key: string, value: string): Promise<void> => {
  const entry = await encodeEntry(value)
  const store = readSecureStore()
  store[key] = entry
  writeSecureStore(store)
})

ipcMain.handle('secure-storage:delete', (_event, key: string): void => {
  const store = readSecureStore()
  delete store[key]
  writeSecureStore(store)
})

// ── Bundled connect backend (packaged builds only) ──────────────────────────
//
// Dev keeps today's flow unchanged — `pnpm dev` runs connect/ separately via
// the `dev:connect` script, and readConnectDefaults() below still reads its
// .env/.connect-token the same way it always has. Rebuilding the PyInstaller
// binary on every source change would kill iteration speed, so unpackaged
// runs are never expected to spawn it themselves. A packaged build has no
// such separately-started process to rely on, so Electron spawns the bundled
// binary itself instead (see electron-builder.yml's `extraResources`, built
// by `connect/packaging/build-binary.py`).
//
// The port is a free one the OS hands out per launch (findFreePort() below),
// so a second Beacon instance or anything else on 7071 can't stop this
// one's backend from starting - unless a fixed port is set (Settings, or
// BEACON_PORT), which home automation needs to find the backend again after
// a restart. A fixed port that is taken falls back to a free one rather
// than leaving the app without a backend; see resolveConnectPort().
let packagedConnectPort = 7071
// Generated fresh per launch — unlike connect/.connect-token (used by the
// dev flow, where the backend runs independently and needs a stable value
// across restarts), a bundled/spawned backend only ever needs to agree with
// *this* process, which already knows the value it generated.
const packagedConnectToken = randomBytes(32).toString('hex')
let connectProcess: ChildProcess | null = null

function findFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = createServer()
    srv.unref()
    srv.on('error', reject)
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address() as { port: number }
      srv.close(() => resolve(port))
    })
  })
}

const CONNECT_PORT_ENV = 'BEACON_PORT'
// Below 1024 needs root on Linux/macOS.
const MIN_FIXED_PORT = 1024
const MAX_PORT = 65535

// Settings main needs before the renderer exists - the port is picked
// before connect starts, so it can't live in connect. Plain JSON: nothing in
// it is secret.
interface AppSettings {
  connectPort?: number
  window?: WindowState
}

function appSettingsPath(): string {
  return join(app.getPath('userData'), 'app-settings.json')
}

function readAppSettings(): AppSettings {
  try {
    return JSON.parse(readFileSync(appSettingsPath(), 'utf-8'))
  } catch {
    return {}
  }
}

function writeAppSettings(settings: AppSettings): void {
  writeFileSync(appSettingsPath(), JSON.stringify(settings))
}

function isValidFixedPort(port: unknown): port is number {
  return (
    Number.isInteger(port) && (port as number) >= MIN_FIXED_PORT && (port as number) <= MAX_PORT
  )
}

function configuredConnectPort(): { port: number | null; fromEnvironment: boolean } {
  const fromEnv = Number(process.env[CONNECT_PORT_ENV])
  if (process.env[CONNECT_PORT_ENV] && isValidFixedPort(fromEnv)) {
    return { port: fromEnv, fromEnvironment: true }
  }
  const stored = readAppSettings().connectPort
  return { port: isValidFixedPort(stored) ? stored : null, fromEnvironment: false }
}

// 0.0.0.0, not 127.0.0.1 like findFreePort(): connect binds every interface,
// and a port taken on the LAN side only would pass a loopback-only check.
function portIsFree(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const srv = createServer()
    srv.unref()
    srv.once('error', () => resolve(false))
    srv.listen(port, '0.0.0.0', () => srv.close(() => resolve(true)))
  })
}

async function resolveConnectPort(): Promise<number> {
  const { port } = configuredConnectPort()
  if (port !== null) {
    if (await portIsFree(port)) return port
    console.warn(`[connect] Port ${port} is in use, using a free one instead`)
  }
  return findFreePort()
}

ipcMain.handle('app-config:get-connect-port', () => ({
  ...configuredConnectPort(),
  // null in dev, where connect runs on its own and its .env decides.
  current: app.isPackaged ? packagedConnectPort : null,
}))

ipcMain.handle('app-config:set-connect-port', (_event, port: number | null): void => {
  if (port !== null && !isValidFixedPort(port)) throw new Error(`Invalid port: ${port}`)
  const settings = readAppSettings()
  if (port === null) delete settings.connectPort
  else settings.connectPort = port
  writeAppSettings(settings)
})

// The ffmpeg shipped alongside the backend (see build/ffmpeg/README.md for
// what it is and how it's built), or null when this build has none and the
// backend should look on PATH as it always has. An FFMPEG_PATH already in
// the environment wins over both, so a user with their own build can still
// point us at it.
function bundledFfmpegPath(): string | null {
  if (process.env.FFMPEG_PATH) return null
  const name = process.platform === 'win32' ? 'ffmpeg.exe' : 'ffmpeg'
  const path = join(process.resourcesPath, 'ffmpeg', name)
  return existsSync(path) ? path : null
}

function startConnectServer(): void {
  const binaryName = process.platform === 'win32' ? 'connect-server.exe' : 'connect-server'
  const binaryPath = join(process.resourcesPath, 'connect-server', binaryName)
  if (!existsSync(binaryPath)) {
    console.error(`[connect] Bundled binary not found: ${binaryPath}`)
    return
  }

  const ffmpegPath = bundledFfmpegPath()
  console.log(`[connect] ffmpeg: ${ffmpegPath ?? process.env.FFMPEG_PATH ?? 'from PATH'}`)

  connectProcess = spawn(binaryPath, [], {
    env: {
      ...process.env,
      CONNECT_INTERNAL_TOKEN: packagedConnectToken,
      PORT: String(packagedConnectPort),
      // Everything connect persists (AirPlay pairings, the Jellyfin/Plex
      // client ids, settings, caches) — userData survives app updates, unlike the
      // packaged binary's own resources folder, which gets replaced
      // wholesale on every update.
      CONNECT_DATA_DIR: app.getPath('userData'),
      ...(ffmpegPath ? { FFMPEG_PATH: ffmpegPath } : {}),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })

  connectProcess.stdout?.on('data', (data: Buffer) => {
    for (const line of data.toString().split('\n')) {
      if (line.trim()) console.log(`[connect] ${line.trimEnd()}`)
    }
  })
  // Not console.error — connect/main.py's own root logger is a plain
  // logging.StreamHandler(), which defaults to stderr regardless of level
  // (standard Python convention, not an error signal). Routing it through
  // console.error tagged every single INFO line from the backend as
  // "[error]" in setupFileLogging()'s file — misleading, since the line's
  // *actual* level is already right there as visible text ("INFO ..."). A
  // real backend crash/traceback still shows up just as clearly via
  // console.log, just without a doubly-misleading wrapper on top of it.
  connectProcess.stderr?.on('data', (data: Buffer) => {
    for (const line of data.toString().split('\n')) {
      if (line.trim()) console.log(`[connect] ${line.trimEnd()}`)
    }
  })
  connectProcess.on('error', (error) => {
    console.error('[connect] Failed to start bundled backend:', error)
  })
  connectProcess.on('exit', (code, signal) => {
    console.log(`[connect] Bundled backend exited (code=${code}, signal=${signal})`)
    connectProcess = null
  })
}

// spawn() above only means the OS has started the process — the bundled
// PyInstaller binary still needs real wall-clock time (interpreter startup,
// importing FastAPI/uvicorn/media libs) before it's actually listening.
// Without waiting for that here, createWindow() below used to load the
// renderer immediately after spawn(), which could fire its very first
// /config request before anything was listening on packagedConnectPort yet
// — a genuine (if usually self-resolving a moment later) "Connect backend
// unreachable" error on an otherwise-correct port. A single TCP connect
// succeeding is enough to know the port is bound and accepting connections;
// it doesn't need to be a real HTTP/authenticated request.
function waitForConnectReady(port: number, timeoutMs = 10_000): Promise<void> {
  const deadline = Date.now() + timeoutMs
  return new Promise((resolve) => {
    const attempt = (): void => {
      const socket = createConnection({ host: '127.0.0.1', port }, () => {
        socket.destroy()
        resolve()
      })
      socket.on('error', () => {
        socket.destroy()
        if (Date.now() >= deadline) {
          console.error(
            `[connect] Backend still not reachable on port ${port} after ${timeoutMs}ms — continuing anyway`,
          )
          resolve()
          return
        }
        setTimeout(attempt, 100)
      })
    }
    attempt()
  })
}

function stopConnectServer(): void {
  // Default kill() sends SIGTERM, which uvicorn (see connect/main.py)
  // already shuts down on gracefully — no separate "please stop" request
  // needed first. Idempotent — safe to call from more than one shutdown
  // hook (see the app.on() handlers below).
  connectProcess?.kill()
  connectProcess = null
}

// Learns the Connect API token the same way the Python backend resolves it (see
// connect/core/auth.py), so the renderer never has to ask the user to type
// it in — same idea as the web/Docker build's nginx config injecting
// X-Connect-Token itself (see ng.conf.template): a trusted layer the user
// never sees knows the secret, instead of the login form asking for it.
//
// Packaged builds bypass the file-based resolution entirely: startConnectServer()
// above already generated packagedConnectToken and knows exactly which port
// it told the bundled binary to listen on. Dev reads connect/.connect-token,
// the random token the backend generates on first run and persists so it
// stays stable across restarts.
function readConnectDefaults(): { connectToken: string; connectUrl: string } {
  if (app.isPackaged) {
    return {
      connectToken: packagedConnectToken,
      connectUrl: `http://localhost:${packagedConnectPort}`,
    }
  }

  const connectDir = join(__dirname, '../../connect')
  const envPath = join(connectDir, '.env')
  const parsed = existsSync(envPath) ? (loadDotenv({ path: envPath }).parsed ?? {}) : {}
  const port = parsed.PORT || '7071'

  const tokenFile = join(connectDir, '.connect-token')
  const connectToken = existsSync(tokenFile) ? readFileSync(tokenFile, 'utf-8').trim() : ''

  return {
    connectToken,
    connectUrl: `http://localhost:${port}`,
  }
}

ipcMain.handle('app-config:get-connect-defaults', () => readConnectDefaults())

// Downloads the release the renderer found newest on the chosen update
// channel (services/updateCheck.ts) and installs it on the next quit, with
// electron's native "restart to update" prompt. Asked for by the renderer
// rather than checked here on its own: the channel can include development
// builds, and electron-updater's own GitHub lookup never moves a development
// build on to the release that ends its line. A no-op outside a packaged
// build (electron-updater looks for app-update.yml, which only exists in a
// real electron-builder output) and opt-out-able via DISABLE_AUTO_UPDATES.
//
// The tag is checked before it becomes part of a URL: only a version tag of
// this repo's own releases (electron-builder.yml's `publish` block).
const RELEASE_TAG = /^v\d+\.\d+\.\d+(-dev\.\d+)?$/
const RELEASE_DOWNLOADS = 'https://github.com/mihaitom/beacon/releases/download'
let updateTag: string | null = null

ipcMain.handle('updater:download', async (_event, tag: unknown): Promise<void> => {
  if (!app.isPackaged || process.env['DISABLE_AUTO_UPDATES']) return
  if (typeof tag !== 'string' || !RELEASE_TAG.test(tag) || tag === updateTag) return
  updateTag = tag
  autoUpdater.autoInstallOnAppQuit = true
  autoUpdater.setFeedURL({ provider: 'generic', url: `${RELEASE_DOWNLOADS}/${tag}` })
  try {
    await autoUpdater.checkForUpdatesAndNotify()
  } catch (error) {
    updateTag = null
    console.error('[updater] Update to', tag, 'failed:', error)
  }
})

app.on('second-instance', () => {
  const window = BrowserWindow.getAllWindows()[0]
  if (!window) return
  if (window.isMinimized()) window.restore()
  window.show()
  window.focus()
})

app.whenReady().then(async () => {
  if (!isPrimaryInstance) return
  electronApp.setAppUserModelId('com.beacon.app')

  app.on('browser-window-created', (_, window) => {
    optimizer.watchWindowShortcuts(window)
  })

  if (app.isPackaged) {
    packagedConnectPort = await resolveConnectPort()
    startConnectServer()
    await waitForConnectReady(packagedConnectPort)
  }
  createWindow()

  app.on('activate', () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow()
  })
})

// True once the quit flow below has actually started — lets the second,
// self-triggered 'before-quit' (fired by finishQuit()'s own app.quit() call)
// tell itself apart from the very first quit request and just let it
// through, instead of looping back into requestQuit() again.
let quitting = false

function finishQuit(): void {
  stopConnectServer()
  app.quit()
}

// Casting doesn't stop on its own just because this app closes — the
// backend keeps streaming to Sonos/Chromecast/DLNA/AirPlay until told
// otherwise (or until its own session-idle reaper eventually kicks in, way
// later than a user would expect). Only the renderer's connect store can
// actually stop it correctly though: doing it here would need the same
// key to the account's connect session, which only the renderer has
// (stores/auth.ts). So: ask the renderer, wait briefly for it to
// confirm, then tear down for real either way.
function requestQuit(): void {
  if (quitting) return
  quitting = true

  const win = BrowserWindow.getAllWindows()[0]
  if (!win) {
    finishQuit()
    return
  }

  let settled = false
  const finish = (): void => {
    if (settled) return
    settled = true
    finishQuit()
  }
  ipcMain.once('app:before-quit-done', finish)
  // The renderer might be slow (a device taking a moment to respond) or
  // simply gone (crashed) — don't hang app quit on it indefinitely.
  setTimeout(finish, 3000)
  win.webContents.send('app:before-quit')
}

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') {
    requestQuit()
  }
})

// Covers macOS, where window-all-closed above doesn't quit the app (it stays
// resident, per OS convention) — before-quit still fires here right before
// the process actually exits. Also the second entry point once requestQuit()
// itself is already running everywhere else (its finishQuit() calling
// app.quit() re-fires this event) — the `quitting` guard lets that second
// firing proceed instead of preventing default forever.
app.on('before-quit', (event) => {
  if (quitting) return
  event.preventDefault()
  requestQuit()
})

// A raw OS signal (Ctrl+C in a dev-mode terminal, or `concurrently -k`
// forwarding SIGTERM when the connect dev process exits first — see
// package.json's `dev` script) kills this process immediately via Node's
// default signal disposition. Electron's own 'before-quit'/'window-all-closed'
// above are never reached that way — those only fire for app.quit() calls
// and actual window closes, not raw signals — so without this, a dev-mode
// Ctrl+C stopped this process but left casting running on the device
// (Python does shut down cleanly on its own signal — this is specifically
// about *this* process never asking it to stop streaming first). Registering
// a handler here overrides Node's default "just die" behavior and routes
// through the exact same clean-shutdown flow instead.
process.on('SIGINT', requestQuit)
process.on('SIGTERM', requestQuit)
