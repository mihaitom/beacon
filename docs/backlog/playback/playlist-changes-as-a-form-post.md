# Playlist changes send every song id in the address

**Status:** open, the urgent part is done. Found in a review on 2027-01-01.

Subsonic's `createPlaylist` and `updatePlaylist` are sent as a GET with one
parameter per song (`getMulti` in
`src/renderer/src/services/subsonic/client.ts`). nginx refused that from about
250 songs on; its limit is 64 KB now (`large_client_header_buffers` in
`ng.conf.template`). What is left:

- httpx takes no query above 65,536 characters, which is about 2,000 songs,
  in the desktop app as well.
- A reverse proxy in front of Beacon has limits of its own.

The way out is a form POST, as `savePlayQueue` does it. The bridges only read
the query so far (`bridge.handle`, `external_bridge.without_external_ids`,
`linked_bridge._ask`) and would have to read a form too.
