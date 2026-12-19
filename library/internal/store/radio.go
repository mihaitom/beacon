package store

import (
	"context"
	"time"
)

// RadioStation is an internet radio station, shared by every account.
type RadioStation struct {
	ID, Name, StreamURL, HomepageURL string
}

// RadioStations are every station, by name.
func (s *Store) RadioStations(ctx context.Context) ([]RadioStation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, stream_url, homepage_url FROM radio_station
		ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RadioStation
	for rows.Next() {
		var r RadioStation
		if err := rows.Scan(&r.ID, &r.Name, &r.StreamURL, &r.HomepageURL); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateRadioStation adds a station.
func (s *Store) CreateRadioStation(ctx context.Context, r RadioStation) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO radio_station (id, name, stream_url, homepage_url, created_at)
		VALUES (?, ?, ?, ?, ?)`, id, r.Name, r.StreamURL, r.HomepageURL, time.Now().Unix())
	return id, err
}

// UpdateRadioStation changes a station.
func (s *Store) UpdateRadioStation(ctx context.Context, r RadioStation) error {
	res, err := s.db.ExecContext(ctx, `UPDATE radio_station SET name = ?, stream_url = ?, homepage_url = ? WHERE id = ?`,
		r.Name, r.StreamURL, r.HomepageURL, r.ID)
	return affected(res, err)
}

// DeleteRadioStation removes a station.
func (s *Store) DeleteRadioStation(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM radio_station WHERE id = ?`, id)
	return affected(res, err)
}

func affected(res interface{ RowsAffected() (int64, error) }, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
