import type { Component } from 'vue'
import type { ServerType } from '@/services/capabilities'
import BeaconLibraryIcon from './BeaconLibraryIcon.vue'
import JellyfinIcon from './JellyfinIcon.vue'
import NavidromeIcon from './NavidromeIcon.vue'
import PlexIcon from './PlexIcon.vue'

const ICONS: Record<ServerType, Component> = {
  subsonic: NavidromeIcon,
  jellyfin: JellyfinIcon,
  plex: PlexIcon,
}

/** A server's logo. Another Beacon's library is a Subsonic server that says
 * what it is (`software`), and gets Beacon's. */
export function serverIcon(type: ServerType | 'beacon', software?: string | null): Component {
  if (type === 'beacon' || software === 'beacon') return BeaconLibraryIcon
  return ICONS[type]
}
