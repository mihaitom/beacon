/** Ids of items on a linked media server are `srv:<key>:<id>`, the main
 * server's are its own (connect/media/server_ids.py). */
const PREFIX = 'srv:'

/** Stands for a server's whole library where a music folder's id would. */
export const WHOLE_SERVER = '*'

/** The key of the server an item is on, '' for the main one. */
export function serverOf(id: string | null | undefined): string {
  if (!id?.startsWith(PREFIX)) return ''
  const end = id.indexOf(':', PREFIX.length)
  return end > PREFIX.length && end < id.length - 1 ? id.slice(PREFIX.length, end) : ''
}

export function wholeServerId(server: string): string {
  return server ? `${PREFIX}${server}:${WHOLE_SERVER}` : WHOLE_SERVER
}

/** The one server all of `ids` are on, or null when there are several. */
export function commonServer(ids: readonly string[]): string | null {
  const first = serverOf(ids[0])
  return ids.every((id) => serverOf(id) === first) ? first : null
}
