package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ImportAnswer is what MusicBrainz said about an album of the import folder,
// or about parts asked for together.
type ImportAnswer struct {
	Key   string
	Parts []string
	Match []byte // packed, nil for not found
	Asked time.Time
}

// ImportAnswers are all of them, without those not found before none and any
// from before old: they are forgotten, to be asked for again.
func (s *Store) ImportAnswers(ctx context.Context, none, old time.Time) ([]ImportAnswer, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM import_answer WHERE asked_at < ? OR (match IS NULL AND asked_at < ?)`,
		old.Unix(), none.Unix()); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, parts, match, asked_at FROM import_answer`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportAnswer
	for rows.Next() {
		var a ImportAnswer
		var parts string
		var asked int64
		if err := rows.Scan(&a.Key, &parts, &a.Match, &asked); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(parts), &a.Parts); err != nil {
			return nil, err
		}
		a.Asked = time.Unix(asked, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveImportAnswer notes one, in place of an earlier one.
func (s *Store) SaveImportAnswer(ctx context.Context, a ImportAnswer) error {
	parts, err := json.Marshal(a.Parts)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO import_answer (key, parts, match, asked_at) VALUES (?, ?, ?, ?)`,
		a.Key, string(parts), a.Match, a.Asked.Unix())
	return err
}

// ForgetImportAnswers drops those with these keys.
func (s *Store) ForgetImportAnswers(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM import_answer WHERE key IN (SELECT value FROM json_each(?))`, jsonList(keys))
	return err
}

// Pack is v as gzipped JSON: the values of a match are much alike from song
// to song.
func Pack(v any) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	_, err = w.Write(plain)
	err = errors.Join(err, w.Close()) // which writes the rest
	return packed.Bytes(), err
}

// Unpack reads what Pack wrote.
func Unpack(packed []byte, v any) error {
	r, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return err
	}
	return json.NewDecoder(r).Decode(v)
}
