/** The kinds of access a line in a setup figure stands for, in the order a
 * legend lists them, with the word for each. In English, like the help the
 * figures are drawn for. */
export const ACCESS_KINDS = {
  password: { icon: 'mdi-account-key-outline', label: 'Account password' },
  signIn: { icon: 'mdi-account-key-outline', label: 'Sign-in' },
  app: { icon: 'mdi-form-textbox-password', label: 'App password' },
  key: { icon: 'mdi-key-variant', label: 'Device key' },
  sync: { icon: 'mdi-sync', label: 'Sync' },
  server: { icon: 'mdi-server-network', label: "Media server's login" },
  music: { icon: 'mdi-folder-music-outline', label: 'Reads the folder' },
  stream: { icon: 'mdi-waveform', label: 'Fetches the stream' },
} as const

export type AccessKind = keyof typeof ACCESS_KINDS

/** One box at the end of a line. */
export interface FigureNode {
  id: string
  icon: string
  name: string
  sub?: string
  kind: AccessKind
  /** In place of the kind's own word in the box, for a line carrying two. */
  via?: string
}

/** The box every line runs into: an installation, with what runs in it. */
export interface FigureGroup {
  icon?: string
  name: string
  where?: string
  parts?: { icon: string; name: string; sub?: string }[]
  facts?: string[]
}

/** A column of what stays on one side. */
export interface StaysColumn {
  icon: string
  head: string
  items: string[]
}

/** One household in a picture of friends sharing their music: what it
 * offers the others, what it listens with, and whose servers it reaches. */
export interface FriendCard {
  id: string
  name: string
  sub: string
  shares: { icon: string; name: string }
  listensWith: { icon: string; name: string; sub: string }
  /** The head over the others' servers: added to a Beacon, or signed in to
   * one by one. */
  reachesHead: string
  reaches: { icon: string; name: string }[]
}
