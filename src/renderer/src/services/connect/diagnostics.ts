import { fetchConnect } from './http'

/** What connect adds to the setup summary (connect/core/diagnostics.py):
 * versions, speaker models and how it runs. Never an address or a name. */
export interface ConnectDiagnostics {
  servers: {
    main_version: string
    /** By linked server key; "" where the server did not say. */
    linked_versions: Record<string, string>
  }
  /** Speaker models per type from the last search, "" where unknown. */
  speakers: Record<'sonos' | 'airplay' | 'chromecast' | 'dlna', string[]>
  install: {
    docker: boolean
    os: string
    python: string
    ffmpeg: string
    log_level: string
    trusted_proxies_custom: boolean
    audiomuse: boolean
    lastfm: boolean
    fanart_key: boolean
  }
}

export async function getDiagnostics(): Promise<ConnectDiagnostics> {
  return fetchConnect<ConnectDiagnostics>('/diagnostics')
}
