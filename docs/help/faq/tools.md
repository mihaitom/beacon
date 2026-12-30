---
group: listening
order: 13
---

# Measuring, duplicates and deleted songs

This is about the Tools page of [Beacon's own library](../guides/own-library.md#tools). Tags, renaming and importing have pages of their own: [Editing tags and renaming files](tagging.md) and [Importing music](importing.md).

## Where is the Tools page?

In the browser, for administrators of Beacon's own library. The phone app and the desktop app do not have it, and neither does Beacon with only Navidrome, Jellyfin or Plex.

## What does "Waiting for the scan" mean?

Only one thing at a time may change the library: a scan, a measuring run, a search for duplicates or a change to tags or files. What you ask for meanwhile waits for its turn and then begins by itself; the notice at the bottom says what it waits for, and calls it off. Keep Beacon open until then: what has not begun is dropped soon after you close it. Measuring a whole library takes long, but holds nothing up for more than the songs it is at.

## Does measuring change how my music sounds?

No. Beacon writes loudness (ReplayGain) and tempo (BPM) into the tags and leaves the sound alone. Players that know ReplayGain use the value to play all songs about equally loud.

## Why do some songs have no BPM?

Because Beacon was not sure of the tempo, or the song has no clear beat, and a wrong number is worse than none. Very short songs get no loudness either.

## The BPM is half or double of what I expect

A song at 75 beats is also one at 150, depending on how you count. Beacon always gives a value between 70 and 180.

## Why were some files skipped when measuring?

The list after the run says why. A file with a second name (a hardlink, often from a torrent client) is only written if you allow it. A file that changed since the last scan gets its turn after the next one. Some formats cannot be written, and a library mounted read-only is not measured at all.

## What counts as a duplicate?

The same file, the same recording, or the same artist and title with the same sound. A radio edit or a longer intro counts too, and so does a remaster. Live, remix, extended, acoustic and instrumental versions are songs of their own.

Songs that sound the same but have other names are found once "Recognize songs" under Tools > Tags & files has listened to them. One of the copies often has the wrong name then, and the copy that stays keeps its tags. "Accept all suggestions" asks which kinds of duplicates to take, and keeps the better file here too. If Beacon heard another song in it, it is listed afterwards under "Recognize songs", where you can correct it. To keep the other copy, pick it before.

Songs that are on an album and on a best-of are found as well, since they are the same recording. If you want to keep both, choose "Keep both", and the group does not come back.

## Does the same song in two libraries count as a duplicate?

No. The search stays within each library, and no file is removed in favour of one in another library. To compare across all of them, turn off **Keep libraries apart** under Settings > Library, below the list of libraries, and search again. The switch appears once you have two libraries.

## Which copy does Beacon suggest keeping?

The one in better quality, lossless before lossy. A WAV or AIFF file that another program damaged comes last and is marked. You can listen to each copy and pick another one. Favourites, ratings, playlists and plays of all accounts go to the copy you keep.

## I resolved a duplicate by mistake. How do I get the file back?

Tools > Trash lists it for 30 days, and "Put back" moves the file to its old place. Its favourites and plays stay with the copy you kept. "Empty the trash now" deletes these files too.

## Songs are listed as missing, but the files are there

If they were moved and changed at the same time, by another tagger for example, a scan takes them for new songs. "Assign a new file" hands the favourites, ratings, plays and places in playlists to the new one. A file that was only moved is recognised by itself.

If many are missing at once, check first whether a drive or share is mounted. The songs keep everything and come back with their files. So do not remove them before you are sure.

## How do I delete songs, and can I get them back?

Administrators find "Delete" in the menus of songs and albums. The files wait in `.beacon-deleted` for 30 days, and Tools > Trash puts them back with their favourites, plays and places in playlists. After that, or once you empty the trash, they are gone for good.

If a new file is in the old place by then, move that one away first.

## Why is my disk not getting any emptier?

Deleted songs and resolved duplicates stay on the disk for 30 days. "Empty the trash now" under Tools > Trash frees the space at once, and nothing can be put back after that.
