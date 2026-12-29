# Sorting many artists at once

Status: planned 2026-12-29. Built on
`feature/sort-many-artists`, not tried on a real library yet. Extends step 3 of
[Tags & files](tagging-steps.md); how one artist is sorted is in
[tagging.md](tagging.md), "Sorting an artist's albums".

An album that is there as two editions wants one folder twice, and renaming
leaves one of them where it is. In a real library (35,314 songs) that is 193
albums of 282 artists, nearly all with a single song. Sorting puts most of them
together, but only one artist at a time.

It belongs in step 3, not in the renaming: the artists are listed there already,
and files are renamed two steps later, when this should be settled.

## Two ways

|                       | Join albums | Everything anew |
| --------------------- | ----------- | --------------- |
| Conflicts left of 193 | 85          | 66              |
| Songs left of 216     | 95          | 73              |
| Songs moved of 4,162  | 254         | 880             |

Measured on a copy, one artist after the other, with the type added to a folder
(`Survivor (2001) [Single]`) counted as settled. That alone leaves 168 albums.

- **Join albums** (new): every song stays on its album, and only editions of
  the same album become one, whatever the settings say about compilations and
  avoided types, by the rules there are (`join_editions`): all
  songs have room, never into an unofficial edition or a worse kind, and an
  album at least half there does not go into a mostly empty one. The default.
- **Everything anew** as it is today.
- "Fill up albums" stays for a single artist and is not offered here.
- Not built: joining on a third edition that has room for both. Three albums
  more, for a rule more to explain.
- What is left has no edition with room for all, or is a second file of a song.
  Renaming goes on naming those.

## The step

- The list gets a second reason beside "scattered": **an album there twice**.
  It is what `foldersFor` shuts out because of another edition, or of what may
  be one. Two different albums of one name are not in it: nothing joins them. Of the 282 artists only 45 are scattered too; both together are 362.
- A row says why it is there: "3 albums there twice", "24 albums with one song".
- Filter by reason, tick artists, tick all shown. The button says the number:
  "Sort 282 artists". Then the choice between the two ways.
- Before it starts: how many songs, and how long looking them up may take. What
  MusicBrainz answered is kept for 30 days.
- "Leave it as it is" goes per artist as today, and for either reason. A new
  double brings the artist back.
- An artist opened alone works as before, with "Join albums" as a third way.
- Renaming: "Another album already has the folder" links to the step, filtered
  by doubles, where it is another edition that has it.

## The result

- The page there is (`SortArtistView`), with the artists as its rows and all albums
  of one beside them, instead of groups that open: a list to work through never
  jumps (style guide). A row says what happens: "Klangkarussell: 1 album joined, 5 songs move".
- Ticks for an artist, an album and a song. One button writes all that is
  ticked, as one entry of the history that can be undone as a whole or by album.
- Doubts are not decided for all artists together: they stay where they are
  unless somebody opens them.

## How it is built

1. **connect** (built): `join` as a way for `/library-sort/places`: all songs
   placed where they are, then `join_editions`. The library's versions move together
   with connect's in one image, so no old one has to understand it.
2. **library, the run** (built): `Run` has a list of artists instead of one, and each
   song says whose it is. A run kept from before is read as a list of one. A
   song that belongs to two artists of the run is in it once.
3. **library, the list** (built): doubles from `foldersFor`, kept in the background like
   the count of files to rename, as it needs every song's path.
4. **Frontend** (built): the list (`SortArtistsView.vue`), the start, the artists in
   the result.
5. **Texts** (built) in five languages, help (`docs/help/faq/tagging.md`), changelog.

What the library does beyond that:

- An artist of the run for whom nothing could be done counts as "nothing more to
  be had" once it was written, and no longer as open. Another double (by its
  two editions, not by the number), or ten more scattered songs, bring them back. A run
  that found nothing at all settles its artists when it is put away with "Done".
- Artists stay open with a song that failed or has changed since, or if nothing
  was written for them and a place was turned down or a doubt not decided.
  Joining settles only what is there twice, never that an artist is scattered.
- Each library is sorted for itself, with a question of its own to connect: an
  album is never in two of them.
- `POST /sorting/start` takes `artists`, and still `artist` from an app that
  knows only one. A run is called "Klangkarussell +281" where there is room for
  one name only.
- `GET /tagging/steps/artists?open=true` lists all, with `doubles` and `songs`.
- Counting the doubles takes 1.2 s and reads no folder, so it runs before the
  look at the files. In the real library: 238 artists have doubles, 315 are open
  with the scattered ones, and a run of the 238 has 3,841 songs.

To check while building:

- All artists are placed in one question to connect, which has three minutes.
  Tried with the 282 (4,162 songs): 19 seconds to join, 39 for everything anew.
  The numbers hold: 254 songs moved as before, and 883 instead of 880. For how
  many songs the time does is open.
- Results of thousands of songs: a page only draws what is on screen, and gets
  only what changed (`Run.Rev`), as it does for 9,514 songs today.
- An undo while part of the run is still to be written.

Not on the phone and not in the Remote, administrators only, as all of Tools. A
paired desktop app has no library of its own: nothing to sync.

## Decided

- 2026-12-29: in step 3, not in the renaming dialog; two ways, joining and
  everything anew.
