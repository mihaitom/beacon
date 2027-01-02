---
group: listening
order: 2
---

# Lyrics

## Where do the lyrics come from?

From the song file first, if it has any: from its tags, or from an `.lrc` file beside it. Where it has none, Beacon asks lyrics services on the internet, and prefers synced ones that fit the length of the song. Below the lyrics you see which source they are from. **From the media server** stands for the ones in the file. If your media server fetches lyrics from the internet itself, with a Navidrome plugin for example, Beacon shows those under the same name and does not search for others.

Which services Beacon asks is up to you, under Settings > Services > **Lyrics providers**. With none chosen, only lyrics in the file are shown. That goes for party guests and [your own apps](apps-and-api.md) too. What is sent to them is listed under Settings > About Beacon > **Privacy**.

Other apps on [Beacon's own library](../guides/own-library.md) get the same lyrics as Beacon: the ones in the file, or what Beacon finds online, with your choice and your timing correction.

## The lyrics are wrong, or from another version of the song

Point at the lyrics, click **Matches** below them and pick another one. On a phone or tablet, tap the round button at the bottom right of the lyrics first. Matches under **Word by word** light up as they are sung, those under **Line by line** follow the song a line at a time. Your choice stays, also over lyrics in the file, and counts on all your devices. A desktop app has to be [connected to your server](../guides/desktop-and-server.md) for that.

None of them fits? Say so with the button at the end of the list, and the song shows no lyrics on any of your devices. The same button brings them back.

Matches from another version of the song, longer or shorter than yours, are under **Other versions**. Beacon never takes one of those by itself.

## Somebody else picked my lyrics

If others use the same Beacon server and media server, a match one of them picked by hand is shown to everybody who has not picked one, together with its timing. Below the lyrics it says **Picked by someone on this server**, but not who. Lyrics in the file come before it, and so does anything you choose or correct yourself. If they picked different ones, you get the one most of them chose. A song somebody wants no lyrics for keeps them for everybody else.

## The lyrics run too early or too late

They were probably timed for another version of the song. Below the lyrics (on a phone or tablet behind the round button at the bottom right) you have two ways to shift them:

- **Calibrate to a line:** click the target, then the line that is being sung right now.
- **By hand:** the two arrows shift them by a tenth of a second.

A click on the number between the arrows puts them back. Beacon remembers the correction for each song, on the same devices as your choice of lyrics. Pick another match and it starts without one. If the lyrics drift further and further, another match helps more than shifting.

## Why do the lyrics not follow the song?

They have no times, so there is nothing to follow. See whether **Matches** has one marked "Synced".

If they followed until you scrolled, click the button to follow the song again. It appears once you have scrolled away.

## Why does a song have no lyrics?

None of the services has it, often because the song is instrumental or rare, or because its title or artist is wrong in the tags. Beacon looks again after a day. Plex never passes on lyrics from a file's tags, only from an `.lrc` file.

Previews and radio stations have no lyrics.

## I added lyrics to a file. Why do I still see the old ones?

Beacon keeps the lyrics it found. If they came from a lyrics service, it looks into the file again once they are a week old. A match picked by hand stays. To see the new ones at once, let your media server scan the file and choose **Clear cache** under Settings > System.
