/** App-level library models — views/stores/components never touch raw Subsonic field names. */

/** One performer of a song, as the server tells them apart. */
export interface SongCredit {
  id: string
  name: string
}

export interface Song {
  id: string
  title: string
  artist: string
  artistId: string
  /** Who `artist` names, where the server says so in its lists: what tells
   * two artists of one name apart. */
  credits?: readonly SongCredit[]
  album: string
  albumId: string
  duration: number
  trackNumber: number | null
  discNumber: number | null
  year: number | null
  genre: string | null
  /** Every genre, where `genre` above is only the first. Read both through
   * genresOf() (services/library/songGenres.ts). */
  genres?: string[]
  coverArtId: string | null
  starred: boolean
  /** User's own 1–5 star rating, 0 when unrated — distinct from `starred`
   * (a plain favorite flag). Set via SubsonicClient.setRating(). */
  rating: number
  playCount: number
  format: string | null
  bitRate: number | null
  /** ReplayGain dB values + true-peak (linear, 0–1) from the source, when
   * present — null when the file/server has none at all. Peaks are used to
   * clip the computed gain so a quiet, heavily-gained master can't push
   * past 0dBFS and audibly distort. See utils/replayGain.ts. */
  replayGain: {
    trackGain?: number
    albumGain?: number
    trackPeak?: number
    albumPeak?: number
  } | null
  // Everything below backs an optional column (see
  // services/library/songColumns.ts) and comes out of the same list
  // response as the fields above - no extra request per row. Optional
  // rather than `| null` like the rest of the model: a Song can also come
  // from a queue snapshot persisted by an older build, which has none of
  // them, and a column reads "the server doesn't report this" the same way
  // whether the field is absent or null.
  /** ISO 8601, when the file was added to the library. */
  added?: string | null
  /** ISO 8601, when this account last played it. */
  lastPlayed?: string | null
  /** Bytes. */
  size?: number | null
  bpm?: number | null
  /** Hz. */
  sampleRate?: number | null
  bitDepth?: number | null
  comment?: string | null
  /** Whatever the server calls the file's location - Navidrome synthesises
   * this one for Subsonic clients unless "Report Real Path" is on. */
  path?: string | null
}

export interface Album {
  id: string
  name: string
  artist: string
  artistId: string
  coverArtId: string | null
  songCount: number
  duration: number
  year: number | null
  genre: string | null
  starred: boolean
  /** User's own 1–5 star rating, 0 when unrated. */
  rating: number
  /** The server's sort key for the name — see Artist's own comment; the
   * album list is ordered by this, not by `name`. */
  sortName?: string | null
  songs: Song[]
  /** Record labels, where the server knows them. */
  labels?: string[]
  /** MusicBrainz's release types, lower-case ("album", "single", "ep",
   * "compilation", "live", ...) - an album can be several at once. */
  releaseTypes?: string[]
  /** Every genre, where `genre` above is only the first. */
  genres?: string[]
  /** The edition's own name ("Deluxe Edition", "Remastered"). */
  version?: string | null
  /** The year the album first came out, and the year of this edition when
   * it is a later one (a reissue); null where the server does not say. */
  originalYear?: number | null
  reissueYear?: number | null
  /** The MusicBrainz release this album is, where the server knows it. */
  musicBrainzId?: string | null
  /** When the album entered the library (ISO 8601), for the album list's
   * "recently added" order; null where the server does not say. */
  created?: string | null
  /** When this account last played it (ISO 8601) and how often, where the
   * server says so. */
  played?: string
  playCount?: number
}

/** One of the server's music libraries (a Subsonic "music folder"). */
export interface MusicFolder {
  id: string
  name: string
}

export interface Artist {
  id: string
  name: string
  albumCount: number
  coverArtId: string | null
  /** Direct artist-photo URL (getArtists.view only) — prefer over coverArtId
   * when present, it's a real photo rather than an album-cover fallback. */
  imageUrl: string | null
  starred: boolean
  /** User's own 1–5 star rating, 0 when unrated. */
  rating: number
  albums: Album[]
  /** The server's sort key for the name, where it sends one (Navidrome
   * does, for both getArtists.view and getArtist.view). Differs from `name`
   * by punctuation, case, or a stripped leading article ("La Bête Blooms"
   * sorts as "bête blooms"), and it is what the artist list is ordered by.
   * Absent on servers and bridges that send none. */
  sortName?: string | null
  /** Where the server knows it. */
  musicBrainzId?: string
  /** A few words on which artist this is ("American singer"), only where
   * several have the name. In MusicBrainz' own words, so mostly English. */
  disambiguation?: string
  /** The same artist's ids on further media servers - see
   * services/library/mergeArtists.ts. */
  elsewhere?: string[]
}

export interface Genre {
  name: string
  albumCount: number
  songCount: number
}

export interface Playlist {
  id: string
  name: string
  songCount: number
  duration: number
  coverArtId: string | null
  public: boolean
  owner: string
  /** ISO 8601. Null where the server does not say. */
  changed: string | null
  /** The server refuses changes to the song list: someone else's playlist,
   * one synced from a file, or a smart playlist. Renaming and deleting are
   * a separate question - see the views that check `owner`. */
  readonly: boolean
  /** Filled from rules by the server rather than by hand. */
  smart: boolean
  /** The description. Absent where the server has none to give. */
  comment?: string
  /** Said outright by the Jellyfin and Plex bridges; absent where the
   * server only names the owner. See isOwnedBy(). */
  ownedByUser?: boolean
  songs: Song[]
}

export interface RadioStation {
  id: string
  name: string
  streamUrl: string
  homePageUrl: string | null
  // Radio Browser's own favicon URL (RadioBrowserStation.favicon) — only
  // ever set for a station played straight out of RadioView.vue's discover
  // dialog without being added first (see playBrowsedStation()'s own
  // comment); a saved/library station has no equivalent and relies on
  // homePageUrl scraping instead (see connect/routes/radio.py).
  favicon?: string
}
