import type { FigureGroup, FigureNode, FriendCard, StaysColumn } from './figure'

interface SetupContent {
  leftHead: string
  rightHead?: string
  left: FigureNode[]
  right?: FigureNode[]
  center: FigureGroup
}

interface FriendsContent {
  friends: FriendCard[]
}

export type HelpFigureContent = (SetupContent | FriendsContent) & {
  stays?: StaysColumn[]
  caption?: string
}

/** The help's pictures, by the name a page gives them
 * (`<!-- figure own-library -->`, services/help/docs.ts). In English like
 * the pages around them; the names are examples. */
export const HELP_FIGURES: Record<string, HelpFigureContent> = {
  'own-library': {
    leftHead: 'Who reaches it',
    left: [
      { id: 'browser', icon: 'mdi-web', name: 'Browser', sub: 'Your user name', kind: 'password' },
      {
        id: 'desktop',
        icon: 'mdi-laptop',
        name: 'Beacon desktop app',
        sub: 'One tick at sign-in',
        kind: 'sync',
        via: 'Account password and sync',
      },
      {
        id: 'apps',
        icon: 'mdi-cellphone-sound',
        name: 'Amperfy, Symfonium …',
        sub: 'One for each app',
        kind: 'app',
      },
      {
        id: 'automation',
        icon: 'mdi-home-automation',
        name: 'Home Assistant, own apps',
        sub: 'One for each app',
        kind: 'key',
      },
    ],
    center: {
      name: 'Beacon (Docker)',
      where: 'beacon.example',
      parts: [
        { icon: 'logo:beacon', name: 'Own library', sub: 'Accounts, passwords, scrobbling' },
        { icon: 'mdi-folder-music-outline', name: '/music', sub: 'Your music folder, mounted' },
      ],
    },
  },

  'sharing-with-friends': {
    friends: [
      {
        id: 'a',
        name: 'Friend A',
        sub: 'Navidrome and the desktop app',
        shares: { icon: 'logo:navidrome', name: 'Navidrome' },
        listensWith: {
          icon: 'mdi-laptop',
          name: 'Beacon desktop app',
          sub: 'Signed in to their Navidrome',
        },
        reachesHead: 'Added servers',
        reaches: [
          { icon: 'logo:beacon', name: "B's own library" },
          { icon: 'logo:jellyfin', name: "C's Jellyfin" },
        ],
      },
      {
        id: 'b',
        name: 'Friend B',
        sub: 'Beacon in Docker with its own library',
        shares: { icon: 'logo:beacon', name: 'Own library' },
        listensWith: {
          icon: 'mdi-server',
          name: 'Their Beacon',
          sub: 'Signed in to its own library',
        },
        reachesHead: 'Added servers',
        reaches: [
          { icon: 'logo:navidrome', name: "A's Navidrome" },
          { icon: 'logo:jellyfin', name: "C's Jellyfin" },
        ],
      },
      {
        id: 'c',
        name: 'Friend C',
        sub: 'Jellyfin only',
        shares: { icon: 'logo:jellyfin', name: 'Jellyfin' },
        listensWith: {
          icon: 'mdi-apps',
          name: 'Each server on its own',
          sub: 'Three sign-ins, each with its own search and queue',
        },
        reachesHead: 'Listens to, one by one',
        reaches: [
          { icon: 'logo:jellyfin', name: 'Their own Jellyfin' },
          { icon: 'logo:navidrome', name: "A's Navidrome" },
          { icon: 'logo:beacon', name: "B's own library" },
        ],
      },
    ],
    stays: [
      {
        icon: 'mdi-server-network',
        head: 'Stays with the server that shares',
        items: ['Accounts and passwords', 'Favourites, ratings, playlists', 'Play counts'],
      },
      {
        icon: 'mdi-server',
        head: "Stays with each friend's Beacon",
        items: [
          'Its speakers and casting',
          'Its settings and themes',
          'A listening history of its own',
        ],
      },
    ],
  },

  'in-front': {
    leftHead: 'Who reaches it',
    rightHead: 'Music from',
    left: [
      {
        id: 'browser',
        icon: 'mdi-web',
        name: 'Browser, phone',
        sub: "With the media server's account",
        kind: 'server',
      },
      {
        id: 'desktop',
        icon: 'mdi-laptop',
        name: 'Beacon desktop app',
        sub: 'Listening history and settings',
        kind: 'key',
      },
      {
        id: 'speakers',
        icon: 'mdi-speaker-wireless',
        name: 'Speakers',
        sub: 'Sonos, Chromecast, DLNA',
        kind: 'stream',
      },
    ],
    center: { name: 'Beacon', where: 'Docker' },
    right: [
      {
        id: 'server',
        icon: 'logo:navidrome+jellyfin+plex',
        name: 'Navidrome, Jellyfin or Plex',
        sub: 'Accounts, music, playlists',
        kind: 'server',
      },
    ],
  },

  'desktop-and-server': {
    leftHead: 'On the computer',
    rightHead: 'On the server',
    left: [
      {
        id: 'desktop',
        icon: 'mdi-laptop',
        name: 'Beacon desktop app',
        sub: 'Laptop',
        kind: 'sync',
      },
    ],
    center: {
      icon: 'mdi-swap-horizontal',
      name: 'Shared',
      facts: [
        'Listening history',
        'Settings',
        'Your themes',
        'Lyrics timing',
        'Added media servers',
        'Speakers in use',
      ],
    },
    right: [
      {
        id: 'server',
        icon: 'mdi-server',
        name: 'Beacon server',
        sub: 'beacon.example',
        kind: 'sync',
      },
    ],
    stays: [
      {
        icon: 'mdi-laptop',
        head: 'Stays on the computer',
        items: ['Audio quality', "This device's equalizer", 'Hue lights', 'Casting permissions'],
      },
      {
        icon: 'mdi-server',
        head: 'Only on the server',
        items: ['Plays from other devices, read from there', 'Imported plays'],
      },
    ],
  },

  'several-servers': {
    leftHead: 'You',
    rightHead: 'Music from',
    left: [
      {
        id: 'you',
        icon: 'mdi-web',
        name: 'Beacon',
        sub: "Browser or app, with the main server's account",
        kind: 'server',
      },
    ],
    center: { name: 'Beacon', facts: ['One search', 'One queue', 'The same speakers'] },
    right: [
      {
        id: 'navidrome',
        icon: 'logo:navidrome',
        name: 'Navidrome',
        sub: 'Main server',
        kind: 'server',
      },
      {
        id: 'jellyfin',
        icon: 'logo:jellyfin',
        name: 'Jellyfin',
        sub: 'Added server',
        kind: 'server',
      },
      {
        id: 'beacon',
        icon: 'logo:beacon',
        name: "Another Beacon's own library",
        sub: 'Added server',
        kind: 'server',
      },
    ],
    caption:
      "Every server's playlists show up too. A single playlist holds songs from its own server only.",
  },
}
