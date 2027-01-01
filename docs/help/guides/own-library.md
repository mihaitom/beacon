---
group: connecting
order: 3
---

# Beacon's own library

The Docker image can play your music folder itself, without Navidrome,
Jellyfin or Plex in between. It reads the files, groups them into albums and
artists, keeps favourites, ratings, playlists and play counts per account, and
answers other apps the way Navidrome does. On the login page it is the
**Beacon** tile, beside the other servers, which stay available: you can keep
using Navidrome, Jellyfin or Plex next to it, or several of them at once.

<!-- figure own-library -->

It is still a beta. It runs in the Docker image only; the desktop app signs in
to a Beacon server's library instead (see
[Desktop app and Beacon server](desktop-and-server.md#signing-in-to-the-servers-own-library)).
Another Beacon can sign in to it as well, like to a Navidrome: on its login
page, the Beacon tile then offers "Another Beacon" with an address field, and
under More media servers it can be added beside the server signed in to. A
Beacon without a library of its own offers only that. Signed in this way,
that Beacon is a player of this library: the account's password, app
passwords, scrobbling, moving in and the tools stay here, in the browser.
What it plays counts here too: in the play counts, for scrobbling and on
the Stats page.

## Sharing music with friends

Friends can listen to each other's music, each with their own Beacon. Whoever
shares makes an account on their server for each of the others, and the
others add that server under Settings > Library > More media servers (see
[Several media servers](several-servers.md)). What is shared is always a
server: a Beacon's own library, a Navidrome, a Jellyfin or a Plex. A Beacon
without a library of its own, such as a desktop app in front of a Navidrome,
shares the Navidrome behind it. A friend with only a Jellyfin shares too, but
cannot bring the others' music into it the way Beacon does: they sign in to
each of the others' servers on its own, in its web page or with a music app
that speaks to it, for a Beacon's own library with an
[app password](#other-apps) made there. That makes three places to listen,
each with its own search and queue, where Beacon has one.

<!-- figure sharing-with-friends -->

## Switching it on

Mount your music at `/music`. That is all: the library starts whenever
something is mounted there, and stays off otherwise.

```yaml
services:
  beacon:
    image: ghcr.io/mihaitom/beacon:latest
    restart: unless-stopped
    network_mode: host
    environment:
      - PUID=1000 # who owns the music, see below
      - PGID=1000
    volumes:
      - ./data:/data
      - /srv/music:/music
```

Several folders can be mounted below it, for example
`/srv/music:/music/main` and `/srv/vinyl-rips:/music/vinyl`, and
become separate libraries later. The library's database lives in
`/data/library`, beside everything else Beacon keeps.

The library answers on `127.0.0.1:7072`, which nobody outside the container's
host reaches. If another program on the host already uses that port, set
`LIBRARY_PORT` to another one.

It does not start while the login is locked to another server
(`SERVER_LOCK`); the log says so.

`PUID` and `PGID` are the user and group the library writes into the music
as: set them to whoever owns the music folder (`id -u` and `id -g` on the
host, as that user), so measured tags, downloads and moved files keep their
owner and a file you made read-only stays unwritten. Without them the
library writes as root. At start, Beacon hands the data folder and the
library's files in it (`library/`: database, key, backups and cover cache) to
this user, and the `logs` folder to its group; Beacon's other files there
stay as they are.

### What Beacon writes into your music

Scanning only reads. Beacon changes the music folder in exactly five cases,
each started by hand, never by itself:

- **Measuring** writes ReplayGain and BPM into a file's tags. The sound is
  not touched.
- **Editing tags** writes what you confirmed into a file's tags, and the cover
  if you chose one, also over the album folder's cover image. The sound is not
  touched here either.
- **Resolving duplicates** moves the copies you did not keep into a
  `.beacon-duplicates` folder.
- **Deleting songs** moves them into a `.beacon-deleted` folder.
- **Add to library** on an added server's music writes the songs into a
  library.
- **Importing** copies an album from the import folder into a library, and then
  removes it from the import folder.

Moved files stay there for 30 days. Deleted songs can be restored in Beacon
until then, duplicates by moving them back by hand. Mount the
music read-only (`/srv/music:/music:ro`) and Beacon plays everything just the
same; measuring, editing tags, deleting, resolving duplicates, importing and adding to it are then
refused for it.

## The first account

On every start until an account exists, the log shows a new **setup code**,
framed so it stands out. Open Beacon, choose **Beacon** and enter the code.
Then pick the folder of the first library and choose the administrator's name
and password, and you are signed in.

A long first scan can push the code out of sight. Get a new one at any time:

```sh
docker exec beacon beacon-library setup-code
```

**Lost the administrator password?** The same command, once an account
exists, writes a reset code that lasts an hour. While it waits, the login page
offers to reset the administrator's password with it. Nobody without access to
the container can do this. A reset signs every browser out of that account, so
whoever knew the old password is out too. App passwords stay: if someone else
knew the password, revoke the ones you did not make under Settings >
Connections.

## Libraries and accounts

An administrator adds accounts under Settings > General and libraries under
Settings > Library:

- **A library** is a name and a folder below `/music`. Two libraries may not
  overlap, since a song would then be in both. Deleting a library takes its
  songs out of Beacon, with the favourites, ratings and playlist entries kept
  for them; the files stay where they are.
- **An account** sees the libraries it is given, chosen either with the
  account (all of them ticked for a new one, or "Edit account" in its
  menu) or with the library. An administrator manages the rest, and sees
  only the libraries ticked for them too. Everyone can change their own
  password under Settings > General in the browser. A new password signs the account out
  everywhere else; app passwords keep working, since they open only the
  music. If someone else knew the old password, also revoke the app
  passwords you did not make.
- **Downloads** are allowed for every account unless switched off in its
  form. Switched off, songs cannot be saved to a device, neither from Beacon
  nor by other apps for listening offline.
  This is no lock on the files: an app that plays a song untranscoded gets
  the same file.

Within Beacon, the library picker switches between libraries as it does for
any other server. New and changed files are noticed by themselves; Settings >
Library also has a rescan.

## Signing in, and what Beacon keeps

Beacon signs in with your account password once and gets a password of its
own for that sign-in, listed in Settings and revoked when you log out. Your
account password itself is only ever checked, never stored readable.

Favourites, ratings, playlists (smart ones too), play counts and bookmarks are
kept per account in the library, as a media server keeps them. Plays can be
scrobbled to ListenBrainz or a service with its API (Maloja, for example), set
up per account under Settings > Services in the browser, and they count plays
other apps report too.

## Other apps

Phone apps, other players and tools reach the library the way they reach a
Navidrome: the server's address as you use it for Beacon, your user name, and
an **app password**, never the account password.

1. In Beacon in the browser, open Settings > Connections > Apps and devices,
   choose **Add** and **Music app**, and name it after the app. Beacon makes
   the password and shows it once, or you choose one yourself that is easier
   to type into a phone: at least 8 characters, and not your account
   password.
2. In the app, choose Navidrome, Subsonic or OpenSubsonic as the server type
   and enter the address, your user name and that password.

Each app gets its own, so one can be revoked without touching the others. An
app password can also carry a format and highest bit rate for that app, for
a phone on mobile data for example; Beacon then converts what it streams. An
app password Beacon made also works as an OpenSubsonic API key; one you chose
does not, since a key is sent without a user name and a password short enough
to remember could be guessed against every account at once.

Navidrome takes the account password in other apps too; Beacon does not, on
purpose. Subsonic's sign-in sends a checksum of the password that the server
can only verify if it can read the password itself, so a server that accepts
the account password there has to keep it in a form it can turn back into the
password. Beacon keeps the account password only as a one-way hash, which
cannot be turned back. App passwords are generated, so the copy that has to be
readable is never a password you use anywhere else, and one that leaks (some
apps put it in the address, where a proxy's log keeps it) opens only the music,
not the account or its settings.

An app that uses Navidrome's own web API instead of Subsonic, such as Feishin
with the server type "Navidrome", has to be switched to Subsonic once.

Ten wrong passwords in five minutes from one address make the library stop
checking passwords from there for a few minutes. Each wrong one is logged with
the address, for CrowdSec or fail2ban.

### Behind a login

If Beacon sits behind Authentik, Authelia or another forward-auth, `/rest/`
has to be let through without it, since apps cannot pass a login page, and
`/library/v1/` too for the desktop app. Both check every request themselves.
With Traefik:

```yaml
labels:
  - traefik.http.routers.beacon-library.rule=Host(`beacon.example.com`) && (PathPrefix(`/rest/`) || PathPrefix(`/library/v1/`))
  - traefik.http.routers.beacon-library.priority=100
  - traefik.http.routers.beacon-library.service=beacon
```

## Prometheus metrics

With `LIBRARY_METRICS_PASSWORD` set in the compose file, the library answers
Prometheus at `/metrics` on Beacon's address. The metrics have the names
Navidrome gives them: the version, how many songs, albums, artists and
accounts there are, the scans and when the last one finished, and each
request from other apps by method, app and result. A Grafana dashboard made
for Navidrome shows them unchanged. Prometheus signs in with user `beacon`
and that password:

```yaml
scrape_configs:
  - job_name: beacon
    scheme: https
    static_configs:
      - targets: ['beacon.example.com']
    basic_auth:
      username: beacon
      password: your-metrics-password
```

Behind a forward-auth, let `/metrics` through as `/rest/` above. Without the
password there is no `/metrics`. Ten wrong passwords in five minutes from one
address stop it answering there for a few minutes, as for other apps.

## Tools

Administrators get a **Tools** page in the browser. It is not in the phone app
or the desktop app. Common questions are answered in
[Measuring, duplicates and deleted songs](../faq/tools.md).

What takes longer goes on when you leave its page. An icon at the right end of
the top bar shows that something is under way; click it for how far each job
is, what it waits for, and to pause or stop it where that is possible. If
something could not be done, it says so there until you have looked.

### Loudness & tempo

Measures loudness (ReplayGain, track and album) and tempo (BPM) and writes
them into the tags, so every app and player sees them. By default only songs
without a value are measured; "Everything again" overwrites what is there.
Writing is careful:

- Only the tag area of a file changes, and a file changed by another program
  since the last scan is skipped and measured after the next one.
- A file that also exists under a second name (a hardlink, often from a
  download client still seeding it) is skipped and listed, unless you allow
  it.
- A tempo Beacon is not sure of is left out rather than guessed.

Measuring can be paused, resumed and stopped; it works album by album.

### Tags

Lists every change made to tags in Beacon, with old and new values, and every
renaming of files, and takes it back for 30 days. See "Editing tags" and
"Renaming files" below.

### Duplicates

Finds the same song more than once: the same file, the same recording, or the
same artist and title with the same audio, a radio edit or a longer intro
included. Live versions, remixes and other takes stay apart. With several
libraries, each is searched on its own; turn off "Keep libraries apart" under
Settings > Library to compare across them.

For each group you pick the copy to keep. Everyone's favourites, ratings,
playlists and plays go to it, and the other copies move into
`.beacon-duplicates`. If some accounts cannot see the copy you keep, the page
says whose history it would cost, and "Accept all suggestions" leaves those
groups for you to decide. "Keep both" leaves a group as it is, and it does not
come back.

### Missing files

A song whose file a scan no longer finds is kept, with its favourites,
ratings, plays and places in playlists, in case the file comes back (a drive
that was only not mounted). The list shows what hangs on each one. You can
hand a missing song's history to a new file, with a suggestion which one, or
remove it for good. Nothing is removed by itself.

### Trash

Songs and albums can be deleted from the song and album menus. They move into
`.beacon-deleted` in their library, can be restored for 30 days, and are then
deleted for good. Lyrics, covers, cue sheets and rip logs beside a song go
with it, and its folder goes too once nothing else is left. Anything else
stays where it is, music Beacon does not play (DSD's `.dff`, say) included.

## Editing tags

Administrators can change what is in the files, in the browser:

- **One song:** open its info dialog and press the pencil. The rows can then be
  edited where they are, and a changed one shows its old value below.
- **A whole collection:** Tools > Tags & files leads you through it in five
  steps, from recognizing songs to renaming files. Each says what was put right,
  what was fine and what needs you. You can skip a step or put all of them away.
- **What needs it:** below the steps are the albums that lack something: a year,
  a cover, a genre, a track number, a title.
  Pick what to look for above the covers and click an album to edit it. The
  search there finds every album, complete ones too. What a search found
  nothing for is under "Nothing more to find". "Sounds different" leads to
  songs that are not what their tags say, once Beacon has checked them by sound.
- **An album:** choose "Edit tags" in the album's menu or on its page. Beacon
  asks MusicBrainz right away and lists the editions that fit, with their
  covers; one that surely fits is opened at once. Pick another, change the
  search words or paste the link of a release. Beside it you see what changes.
- **Check the songs:** a file that may be another song is marked, with the
  reason, and can be given the right one. MusicBrainz' values replace the ones
  in the file, genres included; click a field to keep what is there. What
  MusicBrainz does not know stays.
- **Many albums at once:** under Tools > Tags & files, pick what is missing or
  "All albums", or tick some, then have them looked up at MusicBrainz. That
  goes on when you leave the page; for thousands of albums it takes hours. In the results, all
  clear matches are taken over with one button. By default only missing values
  and covers are filled in; "Match everything" replaces existing ones too.
  Albums that need a look are only written if you tick them, and a click opens
  one, with the cover it would get. "Loose songs" are filed together without
  being from one album, and are looked for one by one. The results also have a button that undoes everything written. It is
  there until you discard them or start another search; after that, each album
  can still be undone in the history.
- **By hand:** "Edit by hand" on the same page. Album fields are filled in once
  for all songs; one that differs between songs is only written if you change
  it.
- **Preferred editions:** under Settings > Tags & files you can name countries and
  types that come first in that list, and types you do not want. This decides
  between editions that fit equally well; how well one fits does not change, and
  unwanted ones only move down. Many CDs and most downloads are filed under
  Europe or Worldwide rather than one country, so add those too. "Best-of" is
  a compilation of a single artist, to be ranked apart from samplers.
- **The cover** comes from the Cover Art Archive, or from Deezer or the iTunes
  Store if it has none. Those two are searched by artist and title, so look at
  the picture: it may be another edition's.

Before anything is written you see old and new values, and Beacon asks if the
change would split an album or join it with another one. Good to know:

- All files of a change are prepared and checked first. If one cannot be
  written, none is.
- Every file is written anew, so a backup or a snapshot stores it again in full.
- A file changed by another program in the meantime is not written; let Beacon
  read the files again.
- A hardlinked file is only written if you allow it. Its second name, in a
  download client's folder for example, keeps the old version, so both take up
  space from then on.
- WMA and M4A hold less than other formats: WMA has room for only one genre, for
  example. Beacon says so before saving, and stores as much of MusicBrainz'
  values as fits.
- A few files are refused rather than damaged: FLAC inside Ogg (`.oga`),
  fragmented MP4, and files with rare tags that would get lost. The message
  says which and why.
- MP3 tags are written as ID3v2.4, whatever version they had.
- Favourites, ratings, plays and playlists stay with their songs. When two
  albums become one, what was marked on the albums themselves goes to that one.
  An undo within 30 days gives each of them back what it had before.
- **Undo** is under Tools > Tags & files, for 30 days. It puts back only what still is
  as Beacon wrote it, and says what it left alone. An undo can be undone too.

## Renaming files

Beacon can name the files after their tags, below the library's folder. How is
up to you: under Settings > Tags & files there are three ways to choose from,
shown with your own songs. They count for all libraries, unless you switch on
"A path for each library". "A path of your own" lets you write it yourself.
A few examples:

| Path                                                  | Result                                    |
| ----------------------------------------------------- | ----------------------------------------- |
| `{artist}/{album}/{track} - {title}`                  | `Artist/Album/03 - Title.flac`            |
| `{mainartist\|artist}/{album}[ ({year})]/{title}`     | `Main Artist/Album (2001)/Title.flac`     |
| `{albumartist}/{album}/[Disc {disc}/]{track} {title}` | `Album Artist/Album/Disc 1/03 Title.flac` |

- `/` starts a new folder.
- `{mainartist}` is the first artist of an album by several: "David Guetta,
  Alok & Stick Figure" goes into the folder `David Guetta`. A name like "Simon &
  Garfunkel" stays whole, and so does one where the tags do not say who the
  first artist is. `{albumartist}` is always the whole credit. The tags stay as
  they are.
- A part in `[ ]` is left out when a value in it is missing.
- With `|` between them, the first value that a song has is taken.
- For brackets in the name itself, write `\[` and `\]`.

A new path only counts for downloads from linked servers at first. Files already
there move when you say so: "Rename files" in an album's menu or where its tags are edited,
or for a whole library with the last step under Tools > Tags & files. Before anything moves you see
the folders as they are now beside how they will be, with what differs in colour.
For a large library those are a few folders as examples, with the full list one
click away.
Good to know:

- Nothing is overwritten. If another file has the name already, the song gets a
  number behind its own, such as `_1`. A song without a value the path needs
  stays where it is, and so does a file Beacon may not move. The others move all
  the same.
- Of the same song twice, the better file gets the name and the other a number.
  Tidy up under Tools > Duplicates first.
- Two editions of an album that would end up in one folder are not mixed: one
  moves, the other stays. `{version}` in the path tells them apart where the
  files have that tag.
- Lyrics move with their song. Covers, booklets and everything else in the
  folder move once all of its music goes to the same place, and folders left
  empty are removed. For an album split into disc folders they go into the
  folder above.
- If Beacon is stopped halfway, rename once more: it carries on, covers left
  behind included.
- A Synology NAS puts hidden `@eaDir` folders beside the music. Beacon leaves
  them alone, so the old folders stay there with nothing else in them.
- Playlists, favourites, ratings and plays in Beacon stay with the song. Other
  programs that know the files by their path, a download client or a cue sheet
  for example, no longer find them.
- It can be undone for 30 days under Tools > Tags & files. A file that has moved on since
  stays where it is.

More answers are in [the FAQ on tags and renaming](../faq/tagging.md).

## Importing new albums

New music can wait in a folder of its own, the one your downloads or ripped
CDs land in, until you file it into a library. Mount that folder at `/import`:

```yaml
volumes:
  - /srv/music:/music
  - /srv/import:/import
```

It has to lie outside of your music. If one is part of the other, Beacon says
so and leaves it alone. With `PUID` set, that user has to be allowed to delete
in the import folder too.

Tools > Import then lists the albums in it, in the desktop layout and for
administrators:

1. **Beacon waits until an album has arrived.** Nothing in its folder may have
   changed for a minute, and no download may be under way there. A folder with
   disc folders in it (`CD1`, `CD2`) is one album. Loose files are sorted by
   the album their tags name. Then it reads the tags, and shows how far it is.
   Folders that hold parts of one album become one, if that is certain or one
   edition at MusicBrainz has all of the songs. "Separate" undoes it.
2. **It looks the album up at MusicBrainz** and sorts it into a group: "New",
   "Better than yours", "Maybe one album", "Needs a look" or "Already there".
3. **You pick the library and add them**, all of a group at once or only those
   you select. Nothing is moved before you confirm. "Stop" leaves the albums
   that still wait in the import folder.

New albums get the tags from MusicBrainz. One without a clear match there needs
a look, and its row says why: open it to choose another edition or to edit its
tags by hand, or add it as it is. "Keep tags" leaves all albums as they are,
and then nothing has to wait for MusicBrainz, which takes hours for thousands of
albums. Then only an album whose files lack a title, artist or album name needs
a look. A row also says when the songs join an album you have already, and
the arrow shows which of its tracks they are. The headphones beside a song or an album play a short excerpt.

**Joining two libraries:** mount the second one at `/import`, choose "Keep
tags" if its tags are fine, and add everything under "New". Then replace what is
listed under "Better than yours". What remains under "Already there" are songs
you have, and you can delete those files yourself.

The songs are tagged, named by the library's path (see "Renaming files") and
filed. Lyrics go along with their song. Covers and booklets go along once all the
music in their folder does. The originals are removed only after every song of
the album is in its place. If something goes wrong before that, the album stays
in the import folder as it was.

- **Songs the library has already**, on the same album, are marked and stay in
  the import folder. They are recognised as duplicates are: a live version, a
  remix or another take is a song of its own, while a radio edit of the same
  recording is shown as another cut of it. If you select one by hand, it is
  added beside the one that is there.
- **Replacing** many at once is under "Better than yours". It goes by format
  and bitrate, and leaves other cuts alone. Open an album to see how the two
  files compare. Beacon then also
  listens to the library's file and says if it is damaged. Where the new one is
  better, or the old one is damaged, "Replace" suggests itself; you can tick it
  for any other song too. The new file takes the old one's place, name,
  favourites, ratings, playlists and plays. The old one moves into
  `.beacon-duplicates` and is deleted after 30 days. A new file that is
  damaged itself replaces nothing. Lyrics that came with the new file replace
  the old ones.
- **Files a torrent client still shares** through a hard link stay where they
  are, and so does everything in a folder mounted read-only (`:ro`). They are
  copied, and not offered again.
- **An import cannot be undone.** Its songs can be edited or deleted like any
  others.

More answers are in [the import FAQ](../faq/importing.md).

## Moving over from Navidrome, Jellyfin or Plex

Both can run side by side for as long as you like, and each account brings
its favourites, ratings, play counts and playlists along when it is ready:

1. Mount the same music folder the old server uses at `/music`. The old
   server keeps working; what Beacon measures into the tags it picks up at
   its next scan.
2. Create the account and libraries as above, then try the Beacon tile while
   the old server is still there.
3. Move your other apps one by one: new server address if it differs, your
   Beacon user name and an app password.
4. In the browser, signed in to the library, add the old server under
   Settings > Library > More media servers (Navidrome, Jellyfin or Plex), and
   choose "Move into the library" in its menu. The check reads what you have there and shows
   what is new to the library; nothing changes until you confirm. Untick
   what you do not want, single playlists included: it is offered again next
   time. Songs it did not find are listed.
5. On a Navidrome, enter your password in the check to bring the rules of
   your smart playlists along; without it they come as the songs they have
   now. From another Beacon added with the Beacon tile they come along
   without it. An administrator
   brings the radio stations too.

Moving in only ever adds, so you can go on listening on the old server and
come back for "Bring over what is new" in its menu whenever you like:

- **Plays** made there since the last time are added to those in the library.
  Plays of other apps come as a number only, without their dates.
- **Favourites and ratings** given there since come along. A favourite you
  removed in the library stays removed, and a rating you gave in the library
  stands.
- **Playlists** that are new there are added. One brought over before stays
  as it is in the library, also when you changed or deleted it.
- **The play queue** only comes while the library has none.

The Stats page counts a song that is on both servers once, and plays that
came along only in the library.

What Beacon itself keeps for you on the old server is copied too: the play
history behind the statistics, lyrics timing, uploaded Milkdrop presets and
your settings (a setting you already made in the library stays). An
administrator of both also brings the rules for who may cast, unless the
library has its own. Three things to know:

- Beacon keeps all this by the server's address. Add the old server with the
  address you used to sign in to it, or Beacon finds no history; the check
  says so.
- Moving in happens in the browser, and brings the history this Beacon has.
  The desktop app is a player that gets its data from the server, so it does
  not move in itself.
- Paired desktop apps and apps with a key from Beacon's settings have to be
  connected to the library again.

Your old account keeps everything. AudioMuse-AI does not have
to analyse everything again, see [its FAQ](../faq/audiomuse.md).

## Adding music from another server

Songs, albums and artists of a server you added under Settings > Library >
More media servers can be copied into the library as files by an
administrator: **Add to library** in their menu, then pick the library they
go into. Beacon fetches the original files and files them into that
library's folder as `Album Artist/Album (Year)/Disc-Track Title`. Songs the
library already has are left out, and a message says how many came, how many
were there already and which failed.

It needs a library that is not mounted read-only, and an added server that
allows your account downloads (on Navidrome downloads switched on, on
Jellyfin "Allow media downloading", on Plex "Allow Downloads" for a shared
account). Up to 5,000 songs go in one go, enough for an artist's whole work.
**Download to this device**, in the same menu, saves the files on the device
you are using instead.

## Backups

Everything the library knows beyond the files lies in `/data/library`:
accounts, favourites, ratings, playlists, plays and the ids other apps know
songs by. Back up the whole data folder; `library/cache/` and
`beacon-cache/` can be left out. Beacon copies the database once a day into
`library/backups/` and keeps a week of copies, which help against a mistake or
a broken update but not against losing the data folder itself.

The music is not in the data folder. What Beacon writes into it (measured
tags) is in the files, and deleted songs and resolved duplicates wait in
`.beacon-deleted` and `.beacon-duplicates` beside them for 30 days.

## Compared with Navidrome

The library speaks the same API to other apps, takes over Navidrome's smart
playlist rules and reports to Prometheus under the same names, but it is
Beacon's own and does some things differently:

- **Other apps sign in with app passwords**, not the account password (see
  [Other apps](#other-apps)).
- **Downloads are allowed per account**, and format and bit rate are set per
  app password.
- **Albums are grouped a little differently.** Without an album artist tag,
  "Artist" and "Artist feat. Guest" stay one album. When an album's songs
  disagree on its name, artist or version, most of them win, where Navidrome
  takes the last file. One MusicBrainz id is one artist, named as most of its
  credits spell it.
- **Lyrics from the internet** reach other apps without a plugin, from the
  services switched on in the account's settings
  ([Lyrics](../faq/lyrics.md)).

Not part of it: scrobbling to Last.fm, public share links, the jukebox,
plugins, the Jellyfin API and Navidrome's own web API, signing in through a
login proxy's header, `.m3u` and `.ndignore` files, credits other than artist
and album artist, lyrics as TTML or SRT or word by word, and a few rarely
used smart playlist fields.

## AudioMuse-AI

AudioMuse-AI analyses the library through the Subsonic API, so it treats
Beacon's library as a Navidrome:

1. In AudioMuse-AI, add a media server of the type **Navidrome**, with the
   address you use for Beacon, your user name and an app password made for
   AudioMuse-AI.
2. Let it analyse the library. Songs it already analysed on another server
   are recognised and only mapped, so a library moved over from Navidrome is
   not analysed again (see [its FAQ](../faq/audiomuse.md)).
3. In Beacon, connect AudioMuse-AI under Settings > Services as described in
   [AudioMuse-AI](../faq/audiomuse.md). Beacon finds the library among
   AudioMuse-AI's servers by its address.

Other apps get AudioMuse-AI's similar songs and song paths from the library
too, as Navidrome's AudioMuse plugin offers them, using the address and token
set in Beacon; nothing has to be entered twice.
