package subsonic

import (
	"cmp"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/onlinelyrics"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// WithLyrics lets other apps have the lyrics Beacon finds online.
func (s *Server) WithLyrics(c *onlinelyrics.Client) *Server {
	s.lyrics = c
	return s
}

func (s *Server) getLyricsBySongID(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	song, err := s.store.Song(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	lyrics, err := s.fileLyrics(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	if lyrics, err = s.asInBeacon(ctx, r, song, lyrics); err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.LyricsList = &LyricsList{}
	// The song's own artist and title where the lyrics name none, as
	// Navidrome.
	for _, l := range lyrics {
		sl := StructuredLyrics{Lang: l.Lang, Synced: l.Synced, Offset: l.Offset,
			DisplayArtist: cmp.Or(l.DisplayArtist, song.Artist), DisplayTitle: cmp.Or(l.DisplayTitle, song.Title), Line: []Line{}}
		for _, line := range l.Lines {
			sl.Line = append(sl.Line, Line{Start: line.Start, Value: line.Value})
		}
		resp.LyricsList.StructuredLyrics = append(resp.LyricsList.StructuredLyrics, sl)
	}
	return resp, nil
}

// isBeacon tells Beacon itself from another app. It asks for the lyrics of
// the file and looks for others by its own means: handed some from online, it
// would take them for the file's.
func isBeacon(r *request) bool {
	if r.login != nil && (r.login.Kind == store.KindSignIn || r.login.ForBeacon) {
		return true
	}
	return strings.HasPrefix(strings.ToLower(r.str("c")), "beacon")
}

// asInBeacon is what another app gets for a song with these lyrics in its
// file: what the account sees in Beacon. The timing correction goes into the
// lines, as many apps ignore the offset beside them. An error where there may
// be lyrics that could not be asked for, or an app would keep that there are
// none.
func (s *Server) asInBeacon(ctx context.Context, r *request, song *store.Song, file []tags.Lyrics) ([]tags.Lyrics, error) {
	if s.lyrics == nil || r.user == nil || isBeacon(r) {
		return file, nil
	}
	found, err := s.lyrics.Lyrics(ctx, r.user.Username, song, len(file) > 0)
	if err != nil {
		s.log.Debug("lyrics not asked of connect", "song", song.Title, "err", err)
		if len(file) == 0 {
			return nil, fail(ErrGeneric, "lyrics cannot be looked up right now")
		}
		return file, nil
	}
	if found.Hidden {
		return nil, nil
	}
	lyrics := file
	if found.Lyrics != nil {
		lyrics = []tags.Lyrics{*found.Lyrics}
	}
	for n, l := range lyrics {
		if found.Later != 0 {
			// Made in Beacon, which does not read the file's [offset:]: it has
			// what that says in it.
			lyrics[n].Offset = 0
		}
		for i, line := range l.Lines {
			if line.Start != nil {
				start := max(0, *line.Start+found.Later)
				l.Lines[i].Start = &start
			}
		}
	}
	return lyrics, nil
}

// fileLyrics reads a song's lyrics in Navidrome's default order: a .lrc
// next to the file, a .txt, then the tag.
func (s *Server) fileLyrics(ctx context.Context, id string, libs store.Libraries) ([]tags.Lyrics, error) {
	tag, libPath, rel, err := s.store.SongLyrics(ctx, id, libs)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(rel, path.Ext(rel))
	for _, ext := range []string{".lrc", ".txt"} {
		if data, err := readInside(libPath, base+ext); err == nil {
			if l, ok := tags.ParseLyrics(tags.DecodeLyrics(data)); ok {
				return []tags.Lyrics{l}, nil
			}
		}
	}
	if l, ok := tags.ParseLyrics(tag); ok {
		return []tags.Lyrics{l}, nil
	}
	return nil, nil
}

// readInside reads a file of the library, but not one a link leads out of
// it: such a link would hand any file on the server to whoever may listen.
func readInside(libPath, rel string) ([]byte, error) {
	file, err := filepath.EvalSymlinks(ondisk.Path(libPath, rel))
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(libPath)
	if err != nil {
		return nil, err
	}
	if in, err := filepath.Rel(root, file); err != nil || !filepath.IsLocal(in) {
		return nil, os.ErrPermission
	}
	return os.ReadFile(file)
}

// getLyrics is the older call, by artist and title: it answers from the
// first song that fits and has lyrics, in its file before online.
func (s *Server) getLyrics(ctx context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	resp.Lyrics = &Lyrics{}
	artist, title := r.str("artist"), r.str("title")
	if title == "" {
		return resp, nil
	}
	_, _, songs, err := s.store.SearchAll(ctx, store.Search{Query: title, SongCount: 20}, r.libs)
	if err != nil {
		return nil, err
	}
	songs = slices.DeleteFunc(songs, func(song *store.Song) bool {
		return !strings.EqualFold(song.Title, title) || (artist != "" && !strings.EqualFold(song.Artist, artist))
	})
	if len(songs) == 0 {
		return resp, nil
	}
	song, lyrics := songs[0], []tags.Lyrics(nil)
	for _, candidate := range songs {
		if lyrics, err = s.fileLyrics(ctx, candidate.ID, r.libs); err == nil && len(lyrics) > 0 {
			song = candidate
			break
		}
	}
	if lyrics, err = s.asInBeacon(ctx, r, song, lyrics); err != nil {
		return nil, err
	}
	if len(lyrics) == 0 {
		return resp, nil
	}
	var lines []string
	for _, l := range lyrics[0].Lines {
		lines = append(lines, l.Value)
	}
	resp.Lyrics = &Lyrics{Artist: song.Artist, Title: song.Title, Value: strings.Join(lines, "\n")}
	return resp, nil
}
