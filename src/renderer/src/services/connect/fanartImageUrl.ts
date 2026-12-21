// A module of its own: recommendations.ts needs it and is itself loaded by the
// stores fanart.ts depends on. Importing fanart.ts there closes a circle, in
// which a browser test that mocks fanart.ts waits for itself for ever.
import { useAuthStore } from '@/stores/auth'
import { fanartImageWidth } from './fanartWidth'

/** Loads one of Fanart.tv's images through connect, which disk-caches it and
 * serves it with a long Cache-Control — see connect/routes/fanart.py. The
 * token rides in the query because an <img>/background cannot send a header;
 * require_token accepts it there for exactly this. connect serves it as
 * WebP, scaled down to this screen (fanartImageWidth). */
export function fanartImageUrl(url: string): string {
  const auth = useAuthStore()
  const params = new URLSearchParams({ url, token: auth.connectToken })
  const width = fanartImageWidth()
  if (width) params.set('w', String(width))
  return `${auth.apiUrl}/fanart/image?${params.toString()}`
}
