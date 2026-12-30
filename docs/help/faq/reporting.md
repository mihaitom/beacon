---
group: about
order: 3
---

# Reporting a problem

## Which log level do I need?

Set the log level in Settings > System, or with `LOG_LEVEL` (see the environment variables in the README) if the app never comes up far enough to reach Settings:

- **Debug** covers Beacon's own code. Enough for most problems, and it also turns on the cast panel below.
- **Trace** also turns on the SoCo/pyatv/HTTP libraries actually talking to the device, which is normally what you need for a casting issue. Expect a lot of output.

The setting takes effect immediately and survives a restart, so remember to put it back afterwards.

## Where is the log?

The quickest way: **Settings > System > Show log**. It opens at the end and keeps up while it is open. A timeline across the top shows when warnings and errors happened; drag across it to see only that stretch. It narrows the whole log, up to the last 20 MB, down to warnings and errors, to areas such as `delivery` or `sonos`, to a time span, or to what you search for, and marks where Beacon restarted. The download holds what the filters show, every matching entry and not only the newest; without filters it is the whole file. In the desktop app, the same dialog also shows the app's own log of this start and of the one before. On a server only administrators of the media server see it there, since it names everybody's activity; the desktop app always shows it.

Otherwise:

- **Docker:** `docker logs <container>`, or `logs/connect.log` in the data folder (`/data` in the container), which outlives the container.
- **Desktop app:** `logs/connect.log` in the app's data folder - `%APPDATA%\Beacon` on Windows, `~/Library/Application Support/Beacon` on macOS, `~/.config/Beacon` on Linux. `logs/main.log` next to it also has what the app window itself logged; the previous session's is `main.log.old`.

Unlike the summary, the log names addresses, speakers, accounts and songs. The log dialog anonymizes it unless you switch that off: addresses, accounts and speakers become stand-ins such as `room A`, `user 1` or `10.0.0.1`, the same one throughout, so the log still shows what happened. Songs stay, since a playback problem is often about one particular file. The files in the data folder are not anonymized. Either way, look through it before posting it in public, or send it privately.

## What does the panel in Now Playing show while casting?

With the log level at Debug, Now Playing shows a small panel while casting: what was sent and how far into the song it reaches, whether the speaker is still reading (`STALLED` once it has stopped), how many seconds it has ahead, and what it asked for. The `?` on the panel explains each line. Copying it needs the page to be served over HTTPS; on plain HTTP, select the text and copy it by hand.

## Beacon picked the wrong album or song. What should I send?

First look where the mistake is. The data comes from MusicBrainz and AcoustID, which are kept by their own communities, and Beacon has no influence on it. If an album is missing or wrong at MusicBrainz, or AcoustID has a sound under the wrong song, please correct it there: a report to Beacon cannot change that. In the meantime, pick another edition or song, or edit the tags by hand.

If the right one was there and Beacon chose another, that is ours. The log does not say why Beacon chose something, so make a report on the spot:

- **For an album:** open "Edit tags" and choose the bug icon at the top right.
- **For a song:** under Tools > Tags & files, in "Recognize songs", open the menu below what is offered for the song and choose "Report a problem".

Beacon shows you the file first. It holds the tags, lengths and paths of the files, what MusicBrainz and AcoustID answered at that moment, what was chosen, your settings for tags and files, and the latest changes to these files. Names of accounts and libraries, addresses and the music itself are not in it. Save it and attach it to your report, and say which album or song would have been right.

Do it before you correct anything, if you can: afterwards the answers may be different ones. Never send the library's database, as it also holds accounts and plays.

## What should a report contain?

- The summary from Settings > System > Setup summary, which has a copy button. You tick what goes in: your media servers with their versions, this device and browser, the speaker models Beacon found, your playback settings, and how Beacon is installed. Beacon's version is always there. Whatever you tick, it holds no addresses and no names - not of servers, accounts or speakers.
- What you did, what you expected and what happened instead, with the time it happened.
- The log around that time, at Debug or Trace.
- For a casting problem: the panel's reading from the moment it went wrong.
- For a network problem: whether Beacon and the speaker are in the same network, and whether the server has more than one network connection. [Networking](../guides/networking.md#when-a-speaker-stops-or-starts-over) has a checklist worth going through first.

The media server login, tokens and API keys in addresses are always masked, in the files too.
