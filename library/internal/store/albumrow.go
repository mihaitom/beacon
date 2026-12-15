package store

import (
	"reflect"
	"slices"
	"strings"
)

// albumColumn is a column of the album table and the field that holds it.
type albumColumn struct {
	name string
	// field points into the albumRow, at a string, number or bool:
	// sameAlbum compares with ==, which panics on a slice or map.
	field any
}

// columns are the columns a regroup works out: what is read, compared and
// written of an album follows from this one list. Not among them are its
// id and dates, its artists (a table of their own) and search_text, which
// goes with the search entry and is no change of the album.
func (a *albumRow) columns() []albumColumn {
	return []albumColumn{
		{"key", &a.key},
		{"name", &a.name},
		{"sort_name", &a.sortName},
		{"order_name", &a.orderName},
		{"album_artist", &a.albumArtist},
		{"order_album_artist", &a.orderAlbumArtist},
		{"version", &a.version},
		{"compilation", &a.compilation},
		{"mbz_album_id", &a.mbzAlbumID},
		{"mbz_release_group_id", &a.mbzReleaseGroupID},
		{"year", &a.year},
		{"original_year", &a.originalYear},
		{"release_year", &a.releaseYear},
		{"original_date", &a.originalDate},
		{"release_date", &a.releaseDate},
		{"genre", &a.genre},
		{"release_types", &a.releaseTypes},
		{"labels", &a.labels},
		{"moods", &a.moods},
		{"explicit_status", &a.explicitStatus},
		{"song_count", &a.songCount},
		{"duration", &a.duration},
		{"size", &a.size},
		{"cover_path", &a.coverPath},
		{"cover_song_id", &a.coverSongID},
		{"cover_version", &a.coverVersion},
		{"missing", &a.missing},
	}
}

var albumColumnNames = func() []string {
	var names []string
	for _, c := range new(albumRow).columns() {
		names = append(names, c.name)
	}
	return names
}()

var (
	selectAlbums = `SELECT id, search_text, ` + strings.Join(albumColumnNames, ", ") + ` FROM album WHERE library_id = ?`
	insertAlbum  = `INSERT INTO album (id, library_id, ` + strings.Join(albumColumnNames, ", ") +
		`, created_at, updated_at) VALUES (` + placeholders(len(albumColumnNames)+4) + `)`
	updateAlbum = `UPDATE album SET ` + strings.Join(albumColumnNames, " = ?, ") + ` = ?, updated_at = ? WHERE id = ?`
)

// albumValues are an album's values in the order of its columns.
func albumValues(a *albumRow) []any {
	columns := a.columns()
	out := make([]any, len(columns))
	for i, c := range columns {
		out[i] = reflect.ValueOf(c.field).Elem().Interface()
	}
	return out
}

func sameAlbum(x, y *albumRow) bool { return slices.Equal(albumValues(x), albumValues(y)) }
