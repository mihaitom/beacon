package store

import "context"

// SettingLibrariesApart keeps the same song in two libraries apart: "off" or
// anything else, on by default. A copy in a second library is often there on
// purpose, as libraries are how songs are given to some accounts only.
const SettingLibrariesApart = "libraries_apart"

// LibrariesApart says whether no copy may be sorted out, or suggested, for one
// in another library. A database that cannot say is taken as on: nothing is
// deleted on a guess.
func (s *Store) LibrariesApart(ctx context.Context) bool {
	v, err := s.Setting(ctx, SettingLibrariesApart, "on")
	return err != nil || v != "off"
}

// LibrariesOf are the libraries songs are in, by the songs' ids, without the
// ids nobody knows.
func (s *Store) LibrariesOf(ctx context.Context, songs []string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, library_id FROM song WHERE id IN (SELECT value FROM json_each(?))`, jsonList(songs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var library int64
		if err := rows.Scan(&id, &library); err != nil {
			return nil, err
		}
		out[id] = library
	}
	return out, rows.Err()
}
