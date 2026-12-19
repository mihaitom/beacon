import { useAuthStore } from '@/stores/auth'
import { fetchConnect } from './http'

/** Music saved to this device (connect/routes/downloads.py). */

/** What to save, by the ids the app has. */
export interface DownloadTarget {
  /** What a ZIP of several songs is called. */
  name: string
  artists?: string[]
  albums?: string[]
  songs?: string[]
}

/** Which of the account's servers hand out their files, by key; the main
 * server's is ''. */
export function getDownloadSources(): Promise<Record<string, boolean>> {
  return fetchConnect<{ servers: Record<string, boolean> }>('/downloads/sources').then(
    (a) => a.servers,
  )
}

/** Has connect look up the songs; the answer is what downloadUrl() takes. */
export function prepareDownload(target: DownloadTarget): Promise<string> {
  return fetchConnect<{ download: string }>('/downloads', { method: 'POST', body: target }).then(
    (a) => a.download,
  )
}

/** Fetched by the browser itself, so token and session travel as query
 * parameters. */
export function downloadUrl(download: string): string {
  const auth = useAuthStore()
  const params = new URLSearchParams()
  if (auth.connectToken) params.set('token', auth.connectToken)
  if (auth.sessionId) params.set('session', auth.sessionId)
  return `${auth.apiUrl}/downloads/${encodeURIComponent(download)}?${params.toString()}`
}
