import type { Component } from 'vue'
import type { ServerType } from '@/services/capabilities'
import JellyfinIcon from './JellyfinIcon.vue'
import NavidromeIcon from './NavidromeIcon.vue'
import PlexIcon from './PlexIcon.vue'

const ICONS: Record<ServerType, Component> = {
  subsonic: NavidromeIcon,
  jellyfin: JellyfinIcon,
  plex: PlexIcon,
}

export function serverIcon(type: ServerType): Component {
  return ICONS[type]
}
