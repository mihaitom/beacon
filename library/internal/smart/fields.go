package smart

import (
	"strings"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// kind is what a field holds, and so which operators it takes.
type kind int

const (
	text kind = iota
	number
	boolean
	// timestamp is Unix milliseconds, or NULL for never.
	timestamp
	// date is text as the tags have it, whole or in part ("1969",
	// "1969-09-26"), compared as text, as on Navidrome: "1969-09-26" is
	// after "1969", and no date ("") before every other.
	date
	// multi is a list per song (genres, credited artists, moods): a rule
	// holds when one of its values matches, isNot when none does.
	multi
)

// field is one name a rule may use. The SQL refers to the aliases the
// query that runs it sets up (see Query): s the song, al its album,
// an_s, an_al and an_ar the owner's annotation of the song, its album and
// its first artist.
type field struct {
	kind kind
	// expr is the column or expression. For multi, the subquery over the
	// values, each named v, of the song s.
	expr string
	// presence allows isMissing and isPresent; missing is the condition
	// for having no value.
	missing string
	// sort is what to order by, where expr is not.
	sort string
	// order is a list's order, for sorting by this field to give the same:
	// the columns after the first only count where no other sort field
	// follows, or they would settle every tie before it.
	order []string
}

// The orders Navidrome's song lists have (persistence/mediafile_repository.go),
// by names folded and without their article. Unlike Navidrome's, they follow
// sort tags where a file has them, but for the album artist's, as the
// library's own lists do. A song not grouped yet has only its tags, whose
// accents SQL cannot fold.
var (
	artistName = "COALESCE((SELECT a.order_name FROM song_artist sa JOIN artist a ON a.id = sa.artist_id" +
		" WHERE sa.song_id = s.id ORDER BY sa.position LIMIT 1), " + withoutArticle("lower(s.artist)") + ")"
	albumArtistName = "COALESCE(al.order_album_artist, " + withoutArticle("lower(s.album_artist)") + ")"
	albumName       = "COALESCE(al.order_name, " + withoutArticle("lower(s.album)") + ")"

	titleOrder       = []string{titleName()}
	artistOrder      = []string{artistName, albumName, "s.release_date", "s.disc", "s.track"}
	albumArtistOrder = []string{albumArtistName, albumName, "s.release_date", "s.disc", "s.track"}
	albumOrder       = []string{albumName, "s.album_id", "s.disc", "s.track", artistName, "s.title COLLATE NOCASE"}
)

// articleOf is the article a lower-case name begins with and the space after
// it, and the condition that it has one.
func articleOf(name string) (article, has string) {
	article = "substr(" + name + ", 1, instr(" + name + ", ' '))"
	articles := make([]string, len(tags.IgnoredArticles))
	for i, a := range tags.IgnoredArticles {
		articles[i] = "'" + strings.ToLower(a) + " '"
	}
	return article, article + " IN (" + strings.Join(articles, ", ") + ")"
}

func withoutArticle(name string) string {
	_, has := articleOf(name)
	return "CASE WHEN " + has + " THEN substr(" + name + ", instr(" + name + ", ' ') + 1) ELSE " + name + " END"
}

// titleName is a title folded, its article kept: Navidrome leaves it out of
// artists' and albums' names only, order_title does so for titles as well.
func titleName() string {
	article, has := articleOf("lower(s.title)")
	return "(CASE WHEN s.sort_title = '' AND " + has + " THEN " + article + " ELSE '' END || s.order_title)"
}

// fields are Navidrome's names (model/criteria/fields.go) the library has
// something for. Lower case: Navidrome reads them case-insensitively.
var fields = map[string]field{
	"title":                {kind: text, expr: "s.title", order: titleOrder},
	"album":                {kind: text, expr: "COALESCE(al.name, s.album)", missing: "COALESCE(al.name, s.album) = ''", order: albumOrder},
	"comment":              {kind: text, expr: "s.comment", missing: "s.comment = ''"},
	"lyrics":               {kind: text, expr: "s.lyrics", missing: "s.lyrics = ''"},
	"sorttitle":            {kind: text, expr: "s.sort_title", missing: "s.sort_title = ''"},
	"sortalbum":            {kind: text, expr: "s.sort_album", missing: "s.sort_album = ''"},
	"sortartist":           sortName("s.artists"),
	"sortalbumartist":      sortName("s.album_artists"),
	"discsubtitle":         {kind: text, expr: "s.disc_subtitle", missing: "s.disc_subtitle = ''"},
	"filepath":             {kind: text, expr: "s.path"},
	"filetype":             {kind: text, expr: "s.suffix"},
	"explicitstatus":       {kind: text, expr: "s.explicit_status", missing: "s.explicit_status = ''"},
	"mbz_recording_id":     {kind: text, expr: "s.mbz_recording_id", missing: "s.mbz_recording_id = ''"},
	"mbz_album_id":         {kind: text, expr: "s.mbz_album_id", missing: "s.mbz_album_id = ''"},
	"mbz_release_group_id": {kind: text, expr: "s.mbz_release_group_id", missing: "s.mbz_release_group_id = ''"},
	"mbz_release_track_id": {kind: text, expr: "s.mbz_release_track_id", missing: "s.mbz_release_track_id = ''"},

	"tracknumber":  {kind: number, expr: "s.track"},
	"discnumber":   {kind: number, expr: "s.disc"},
	"year":         {kind: number, expr: "s.year"},
	"originalyear": {kind: number, expr: "s.original_year"},
	"releaseyear":  {kind: number, expr: "s.release_year"},
	// No tempo is stored as 0, which "has no value" means.
	"bpm":         {kind: number, expr: "s.bpm", missing: "s.bpm = 0"},
	"duration":    {kind: number, expr: "s.duration"},
	"bitrate":     {kind: number, expr: "s.bitrate"},
	"bitdepth":    {kind: number, expr: "s.bit_depth", missing: "s.bit_depth = 0"},
	"samplerate":  {kind: number, expr: "s.sample_rate"},
	"channels":    {kind: number, expr: "s.channels"},
	"size":        {kind: number, expr: "s.size"},
	"library_id":  {kind: number, expr: "s.library_id"},
	"rgtrackgain": {kind: number, expr: "s.rg_track_gain", missing: "s.rg_track_gain IS NULL"},
	"rgtrackpeak": {kind: number, expr: "s.rg_track_peak", missing: "s.rg_track_peak IS NULL"},
	"rgalbumgain": {kind: number, expr: "s.rg_album_gain", missing: "s.rg_album_gain IS NULL"},
	"rgalbumpeak": {kind: number, expr: "s.rg_album_peak", missing: "s.rg_album_peak IS NULL"},

	"albumduration":  {kind: number, expr: "al.duration"},
	"albumsongcount": {kind: number, expr: "al.song_count"},
	"albumsize":      {kind: number, expr: "al.size"},

	"date":         {kind: date, expr: "s.date"},
	"originaldate": {kind: date, expr: "s.original_date"},
	"releasedate":  {kind: date, expr: "s.release_date"},

	// Taken so that the rules run; no playlist holds a missing song.
	"missing":     {kind: boolean, expr: "(s.missing != 0)"},
	"compilation": {kind: boolean, expr: "(s.compilation != 0)"},
	"hascoverart": {kind: boolean, expr: "(COALESCE(al.cover_version, '') != '')"},

	"dateadded":    {kind: timestamp, expr: "(s.created_at * 1000)"},
	"datemodified": {kind: timestamp, expr: "(s.mtime * 1000)"},

	"albumdateadded": {kind: timestamp, expr: "(al.created_at * 1000)"},
	// When its newest file was changed; al.updated_at is when a scan last
	// wrote the album.
	"albumdatemodified": {kind: timestamp, expr: "(SELECT max(m.mtime) * 1000 FROM song m WHERE m.album_id = s.album_id AND s.album_id != '' AND m.missing = 0)"},

	// The owner's marks and plays. Ratings and counts read 0 where there
	// are none, as Navidrome's defaults; dates stay NULL.
	"loved":     {kind: boolean, expr: "(an_s.starred_at IS NOT NULL)"},
	"dateloved": {kind: timestamp, expr: "an_s.starred_at"},
	"rating":    {kind: number, expr: "COALESCE(an_s.rating, 0)"},
	"playcount": {kind: number, expr: "COALESCE(an_s.play_count, 0)"},
	// Every account's ratings, as the averageRating songs carry.
	"averagerating":   {kind: number, expr: "(SELECT COALESCE(round(avg(a.rating), 2), 0) FROM annotation a WHERE a.item_type = 'song' AND a.item_id = s.id AND a.rating > 0)"},
	"lastplayed":      {kind: timestamp, expr: "an_s.played_at"},
	"albumloved":      {kind: boolean, expr: "(an_al.starred_at IS NOT NULL)"},
	"albumdateloved":  {kind: timestamp, expr: "an_al.starred_at"},
	"albumrating":     {kind: number, expr: "COALESCE(an_al.rating, 0)"},
	"albumplaycount":  {kind: number, expr: "COALESCE(an_al.play_count, 0)"},
	"albumlastplayed": {kind: timestamp, expr: "an_al.played_at"},
	// Artists' plays are not counted (see store/plays.go), so only marks.
	"artistloved":     {kind: boolean, expr: "(an_ar.starred_at IS NOT NULL)"},
	"artistdateloved": {kind: timestamp, expr: "an_ar.starred_at"},
	"artistrating":    {kind: number, expr: "COALESCE(an_ar.rating, 0)"},

	"genre": {kind: multi, expr: "SELECT g.name AS v FROM song_genre sg JOIN genre g ON g.id = sg.genre_id WHERE sg.song_id = s.id",
		sort: "(SELECT g.name FROM song_genre sg JOIN genre g ON g.id = sg.genre_id WHERE sg.song_id = s.id ORDER BY sg.position LIMIT 1)"},
	"artist": {kind: multi, expr: "SELECT a.name AS v FROM song_artist sa JOIN artist a ON a.id = sa.artist_id WHERE sa.song_id = s.id",
		order: artistOrder},
	"albumartist": {kind: multi, expr: "SELECT a.name AS v FROM album_artist aa JOIN artist a ON a.id = aa.artist_id WHERE aa.album_id = s.album_id",
		order: albumArtistOrder},
	// Navidrome has these two and leaves them empty since it credits several
	// artists to a song; here they are the ids of all of them.
	"mbz_artist_id": {kind: multi, expr: "SELECT a.mbz_artist_id AS v FROM song_artist sa JOIN artist a ON a.id = sa.artist_id WHERE sa.song_id = s.id AND a.mbz_artist_id != ''",
		sort: "(SELECT a.mbz_artist_id FROM song_artist sa JOIN artist a ON a.id = sa.artist_id WHERE sa.song_id = s.id AND a.mbz_artist_id != '' ORDER BY sa.position LIMIT 1)"},
	"mbz_album_artist_id": {kind: multi, expr: "SELECT a.mbz_artist_id AS v FROM album_artist aa JOIN artist a ON a.id = aa.artist_id WHERE aa.album_id = s.album_id AND a.mbz_artist_id != ''",
		sort: "(SELECT a.mbz_artist_id FROM album_artist aa JOIN artist a ON a.id = aa.artist_id WHERE aa.album_id = s.album_id AND a.mbz_artist_id != '' ORDER BY aa.position LIMIT 1)"},
	"mood":        {kind: multi, expr: "SELECT value AS v FROM json_each(s.moods)", sort: "s.moods"},
	"releasetype": {kind: multi, expr: "SELECT value AS v FROM json_each(s.release_types)", sort: "s.release_types"},
	"recordlabel": {kind: multi, expr: "SELECT value AS v FROM json_each(s.labels)", sort: "s.labels"},
}

// sortName is the first credit's sort name in a song's list of credits.
func sortName(credits string) field {
	expr := "COALESCE(json_extract(" + credits + ", '$[0].sort'), '')"
	return field{kind: text, expr: expr, missing: expr + " = ''"}
}

// aliases are Navidrome's other names for a field.
var aliases = map[string]string{
	"albumtype":             "releasetype",
	"label":                 "recordlabel",
	"recordingdate":         "date",
	"replaygain_track_gain": "rgtrackgain",
	"replaygain_track_peak": "rgtrackpeak",
	"replaygain_album_gain": "rgalbumgain",
	"replaygain_album_peak": "rgalbumpeak",
}

func lookup(name string) (field, bool) {
	if a, ok := aliases[name]; ok {
		name = a
	}
	f, ok := fields[name]
	if ok && f.kind == multi && f.missing == "" {
		f.missing = "NOT EXISTS (" + f.expr + ")"
	}
	return f, ok
}
