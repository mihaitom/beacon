package store

import (
	"context"
	"time"
)

// sharedName: the artist ar is not the only one of that name. A list made
// once, as looking for a namesake per artist walks all of them each time.
const sharedName = `lower(ar.name) IN (SELECT lower(name) FROM artist GROUP BY lower(name) HAVING count(*) > 1)`

// ArtistsWithoutNote are the artists who share their name and are to be asked
// about, never asked first.
func (s *Store) ArtistsWithoutNote(ctx context.Context, now time.Time, limit int) ([]*Artist, error) {
	return s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id, 0, ''
		FROM artist ar LEFT JOIN artist_note n ON n.artist_id = ar.id
		WHERE ar.mbz_artist_id != '' AND (n.artist_id IS NULL OR n.ask_at <= ?) AND `+sharedName+` AND `+artistPresent+`
		ORDER BY n.artist_id IS NOT NULL, n.ask_at, ar.id LIMIT ?`, now.Unix(), limit)
}

// SaveArtistNote keeps the words on an artist, "" for none, until askAt. An
// artist gone meanwhile is no error.
func (s *Store) SaveArtistNote(ctx context.Context, artistID, note string, askAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO artist_note (artist_id, note, ask_at)
		SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM artist WHERE id = ?)
		ON CONFLICT (artist_id) DO UPDATE SET note = excluded.note, ask_at = excluded.ask_at`,
		artistID, note, askAt.Unix(), artistID)
	return err
}

// withNotes gives the artists who share their name the words that tell them
// apart. One whose namesake is gone needs none.
func (s *Store) withNotes(ctx context.Context, artists []*Artist) error {
	if len(artists) == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ar.id, n.note FROM artist_note n JOIN artist ar ON ar.id = n.artist_id
		WHERE n.note != '' AND `+sharedName)
	if err != nil {
		return err
	}
	defer rows.Close()
	notes := map[string]string{}
	for rows.Next() {
		var id, note string
		if err := rows.Scan(&id, &note); err != nil {
			return err
		}
		notes[id] = note
	}
	for _, a := range artists {
		a.Note = notes[a.ID]
	}
	return rows.Err()
}
