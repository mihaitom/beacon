import { contextBridge, ipcRenderer } from 'electron'
import { electronAPI } from '@electron-toolkit/preload'
import type { TaskbarCommand, TaskbarState } from './index.d'

interface ConnectPortInfo {
  port: number | null
  fromEnvironment: boolean
  current: number | null
}

const api = {
  secureStorage: {
    get: (key: string): Promise<string | null> => ipcRenderer.invoke('secure-storage:get', key),
    set: (key: string, value: string): Promise<void> =>
      ipcRenderer.invoke('secure-storage:set', key, value),
    delete: (key: string): Promise<void> => ipcRenderer.invoke('secure-storage:delete', key),
  },
  appConfig: {
    getConnectDefaults: (): Promise<{ connectToken: string; connectUrl: string }> =>
      ipcRenderer.invoke('app-config:get-connect-defaults'),
    getConnectPort: (): Promise<ConnectPortInfo> =>
      ipcRenderer.invoke('app-config:get-connect-port'),
    setConnectPort: (port: number | null): Promise<void> =>
      ipcRenderer.invoke('app-config:set-connect-port', port),
  },
  appLifecycle: {
    // Main can't stop an active cast session itself (see main/index.ts —
    // it doesn't know the per-login connect session id, only the
    // renderer's auth store does), so it asks the renderer to do it and
    // waits for beforeQuitDone() before actually exiting.
    onBeforeQuit: (handler: () => void): void => {
      ipcRenderer.on('app:before-quit', () => handler())
    },
    beforeQuitDone: (): void => {
      ipcRenderer.send('app:before-quit-done')
    },
  },
  appLog: {
    sizes: (): Promise<Partial<Record<'current' | 'previous', number>>> =>
      ipcRenderer.invoke('app-log:sizes'),
    read: (
      which: 'current' | 'previous',
      from: number,
    ): Promise<{ start: number; size: number; bytes: Uint8Array }> =>
      ipcRenderer.invoke('app-log:read', which, from),
  },
  updater: {
    download: (tag: string): Promise<void> => ipcRenderer.invoke('updater:download', tag),
  },
  taskbar: {
    update: (state: TaskbarState): void => {
      ipcRenderer.send('taskbar:update', state)
    },
    onCommand: (handler: (command: TaskbarCommand) => void): void => {
      ipcRenderer.on('taskbar:command', (_event, command: TaskbarCommand) => handler(command))
    },
  },
}

if (process.contextIsolated) {
  try {
    contextBridge.exposeInMainWorld('electron', electronAPI)
    contextBridge.exposeInMainWorld('api', api)
  } catch (error) {
    console.error(error)
  }
} else {
  // @ts-expect-error (define in dts)
  window.electron = electronAPI
  // @ts-expect-error (define in dts)
  window.api = api
}
