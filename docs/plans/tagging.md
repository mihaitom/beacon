# Plan: tagging, renaming and importing music

Status: packages A (tagging), B (renaming) and C (importing) are built, not
released yet. A and B were tried with copies of real albums on an SMB share,
saved, renamed and undone; what is left to try is in
[backlog/live-checks.md](../backlog/live-checks.md). This is phase 9 of
`own-library.md`, worked out in more detail and widened by renaming and an
import folder.

For Beacon's own library only, for administrators, in the desktop shell only,
like everything else that manages the music.

## Decided

2026-12-18:

- **Songs and albums in the first version.** One song is edited in the info
  dialog, an album in a dialog of its own, matched with MusicBrainz.
- **MusicBrainz replaces what is there**, genres included. Every field can be
  unticked, and a value MusicBrainz does not have leaves the old one.
- **Covers are embedded.** An image file already in the album's folder is
  replaced with it, since it would win over the embedded one; where there is
  none, none is made.
- **AcoustID is part of it**, for files whose tags are no help.
- **Undo for 30 days**, as long as deleted songs are kept.
- **The usual fields in the info dialog, the rest folded away.** Shown: title,
  artist, album, album artist, numbers, year, genres. Folded: sort names,
  label, ISRC, MusicBrainz ids, comment.
- **The import folder is emptied by moving**, and nothing goes into the
  library before an administrator confirms it.
- **File names from a pattern of the user's own**, set per library.
- **Renaming only when asked for**, never as a side effect of tagging.

2026-12-23:

- **Building starts with A**, without a trial of other taggers first.
- **Every tagged file is written anew**, not patched in place as measured
  values are.

## Three packages

A tagging, B renaming, C importing. Each is usable without the next, and
after each one it is decided whether to go on. C needs A and B.

Tagging starts with a dialog that only reads: how good the matches are shows
before anything can be written.

## A: Tagging

### A1. The album dialog, preview only

- Searched by the MusicBrainz ids the files have, otherwise by artist, album,
  number of songs and lengths. A pasted release link works too.
- The administrator picks the edition, checks which file is which track, and
  sees old and new values for every file.
- Files are paired in a fixed order: the administrator's own choice, the
  recording AcoustID heard, disc and track number, then title and length.
  A number is not trusted where title and length both disagree, or where the
  title names another free track of the edition: an edition can have another
  order than the files. Of tracks that fit alike the nearest in length is
  taken, and with less than a second between them the pair is in doubt.
  Doubtful pairs are marked.
- **What went with a name goes with it**: a sort name, an id or "compilation"
  that the match has nothing for is taken away once the title, artist or album
  it belongs to is another (`importing.Stale`, `withoutOld` on the page).
  Replacing all values of many albums also takes away what only the old edition
  has, such as its barcode and label. The album's page leaves those: somebody
  sees them there.
- Preferred editions (types and countries, and types to avoid) only order the
  list. They never make a doubtful match look certain. They are kept in the
  library's settings and hold for everyone who edits tags. A preference is
  worth less than one point of the score and so only breaks a tie; an avoided
  type costs 15 (`tag_match.py`). Measured with searches for nine real albums:
  4 points put editions with the wrong number of songs first, and more than a
  tie-break brought up the preferred country hardly more often.
- A best-of of the artist's own is a compilation too, so avoiding those costs it
  the same 15. Where songs of one artist say "Various Artists" and compilations
  are avoided, the list is ordered by the song's artist instead
  (`_ranked_as`). The score shown stays as it is.
- Requests go through connect's `mb_get` (`core/recommendations.py`), which
  keeps to MusicBrainz' one request a second already. The privacy dialog
  gets an entry.

**A page instead of the dialog** (decided 2026-12-23): 900 pixels were too
narrow for editions beside songs, and administrators decide whether Beacon is
used at all. `/tools/albums/:id` (`TagAlbumView.vue`):

- MusicBrainz is asked on opening. An edition with the right number of songs
  and a score of 90 or more, or the one the files name, is opened by itself;
  that writes nothing.
  Never in place of one that is open, though: pairs put right by hand would
  be lost.
- **All editions stay on the left** (2026-12-25), each with artist, title and
  how many of the files it fits, also where the files name one: that id may be
  wrong with the rest. The numbers come one after another
  (`/fit`), as MusicBrainz answers once a second, and the list is
  put in order of them once, at the end and not while the mouse is over it:
  one that moves with every answer cannot be read. The order by name and tags
  before that is only right where the tags are.
- **An edition the library has songs of says so** (2026-12-25):
  `/tagging/match` asks the library (`POST /tagging/editions`) for the
  releases found and for others of the likeliest release groups, without the
  files being tagged; up to two the search missed are added. Where the files
  would complete the album it gets 5 points, and goes first among those that
  fit as many files: the same release id makes them one album. One that is
  complete already is only marked, since the files would be there twice.
  Only albums in the library of the files count, as an album is never of two
  (2026-12-29): songs of several libraries are looked up library by library.
  Opened, the edition shows the songs that are there on their tracks
  (`POST /tagging/editions/songs`), by the track's id or its number, and
  warns where a file would be a second one of them.
- **After a save the page goes on** (2026-12-25): the files are read again,
  and it says "Saved" until something else is chosen or typed. What a format
  cannot hold does not count as a change, and a cover is not written twice.
  Only the import closes the page: its files are gone from there.
- **On the right the files lie beside the edition's songs**, with what is
  missing and what is none of it. What a file says about its track (`_fit()` in
  `connect/core/tag_match.py`) goes by length, title and sound, never by the
  ids and numbers it was paired with: those are the tags in question.
- A file without a track on the edition keeps its tags and its cover, and has
  no tick, but for an import, which takes it in with the album. One whose track
  another file has is listed apart, as there twice.
- The list a track is chosen from also removes the file's tags or moves it to
  the trash, at once and not with the save. The file then leaves the page and
  the rest is paired anew, as its track may be free.
- Fewer than half fitting, and three or more that do not: "very likely not
  this album". Then only the songs that fit are written at first. Otherwise
  every paired one is, but for those AcoustID surely hears as another song. A
  single other length is left in, or a radio edit would split an album in two.
- From the press on Save on, the page is closed: what is shown is what gets
  written.
- Editions are told apart by artist, year, country and their own small cover
  (`/edition-cover`, the archive only: another edition's picture would mislead,
  two at a time, so a slow archive leaves connections to everything else).
- Title, artist, album, album artist, date and genres are shown, the rest is
  folded.
- "By hand" leaves the match out of what is saved, and going back finds it as
  it was, unless something was typed: then it is searched anew.
- Songs are ticked off only at the end. The library's progress counts mostly
  the checked copies, of which none is in place before all are.

Tools > Tags & files is the way in: how many albums are complete, what the
others lack, and each of them a click from its page. Only what is certain
counts as lacking: a hole in the numbers is a song that is not there, and a
missing album artist is not kept in the database, as the first artist stands
in for it. A record's numbers ("A1") count as numbers. Coming back from an
album finds the same filter and the same place.

- The search takes 6 to 16 s on a real server (measured 2026-12-25): several
  questions to MusicBrainz, one a second, many refused with a 503 at first.
  Reading the files takes 0.1 s. So the edition all files name is opened at
  once, without waiting for the list, and the page says that it is searching.

### A2. Writing, the risky part

`tagwrite` writes one value per field and knows only ReplayGain and BPM: any
other key would land in a free-text field of an MP3 or M4A. Extending it to
every field, several values, removing values and pictures, in every format,
would be a tag library of our own.

- **go-taglib writes into a copy** beside the original instead. It is what
  the library reads with already. Measured values stay with `tagwrite`.
- **The copy is checked before it takes the original's place:** all its tags
  are the old ones with the change applied, its pictures are the expected
  ones, and its audio has the same hash as before.
- **Swapped in by `tagwrite`'s rename**, with its journal and its rules for
  SMB, hardlinks, ownership and files somebody else changed (`own-library.md`,
  "Writing files safely").
- **All files of an album are checked before the first is replaced.** If one
  cannot be written, or its copy fails the check, the album stays as it was.
  Sorting an artist's songs is the exception (`Request.Partly`): they have
  nothing to do with each other, so only the song whose file refuses stays.
- **Space is asked for before each copy**, not for the album at once: where the
  file system copies by reference, a copy takes next to nothing. Without enough
  of it, all of the change ends and the originals are as they were.
- **A backup that cannot be removed** (in use on a share) is marked as such in
  the journal and only ever cleared away later, never put back: the file may
  have been renamed or deleted meanwhile. Tried again every hour, as is what a
  library out of reach held up.
- **What was cut off is finished before the next change** to files
  (`Setup.Settle`), and not only within the hour: a file is repaired by its
  name, which that change may give away. If another file has taken the name of
  an original that waits as a backup, the original goes beside it
  (`Song_1.mp3`). A change of case the share went away in is finished the same
  way, though its renaming is over and says it failed.
- **A file that could not be put right yet is left alone**: it is not written,
  renamed, deleted or put aside as a duplicate, while the others of the change
  go on where they can. What it takes is known by its name and its bytes.
- **A change of case that finds both its names taken** puts the file beside
  whoever has them, as `Song_1.mp3`: hidden, no scan would find it.
- **An undo made again** only looks at what the last one left alone.
- **An undo that left values alone can be made again** (`TagChange.Rest`), for
  when the change that came after it is undone too.
- **Hardlinked files** are written only when that is switched on: in the
  editor, in the results of many albums and when sorting an artist.
- **Every name a field goes by is changed**, `ALBUM ARTIST` beside
  `ALBUMARTIST` for one, or the old value stays in effect.
- **To find out first:** what go-taglib cannot write. Expected are several
  values in WMA and Picard's lowercase `originaldate` in M4A. The dialog
  says so before saving and stores what fits; only a value typed by hand is
  refused. ID3v2.3 tags with an extended header, which
  TagLib misreads, are refused, as in `tagwrite`.
- **What TagLib loses in an MP3 is put back** into the copy: with any save it
  drops a year or track without a number in it (`0000`, `A1`, `0/3`) and
  repeats the first of several comments. Lyrics in several languages would
  lose those. A comment frame with several values stays byte for byte, unless
  the comment itself is edited: then the file is refused.
- **What lies behind the end a WAV or AIFF file says it has stays there**: old
  tags of another tagger, which TagLib would make part of the file.
- **An MP3 whose tags TagLib does not see in full is refused**, as a save would
  drop the rest and the check compares only what TagLib shows: a second ID3
  tag, an empty frame in front of others, UTF-16 without its byte order.
  In WAV, AIFF and DSF also several values in one comment.

The price is that every tagged file is written anew, so a snapshot or a
backup keeps the old one in full. Measuring avoids that because it touches a
whole library. Tagging many albums at once does so too, and pays this price;
the help says so.

Afterwards the files are read in again and albums regrouped, without a full
scan.

### A3. History and undo

- Old and new values per file, embedded covers and folder images are kept
  for 30 days. A cover shared by an album is kept once.
- Undo puts a value back only where the file still holds what Beacon wrote.
  Anything changed since is left alone and named.
- The MusicBrainz ids go back together or not at all, so no file ends up
  with ids of two releases.
- An undo can be undone.

The next migration was 0031 on 2026-12-23; check every worktree before
taking a number.

### A4. Favourites and ratings

Song ids do not depend on the tags. Album and artist ids can change
(`carryID` in `store/regroup.go`):

- Two albums that become one keep the id most songs come from, with the
  marks of both. What each had is remembered for 30 days (`mark_gone`):
  taken apart again, they are the albums they were. The same goes for an
  album scattered over others, whose marks go nowhere meanwhile, and for
  artists.
- An album or artist is judged by all songs that left it within 30 days
  (`mark_left`), not by the last ones: a long run regroups in between, and
  the last two songs of a compilation would hand its rating to their album.
- An artist only comes back with its marks when one of its songs does. A new
  album with the old, wrong spelling takes nothing from the corrected artist.
- An artist who gets a MusicBrainz id can get a new one, if another library
  still lists them without it.

Both are to be solved before the first write. The dialog also warns before
saving when an album would fall apart or merge with another one. An album
tagged only in part does fall apart, as the release id decides the grouping.

### A5. One song, in the info dialog

A pencil makes the dialog's own rows editable: same sections, same order, the
values where they stood (`InfoRows.vue` draws both). A form of its own was
built first and dropped, because reading and editing looked like two different
dialogs. What is no tag stays to be read; tags the view has no row for are
behind "More fields".

A changed field shows the old value below it, also one that only changes
along with another (`artists` and the ids with `artist`), so there is no extra
page to review before saving. Enter does not save: it would write into the
file at once. Writing and history are the same as for an album.

### A6. AcoustID

- The fingerprint comes from the bundled ffmpeg's chromaprint muxer, of the
  first two minutes in its base64 form: the same, byte for byte, as fpcalc's
  (compared 2026-12-23).
- From 2027-01-01 a lookup needs two keys: the application's, which ships
  with Beacon, and one of the user's own
  (<https://acoustid.org/webservice>). The administrator approves Beacon
  through AcoustID's link, or pastes a key.
- At most three requests a second. Free for non-commercial use.
- Beacon has to be registered at acoustid.org first, by the maintainer.

**With many albums** (2026-12-25, `tagbulk/listen.go`) it is a choice
asked before the search starts (`TagSearchDialog.vue`), and confirms rather
than finds:

- What it hears is compared with the track each file was matched to. Another
  song, by title and artist and with a score of 0.9 or more, is a doubt. The
  same song under another recording is none, as AcoustID lists many twice.
- It decides on a match only for files without a title and ids: a recording is
  on many releases, and cannot say which one somebody has.
- By the AcoustIDs the files have, or all heard anew. The first saves reading
  and decoding the files, not the question to AcoustID. In a sample of 400
  songs 73 % had one.
- An AcoustID in a file is a tag like the others and may be as wrong. Where
  most lengths are others, the songs are heard anew in any case.
- A song AcoustID does not know is no doubt: rare music is like that. That it
  knows none of an album's is said beside it.
- The id is written with the other tags (`ACOUSTID_ID`) where the song is the
  one the tags say.
- Without a key the search stops and says so, rather than fail every album.

### Songs of no album together

Built 2026-12-25 (`/tools/albums/:id/songs`, `TagSongsView.vue`): a folder of
songs somebody tagged as one album they are not from.

- AcoustID hears each song, and one search at MusicBrainz names the releases
  all of them are on (`connect/core/song_match.py`): one edition of each, those
  with a track as long as the file first, the artist's own album before a
  single and a compilation.
- Of an album's editions, the one most of the files are on in their length.
  Chosen song by song, one album ended up as two with different covers.
- Chosen beforehand only where AcoustID knows the sound as one song. It files
  two under one now and then (Milk Inc.'s Sunrise and Sleepwalker).
- On an album's page a track filed under the sound at most a third as often as
  another song is called doubtful, and pairs a file only in its own length
  and where the other song is not on the album (`song_sound.is_stray`). Where
  nobody looks (`_verdict`), it pairs none, and neither does an unsure sound. One file sounded like "I Wish Everyday Could Be Like Christmas"
  on a single and like "Bed of Roses" on the album: 1 entry against 6. Of 35,000
  songs a quarter had several titles, the most frequent mostly the right one.
- The page is a list with the choice beside it (2026-12-26): which song first,
  then which of its albums. One list of both named the same artist five times
  and hid the other song in between.
- An album the library has songs of comes first, and of an album's editions the
  one that is there, both only in the file's length. A sampler of various
  artists does so only with half of its songs: 1 of 100 came before the artist's
  own album. An artist's best-of counts like any album (2026-12-26). One that
  has the very song already is never chosen beforehand (`song_match.Shelves`).
  Another edition of an album there is not recognised as such.
- The library's settings order the kinds (`song_match.kind_rank`, 2026-12-26):
  preferred ones first, avoided ones last. Where they say nothing, the artist's
  own album comes before a compilation. Until then only avoided kinds counted.
- An album opens to its tracks, label and format (`SongAlbumTracks.vue`), asked
  for only then: MusicBrainz takes one question a second.
- What it does not know stays as it is, unless it is searched for by name, its
  wrong tags are removed or it goes into the trash.
- A song's old tags all go, but for the comment: also those no field is for,
  such as lyrics and composer (`tagedit.OfTheSong`), and every picture that
  would count as the cover. They are another song's. Measured loudness and
  tempo stay, as they are about the sound.
- Two copies of a song get the same track, asked about one after the other. A
  file whose track the release has no more is left alone and named.
- One change in the history for each album.
- Once an album is saved, its page leads on to the songs left out and those the
  edition has no track for, and only to them (`?song=`): the album may have another id by then, and the others have
  just been put right.
- The files still lie together afterwards, so the page leads on to renaming.
  Until then the folder's image is shown for them.

### Covers

From the Cover Art Archive, 1200 pixels, with the choice to fill in only
where one is missing, replace, or leave them. Replacing is set at first
(2026-12-25): an album tagged as the wrong one has the wrong cover as well.
Only an album from the results of a run that fills in what is missing starts
with that.

## B: Renaming

- A pattern per library with a live example. The default is what downloads
  from linked servers use today, album artist / album (year) / disc-track
  title, and downloads follow the pattern from then on.
- Placeholders, "the first of these that has a value", and parts left out
  when empty. No scripting language.
- From the album dialog and the album's menu, and for a whole library from
  Tools > Tags & files, above the history. The pattern itself is a setting
  (Settings > Tags & files), as downloads follow it too. It is stored per
  library but set for all of them at once; a switch gives each its own, and is
  on by itself when they differ. A new library takes the one the others share. Old and new paths are shown
  first, and only the plan that was shown is carried out.
- A song without a value the pattern needs stays where it is, and says which.
  Downloads get a placeholder instead, as they have to go somewhere.
- `{mainartist}` (2026-12-23, the default since): the first artist of an album
  by several (`tags.MainArtist`). "&" alone never splits a name. One of the
  album's songs has to spell the credit out with its list of artists, else the
  first of the album's own artists counts, else the whole credit. The album
  artist's first MusicBrainz id settles it where a song has an artist with that
  id; it is kept with the song, so every file is read once more. Tried
  read-only on 965 real folders with several names: 701 got a main artist, 33 of them by the id, and
  no band's name was split in the samples looked at.
- Album artist, year and genre are the album's, not the song's, so that one
  album goes into one folder.
- Never over an existing file. Lyrics go with their song, covers and
  booklets with the whole album, above its disc folders if it gets some, and
  folders left empty are removed. What
  lies in a folder with other music stays there.
- File by file, each recorded before it moves, rather than all or nothing: a
  library of 20,000 songs cannot be taken back because of one file. A stop
  halfway leaves a change that can be undone as far as it got.
- Album by album, songs first and then what is beside them, so that a stop
  costs one album its cover, not all of them. The next renaming finds what was
  left behind in the history and moves it after its music.
- Two albums that Beacon tells apart never share a folder the pattern makes
  for an album: the one with songs there already gets it, the other stays.
- Another release of the same name, a single beside its album, gets its type
  behind the folder's name: `Survivor (2001) [Single]`. Only where the folder is
  taken, and whoever has it keeps the plain name, so an album beside a single
  that came first is the one with `[Album]`. Release group and type both have to
  differ; two editions of one album stay apart as before (2026-12-29).
- Of copies with the same path the one the duplicates would keep gets it. The
  others get a number behind their name (`_1`), as downloads and imports do, and
  keep it as long as the plain name is taken (2026-12-30). A
  resolved duplicate's entry moves into the trash folder with its file, so
  that its old path is free.
- Songs of one folder that have each other's names, 1 and 2 with their numbers
  mixed up for one, swap by way of a third name (`beacon-swap-1.flac`). If one
  of them cannot be moved, all go back with their lyrics: the first would have
  no place left. It is a name the scan reads, so a crash just then loses no
  song, and the next renaming goes on from there. Across folders they stay, as a cover could not follow.
- A file that cannot be moved is skipped and named, the others go on. Only a
  library out of reach or read-only ends it.
- A song without a title tag stays: its title is the file's name, which would
  get longer with every renaming.
- What an album is called when its songs are divided evenly never depends on
  their paths: those follow from it, and a file would go back and forth with
  every renaming.
- Many shares do not tell upper from lower case. A folder there in another
  case is taken as it is, and two names that differ in case only count as one.
  Whether a share does is told by the names it lists, not by inodes: some SMB
  mounts make up another one for each spelling. A file's own name does get its
  new case, by way of a third name, after waiting for the mount to forget the
  old one (`fsmove.Recase`, tried on Samba). A folder's does not: "Afrojack" and
  "AFROJACK" in the tags of two songs would rename it back and forth.
- The path in the database changes with the file, so the song keeps its id
  without the scan having to recognise it.
- Undone like tags, for 30 days, in the same history.
- Cue sheets and playlists that name the files are moved, not rewritten.
- Planning a whole library over a network share can take longer than a proxy
  waits. Folders are read once and several at a time, and preview, renaming and
  undo answer "still at it" after 20 seconds and are asked again. The app names
  each call, so asking again after a broken connection starts nothing twice, and
  "Cancel" stops a renaming that is still being checked.
- Old and new paths are shown as two folder trees side by side, with only what
  differs coloured. A folder that is there already is not shown as new, and one
  the files leave is only faded: it may keep others. Of files going the same
  way the first three stand for all until asked for.
- More than 50 files are summed up, with three folders as examples; the full
  list and the history fetch and draw only what is looked at.

## C: Importing

- A mount of its own, `/import`, apart from `/music` and never part of a
  library. Without it the page does not show.
- Beacon waits until files have arrived in full, groups them into albums and
  looks for matches in the background.
- An "Import" tab on the tools page: check the match, pick the library,
  confirm. Clear matches can be confirmed together, and an album can be taken
  in without MusicBrainz.
- A doubtful match says why, "only 7 of 12 songs are here" for one.
- Songs already in the library are recognised as downloads do it, shown, and
  not overwritten.
- Files and folders made in the library get the permissions of the folder they
  go into, so whoever may write there may write them too.
- Space is checked for all albums in line together, and again for each before
  it is copied.
- Separate mounts allow no rename: copy, check, tag, file, and only then
  remove the original. Hardlinked files, often still seeded, stay where they
  are.

Worked out 2026-12-23 (`library/internal/importing`), on `feature/import`:

- **Arrived** means that Beacon saw a file unchanged for a minute and nothing
  beside it is named like a download under way (`.part`, `.!qB`, ...). Looked at
  every half minute while the page is open or something is arriving, else every
  five minutes: network shares report no changes.
- **Read** are eight files at once, and what is read is shown every two seconds
  while the rest still is. Measured on a network share: 17 songs a second one
  after the other, 32 with eight at once, no more with sixteen.
- **An album** is a folder with its disc folders. Where a folder's files name
  several albums, each is one of its own, so a pile of loose files works too.
- **Matches** are asked for by the library, through connect, with the
  library's own token. Clear is a match with a score of 90 or more, as many
  songs as the edition has, and every song paired without a doubt. Incomplete
  is one where only songs are missing: those there are paired without a doubt,
  and the score is 90 or more without their number. It counts as sure too, and
  the question before adding has a switch for it. A length MusicBrainz does
  not have says nothing, and another one than the file's is no doubt where the
  file's tags name that very track by id and title: in a library of 15,000
  albums most doubts were only that. Unless it is most of them (2026-12-25):
  three songs or more, and more than half of those with a known length, are a
  doubt whatever the tags say. An album of cover versions with every tag and
  id of the original had been a clear match with 100 points; 8 of its 12
  lengths were others. It holds for about 1 in 50 albums of three songs or
  more. The page still shows both lengths. Such a
  change to the rules raises `importing.Judging`, and what was in doubt is
  asked for once more after the update, here and in tagging many albums.
  Answers are
  kept over a restart (`import_answer`, migration 0042) as long as the files
  are the same: 30 days, or 7 where nothing was found.
- **A few songs** go to the album they are from (`tag_match._part_of`), looked
  for where the likeliest release does not surely fit. The edition the files
  name is never exchanged. Otherwise an edition that counts as the files do
  comes first, then the preferences, then the one with the fewest other songs.
  Numbers that differ are no doubt where titles and lengths all agree. Files
  without an artist are found by the album's name, but never surely. Files
  without an album name are looked for by title, artist and length, and
  only on the artist's own albums, EPs and singles: never a compilation, a live
  album or one by various artists.
- **One album goes in as a whole or not at all.** Every song is copied beside
  the library's music (`.beacon-import/`), read back, tagged and named before
  the first gets its place; the originals go only when all have theirs. A
  journal (`import_file`) says after a stop whether to take back or to finish.
- **Already there** means the same song on the same album. The same recording
  on another one, a best-of say, is no reason to leave it out. Such a song can
  be taken in all the same, and gets a name of its own.
- **The same song** is told as the duplicates are (`duplicates/compare.go`):
  versions stay apart, and where lengths differ the fingerprints decide.
- **A damaged file without tags** is told by its name (2026-12-24,
  `importing/nameless.go`), since a WAV damaged by another tagger often has none
  that can be read: folder, artist, title, number and length all have to agree,
  and the damage has to show. Tried against a library of 36,000 songs: all 19
  such files found, nothing else.
- **Replacing** (decided 2026-12-23): only where an administrator ticks it. The
  new file goes to the old one's folder; once a scan has read it, the old one
  is set aside as a resolved duplicate (`import_replace` remembers that over a
  restart). Whether the old file is damaged is found by decoding it, once
  somebody opens the album. A damaged new file replaces nothing.
  The page sends the id of the song it showed, and another one is refused. A
  file that cannot be read is "unheard", never damaged and never another song.
- **The edition a library has** (`Match.Here`, 2026-12-29): a match is looked
  for before anybody says which library the album goes to. So the edition of
  each library that has the album is kept with it, and the page asks for the
  albums as they would go into the one chosen (`Album.In`).
- **Many at once** (2026-12-23, for joining two libraries): the page shows one
  group at a time, with one button for all or those ticked. With tags from
  MusicBrainz, an album without a sure match needs a look (changed 2026-12-27:
  well-tagged ones were under "New", where nothing said that MusicBrainz does
  not know them). With "Keep tags", only one whose files do not name themselves
  does. The row names the library's album the songs would join, told by the key
  the regroup uses, for the tags chosen, and opens to that album's tracks
  with the new songs marked. Replacing in bulk goes by format and bitrate; damage is not
  looked for, since that means playing every file. A long line of albums is
  scanned every five minutes and at its end, and the folder is not walked
  meanwhile. Measured on local disk: 1,500 albums with 18,000 songs are
  answered in 20 ms, or 0.4 s after each change.
- **A power cut** can lose a new name while the original is gone already. So
  the target folders are synced before the first original is removed, and
  without that the originals stay. A copy left in `.beacon-import/` is only
  cleared away while its original is there, else it goes back into the import
  folder (`Beacon recovered`).
- **What stays**, hardlinked or on a read-only mount, is remembered and not
  offered again until the file changes or its library is removed.
- **Covers, booklets and lyrics** go with the album, once all music of their
  folder is taken in.
- A missing title or artist gets a placeholder in the path, as for downloads.
- `/import` inside the music, also through a second mount of the same folder,
  is refused: its files would be songs already.
- An import cannot be undone: the original is gone, and a song can be edited or
  deleted like any other.

### Planned: importing clear albums by itself

Agreed 2026-12-25, not built. The one exception to "nothing goes into the
library before an administrator confirms it", and off unless switched on: an
import cannot be undone, and 100 points alone are not proof (see the album of
cover versions above).

- A switch, "Import clear albums automatically", with the library they go to.
- Only where all of this holds: the match is clear and complete, every length
  is known and fits, none of the songs is in the library yet, and AcoustID,
  where it is connected, surely hears no song as another one. A song it does
  not know is no obstacle, or rare music would never go in.
- Everything else waits as before: incomplete albums, better versions, and
  whatever would replace something.
- It waits about ten minutes after the last file arrived instead of one, so
  that an album is not taken in while a disc is still missing.
- The import page lists what went in by itself, each with a link to its album,
  where the tags can be corrected or the album deleted.
- First a trial: Beacon only marks what it would have imported. The switch is
  turned on for good once that has proved right for a week or two.

## Many albums at once

Built 2026-12-23 (`library/internal/tagbulk`, `views/TagBulkView.vue`), after
all: with two libraries joined, album by album takes too long.

- **One run at a time**, kept in the database (migration 0038) until it is
  discarded or another search replaces it. A restart goes on where it was.
- **What MusicBrainz answered outlasts the run** (since 2026-12-27): connect
  keeps it for 30 days, and for a day that it found nothing
  (`mb_ask.from_disk`, `core/recording_cache.py`), for the import as well.
  A run of 2,469 albums was once replaced by accident, and hours with it. The
  matches themselves are worked out anew, as the files and preferences change.
  A search by hand always asks MusicBrainz.
- **Only what is missing** is the default. A field that belongs to another is
  filled only when that one agrees with the match: a sort name beside another
  artist, or a barcode beside another edition, would be worse than none.
- **Clear matches** are written together, those of incomplete albums too unless
  the switch in the question is off. Doubtful ones only when ticked, and an
  album that would be split or joined with another never from the list.
- Every album is a change of its own, through the same saving, checks and
  history as one edited by hand. The whole run can be taken back as well.
- A file that changed since the search fails only its album. Trying again looks
  for it anew instead of writing values worked out for another file.
- A library's folder out of reach is waited for, in the search and in the
  writing: files that cannot be read then say nothing about their album.
- A song that names another edition, by its id, barcode or catalogue number,
  gets nothing of the edition found, its date included.
- Tags written without their cover, because no service answered, count as not
  finished. Trying again finds the cover alone; the undo takes back both.
- **Covers the release does not have** are asked for during the search: another
  edition's in the archive, then Deezer, then the iTunes Store, by artist and
  title (`cover_art.exists`). One album at a time and slowly, as Apple allows
  about twenty requests a minute. Where it was found is kept for the writing.
  The picture is only fetched for an album looked at, small (`/cover-preview`),
  and when it is written.
- Files are not renamed along.
- Measured with 1,500 albums (18,000 songs) on local disk: 0.26 s of work per
  album found, on top of MusicBrainz' own pace. The
  page gets 0.9 MB once, then only what changed. Tried once with a real album
  through connect and MusicBrainz, written and taken back.
- **Loose songs** are a group of their own (2026-12-27): "[Unknown Album]",
  "[standalone recordings]" and the like without a sure match are single songs,
  and no one release is right for them. The group opens all of
  their songs at once to be assigned one by one (`/tools/tags/loose`), not a
  list of albums; an album left without songs is put aside in the run.
  Told by the name and the match (`isLoose`), as a folder of an album nobody
  tagged is called the same.
- **The history shows a run as one entry**, its undos as another. Each album
  stays a change of its own below it, so one can fail or be taken back alone;
  the failed ones can be shown by themselves.
  The whole run can be taken back from there too, until another search
  replaces it.
- **The library is regrouped after 50 albums or a minute, and at the end**, not
  after each: with 36,000 songs that took 0.8 s per album (local disk, now
  0.02 s), about as much as writing a file on a share. Songs not regrouped yet
  still count when an album would be joined with another. Joined albums are
  regrouped at once, since their id changes. So is the library before the first
  change after a start, as the scan then fails where a share is not mounted
  yet, and before a name is taken that another album or artist has just left:
  its favourites would go to the newcomer.

## Checking the tags by sound

Built 2026-12-25 (`library/internal/soundcheck`, `SoundCheckPanel.vue`): is each
song of the library what its tags say? It writes into no file and needs no
MusicBrainz, so it is not part of measuring and nothing has to wait for it.

- Every song is heard anew by its fingerprint. The AcoustID in a file is not
  used: a wrong one would hide the very mistake that is looked for.
- connect judges (`song_sound.heard_against_tags`), as on the page of an album.
  Only a sound AcoustID is sure of speaks against the tags.
- 24 songs are asked about at a time, three files read at once. AcoustID's limit
  of three a second is what takes the time, not the network share.
- The result is kept per song with the title, the artists, the recording's id
  and the length it was judged with, not with the file's time: measuring the
  loudness writes into every file and would have made all of them due again.
- A song tagged anew is not heard again while its sound is known: the new tags
  are held against that, by the same rule (`POST /library-import/judge`), so a
  recording AcoustID does not list still counts by its title and artist. A sound
  AcoustID does not know or is not sure of keeps its verdict whatever the tags
  say. Before 2026-12-26 only the recording's id counted here: of 94 songs a
  sorting had just written, 44 were due to be heard again for nothing.
- What was heard is kept too (`song_sound`, with the length it was heard with),
  also from "Recognize by sound" and from many albums at once. The pages that
  match an album or single songs start with it, and so does a run over many
  albums, however it listens; only "listen to everything again" hears anew. A
  sound AcoustID does not know is not kept, as it may learn it.
- No file is written for the AcoustID alone. A save that writes a song anyway
  adds it where the file has none and the check found the tags to name that song
  (`tagging.addSound`). Not when the song is given another one's tags as a
  whole, and not by measuring, which writes measured values and nothing else.
- Stopping holds it, and starting goes on with the songs that are left. A
  restart goes on by itself. Away AcoustID or an away music folder is waited for.
  AcoustID is asked again after two seconds, then after twice as long each time
  up to a minute: at a start of Beacon the library is up before connect, and a
  full minute without progress looked as if the check had stopped.
- "AcoustID is wrong, the tags are right" takes a song off the list, for as long as it has the same
  title, artist and length.
- One song never holds the others. AcoustID refuses the empty fingerprint of a
  song of up to three seconds (error 3, asked 2026-12-25): it is not sent, and
  counts as not known. What AcoustID refuses about a song is that song's
  alone. If a group fails three times, its songs are asked about one by one,
  and one that fails while AcoustID answers otherwise is left out.
- The songs of a music folder that is away come last, and only they are waited
  for.
- Files that could not be read are tried again at each start.
- The overview counts albums with such a song beside those that lack something
  (`other` and `open` of `GET /tagging/albums`), and the tab counts both. The
  ring stays at what is complete. Once all songs are checked, the search for
  many albums no longer offers "Check by sound too", as it uses what was heard.
- Of 150 random songs of a real library, 9 were listed at first, 5 of them
  with right tags written differently ("A presents B", "A vs. B", medleys).
  Those are told apart since; of 150 others, 2 were listed.

### Two sounds with the tags of one recording

Built 2026-12-28 (`store/soundrivals.go`, `soundcheck/rivals.go`). AcoustID files
a remix or a radio edit under the recording of the song too, so each of two
different files counted as what its tags say. It showed as files that could not
be renamed, as another one had their place, and that were no duplicates either.

- In a library of 35,000 songs 317 recordings were the tags of more than one
  sound. Of 81 such pairs 66 had less than a fifth of their fingerprints in
  common, 13 between that and 80 %, and two were the same.
- Only pairs AcoustID has under two ids are compared, by the whole fingerprint,
  as the search for duplicates does. Each once (`sound_rival`), in the background
  after a check and every five minutes, and never while a check runs.
- Whose the tags are is told by the length of the track they name: within 3
  seconds, and the other one further off. That decided 222 of the 317. Otherwise
  all are listed as doubtful. "The tags are right" decides it too.
- Those between a fifth and 80 % are listed only as the same track of the same
  release, and always as doubtful: elsewhere it is likely another mastering.
- The suggestion leaves the tagged recording out (`song_match.heard`, `rivals`).
  It is chosen beforehand only where the title is the same song, the length is
  within 3 seconds and no other version is as long, for which all recordings
  AcoustID names are asked about. In the sample that was 12 of 43, before all of
  them were; the others get their options, or a search by name. It has to be by
  the artist the tags name, and two versions of one title are told apart by
  MusicBrainz' comment ("live, 1999: Hamburg") or by being on live albums only;
  a comment such as "explicit" is about no other version.
- Sorting an artist's songs leaves all of them where they are until it is decided,
  doubtful ones too, and with them the right file: which one that is nobody knows,
  and the wrong one would take its place on the album.
- Somebody is only asked where there is something to decide (2026-12-30): the
  file is off its track's length, and a recording under its sound is as long as
  it (1.5 s) on a release that is no sampler or DJ mix; an artist's best-of is
  one like any other. Of 378 songs listed before, that left 79: the others had
  nothing to be chosen but "leave as is". They are counted and listed apart
  ("other versions"), where the tags of one can be said to be right, and all that
  keeps them from being taken for the recording they name still holds.
- That is looked up again after a day, or once AcoustID was asked anew. A new
  pair is listed until MusicBrainz has answered.
- A track somebody chose under "recognise songs" is kept (`settled_as`,
  2026-12-30) once its tags are written: while they name that track, title and
  artist and the file is as long, it is not asked about again, neither for
  another file with these tags nor for its sound. The other file still can be.
  Nor is one on an album of a shop, which has no ids: then title, artist and
  length have to do.
- Nobody is asked about a file as long as its track, whatever was said of the
  others: leaving one as it is makes this one no worse.
- What cannot be read is tried again after an hour and holds up no other pair.
- The other file never counts as "already there", as it would be suggested for
  the trash.

Several songs of an album may be from another edition of it, as those of a DJ
mix tagged as the album. From four that are exactly as long as its tracks, that
edition comes first and is chosen beforehand (`song_match._other_editions`,
2026-12-30); nothing is written before somebody confirms it. Tried on 1,576
songs with sure tags, on half a second and without compilations:

- From four songs of an album on, the release group was always the right one, the
  edition mostly not. 1 % of the songs got a wrong recording, and none did where
  the right one was taken out. Two or three are too few: of songs named as a
  version up to 14 % were wrong.
- A single song by its length and a version's name is less sure, as remixes of one
  release are often equally long. It is only chosen beforehand as before: where
  no other version is as long.
- Two songs of the edition equally long, for one file, are for a listener. An
  unofficial release is never chosen beforehand, one of a kind to avoid only
  after the others, however many of the songs are on it.
- An artist's best-of is an edition like any other, but comes after an album with
  as many of the songs. Samplers are none, nor is one by somebody else.
- 5.1, surround, 360 Reality Audio, Atmos, a cappella, instrumental, karaoke and
  demo versions are never to be chosen beforehand.

### All of them at once

Built 2026-12-26: `TagSongsView.vue` with `all` (`/tools/tags/sound`), as 832
songs in 577 albums were too many to open one by one. The check itself is on
top of the same page. For a day there was a page of its own with a card for
each album; it showed less, and led to this one anyway.

- Looked up 50 at a time, as every sound is known already: each part is one
  question for the tags and a few to MusicBrainz, and shows once it is there.
- Three groups by what is suggested (`suggestionFor`). A song stays in its group
  when decided, so nothing jumps.
- **Already there** is another file that names one of the recordings heard, or
  was found to be the same sound, in the same length (3 s) and not itself
  sounding like another song (`store.HeardThere`). By name was not good enough
  for something that suggests the trash. It is asked only for a sound that is
  one song without a doubt, and an album that lacks the song goes first.
  Both files are shown with format and bitrate, and only one that is no better
  than the other is suggested for the trash (`duplicates.Quality`, as for the
  import). A better one is matched, and the other is left to the duplicates,
  which carry favourites and plays over.
- The other songs with wrong tags do not count as being on the albums they
  name (`beside`): the place of the real one would seem taken.
- Written from the page, album by album, as before. In the background of the
  library it would survive a closed window, but needs a run of its own like
  `tagbulk`. What is left is on the list again anyway, as only it still sounds
  different from its tags.
- **It outlasts a restart.** connect keeps what MusicBrainz says of a recording
  for 30 days (`core/recording_cache.py`), as answered: what the library has and
  what it prefers change, so the suggestions are worked out anew each time. What
  was chosen lies with the song's verdict in the library
  (`sound_check.choice`), and goes with the tags it was chosen for.
- No keys for choosing: digits and arrows are the player's everywhere.

## Sorting an artist's albums

Built 2026-12-26. A button on the artist's page takes all songs on their
albums, and their songs on compilations of others, and says for each which
album it belongs on. For songs whose tags are right and only the albums are
scattered. "Various Artists" and "[Various Artists]" are two artists and are
sorted apart.

- `connect/core/song_sort.py` decides, by the library's settings: compilations
  avoided are dissolved, preferred ones gather songs, otherwise they count as
  albums do. The page says in words how it sorts; what can be set otherwise for
  a run is behind "Adjust", as most artists need none of it.
- An album at least half there stays, unless "whole" is switched on. Singles
  give their songs to an album that is there and lacks them.
- A song on a compilation goes to an album of its artist's that is there, else
  to the best kind it came out on, where most songs come together.
- What came out on compilations only goes on as few of them as possible, those
  that stay anyway first. Or, as a switch, into one album per artist: without
  a release's id, so a later sorting leaves it alone.
- MusicBrainz often lists a sampler's track as a recording of its own. Songs
  without a home are therefore looked for by artist and title too, in their
  length; with another length, or as another version ("live, 1987"), they are
  only suggested, and only where the track is free. In a sample of 208
  songs of small samplers 29 moved by their recording alone, 97 with this and
  the packing together.
- The search by name (rebuilt 2026-12-27) asks for the title as it is written
  and without what is in brackets, and compares the mix here (`_is_same_title`).
  Before, the folded title with its mix was asked for: of 6,371 songs of a real
  run that found nothing, 915 of these questions did not even find the song
  itself ("cant" for "Can't"), and "(Ann remix)" never found "(Ann radio edit)".
  What is still without a home is then asked for on singles, EPs and albums
  only, as a popular title has more than 100 recordings on samplers alone.
- Other recordings AcoustID has for the same sound count too, if they are the
  same version by title and artist (`heard_as`).
- Many are out on samplers only as far as MusicBrainz knows: dance remixes and
  edits made for them. No search helps there.
- What there is to decide is parted by the doubt (`sortDoubtOf`): 7 to 20
  seconds off is mostly another fade-out and can be moved at once. In that run
  those were 166 of 1,834, and 1,184 were more than a minute longer. The others
  can be moved at once too (2026-12-27), after a question: the files then carry
  the tags of a version they are not.
- A track AcoustID hears another version in the file than is only suggested as
  well, and says so (`_sounds_other`, 2026-12-27). Before, "Hello (club mix)"
  became "Hello (T.M.O. remix edit)" by itself, being as long, and then turned
  up under "Recognize songs". What is written, whoever chose it, counts as
  decided there (`KeepTagsHeard`).
- Another recording AcoustID has for the sound must not be a live one unless the
  song is said to be, nor somebody's remix for a plain "radio edit"
  (`_is_sure`, 2026-12-27). Before, the live note of the other recording counted
  as the song's own, and a studio edit went onto a live album.
- A song left where it is stays so in later runs, for that release
  (`sort_left`).
- Looking up takes one to two seconds a song, so `library/internal/sorting`
  has connect do it in parts of 20, kept for 30 days, and asks for all places
  together afterwards. The run survives a restart.
- "Various Artists" is to be as empty as possible (2026-12-26), so a song goes
  to its artist even where it is alone on that album. An artist's own best-of
  comes before a sampler. From sampler to sampler only where that makes fewer,
  and a song of a film goes to its artist or stays.
- Suggestions are only for songs on a compilation or on no album (2026-12-27):
  one on an album of its artist's is right there, whatever else it came out on.
- Songs whose tags name no release go to an album of their artist's, but never
  onto a compilation, whatever the setting: those set aside for the one album
  per artist look just the same and are to be left alone.
- Songs that stay are looked at again after the moves, until none moves any
  more: an album may have got more songs than the one they are on.
- What counts is how full an album gets, not how many songs it has: a song goes
  from an album with 5 of 20 to one it completes. An album at least half there
  is still not taken apart for that, unless "whole" is on.
- Every song can be listened to in the list. The version suggested cannot: a clip
  is only found by name (`core/previews.py`), so it may be any other one.
- A best-of of the artist's own is an album, not a compilation (decided
  2026-12-27): compilations avoided means samplers of various artists. It comes
  right after the other albums, before EPs and singles (`_Sorting.kind`). Only
  for sorting; a search for one album still goes by MusicBrainz' types.
- "Best-of" can be listed among the preferred or unwanted types for itself
  (2026-12-28), and is a kind of its own then, in sorting and in searches
  (`Preferences.types_of`).
- Everything anew starts a second edition of an album that is there only as the
  last resort, after best-ofs and singles (2026-12-27): a second file of a song
  otherwise made two albums of one name. An edition at least half there is one
  of its own and stays.
- In the end an edition goes into another one that has room for all its songs
  (`join_editions`, 2026-12-27), unless the first is at least half there and
  that one would not be. Two starts become one even where it is emptier than
  the first was (2026-12-29): 5 of 11 and 1 of 15 songs of "Netzwerk" stayed two
  albums before. Over 567 artists that joined 12 more. A single of one track is full with it and was picked
  before the one with all. Here a file may be of another length than its track,
  as it is where it was: "Stay" with 340 seconds instead of 210 was all that
  kept a second "Guetta Blaster". Over 250 artists that made 26 albums fewer.
  Never into an unofficial edition, or onto a track said to be another version.
  What is left is a second file of a song, or a single with other versions.
- Everything anew leaves no bootleg by half: where one of its songs has no other
  place, it counts for the others on it like any release (2026-12-27).
- **Everything anew** (`afresh`, 2026-12-27), a choice beside "fill up": no song
  is held by the album it is on, and albums are picked one after the other,
  each time the one that gets fullest: songs times the square of the share, so
  4 of 4 come before 8 of 12, but 11 of 12 before 2 of 2. Songs of the run that
  MusicBrainz does not know, and those of others on an album, keep their tracks.
  A single comes last, a second edition only for what the first lacks, and
  compilations go by the setting. A second run moves nothing. Changing the
  choice needs no new look-up.
- A song whose tags name no recording is sorted by its sound, where AcoustID is
  sure of it and title and artist agree. One not heard yet says so.
- Every song opens to where it is, whether MusicBrainz has it there (`fits`),
  and where it would go. What is not decided stays, and the page says so.
- One recording at MusicBrainz can be several versions by the names it has.
  Only suggested, and never chosen unasked: a track said to be live or an
  instrumental where the song's is not, or by another remixer; a live album or
  an artist's album of remixes for a song not said to be one; and a second
  edition of an album that is there.
- Checked with a real run of 9,514 songs, worked out again from the answers
  kept, with the old rules and the new.
- A track is taken when a song there names it, or names no track and has its
  disc and number. Checked again when writing.
- MusicBrainz or connect away is waited for. An answer that would not get
  better (400, 422, 500) fails that album or song, and the rest goes on.
- Written album by album through `internal/tagging`, as one entry of the
  history. Only what is about the album changes in a file; a song whose
  release changed since it was sorted is left alone.
- Writing waits for the network, not for the disk: in a run of 374 songs, nearly
  every one an album of its own, MusicBrainz and the cover took 10 to 16 seconds
  an album at the end, reading and writing the file on a share 0.7 (2026-12-27).
  So the next four albums are asked for while one is written (`ahead.go`), and
  the small cover, which only the editor shows, is not fetched for a run.
- A result follows the library (`followLibrary`): songs others retagged count
  as changed and are only looked up again when asked, and every row leads to
  the album a song is on now. With nothing left to move it is done, and no
  longer in the way of another artist.
- An album scattered so that no other gets most of its songs hands its rating
  to none of them; undone, it has it again.

## Scattered albums

Built 2026-12-23. Songs of one album in several folders, or tagged as several
editions, for the import folder and for many albums at once
(`library/internal/albumparts`, one set of rules for both):

- **Suspected** are albums with one name and main artist, one release, or one
  release group, also where only the search found it. Never two that name
  different release groups: a single and the album named after it.
- **Not** when a song or a track number is in both. Those are copies or
  editions, and stay two.
- **Certain** is what the library groups as one album by its tags anyway.
- **Everything else needs proof** (`tag_match.best_together`): one edition with
  a track of its own for every song. An edition the files name comes first,
  then the preferences, then the one with the fewest other songs. Missing songs
  do not matter. Numbers may differ, as editions count differently, and so may
  the length where the file names that very recording.
- AcoustID is not asked: it names a recording, which is on many releases, and
  cannot say which one somebody had.
- Tried with real albums tagged as two editions: 9 of 12 were joined, the
  others hold a song twice or have no edition with all of them.
- First planned and dropped: holding back albums with gaps in their track
  numbers until everything is read. Many collections are single songs, and gaps
  say nothing. Only a folder of the same name still to be read is waited for.
- **An import takes the edition the library has the album in** (2026-12-24),
  where the files fit that as surely as the one found: a complete album is not
  made an incomplete one. An edition the files name stays.

## Listening

Built 2026-12-23. Excerpts of the preview player beside songs and albums while
importing and tagging. A song in the import folder has the id `import:<id>`
and is fetched from `/library/v1/import/songs/{id}/audio`, for administrators;
connect casts it from there too, without a loudness measurement.
A song of the library can be played whole from its excerpt. One that waits in
the import folder cannot: no server knows it.

## What only the shops have

Built 2026-12-27. New releases are at Deezer and in the iTunes Store long
before anybody enters them at MusicBrainz. MusicBrainz is preferred everywhere,
as only its ids mean anything elsewhere, and the shops are asked where it has
nothing that fits:

- **A song searched for by name** (`song_match.called`): where MusicBrainz
  lacks it in the file's length, or does not answer, as somebody is waiting.
- **A shop's album can be the release the files name** (2026-12-29): with their
  barcode it is taken for it, and their ids stay (`importing.Named`,
  `withKnownIds`). Decided for all files of an album at once, as one that kept
  its id beside others without would be an album of its own. Without a barcode
  to go by, what is of the old edition still goes.
- **The import folder** (`shop_match.best`): once MusicBrainz has answered and
  has no album of that name with enough songs. While it is away the album waits
  as before, or it would be left without ids for good. A shop's album is never
  clear, so somebody looks at it, and it is kept for a week only: then
  MusicBrainz is asked again. Deezer goes first, the store only where Deezer
  has no sure match, as it allows about 20 questions a minute.
- **The list of editions** when tagging an album or looking at one in the
  import folder (`shop_match.beside`).
- **Not for many albums at once**: they would still lack their ids after it,
  and the store could not keep up. Both use `/library-import/match`; only the
  import sets `shops`.

"Has no album of that name" includes a single called like the album: a shop's
album goes before it, and where no shop has one it is kept for a week too. The
week also ends while Beacon runs. A shop that does not answer is asked again
a day later, and nothing found without it outlasts a restart.

The shops are to notice as little of Beacon as possible: only albums
MusicBrainz lacks get there, one shop after the other, and an album found at
one is asked about at MusicBrainz only from then on. Deezer's tracks, a request
each, wait until the album is chosen and are asked for one after the other,
with a pause when it is busy. The store is that of the country preferred most in
the library's settings, the American one without any.

A shop has no ids and no sort names. Those in the files stay where the name
stays the same and go where it changes, as the library tells artists by their
ids; the ids of the edition always go.

- **A shop's album comes in the shape of a MusicBrainz release**
  (`core/shop_releases.py`), with an id like `deezer:<album>` or
  `itunes:<store>:<album>`. Tracklist, tags, cover and a kept choice then need
  no way of their own.
- An album that both shops have is Deezer's, which knows label, barcode and
  ISRC.
- Deezer names everybody who made a track only when asked for it by itself.
  That is done for albums of up to 40 tracks.
- **No ids and no sort names** go into the tags: a shop has none that mean
  anything elsewhere. So such an album can still be matched with MusicBrainz
  later, once it is there.
- Only with an artist: a title alone finds karaoke. And only hits by that
  artist, those in the file's length if there are any.
- While MusicBrainz is away, the shops' hits are shown with a word about it.
- Genres are the shops' own, asked for in English at Apple; "Techno/House"
  becomes two.
- Samplers are named "Verschiedene Interpret:innen" and the like, by country;
  they are written as "Various Artists".

## Left out

- Writing without a confirmation, tagging during a scan, uploading through the
  browser.
- Discogs as a source of tags. Covers come from Deezer and then
  the iTunes Store where the Cover Art Archive has none or is away (decided
  2026-12-23): found by artist and title, so the source is named.

## Testing

- Real files in every format, read back, with several values, removed values
  and pictures.
- The first live test runs on copies on an SMB share: a measuring run lost
  files on one on 2026-12-13.

## Open

- A folder used as an inbox below `/music` today has to move out of it for C.
