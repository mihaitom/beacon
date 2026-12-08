import type { ServerCapabilities } from '@/services/capabilities'
import { serverOf } from '@/services/serverIds'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { Playlist } from '@/types/library'

/** Whether a playlist is the signed-in user's own, to rename, delete and
 * list under "My playlists". The Jellyfin and Plex bridges say so outright,
 * since neither server names an owner Beacon could compare; a Subsonic
 * server only names one. `username` is the account's on the main server;
 * on a linked one it goes by its own. */
export function isOwnedBy(playlist: Playlist, username: string): boolean {
  const account = serverOf(playlist.id) ? useLinkedServersStore().usernameOf(playlist.id) : username
  return playlist.ownedByUser ?? playlist.owner === account
}

/** Whether this account may rename and delete a playlist: its owner, or a
 * Navidrome admin, whom the server lets change anyone's - on the main
 * server, which is the one `capabilities` is about. */
export function canManagePlaylist(
  playlist: Playlist,
  username: string,
  capabilities: Pick<ServerCapabilities, 'playlistAdmin'>,
): boolean {
  return (capabilities.playlistAdmin && !serverOf(playlist.id)) || isOwnedBy(playlist, username)
}
