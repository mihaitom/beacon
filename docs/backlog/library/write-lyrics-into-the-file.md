# Own library: write lyrics into the file

**Status:** open, an idea of 2027-01-01. Nothing is built, the details below
are a proposal.

Lyrics in the file come before those of a lyrics service, unless a match was
picked by hand (decided 2027-01-01: also where the file's have no times and a
service has synced ones). With Beacon's own library, the lyrics menu could
offer to write the sheet shown into the file. Every other player would then
have it too, and it would stay when the service is gone.

## What to decide

- **Tag or `.lrc` beside the song.** The library reads the `.lrc` first
  (`songLyrics` in `library/internal/subsonic/handlers.go`), so a tag written
  next to an existing one would never be seen. An `.lrc` leaves the music file
  alone; the tag travels with it.
- **Word times.** Other players may show the marks (`<00:58.34>`) as text.
  Leaving them out would lose them here as well, as the file then comes first.
- **The timing correction** belongs into the times that are written, and has
  to go back to zero afterwards, on all devices. Otherwise it counts twice.
- **The pick** made by hand would still win over the file. It has to be given
  up once its sheet is in there.

## What is there

- `library/internal/tagedit/` writes tags, with undo for 30 days. `LYRICS` is
  not a field of the editor yet, and an MP3 with several lyrics loses their
  languages (`mp3Lost` in `mp3.go`).
- Only for administrators and not on the phone, like all managing of files.
- A desktop app paired with a server is only a player: there it would be the
  server's library that writes.
