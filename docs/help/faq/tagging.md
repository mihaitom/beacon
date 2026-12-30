---
group: listening
order: 12
---

# Editing tags and renaming files

All of this is about [Beacon's own library](../guides/own-library.md#editing-tags). The guide describes each step.

## What is the best way to tag a whole library?

Under Tools > Tags & files, five steps lead you through it, in the order in which each makes the next one easier. Two things come before them:

1. **Have a backup.** Everything can be undone for 30 days, but a backup also helps after that.
2. **Set your preferences first**, under Settings > Tags & files: the countries you prefer, unwanted types such as compilations, and the path for renaming.

Then the steps:

1. **Recognize songs.** AcoustID listens to everything. It writes nothing, and the searches afterwards use what it heard. Correct the songs that really are other ones.
2. **Complete tags.** Match the albums with MusicBrainz together, a few first. Stay with "Only fill in what is missing" if your tags are mostly fine. "Match everything" also replaces what you have, so use it where the tags are a mess.
   Go through "Needs a look" by hand: compare lengths, and listen where you are not sure.
3. **Sort albums anew.** For songs scattered over compilations and singles, and for albums that are there in several editions. You can sort many artists at once. Skip it if you like it the way it is.
4. **Remove duplicates.** Songs that are there twice get in the way of renaming.
5. **Rename files.** The folders are named after the tags, so doing it earlier means doing it twice.

You can do them in any order and skip any of them. Choose "Leave as is" for what is meant to be that way, such as a live recording without a year: it no longer counts, and the step lists it in case you change your mind. "Leave all as is" does that for everything still open in a step, except when renaming. Your files stay unchanged. Once everything is through, the steps shrink to one line, which tells you when new albums have not been checked yet. "Put away" hides them for your account.

Three habits save trouble later:

- **Edit whole albums, not single songs.** Songs of one album should all name the same edition, or the album splits in two.
- **Trust your ears over any database.** AcoustID and MusicBrainz are both wrong now and then. A song that sounds like another one but has exactly the right length is worth a listen.
- **Tag new music before it joins the library**, in the [import folder](importing.md).

## One song on an album belongs somewhere else. What do I do?

Listen to it first. If it really is another song:

1. Open the album under "Edit tags" and pick the right edition. Untick the wrong song and save, so that the others stay together.
2. Choose "Match the remaining song", pick the right album for it and save.
3. Choose "Rename files", and the song moves to the folder of its own album.

If the button is not there because all songs seem to fit, the song is probably right where it is.

## Why can I not edit tags?

Editing needs Beacon's own library, an administrator and the desktop layout in the browser. Music on Navidrome, Jellyfin or Plex belongs to that server, and Beacon cannot change its files. The library must not be mounted read-only (`:ro`) either.

If a single file is locked, Beacon says why:

- **It has a second name (hardlink).** Often a torrent client still shares it. You can allow writing it. The client's file then stays as it is, and both take up space.
- **Its tags cannot be written.** That goes for FLAC inside Ogg (`.oga`), fragmented MP4 and files with rare tags that would get lost.
- **It is damaged.** Some taggers write covers into WAV and AIFF files without getting the lengths right. The picture then lies over the end of the song and plays as loud noise. Nothing can repair that, so get the song anew. Until then Beacon leaves the file alone.
- **It could not be read.** The file is probably damaged too.

## Does Beacon change my files by itself?

No. Scans only read. Tags are written when an administrator saves them, measures loudness and tempo or adds an album from the import folder, and files are renamed only when somebody confirms it.

## Can editing tags damage my music?

Beacon writes a copy, checks that all other tags and the sound in it are the same as before, and only then puts it in the original's place. For an album, every copy has to pass before the first file is replaced. A backup is still a good idea, as for everything that writes to your files.

Because every file is written anew, a backup or snapshot stores edited files again in full.

## How do I undo a change?

Under Tools > Tags & files, in the history, for 30 days. This goes for tags, covers and renamed files. Beacon puts back only what is still as it wrote it, and says what it left alone. If you changed a value again later, undo that change first, and then the earlier one once more. You can undo an undo as well.

If two albums became one, an undo within 30 days makes them two again, each with the favourites, ratings and plays it had before. What was starred or rated since then stays with the album it was given to.

## Why does an album count as incomplete?

Because it lacks an album name, a title, an artist, a year, a genre or a cover, or because a track number is missing or there twice. Songs you do not have are no reason.

If a search has shown that nobody has the year, genre or cover an album lacks, it moves to "Nothing more to find" and is no longer asked about. Missing names, artists and track numbers stay incomplete, as only you can put those right. Beacon looks albums in that group up again only if you ask for it: pick the group and start the search from there.

## Beacon opens the wrong edition, or finds none. What can I do?

Pick another one from the list on the left, which says how many of your songs each one fits. Or change the search words, or paste the link to the release on musicbrainz.org. If the names in the files are no help, "Recognize by sound" asks AcoustID, which needs a free key once per Beacon.

If you often get editions from the wrong country, name the ones you prefer under Settings > Tags & files. Add Europe and Worldwide there too, since many releases are filed under those. A preference only decides between editions that fit equally well.

If a part of the album is already in your library, its edition says "Completes your album". Pick that one, and the songs join the others in one album. Beside the edition you see which songs are there already, and which of yours would be there twice.

Changed your mind after saving? Pick another edition on the same page and save again. Every save can be undone by itself.

If MusicBrainz does not know the album, Beacon looks for it at Deezer and in the iTunes Store, also for albums in the import folder. Such an album says "From Deezer" or "From the iTunes Store" and gets no MusicBrainz ids. If nobody has it, use "Edit by hand".

If MusicBrainz itself has it wrong, it has to be corrected there. If the right edition was in the list and Beacon opened another, [report it](reporting.md#beacon-picked-the-wrong-album-or-song-what-should-i-send): the bug icon at the top right makes a file that shows why it chose what it did.

## All songs of an album are tagged wrong. How do I get them right?

Open the album under "Edit tags". Beside the edition you see each of your files with its length, and at the top whether it is this album at all. If it is not, choose "Match songs one by one".

Beacon then has AcoustID recognise each song by its sound and suggests the albums it came out on. Click a song in the list to choose: first which song it is, then from which album. The arrow beside an album shows its tracks, and which of them you have. Albums you already have come first, with how many of their songs are there, and Beacon tells you if you already have that very song on the album. Now and then AcoustID has several songs under one sound. If one of them has far more entries than any other and is as long as your file, Beacon chooses it, and otherwise the choice is yours. The headphones beside each song play a preview from Deezer or the iTunes Store, to compare with your file, and the length beside it says whether it fits. For a song AcoustID does not know, you can search by artist and title, or empty its tags or move it to the trash under "Other options". Listen to it first: "Play the whole song" in the player goes on past the excerpt, so you can skip through it.

If MusicBrainz does not have the song in that length, the search also asks Deezer and the iTunes Store, which have new releases much earlier. An album marked "From Deezer" or "From the iTunes Store" gets its tags and cover from there. MusicBrainz ids are missing then, so you can match the album with MusicBrainz later, once it is listed there.

Afterwards, choose "Rename files" so that the songs move into folders of their own. Until then they may still show the picture of the old folder. You can undo all of it for 30 days.

## Can I tag my whole library at once?

Yes. Under Tools > Tags & files, look up the albums at MusicBrainz, all that lack something or only those you tick, and then take over all clear matches together. Only missing values are filled in unless you choose "Match everything". To go over albums again that lack nothing, pick "All albums" first: the results then start with "Match everything", and nothing is written before you confirm. For thousands of albums the search takes hours, but it runs on the server and goes on after a restart.

Every file that changes is written anew, so a backup or snapshot stores all of them again in full. Try it with a few albums first. Everything written that way can be undone in one go from the results, until you start another search.

## Can Beacon tell when a song is not what its tags say?

Often. If most songs of an album are clearly longer or shorter than MusicBrainz says, Beacon puts it under "Needs a look", however well the tags fit.

For more certainty, choose "Check by sound too" when Beacon asks how closely to look, before the search starts. AcoustID then says which song each file really is, and an album with another song in it is put under "Needs a look" as well. Only songs without an AcoustID that Beacon has never heard before are listened to for that, and albums whose lengths look wrong. "Listen to everything again" also finds files whose AcoustID is wrong. Once Beacon has checked your whole library by sound, "Check by sound too" is no longer there: the search uses what was heard anyway. Listening needs a free AcoustID key, and for thousands of songs it takes hours.

AcoustID does not know every recording. If it knows none of an album's songs, Beacon says so: with rare music that is normal, with a well-known album it is worth a listen.

## Can Beacon check my whole library for wrong tags?

Yes, without changing anything: Tools > Tags & files > **Recognize songs**. AcoustID listens to every song, and Beacon lists those that sound like another one than their tags say. Click a song to compare it, and "To the album" leads to its album's tags. "Sounds different" at the top of the page counts the albums concerned and leads to the same list.

## What are "Loose songs"?

Songs that are filed together without being from one album, for example under "[Unknown Album]" or "[standalone recordings]". When you look up many albums at once, they get a group of their own in the results. Click it, and Beacon looks for each song by itself: by its sound if it was listened to, and you can search by artist and title as well.

You then see the same groups as for songs that sound like another one (see the next question), and one more: **No album found**. No album is known for these, often because the song was only released on its own. They stay as they are, and nothing is wrong with them. You can still search for an album for each of them yourself.

## What happens to a song when I empty its tags?

The file stays where it is and keeps its name, and you can still play the song. Title, artist, album, cover and whatever else belonged to the wrong song, such as lyrics, are removed. The measured loudness and any comment stay.

In the library the song then shows its file name as the title and is under "[Unknown Album]". The next time you look that album up, it is among the loose songs again. You can undo it for 30 days.

Empty the tags only if they are surely wrong and you do not know the song. If only the album is missing, leave the song as it is.

## Hundreds of songs sound like another one. Do I have to go through them all?

No. Beacon looks all of them up at once and sorts them into groups:

- **Clear:** song and album are chosen already. Look over the list and save them together.
- **Same tags, other sound:** two files name the same song and sound different, for example the album version and a remix. The file as long as MusicBrainz says keeps its tags, and only the other one is listed, with a suggestion where there is one. If the lengths do not tell which is right, both are listed and nothing is chosen for you: play both, and pick the right version or say that the tags are right. Where no version is known that would fit better, there is nothing to decide: Beacon does not ask, and the step lists these songs as "other versions". It compares such files by itself once the library was checked by sound, which can take a few minutes.
- **There more than once:** the song is in your library in several files, whether their tags are right or not. Beacon shows the quality of each and what is known of its tags: heard to be right, not confirmed by sound, or wrong. Click the file that should stay, or keep the best one of all songs with one button. When you save, the file you keep gets the right tags and the others go to the trash for 30 days, from where you can put them back. Their favourites, ratings, playlist places and plays move to the one you keep. If none of the files is sure to have the right tags, choose the album as well. If some accounts cannot see the best file, the files differ in length by more than three seconds, or the album is not clear, the button leaves that song for you to decide. Under "None of these" you can also keep all files and give the one with the wrong tags another album. A song that would complete an album you have is under "Clear" instead, unless there are more files of it with wrong tags.
- **Please choose:** these need you. Once you have picked an album, Beacon goes on to the next song. Where nothing offered is right, "None of these" has the ways out: search for another song, empty the tags, or say that AcoustID is wrong and the tags are right, which takes the song off the list for good.

Saving takes a few seconds for each album, so many songs can take an hour. Keep Beacon open meanwhile. You can go on choosing, and stop at any time: what is written stays, and the rest is still on the list the next time, with what you chose for it. Changed tags can be undone for 30 days.

AcoustID takes a little under three songs a second, so 10,000 songs take about an hour. You can stop at any time and go on later, also after a restart, and the music plays on meanwhile. The results are kept: the next time, only new songs and those with a changed title or artist are listened to. A song you corrected to what AcoustID heard counts as checked right away.

What was heard also helps with tagging: Beacon uses it for an album's matches without listening again, also with "Tags and lengths". The check itself writes nothing, but when you save a song's tags anyway, its AcoustID goes into the file too, if it has none and the check found that the tags are right.

Listen before you change anything. AcoustID is sometimes wrong too, for example with rare songs, medleys or titles in another script. "None of these > AcoustID is wrong, the tags are right" takes a song off the list. Songs AcoustID does not know are only counted: with rare music that is normal.

## An artist's songs are scattered over many albums. Can Beacon sort them?

Yes. Open the artist and click **Sort albums anew** beside their name. For many artists at once, see [the next question](#can-i-sort-many-artists-at-once). Beacon looks up every song on MusicBrainz and shows which album each one belongs on. Nothing is written until you confirm it, and you can undo it for 30 days.

- Your preferred and avoided types (Settings > Tags & files) decide. With compilations avoided, songs move from samplers of various artists to the albums, EPs and singles of their own. A best-of of the artist counts as an album, unless you add "Best-of" to one of the lists: then it comes where you put it, for example after singles. You can choose differently for one run under **Adjust**.
- First choose how to sort. **Fill up albums** completes the albums you already have and leaves most songs where they are: albums that are at least half there stay together, unless you change that under **Adjust**. **Join albums** only makes one album of several editions of it, where one of them has room for all songs. **Put everything together anew** places every song anew, so that the albums get as full as possible. That is for a collection that is very mixed up.
- Songs only out on compilations go on as few of them as possible. Or switch on an album of their own for each artist: that album does not really exist, and the compilation's name is lost.
- "To decide" lists songs that an album has in another length or version, often because yours is the radio edit or a live recording. They are sorted into "Nearly as long", "Another length" and "Another version". Listen to a few, then move them one by one or all at once. If you do nothing, they stay where they are, or go into the album of their own for each artist if you switched that on.

This works for "Various Artists" too. With thousands of songs, looking them up takes hours. It goes on on the server, and Tools > Tags & files shows how far it is. The result is behind the same button on the artist's page, until you click **Done** or sort another artist. Songs that sound like another one are left out: correct those first. Songs changed since then are marked, and one click looks them up again.

## Can I sort many artists at once?

Yes, under Tools > Tags & files > Sort albums anew. The list has everyone with songs on many albums, and everyone with **an album there twice**: the same album in two editions, often with a single song in one of them. When files are renamed, only one of the two gets the folder, so it pays to join them first.

1. Choose how to sort. **Join albums** moves the least: editions of the same album become one, and everything else stays. **Put everything together anew** places every song of these artists anew.
2. Tick the artists you want, or none for all that are shown.
3. Once the songs are looked up, you see for each artist what would move. Untick an artist or a song to leave it as it is. Then one button writes all of it, and you can undo it for 30 days.

Some albums stay there twice: no edition has room for all songs, or both have the same song. Those artists leave the list all the same, until another album of theirs is there twice. Artists stay on it if their songs are still scattered over many albums, if a song could not be written, or if nothing was written for them because you turned down what Beacon found or left it undecided.

## What does "Sounds more like" mean?

AcoustID sometimes files several songs under one sound, mostly because somebody once entered a wrong one. "+4 others" beside the song shows all of them, with how many entries each has. The more entries, the likelier it is that song. If the track on the chosen edition is hardly ever among them, Beacon says "Sounds more like" and names the likelier song. Listen to it, and compare the length.

## I only have a few songs of many albums. Does Beacon still tag them?

Yes. Missing songs are no reason to doubt a match, as long as every song you have fits the album in title and length and nothing speaks against the artist. Before anything is written, Beacon says how many of the albums are incomplete, and a switch leaves those out.

Songs that name no album get the artist's own album, the one they came out on, and not a compilation. Only an album the artist has made is picked that way, so a song that exists on compilations alone stays yours to decide. If the files name a compilation or a certain edition themselves, it stays that one.

## Why is one album listed two or three times?

Its songs name different editions, for example the original one and a reissue, or only some of them name one. When you look up many albums at once, Beacon checks whether the ones you picked complement each other. If MusicBrainz has one edition with all of their songs, they are listed under "Join". Once you confirm, all of their songs get that edition, also over other values, and the library shows one album. Undoing it brings back the separate ones, and "Separate" keeps them apart from the start.

Albums that share a song are left alone: they are two copies or two editions. Look for those under Tools > Duplicates.

If a part is not among the albums you picked, Beacon says so but does not add it by itself.

## How can I tell whether a song is what MusicBrainz says?

Listen to it: the headphones on a song or an album play a short excerpt, without counting as a play. In lists they appear when you point at a row.

## Why was an album not written with the others?

The list under "Not finished" says why. Often a file changed after the search: trying again looks the album up anew. If only the cover could not be loaded, the tags are written already, and trying again finds the cover alone. While the music folder cannot be reached, Beacon waits and then goes on by itself. Albums that would be split or joined with another one are never written from the list; open them to decide yourself.

## Will MusicBrainz overwrite tags I care about?

It replaces the fields it has a value for, genres included. You see old and new values first, and a click on a field keeps what is there. Fields MusicBrainz knows nothing about stay as they are, except what belonged to the old name: if the album gets another one, its old name for sorting goes too. If you replace all values of many albums at once, what only the old edition had, such as its barcode or label, is removed as well.

## Why is the cover from another edition?

If the Cover Art Archive has none for the edition, Beacon asks Deezer and then the iTunes Store, which are searched by artist and title only. Beacon says so beside the picture. You can keep the old cover, or fill it in only where one is missing.

## Why did my album split in two after an edit?

Albums are put together from the tags. If only some of the songs get another album name, album artist or release, they become an album of their own. Beacon asks before saving when that would happen. Edit the whole album rather than single songs, or undo the change.

## Why are some values missing after saving?

Some formats hold less than others. WMA, for example, has room for only one genre. Beacon says what does not fit before it saves.

## I changed the path in Settings. Why are my files still in the old place?

A new path only counts for music that comes in from then on: imports and downloads from linked servers. Files already there move when you choose "Rename files", in an album's menu or for a whole library under Tools > Tags & files. You see the folders before and after first.

## Why does one artist have many folders, like "A feat. B" and "A & C"?

The path then uses `{albumartist}`, the album's whole credit. Choose one of the ways under Settings > Tags & files, or write `{mainartist}` in your own path, and rename the files once more: they all go into the first artist's folder.

An album still has a folder of its own if its tags only name the artists together. Tagging it with MusicBrainz adds them one by one.

## Why were some files not renamed?

The list says why for each of them. The usual reasons:

- **A value the path needs is missing.** Fill in the tag, or put that part of the path in `[ ]`, so that it is left out where it is empty.
- **Another file is there already.** Beacon never overwrites one. A song gets a number behind its name then, such as `_1`; other files, a cover for one, stay. If it is the same song twice, tidy up under Tools > Duplicates first.
- **Another album already has the folder**, often another edition. `{version}` or `{year}` in the path can tell them apart. A single and an album of the same name are no problem if MusicBrainz' tags tell them apart: the second one gets its type behind the name, such as `Survivor (2001) [Single]`.

## Do favourites and playlists survive?

Yes. Favourites, ratings, plays and playlists in Beacon stay with their songs, whether you edit tags or rename files. Other programs that know a file by its path no longer find it after renaming: a torrent client, a cue sheet or an `.m3u` file, for example.

## What does Beacon send out for this?

The search words to MusicBrainz, and to Deezer or the iTunes Store if the Cover Art Archive has no cover. They also get the artist and title of an album or song MusicBrainz does not have. AcoustID gets a fingerprint of the songs, not the songs themselves, or the AcoustID a file already has, and only when you choose "Recognize by sound" or "Check by sound too", or start the check of the whole library. Albums in the import folder are looked up at MusicBrainz on their own. Settings > About Beacon > **Privacy** has the full list.
