import { ElectronAPI } from '@electron-toolkit/preload'

interface SecureStorageApi {
  get(key: string): Promise<string | null>
  set(key: string, value: string): Promise<void>
  delete(key: string): Promise<void>
}

/** The fixed port for the bundled backend, if one is set. `current` is the
 * port it actually runs on this launch - different when the fixed one was
 * taken - and null in dev, where connect runs on its own. */
export interface ConnectPortInfo {
  port: number | null
  fromEnvironment: boolean
  current: number | null
}

interface AppConfigApi {
  getConnectDefaults(): Promise<{ connectToken: string; connectUrl: string }>
  getConnectPort(): Promise<ConnectPortInfo>
  /** Takes effect on the next start. null goes back to a free port. */
  setConnectPort(port: number | null): Promise<void>
}

/** The desktop app's own updates. Which release is newest for the chosen
 * channel is the renderer's answer (services/updateCheck.ts); main only
 * fetches it. */
interface UpdaterApi {
  /** Downloads the release tagged `tag` if it is newer than this copy, to
   * install on the next quit. Nothing outside a packaged app. */
  download(tag: string): Promise<void>
}

/** This window's own log, `main.log` of this start and `main.log.old` of
 * the one before, as bytes; services/appLog.ts reads them into entries. */
interface AppLogApi {
  /** The bytes of each file there is. */
  sizes(): Promise<Partial<Record<'current' | 'previous', number>>>
  /** From byte `from` to the end - or, for a very long log, from as far
   * back as one answer reaches: `start` says where it began. */
  read(
    which: 'current' | 'previous',
    from: number,
  ): Promise<{ start: number; size: number; bytes: Uint8Array }>
}

interface AppLifecycleApi {
  onBeforeQuit(handler: () => void): void
  beforeQuitDone(): void
}

/** What the Windows taskbar shows for the window: the playback buttons in
 * its preview and the song's progress over its icon. Ignored elsewhere. */
export interface TaskbarState {
  playing: boolean
  canPlay: boolean
  canPrevious: boolean
  canNext: boolean
  /** 0-1 through the song, or null for nothing to show (a station, or
   * nothing loaded). */
  progress: number | null
  /** The buttons' tooltips, in the app's language. */
  labels: { previous: string; play: string; next: string }
}

export type TaskbarCommand = 'previous' | 'toggle-play' | 'next'

interface TaskbarApi {
  update(state: TaskbarState): void
  onCommand(handler: (command: TaskbarCommand) => void): void
}

declare global {
  interface Window {
    // Absent in the web build (no Electron preload) — every access needs
    // to handle that (see stores/auth.ts's window.api-optional branches).
    electron?: ElectronAPI
    api?: {
      secureStorage: SecureStorageApi
      appConfig: AppConfigApi
      appLifecycle: AppLifecycleApi
      appLog: AppLogApi
      updater: UpdaterApi
      taskbar: TaskbarApi
    }
    // Injected by the web/Docker build's settings.js (see
    // settings.js.template + ng.conf.template) — nginx's same-origin
    // "/api" location for connect-native calls (see services/connect/
    // http.ts). __CONNECT_TOKEN__ is deliberately never set there —
    // nginx injects X-Connect-Token server-side instead, so the browser
    // never has to know it (see stores/auth.ts's loadConnectDefaults()).
    // Both are absent in the Electron build.
    __CONNECT_URL__?: string
    __CONNECT_URL_BASE__?: string
    __CONNECT_TOKEN__?: string
  }
}
