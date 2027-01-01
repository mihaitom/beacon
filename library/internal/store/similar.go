package store

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// SettingExternalInfo switches asking Deezer and ListenBrainz: "off" or
// anything else, on by default.
const SettingExternalInfo = "external_info"

// Setting is a setting's value, def when it was never set.
func (s *Store) Setting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return v, err
}

// SetSetting changes a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO setting (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ExternalInfoOn says whether the library may ask Deezer and ListenBrainz.
// A database that cannot say is taken as off: nothing leaves the server
// on a guess.
func (s *Store) ExternalInfoOn(ctx context.Context) bool {
	v, err := s.Setting(ctx, SettingExternalInfo, "on")
	return err == nil && v != "off"
}

// SimilarArtist is an artist another service named as similar.
type SimilarArtist struct {
	Name string `json:"name"`
	MBID string `json:"mbid,omitempty"`
}

// ArtistInfo is what the services said about an artist.
type ArtistInfo struct {
	ArtistID  string
	DeezerID  int64
	ImageURL  string
	Similar   []SimilarArtist
	FetchedAt int64 // Unix seconds
}

// ArtistInfo is an artist's looked-up info: ErrNotFound when never asked.
func (s *Store) ArtistInfo(ctx context.Context, artistID string) (*ArtistInfo, error) {
	info := ArtistInfo{ArtistID: artistID}
	var similar string
	err := s.db.QueryRowContext(ctx, `SELECT deezer_id, image_url, similar, fetched_at FROM artist_info
		WHERE artist_id = ?`, artistID).Scan(&info.DeezerID, &info.ImageURL, &similar, &info.FetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(similar), &info.Similar); err != nil {
		info.Similar = nil
	}
	return &info, nil
}

// SaveArtistInfo keeps what was looked up. An artist gone meanwhile is
// no error: there is nothing to keep it for.
func (s *Store) SaveArtistInfo(ctx context.Context, info ArtistInfo) error {
	similar, err := json.Marshal(info.Similar)
	if err != nil {
		return err
	}
	if info.Similar == nil {
		similar = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO artist_info (artist_id, deezer_id, image_url, similar, fetched_at)
		SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM artist WHERE id = ?)
		ON CONFLICT (artist_id) DO UPDATE SET deezer_id = excluded.deezer_id, image_url = excluded.image_url,
		similar = excluded.similar, fetched_at = excluded.fetched_at`,
		info.ArtistID, info.DeezerID, info.ImageURL, string(similar), info.FetchedAt, info.ArtistID)
	return err
}

// ArtistsToLookUp are artists with songs whose info is missing or was
// fetched before staleBefore, never asked first. Various Artists is no
// one to ask about.
func (s *Store) ArtistsToLookUp(ctx context.Context, staleBefore time.Time, limit int) ([]*Artist, error) {
	return s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id, 0, ''
		FROM artist ar LEFT JOIN artist_info i ON i.artist_id = ar.id
		WHERE (i.artist_id IS NULL OR i.fetched_at < ?) AND ar.name != ? AND `+artistPresent+`
		ORDER BY i.fetched_at IS NOT NULL, i.fetched_at, ar.id LIMIT ?`,
		staleBefore.Unix(), tags.VariousArtists, limit)
}

// artistPresent: the artist ar has a present song or album.
const artistPresent = `(EXISTS (SELECT 1 FROM song_artist sa JOIN song s ON s.id = sa.song_id
			WHERE sa.artist_id = ar.id AND s.missing = 0)
		OR EXISTS (SELECT 1 FROM album_artist aa JOIN album al ON al.id = aa.album_id
			WHERE aa.artist_id = ar.id AND al.missing = 0))`

// SharesName says whether another artist with songs has the artist's name.
func (s *Store) SharesName(ctx context.Context, artistID string) (bool, error) {
	var shared bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM artist own JOIN artist ar
		ON lower(ar.name) = lower(own.name) AND ar.id != own.id WHERE own.id = ? AND `+artistPresent+`)`,
		artistID).Scan(&shared)
	return shared, err
}

// ArtistTitles are the names of an artist's songs and of its own albums.
func (s *Store) ArtistTitles(ctx context.Context, artistID string) ([]string, error) {
	return s.strings(ctx, `SELECT s.title FROM song_artist sa JOIN song s ON s.id = sa.song_id
			WHERE sa.artist_id = ? AND s.missing = 0
		UNION SELECT al.name FROM album_artist aa JOIN album al ON al.id = aa.album_id
			WHERE aa.artist_id = ? AND al.missing = 0`, artistID, artistID)
}

// ArtistsWithoutPicture are the artists to ask Fanart.tv about: those
// Deezer has no picture of and whose time has come (SaveFanart,
// PostponeFanart), never asked first. An artist Deezer has not answered
// about counts after an hour, so a Deezer that is gone does not leave new
// artists waiting. onlyWithID leaves out those MusicBrainz has to be asked
// about first.
func (s *Store) ArtistsWithoutPicture(ctx context.Context, now time.Time, onlyWithID bool, limit int) ([]*Artist, error) {
	return s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id, 0, ''
		FROM artist ar LEFT JOIN artist_info i ON i.artist_id = ar.id
		LEFT JOIN artist_fanart f ON f.artist_id = ar.id
		WHERE COALESCE(i.image_url, '') = '' AND (i.artist_id IS NOT NULL OR ar.created_at < ?)
		AND (f.artist_id IS NULL OR f.ask_at <= ?) AND (ar.mbz_artist_id != '' OR NOT ?)
		AND ar.name != ? AND `+artistPresent+`
		ORDER BY f.artist_id IS NOT NULL, f.ask_at, ar.id LIMIT ?`,
		now.Add(-time.Hour).Unix(), now.Unix(), onlyWithID, tags.VariousArtists, limit)
}

// PictureCredit names who made a picture, for those whose licence asks for
// it: the ones from Wikimedia Commons.
type PictureCredit struct {
	Author     string `json:"author,omitempty" xml:"author,attr,omitempty"`
	License    string `json:"license,omitempty" xml:"license,attr,omitempty"`
	LicenseURL string `json:"licenseUrl,omitempty" xml:"licenseUrl,attr,omitempty"`
	// Page is the picture's own, with everything about it.
	Page string `json:"page,omitempty" xml:"page,attr,omitempty"`
}

// SaveFanart keeps the address of an artist's picture at Fanart.tv or
// Wikimedia Commons, "" for none, and its credit if it needs one. It is asked
// about again at askAt. An artist gone meanwhile is no error.
func (s *Store) SaveFanart(ctx context.Context, artistID, imageURL string, credit *PictureCredit, at, askAt time.Time) error {
	var kept []byte
	if credit != nil {
		var err error
		if kept, err = json.Marshal(credit); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO artist_fanart (artist_id, image_url, credit, fetched_at, ask_at)
		SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM artist WHERE id = ?)
		ON CONFLICT (artist_id) DO UPDATE SET image_url = excluded.image_url, credit = excluded.credit,
		fetched_at = excluded.fetched_at, ask_at = excluded.ask_at`,
		artistID, imageURL, string(kept), at.Unix(), askAt.Unix(), artistID)
	return err
}

// PostponeFanart asks about an artist again at askAt, after a question nobody
// answered: what is known of its picture stays.
func (s *Store) PostponeFanart(ctx context.Context, artistID string, askAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO artist_fanart (artist_id, fetched_at, ask_at)
		SELECT ?, 0, ? WHERE EXISTS (SELECT 1 FROM artist WHERE id = ?)
		ON CONFLICT (artist_id) DO UPDATE SET ask_at = excluded.ask_at`, artistID, askAt.Unix(), artistID)
	return err
}

// ArtistPictureCredit is the credit of the picture at imageURL, nil for one
// that needs none.
func (s *Store) ArtistPictureCredit(ctx context.Context, artistID, imageURL string) (*PictureCredit, error) {
	var kept string
	err := s.db.QueryRowContext(ctx, `SELECT credit FROM artist_fanart WHERE artist_id = ? AND image_url = ?`,
		artistID, imageURL).Scan(&kept)
	if errors.Is(err, sql.ErrNoRows) || err == nil && kept == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var credit PictureCredit
	if err := json.Unmarshal([]byte(kept), &credit); err != nil {
		return nil, err
	}
	return &credit, nil
}

// DeezerPictures are the addresses of the pictures Deezer has of artists
// with songs.
func (s *Store) DeezerPictures(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.image_url FROM artist_info i JOIN artist ar ON ar.id = i.artist_id
		WHERE i.image_url != '' AND `+artistPresent+` ORDER BY i.artist_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		out = append(out, url)
	}
	return out, rows.Err()
}

// artistPictureID is the cover id of an artist's looked-up picture. The
// address is in it, so a new picture is a new id and a cached one never
// goes stale.
func artistPictureID(artistID, imageURL string) string {
	sum := sha1.Sum([]byte(imageURL))
	return "ar-" + artistID + "_" + hex.EncodeToString(sum[:4])
}

// withPictures gives artists with a looked-up picture that picture as
// their cover, while asking the services is on. The artists must be ones
// the user may see: it does not check (ArtistPicture does, on fetching).
func (s *Store) withPictures(ctx context.Context, artists []*Artist) error {
	if len(artists) == 0 || !s.ExternalInfoOn(ctx) {
		return nil
	}
	ids := make([]any, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	pictures := map[string]string{}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		// Fanart.tv's first, so Deezer's takes its place where there is one.
		in := placeholders(end - start)
		rows, err := s.db.QueryContext(ctx, `SELECT artist_id, image_url, 0 AS best FROM artist_fanart
			WHERE image_url != '' AND artist_id IN (`+in+`)
			UNION ALL SELECT artist_id, image_url, 1 FROM artist_info
			WHERE image_url != '' AND artist_id IN (`+in+`) ORDER BY best`,
			slices.Concat(ids[start:end], ids[start:end])...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, url string
			var best int
			if err := rows.Scan(&id, &url, &best); err != nil {
				rows.Close()
				return err
			}
			pictures[id] = url
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, a := range artists {
		if url, ok := pictures[a.ID]; ok {
			a.CoverArt = artistPictureID(a.ID, url)
		}
	}
	return nil
}

// ArtistPicture is the address of an artist's looked-up picture, Deezer's
// before Fanart.tv's, ""
// without one or while asking the services is off. ErrNotFound when the
// user may not see the artist, by the rule Artist goes by: an album
// artist of a present album, or credited on a present song.
func (s *Store) ArtistPicture(ctx context.Context, artistID string, libs Libraries) (string, error) {
	in, args := libs.clause("s.library_id")
	inAl, argsAl := libs.clause("al.library_id")
	var url sql.NullString
	q := `SELECT COALESCE((SELECT image_url FROM artist_info WHERE artist_id = ? AND image_url != ''),
			(SELECT image_url FROM artist_fanart WHERE artist_id = ?))
		WHERE EXISTS (SELECT 1 FROM song_artist sa JOIN song s ON s.id = sa.song_id
			WHERE sa.artist_id = ? AND s.missing = 0 AND ` + in + `)
		OR EXISTS (SELECT 1 FROM album_artist aa JOIN album al ON al.id = aa.album_id
			WHERE aa.artist_id = ? AND al.missing = 0 AND ` + inAl + `)`
	params := append([]any{artistID, artistID, artistID}, args...)
	params = append(append(params, artistID), argsAl...)
	err := s.db.QueryRowContext(ctx, q, params...).Scan(&url)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || !s.ExternalInfoOn(ctx) {
		return "", err
	}
	return url.String, nil
}

// ArtistKey is what an artist is recognised by when another service
// names it.
type ArtistKey struct {
	ID, Name, MBID string
}

// ArtistKeys are every artist's, for matching names.
func (s *Store) ArtistKeys(ctx context.Context) ([]ArtistKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, mbz_artist_id FROM artist`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArtistKey
	for rows.Next() {
		var k ArtistKey
		if err := rows.Scan(&k.ID, &k.Name, &k.MBID); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// SongsByRecordings are the songs the user may see with one of these
// MusicBrainz recording ids.
func (s *Store) SongsByRecordings(ctx context.Context, mbids []string, libs Libraries) ([]*Song, error) {
	if len(mbids) == 0 {
		return nil, nil
	}
	in, args := libs.clause("s.library_id")
	for _, id := range mbids {
		args = append(args, id)
	}
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.mbz_recording_id IN (`+placeholders(len(mbids))+`)`, args...)
}

// SongsByArtists are the songs the user may see credited to one of these
// artists.
func (s *Store) SongsByArtists(ctx context.Context, artistIDs []string, libs Libraries) ([]*Song, error) {
	if len(artistIDs) == 0 {
		return nil, nil
	}
	in, args := libs.clause("s.library_id")
	for _, id := range artistIDs {
		args = append(args, id)
	}
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.id IN (SELECT song_id FROM song_artist
		WHERE artist_id IN (`+placeholders(len(artistIDs))+`)) ORDER BY s.id`, args...)
}

// SongsSharingGenre are up to n random songs that share a genre with the
// song, without it.
func (s *Store) SongsSharingGenre(ctx context.Context, songID string, n int, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.id != ? AND s.id IN (SELECT sg.song_id FROM song_genre sg
		WHERE sg.genre_id IN (SELECT genre_id FROM song_genre WHERE song_id = ?)) ORDER BY random() LIMIT ?`,
		append(args, songID, songID, n)...)
}

// SampleSongs are up to n random songs of an album ("album") or credited
// to an artist ("artist").
func (s *Store) SampleSongs(ctx context.Context, kind, id string, n int, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	where := `s.album_id = ?`
	if kind == "artist" {
		where = `s.id IN (SELECT song_id FROM song_artist WHERE artist_id = ?)`
	}
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND `+where+` ORDER BY random() LIMIT ?`, append(args, id, n)...)
}

// FavouriteSongsOf are an artist's songs the user played, starred or
// rated five, most played first: the library's own top songs.
func (s *Store) FavouriteSongsOf(ctx context.Context, artistID, userID string, n int, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.id IN (SELECT song_id FROM song_artist WHERE artist_id = ?)
		AND EXISTS (SELECT 1 FROM annotation a WHERE a.user_id = ? AND a.item_type = 'song' AND a.item_id = s.id
			AND (a.play_count > 0 OR a.starred_at IS NOT NULL OR a.rating = 5))
		ORDER BY (SELECT a.play_count FROM annotation a WHERE a.user_id = ? AND a.item_type = 'song'
			AND a.item_id = s.id) DESC, s.id LIMIT ?`, append(args, artistID, userID, userID, n)...)
}
