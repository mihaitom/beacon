# Own library: sort smart playlists like song lists

**Status:** open, to be done. Found 2026-12-23 comparing the own library with
Navidrome 0.66, which changed this
([#6673](https://github.com/navidrome/navidrome/pull/6673)).

## The difference

| Sorted by               | Own library today                                           | Navidrome 0.66                                 |
| ----------------------- | ----------------------------------------------------------- | ---------------------------------------------- |
| `artist`, `albumartist` | "The Beatles" under T, an artist's songs in no useful order | Under B, then album, release date, disc, track |
| `album`                 | An album's songs in no useful order                         | Album, disc, track, artist, title              |
| `title`                 | "The End" under T                                           | Under E                                        |

The own library sorts by the plain name and breaks ties by the song's id
(`parseSort` and `OrderBy` in `library/internal/smart/criteria.go`, the
expressions in `fields.go`).

## What to do

- Sort by the folded names without the article, which also take the sort tags:
  `song.order_title`, `album.order_name`, `album.order_album_artist` and
  `artist.order_name` are there already, so probably no migration. A song has
  no such column for its artist: read its first artist's through `song_artist`,
  as the query in `store/smart.go` does for the marks. A song without an album
  needs a fallback.
- Add the further columns (album, disc, track) only for the **last** sort
  field. For an earlier one they would decide every tie before the next field
  could, which is why Navidrome does the same.
- Descending reverses all of a field's columns: `-album` also turns the disc
  and track order round. That is Navidrome's behaviour; whether it is wanted
  here is open.
- `dateadded` also changed in Navidrome (it follows "Recently Added"); not
  looked at in detail.

Existing smart playlists change their order, and one with a limit can hold
other songs afterwards, so the changelog has to say so.

## Left as it is

`getMusicFolders` lists the libraries in the order they were made, Navidrome
0.66 by name. The gain is tiny, and an app that takes the first folder could
end up on another one.
