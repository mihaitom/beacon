/**
 * What a connected media server can actually do — a single lookup table
 * views/stores check instead of scattering `serverType === 'jellyfin'`
 * comparisons across the codebase. Jellyfin's bridge (see
 * connect/media/jellyfin_bridge.py) deliberately doesn't implement every
 * Subsonic endpoint Navidrome does (no personal 1-5 star ratings, no
 * library-rescan trigger) — this is what hides the corresponding UI
 * instead of showing a dead-end control.
 *
 * Adding Plex later touches exactly this one function — no call site
 * elsewhere needs to change.
 */
/** The three media servers Beacon speaks to. It lives here because this is
 * the file that decides what each of them can do. */
export type ServerType = 'subsonic' | 'jellyfin' | 'plex'

export interface ServerCapabilities {
  /** Boolean favorite toggle (star.view/unstar.view/getStarred2.view) —
   * the heart icon, the Favorites nav item/page. True everywhere; on Plex
   * it is backed by the rating, see favoritesAreTopRating. */
  favorites: boolean
  /** A favorite *is* a five-star rating: Plex's Media Server API has no
   * separate favorite (see media/plex_bridge.py's module docstring), and
   * five stars is what Plexamp's own "like" sets. Changing either one then
   * changes the other, which the library store keeps in step locally (see
   * its toggleFavorite/applyRating). */
  favoritesAreTopRating: boolean
  /** Creating a playlist with no songs yet (PlaylistsView's standalone
   * "New Playlist" dialog) — true for Subsonic and Jellyfin; false for
   * Plex, whose playlist-creation endpoint always needs a starting `uri`
   * of at least one item (see media/plex_bridge.py's create_playlist()).
   * SongRow.vue's own "Create new playlist" entry (right-click -> Add to
   * playlist) always seeds at least one song and stays available
   * regardless of this flag — this only gates the name-only dialog. */
  emptyPlaylistCreation: boolean
  /** 1–5 star personal rating (setRating.view) — Jellyfin only has a
   * boolean favorite, no personal rating scale. */
  personalRating: boolean
  /** Internet radio station management + the /radio nav item. Jellyfin
   * itself has no concept of user-managed stations, but connect hosts its
   * own station list for Jellyfin sessions instead (see
   * core/radio_stations.py) — true for both server types. */
  internetRadio: boolean
  /** Adding, editing and deleting stations, as opposed to listing and
   * playing them (internetRadio above). Two conditions again, the same
   * split as libraryScan: every server type offers it, but on Navidrome
   * create/update/deleteInternetRadioStation sit behind its own `adminOnly`
   * route group — a non-admin account gets Subsonic error 50 back while
   * getInternetRadioStations stays open to it, so the list plays fine and
   * only the editing controls have to go. The Jellyfin and Plex sessions
   * keep their stations in connect's own list (core/radio_stations.py),
   * where no such rule exists — see capabilitiesFor()'s `isAdmin`. */
  internetRadioManagement: boolean
  /** Triggering a library rescan from Settings. Two conditions, both
   * required: the server type has to expose it at all (all three do now —
   * Navidrome natively, Jellyfin and Plex through their bridges), *and*
   * this particular account has to be allowed to run one —
   * every server that offers a scan reserves it for administrators
   * (`adminOnly` in Navidrome's own route table, RequiresElevation in
   * Jellyfin's API, an admin token in Plex's). Being an admin is a fact
   * about the account, not the server type, so it can't live in the
   * tables below — see capabilitiesFor()'s `isAdmin` argument. */
  libraryScan: boolean
  /** Settings' "Casting" section, where a server admin keeps the household
   * allow-list of accounts that may cast (see docs/plans/cast-permissions.md).
   * Two conditions: the server has to be able to list its own users
   * (Subsonic/Navidrome's getUsers.view, Jellyfin's /Users — Plex has no
   * server-side user list and cannot even resolve the casting account's
   * name, so it stays out), and the account has to be an admin. The web/
   * Docker build is a third, checked in the component itself: the desktop
   * build spawns a one-user connect and must never show this. */
  castPermissions: boolean
  /** Song/Artist Radio — Navidrome's getSimilarSongs2.view is bridged to
   * Jellyfin's InstantMix (see jellyfin_bridge.py's get_similar_songs2),
   * true for both server types. */
  songRadio: boolean
  /** Lyrics stored with the audio file itself (getLyricsBySongId.view) —
   * asked for before connect's own third-party providers, since they
   * belong to this exact recording rather than to some other edit of a
   * song with the same name (see stores/lyrics.ts's fetchFileLyrics()).
   * False for Plex: its bridge has nothing to answer this with (see
   * media/plex_bridge.py), and without this flag every single track
   * played there would spend a request finding that out again. Lyrics
   * themselves still work everywhere — this only decides whether the
   * file's own copy is worth asking for first. */
  fileLyrics: boolean
  /** The Stats/"Wrapped" page's playCount-based sections. Relies on
   * scrobble.view actually reaching the server — bridged for Jellyfin via
   * its session-based /Sessions/Playing + /Sessions/Playing/Stopped
   * reporting (see jellyfin_bridge.py's scrobble) for a real accumulating
   * per-play count. */
  playHistoryStats: boolean
  /** Settings' Diagnostics section (log-level dropdown) — not actually a
   * media-server capability (it's app-level, see routes/log_level.py's own
   * docstring), reusing this table anyway because it's the one place that
   * already threads isAdmin through to a view via capabilitiesFor(), and a
   * second gating mechanism for one flag isn't worth it. True for every
   * server type; libraryScan's isAdmin===false branch below takes it away
   * the same way it takes the scan button away — connect has no way to
   * check this server-side (POST /log-level only carries CONNECT_TOKEN, an
   * instance-wide secret every client already has, not an admin proof — see
   * that route's own docstring), so this is UI-gating, not real
   * enforcement, same caveat as libraryScan's. */
  logLevelControl: boolean
  /** Creating smart playlists and editing their rules. Navidrome only: the
   * rules live in its own API, which no other Subsonic server shares and
   * Jellyfin and Plex have no equivalent of (see
   * docs/plans/smart-playlist-builder.md). Decided by what the server
   * says it is rather than by server type - see capabilitiesFor(). */
  smartPlaylistEditor: boolean
  /** A playlist's description and public flag. The bridges have nowhere to
   * put either: Jellyfin's sharing does not map onto a public flag and both
   * drop the field (see their update_playlist()). */
  playlistDetails: boolean
  /** Changing other people's playlists and who owns one: Navidrome grants
   * an admin both. Needs a definite admin, as castPermissions does. */
  playlistAdmin: boolean
  /** Keeping the play queue on the server (savePlayQueue/getPlayQueue), so
   * another app can carry on with it - see services/playback/serverQueueSync.ts. Subsonic
   * only: Jellyfin and Plex keep no queue per account that any other app
   * would read. */
  serverQueue: boolean
}

const SUBSONIC_CAPABILITIES: ServerCapabilities = {
  favorites: true,
  favoritesAreTopRating: false,
  emptyPlaylistCreation: true,
  personalRating: true,
  internetRadio: true,
  internetRadioManagement: true,
  libraryScan: true,
  castPermissions: true,
  songRadio: true,
  fileLyrics: true,
  playHistoryStats: true,
  logLevelControl: true,
  smartPlaylistEditor: false,
  playlistDetails: true,
  playlistAdmin: false,
  serverQueue: true,
}

const JELLYFIN_CAPABILITIES: ServerCapabilities = {
  favorites: true,
  favoritesAreTopRating: false,
  emptyPlaylistCreation: true,
  personalRating: false,
  internetRadio: true,
  internetRadioManagement: true,
  // Bridged onto Jellyfin's own library-scan task (see
  // jellyfin_bridge.py's start_scan) — server-admin only, which
  // capabilitiesFor()'s isAdmin argument takes care of.
  libraryScan: true,
  castPermissions: true,
  songRadio: true,
  // Jellyfin's own /Audio/{id}/Lyrics, which reads what is tagged in the
  // file or sitting next to it as an .lrc — ordinary user permission, no
  // server-admin rights needed (see jellyfin_bridge.py's
  // get_lyrics_by_song_id()).
  fileLyrics: true,
  playHistoryStats: true,
  logLevelControl: true,
  smartPlaylistEditor: false,
  playlistDetails: false,
  playlistAdmin: false,
  serverQueue: false,
}

// Plex bridges browsing — artists/albums/songs/search/cover art — plus
// internet radio stations (self-hosted, identical logic to Jellyfin's, see
// media/base.py), playback, personal ratings (setRating.view -> Plex's own
// PUT /:/rate, its one native personal-marking mechanism for music) and
// playlist CRUD. Ratings are a real feature-parity win over Jellyfin,
// which has no rating scale at all. Favorites ride on the same rating: Plex's
// core Media Server REST API has no separate boolean favorite, so a favorite
// is a five-star rating (see favoritesAreTopRating). playHistoryStats is true: scrobble.view maps onto
// Plex's own PUT /:/scrobble, confirmed live against a real server.
// songRadio is true — bridged onto Plex's own Sonic Analysis
// (`/library/metadata/{id}/nearest`, confirmed live 2026-08-20 — see
// media/plex_bridge.py's get_similar_songs2()) — but
// unlike every other true value here, it's not something *this app*
// controls end to end: Sonic Analysis itself is a Plex Pass-gated feature
// (confirmed against Plex's own support docs), so a listener without an
// active Plex Pass sees the Song/Artist Radio buttons and the Autoplay
// toggle same as everyone else, but they silently return nothing instead
// of a real mix — connect's own bridge turns the 403 that gets back into
// an empty result rather than an error (see get_similar_songs2()'s own
// comment). Left true anyway rather than adding a whole separate "has
// Plex Pass" capability just to hide these for that one case — there's no
// way to know that account-level fact from here without a real call
// first, and a quietly-inert control is a smaller papercut than an
// always-hidden one for every Plex listener regardless of their own
// subscription.
const PLEX_CAPABILITIES: ServerCapabilities = {
  favorites: true,
  favoritesAreTopRating: true,
  emptyPlaylistCreation: false,
  personalRating: true,
  internetRadio: true,
  internetRadioManagement: true,
  // Bridged onto a refresh of the music section (see plex_bridge.py's
  // start_scan) — owner-only, which capabilitiesFor()'s isAdmin argument
  // takes care of.
  libraryScan: true,
  // The account name comes from plex.tv at login (see connect's
  // routes/devices.py); the picker only offers accounts that have signed in,
  // since the server keeps no user list of its own.
  castPermissions: true,
  songRadio: true,
  // Bridged, with one caveat worth knowing: Plex builds a track's lyric
  // stream from a .lrc file next to the audio and ignores lyrics embedded
  // in the file's own tags entirely (verified live 2026-08-27), so a
  // library tagged the way Navidrome and Jellyfin both read happily can
  // still come up empty here — in which case the third-party lookup takes
  // over exactly as it does for an untagged track.
  fileLyrics: true,
  playHistoryStats: true,
  logLevelControl: true,
  smartPlaylistEditor: false,
  playlistDetails: false,
  playlistAdmin: false,
  serverQueue: false,
}

// Beacon's own library (library/, docs/plans/own-library.md) speaks
// Subsonic and reports itself as "beacon". Until phase 3 it keeps nothing
// per account: what would be written is refused, so the controls go instead
// of failing on use. Playlists have no switch of their own; adding to one
// gets the server's plain "not kept yet" message.
const BEACON_LIBRARY_LIMITS: Partial<ServerCapabilities> = {
  favorites: false,
  personalRating: false,
  emptyPlaylistCreation: false,
  playlistDetails: false,
  internetRadio: false,
  internetRadioManagement: false,
  songRadio: false,
  playHistoryStats: false,
  serverQueue: false,
}

/**
 * `isAdmin` is what the signed-in account may do, as the server itself
 * reports it (see SubsonicClient.isAdmin()) — null means it didn't say, or
 * hasn't been asked yet.
 *
 * Only null and false are told apart deliberately: a server that gives no
 * answer leaves every capability where the server type put it, because
 * hiding a working button on a guess is worse than showing one that turns
 * out to be refused. A definite false is the one case that takes something
 * away.
 *
 * `castPermissions` is the exception, and deliberately so: it is the one
 * capability that needs a *definite* admin rather than merely "not a
 * non-admin". Its settings section writes an authorization file server-side
 * (routes/cast_permissions.py) and is refused with a 403 for anyone whose
 * admin flag was not resolved, so showing it on a null would offer a
 * section that cannot work. A definite true is required.
 */
export function capabilitiesFor(
  serverType: string,
  isAdmin: boolean | null = null,
  /** What a Subsonic server says it is (OpenSubsonic's `type`). */
  serverSoftware: string | null = null,
): ServerCapabilities {
  const base =
    serverType === 'jellyfin'
      ? JELLYFIN_CAPABILITIES
      : serverType === 'plex'
        ? PLEX_CAPABILITIES
        : SUBSONIC_CAPABILITIES
  const capabilities: ServerCapabilities = {
    ...base,
    ...(base === SUBSONIC_CAPABILITIES && serverSoftware === 'beacon' ? BEACON_LIBRARY_LIMITS : {}),
    castPermissions: base.castPermissions && isAdmin === true,
    smartPlaylistEditor: base === SUBSONIC_CAPABILITIES && serverSoftware === 'navidrome',
    playlistAdmin:
      base === SUBSONIC_CAPABILITIES && serverSoftware === 'navidrome' && isAdmin === true,
  }
  if (isAdmin === false) {
    return {
      ...capabilities,
      libraryScan: false,
      logLevelControl: false,
      // Navidrome's own rule, not one of Beacon's: only a Subsonic session
      // loses this, because that is where the station list belongs to the
      // media server. Jellyfin and Plex sessions keep theirs in connect.
      internetRadioManagement: base !== SUBSONIC_CAPABILITIES,
    }
  }
  return capabilities
}
