import type Toast from './toast'
import type { Song } from './library'
import type { HelpTarget } from '@/services/help/docs'

/** Shorthand form for emitter.emit('toast', ...) — [level, title, message]. */
export type ToastTuple = [Toast['level'], string, string]

export type AppEvents = {
  toast: Toast | ToastTuple
  // Opens on a newer release's notes when given one - Settings' update
  // card, for the version it is telling about.
  openReleaseNotes: { version?: string } | undefined
  // services/buildCheck.ts, when the deployed web build is newer than the
  // one in this tab - shown by UpdateNotice.vue (mounted once in App.vue).
  buildUpdate: { version: string | null }
  // Opens HelpDialog.vue (mounted once in App.vue) on one of the bundled
  // docs (a page id or folder from docs/help/), or on one page at a
  // heading. Each doc is offered where its question comes up - the party
  // dialog, the home automation key, the quality settings - so the triggers
  // are as spread out as showArtwork's below.
  openHelp: string | HelpTarget
  // ServerLinkSection.vue, when a sync with the paired server has run:
  // what it lends (API keys, AudioMuse) may have changed under Settings.
  serverLinkSynced: void
  // Broadcast by SongRow.vue's openMenu() with its own menuId — every other
  // mounted SongRow closes its context menu on receiving one that isn't its
  // own. Each row's v-menu is independent local state (its own menuOpen),
  // so without this, right-clicking row B never told row A's already-open
  // menu to close, and several could end up open/stacked at once.
  contextMenuOpened: number
  // Opens/closes the keyboard-shortcut reference (KeyboardShortcutsDialog.vue,
  // mounted once in App.vue). An event rather than store state: the dialog is
  // pure UI with nothing else in the app reading whether it happens to be
  // open, and both of its triggers (the "?" key, the Settings entry) sit far
  // away from where it's mounted.
  toggleKeyboardShortcuts: void
  // Opens the full-size artwork viewer (ArtworkLightbox.vue, mounted once in
  // App.vue). Same reasoning as toggleKeyboardShortcuts above — pure UI
  // nothing else reads — and the same shape suits it especially well here:
  // its triggers (a detail header's artwork, a song row's context menu, an
  // album/artist card's) sit in components spread across the library, none
  // of which should have to thread a dialog through their own parents.
  showArtwork: ArtworkView
  // Opens the track-info dialog (SongInfoDialog.vue, mounted once in
  // App.vue) for one song. Same reasoning as showArtwork above: its trigger
  // is a song row's context menu, and SongRow.vue sits under a dozen views
  // that have nothing to do with a metadata sheet. The whole Song is passed
  // rather than just its id so the dialog can name what it is loading
  // straight away, before the server has answered.
  showSongInfo: Song
  // Who sees which library of Beacon's own library changed, from the
  // accounts' side (General tab) or the libraries' (Library tab): the other
  // section reloads, since both are mounted at once and each shows it.
  ownLibraryAccessChanged: 'users' | 'libraries'
  // Asks to delete songs or albums of Beacon's own library
  // (DeleteSongsDialog.vue, mounted once in App.vue), from a song row, a
  // song's or an album's menu. name says what in the confirmation: a
  // title, or nothing for a selection, which is counted instead.
  deleteSongs: { songs?: string[]; albums?: string[]; name?: string }
  // Songs went into the trash, these and all of these albums': song
  // tables take them out at once, the tools page's list reloads.
  songsDeleted: { songs: string[]; albums: string[] }
  // Asks to move files of Beacon's own library to where its pattern puts
  // them (RenameDialog.vue, mounted once in App.vue): a whole library's or
  // albums'. name is what the dialog and the history call them.
  // With pattern the dialog shows it, and where to change it.
  renameFiles: { library?: number; albums?: string[]; name: string; pattern?: string }
  // Tags were written or taken back, or files renamed, and the library's answers changed:
  // whatever shows songs reads them again. Both lists empty means it is not
  // known which ones (an undo from the tools page). Album and artist ids
  // may have changed with it.
  tagsChanged: { songs: string[]; albums: string[] }
  // Duplicates were searched, decided on or kept apart in another place than
  // the list of them: that list and the steps read them again.
  duplicatesChanged: void
  // Something was asked of Beacon's own library that may have begun a job
  // there: the list of what it is working on looks at once (stores/tasks.ts).
  ownLibraryAsked: void
  // An album was left as it is, or brought back: the albums lacking something
  // are other ones.
  albumsLeft: void
  // Puts the cursor in the top bar's search field (TopBarSearch.vue) from
  // the Ctrl+K shortcut, which is handled far away in keyboardShortcuts.ts.
  focusSearch: void
}

/** What the artwork viewer needs to show one picture: whichever of the two
 * sources the artwork has (a cover art id resolved through the batch
 * endpoint, or a ready-made artist photo URL — see CoverArt.vue's own
 * props), plus what to name it underneath. */
/** Who made a picture, where its licence wants that said: the artist photos
 * from Wikimedia Commons (connect/core/commons.py). */
export interface PictureCredit {
  author?: string
  license?: string
  licenseUrl?: string
  /** The picture's own page. */
  page?: string
}

export interface ArtworkView {
  // Both nullable, matching what the library's own types hand out (an album
  // with no cover, an artist with no photo) and what CoverArt.vue's props
  // already accept — so a caller passes its item's field straight through
  // rather than converting it on the way.
  coverArtId?: string | null
  imageUrl?: string | null
  /** A smaller copy of the same picture, already on screen wherever this
   * was opened from, shown while `imageUrl` loads. Without it a viewer
   * opened on a large photo sits on a skeleton for as long as the download
   * takes, having just covered up a perfectly good small version of the
   * very same image. */
  placeholderImageUrl?: string | null
  title: string
  subtitle?: string
  /** Artists are shown as circles everywhere else in the app; passing this
   * through keeps the viewer from squaring one off. */
  rounded?: boolean
  fallbackIcon?: string
  /** Looked up by the viewer itself for an artist of Beacon's own library. */
  credit?: PictureCredit | null
}
