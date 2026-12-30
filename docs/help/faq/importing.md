---
group: listening
order: 11
---

# Importing music

This is about [Beacon's own library](../guides/own-library.md#importing-new-albums), where the guide shows how to set the import folder up.

## Why is there no Import under Tools?

It only shows up when a folder is mounted at `/import` in the Docker image, for administrators, in the desktop layout. After changing the volumes, the container has to be created again. Restarting it is not enough.

If the tab is there but says that the folder is part of the library, the import folder lies inside your music folder or the other way round. It needs a place outside.

## Why does my album not show up, or stay under "Getting ready"?

Beacon waits until nothing in its folder has changed for a minute and no unfinished download (`.part`, `.crdownload` and the like) lies there. A download that broke off keeps the album waiting: finish it, or remove the unfinished file. While the Import page is open Beacon looks every half minute, otherwise every few minutes.

Then Beacon reads the tags, with "Being read" beside the album. With thousands of albums, above all on a network share, this takes a while. The page shows how many albums are read, and those that are done can be added meanwhile. After a restart or an update Beacon reads the folder again, but does not ask MusicBrainz again about albums whose files are the same. Albums you had added that were still waiting for their turn have to be added again.

## Can I join two big libraries this way?

Yes. Mount the second one at `/import` and add everything under "New" at once. If its tags are fine, choose "Keep tags": Beacon then does not have to look up every album at MusicBrainz first, which takes hours for thousands of them. After that, "Better than yours" lists the albums where the second library has the better files. You can leave the page while it works, and "Stop" keeps the albums that still wait where they are.

Adding cannot be undone, so try it with a few selected albums first.

## The songs of an album lie in several folders. Does Beacon put them together?

Yes, if it is sure. Folders whose songs a library would show as one album anyway become one at once. If they name different editions of an album, or only some of them name one, Beacon asks MusicBrainz for one edition that has all of the songs. If there is one, they are listed as one album, and with the tags from MusicBrainz all of them get that edition. That songs are missing does not matter.

They stay apart if a song is there twice, since then it is two copies or two editions, and if they are different albums, such as a single and the album named after it. If Beacon is not sure, they stand together under "Maybe one album". "Compare" puts them side by side, song by song, so you can see whether one has what the other lacks. Then you join them or keep them apart, and Beacon does not ask again.

"Separate" on the album's page undoes it, and Beacon remembers that. With "Keep tags" every song keeps its tags, so songs that name different editions stay different albums in the library too. Songs without an album name are never put together by guessing.

## What happens to albums of which I only have a few songs?

They are added like the others, with the tags of the album they are from. The question before adding counts them separately, and with the switch there they keep the tags they have. Songs that name no album go to the artist's own one, not to a compilation.

## Can I listen to a song before I add it?

Yes. The headphones on a song or an album, which appear in lists when you point at a row, play a short excerpt, and so does "Preview" in the right-click menu. Open the album and, where the library has a song already, you can listen to its copy too and compare. It counts as no play.

## Why does an album need a look?

Because its files lack a title, artist or album name, and no edition at MusicBrainz clearly fits. If MusicBrainz does not know the album, Beacon looks for it at Deezer and in the iTunes Store too. The list says why: there are more songs than the edition has, a song could be another one, or the files name no artist. Missing songs alone are no reason, as long as those that are there surely belong to the album. Open the album to choose another edition or to edit the tags by hand, or add it as it is.

## The library already has a song. What happens to the new file?

Nothing, unless you say so: it stays in the import folder. If you open the album, you can add it beside the one that is there, or let it replace that one.

Only songs on the same album count. A song you have on a best-of is still added with its original album, so that no album ends up with holes.

## Does Beacon see that my new file is better, or that the old one is damaged?

Better files are listed under "Better than yours", by format and bitrate, lossless before lossy. For damage you have to open the album: Beacon then plays the library's file through in the background to find out whether it breaks off early. That takes a few seconds per song. Where the new file is better or the old one is damaged, Beacon suggests replacing it. It never does so by itself, and adding new albums replaces nothing. If it cannot read the file at that moment, for example because a network share is away, it says so and tries again later.

A crackle or a skip in the middle of a file is not found, only a file that ends too soon or cannot be played at all, and a WAV or AIFF file whose end another program wrote over.

## Are live versions, remixes and radio edits mixed up?

Live, acoustic, extended and instrumental versions and remixes are songs of their own. A remaster counts as the same song.

A radio edit of the same recording is shown as "Another cut", with both lengths. Beacon does not suggest replacing it even if it sounds better, because you would lose the longer or shorter version. You still can.

## What happens to the old file when I replace it?

It moves into the `.beacon-duplicates` folder of its library and is deleted for good after 30 days, or earlier if you empty the trash under Tools > Trash. The new file takes over its place, favourites, ratings, playlists and plays. For a few seconds both are there, until the library has read the new one.

To get the old file back within the 30 days, put it back under Tools > Trash. If the new file took its name, move that one away first. The favourites and plays stay with the new one.

## Why are files still in the import folder after I added them?

Because Beacon could not or should not remove them: the folder is mounted read-only (`:ro`), the user set with `PUID` may not delete there, or a torrent client still shares the file through a hard link. They were copied into the library and are not offered again. Songs you left out stay as well, and so do covers and booklets while music is left in their folder.

## What is the "Beacon recovered" folder?

If the power fails in the middle of an import, a song can be left only as the copy Beacon was working on. Beacon then puts it back into the import folder, under "Beacon recovered", and you can add it again.

## Can I undo an import?

No. The songs can be edited, renamed or deleted like any others, and deleted ones can be restored for 30 days.
