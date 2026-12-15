package store

import "context"

// Songs downloaded from a linked server into a library as files
// (docs/plans/own-library.md, "Downloading from other servers"). The
// downloads themselves are held in memory (internal/takein); the store
// only says what a library has already.

// TakeInSong is a song as the linked server describes it, for matching and
// naming before its file is read. Ref is its id there.
type TakeInSong struct {
	MoveInSong
	AlbumArtist string `json:"albumArtist"`
	Year        int    `json:"year"`
	Suffix      string `json:"suffix"`
	Size        int64  `json:"size"`
	CoverArt    string `json:"coverArt"`
}

// TakeInIndex says which songs a library has already: its present songs (a
// missing one is no copy), and the files downloaded that no scan has read
// yet, added by whoever put them there. Matched as moving in matches
// (moveInMatcher).
type TakeInIndex struct {
	m *moveInMatcher
	// The songs downloaded that no scan has read yet, by server and id there.
	refs map[string]string
}

func takeInRef(server, ref string) string { return server + "\x00" + ref }

// TakeInIndex builds the index of a library's present songs.
func (s *Store) TakeInIndex(ctx context.Context, libraryID int64) (*TakeInIndex, error) {
	x := &TakeInIndex{m: newMoveInMatcher(), refs: map[string]string{}}
	if err := s.loadMoveInSongs(ctx, x.m, Libraries{libraryID}, true); err != nil {
		return nil, err
	}
	return x, nil
}

// HasSongs says whether a library has ever had a song it still knows,
// missing and deleted ones included.
func (s *Store) HasSongs(ctx context.Context, libraryID int64) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM song WHERE library_id = ?)`, libraryID).Scan(&has)
	return has, err
}

// Match is the path of the song the library has for this one, "" for none.
// server is where it comes from, "" for a song described by its file.
func (x *TakeInIndex) Match(server string, song MoveInSong) string {
	if server != "" {
		if p, ok := x.refs[takeInRef(server, song.Ref)]; ok {
			return p
		}
	}
	if id := x.m.song(song); id != "" {
		return x.m.songs[x.m.byID[id]].path
	}
	return ""
}

// Add notes a file put in place at path: song by its own tags, from ref on
// server.
func (x *TakeInIndex) Add(server, ref string, song MoveInSong, path string) {
	x.refs[takeInRef(server, ref)] = path
	x.m.addSong(moveInCandidate{id: "take-in:" + path, path: path, album: song.Album, disc: song.Disc,
		track: song.Track, duration: song.Duration}, song.Title, song.Artist, song.Recording, song.ISRC)
}
