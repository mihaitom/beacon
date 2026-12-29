package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// The import folder: what waits there, and taking it into a library
// (importing.Job). Administrators only.

// WithImport gives the API the import folder.
func (s *Server) WithImport(j *importing.Job) *Server {
	s.imports = j
	return s
}

// ImportMatch is the release an album likely is.
type ImportMatch struct {
	Release string `json:"release"` // its id
	Clear   bool   `json:"clear"`
	// Incomplete: sure as well, only songs of the album are missing.
	Incomplete bool              `json:"incomplete"`
	Doubts     []importing.Doubt `json:"doubts"`
}

// ImportAlbum is an album in the import folder.
type ImportAlbum struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Folder   string `json:"folder"`
	// Folders are its parts', more than one where it was joined of several.
	Folders []string `json:"folders"`
	// Akin are albums it may belong with.
	Akin     []ImportAkin `json:"akin"`
	Name     string       `json:"name"`
	Artist   string       `json:"artist"`
	Year     int          `json:"year"`
	Songs    int          `json:"songs"`
	Size     int64        `json:"size"`
	Duration float64      `json:"duration"`
	Formats  []string     `json:"formats"`
	State    string       `json:"state"`
	Done     int          `json:"done"`
	Total    int          `json:"total"`
	Error    string       `json:"error"`
	Detail   string       `json:"detail"`
	// There is how many of its songs each library has, by the library's id.
	There map[int64]int `json:"there"`
	// Better is how many of those are of better quality here.
	Better map[int64]int `json:"better"`
	// Into are the albums it would join, by the library's id, without those
	// where it joins none.
	Into       map[int64]ImportInto `json:"into"`
	Unreadable int                  `json:"unreadable"`
	// Untagged is how many name no title, artist or album.
	Untagged int          `json:"untagged"`
	Matching string       `json:"matching"`
	Match    *ImportMatch `json:"match"`
}

// ImportInto are the albums a library has that the songs would join, with
// their own tags and with the match's; without a name there is none.
type ImportInto struct {
	Own     ImportAlbumIn `json:"own"`
	Matched ImportAlbumIn `json:"matched"`
}

// ImportAlbumIn is an importing.AlbumIn.
type ImportAlbumIn struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ImportAkin is an album another may belong with.
type ImportAkin struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
	// Songs only of an album asked for on its own: what there is to compare.
	Songs []ImportAkinSong `json:"songs,omitempty"`
}

// ImportAkinSong is a song of an ImportAkin; Fields has its title and
// numbers.
type ImportAkinSong struct {
	ID     string              `json:"id"`
	Path   string              `json:"path"`
	Fields map[string][]string `json:"fields"`
}

// akinSongs are the songs of an album another may belong with, none where
// it left meanwhile.
func (s *Server) akinSongs(id string) []ImportAkinSong {
	a, err := s.imports.Album(id)
	if err != nil {
		return nil
	}
	var out []ImportAkinSong
	for _, song := range a.Songs() {
		o := ImportAkinSong{ID: song.ID, Path: song.Path, Fields: map[string][]string{}}
		for _, field := range []string{"title", "track", "disc"} {
			if v := song.Fields[field]; len(v) > 0 {
				o.Fields[field] = v
			}
		}
		out = append(out, o)
	}
	return out
}

// ImportTaken is an album taken in.
type ImportTaken struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Artist    string `json:"artist"`
	Library   string `json:"library"`
	LibraryID int64  `json:"libraryId"`
	Songs     int    `json:"songs"`
	Left      int    `json:"left"`
	Replaced  int    `json:"replaced"`
	AlbumID   string `json:"albumId"`
	At        int64  `json:"at"`
}

// ImportStatus is GET /import.
type ImportStatus struct {
	State   string `json:"state"`
	Removes bool   `json:"removes"`
	Kept    int    `json:"kept"`
	// Looking, Read of ToRead and Through of InLine are importing.Status's.
	Looking bool          `json:"looking"`
	Read    int           `json:"read"`
	ToRead  int           `json:"toRead"`
	Through int           `json:"through"`
	InLine  int           `json:"inLine"`
	Albums  []ImportAlbum `json:"albums"`
	Taken   []ImportTaken `json:"taken"`
}

// importInto is the library a request is about, the first where it names none
// there is: the albums are shown as they would go into it.
func (s *Server) importInto(r *http.Request) (int64, error) {
	libs, err := s.store.Libraries(r.Context())
	if err != nil || len(libs) == 0 {
		return 0, err
	}
	asked := r.URL.Query().Get("library")
	for _, l := range libs {
		if strconv.FormatInt(l.ID, 10) == asked {
			return l.ID, nil
		}
	}
	return libs[0].ID, nil
}

func (s *Server) importStatus(r *http.Request, _ *caller) (any, error) {
	out := ImportStatus{State: importing.Off, Albums: []ImportAlbum{}, Taken: []ImportTaken{}}
	if s.imports == nil {
		return out, nil
	}
	library, err := s.importInto(r)
	if err != nil {
		return nil, err
	}
	st := s.imports.Status()
	out.State, out.Removes, out.Kept = st.State, st.Removes, st.Kept
	out.Looking, out.Read, out.ToRead = st.Looking, st.Read, st.ToRead
	out.Through, out.InLine = st.Through, st.InLine
	present, err := s.imports.Present(r.Context(), st.Albums, false)
	if err != nil {
		return nil, err
	}
	into, err := s.imports.Into(r.Context(), st.Albums, present)
	if err != nil {
		return nil, err
	}
	for _, a := range st.Albums {
		out.Albums = append(out.Albums, importAlbumOf(a.In(library), present, into))
	}
	for _, t := range st.Taken {
		album, err := s.store.AlbumAt(r.Context(), t.LibraryID, t.Path)
		if err != nil {
			return nil, err
		}
		out.Taken = append(out.Taken, ImportTaken{ID: t.ID, Name: t.Name, Artist: t.Artist, Library: t.Library,
			LibraryID: t.LibraryID, Songs: t.Songs, Left: t.Left, Replaced: t.Replaced, AlbumID: album, At: t.At.Unix()})
	}
	return out, nil
}

func importAlbumOf(a importing.Album, present map[int64]map[string]importing.There, into map[int64]map[string]importing.Into) ImportAlbum {
	songs := a.Songs()
	out := ImportAlbum{ID: a.ID, Revision: a.Revision, Folder: a.Folder, Name: a.Name, Artist: a.Artist, Year: a.Year,
		Songs: len(songs), Formats: []string{}, State: a.State, Done: a.Done, Total: a.Total, Error: a.Error, Detail: a.Detail,
		Folders: append([]string{}, a.Folders...), Akin: []ImportAkin{},
		There: map[int64]int{}, Better: map[int64]int{}, Into: map[int64]ImportInto{}, Matching: a.Matching, Untagged: a.Untagged()}
	for _, o := range a.Akin {
		out.Akin = append(out.Akin, ImportAkin{ID: o.ID, Name: o.Name, Folder: o.Folder})
	}
	for _, song := range songs {
		out.Size += song.Size
		out.Duration += song.Duration
		if !slices.Contains(out.Formats, song.Format) {
			out.Formats = append(out.Formats, song.Format)
		}
		if song.Locked == tagging.LockedUnreadable {
			out.Unreadable++
		}
		for library, there := range present {
			if t, has := there[song.ID]; has {
				out.There[library]++
				if t.Quality > 0 && !t.OtherCut {
					out.Better[library]++
				}
			}
		}
	}
	for library, albums := range into {
		if i, joins := albums[a.ID]; joins {
			out.Into[library] = ImportInto{Own: ImportAlbumIn(i.Own), Matched: ImportAlbumIn(i.Matched)}
		}
	}
	if m := a.Match; m != nil {
		out.Match = &ImportMatch{Release: m.ReleaseID(), Clear: m.Clear, Incomplete: m.Incomplete,
			Doubts: append([]importing.Doubt{}, m.Doubts...)}
	}
	return out
}

// ImportFile is a song of the import folder, as the tag editor takes one.
type ImportFile struct {
	TagFile
	Format  string        `json:"format"`
	Bitrate int           `json:"bitrate"`
	There   []ImportThere `json:"there"`
}

// ImportThere is where a library has the song.
type ImportThere struct {
	Library  int64   `json:"library"`
	ID       string  `json:"id"` // "" until a scan has read it
	Path     string  `json:"path"`
	Format   string  `json:"format"`
	Bitrate  int     `json:"bitrate"`
	Duration float64 `json:"duration"`
	// Quality of the new file against it: better, same or worse.
	Quality string `json:"quality"`
	// OtherCut: the same recording, but longer or shorter.
	OtherCut bool `json:"otherCut"`
	Damaged  bool `json:"damaged"`
	// Unheard: whether it is damaged could not be found out.
	Unheard bool `json:"unheard"`
	// Checking: whether it is damaged, or the same song, is not known yet.
	Checking bool `json:"checking"`
}

var qualities = map[int]string{1: "better", 0: "same", -1: "worse"}

func (s *Server) importAlbum(r *http.Request, _ *caller) (any, error) {
	if s.imports == nil {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	library, err := s.importInto(r)
	if err != nil {
		return nil, err
	}
	a, err := s.imports.Album(r.PathValue("id"))
	if err != nil {
		return nil, importRefusal(err)
	}
	present, err := s.imports.Present(r.Context(), []importing.Album{a}, true)
	if err != nil {
		return nil, err
	}
	into, err := s.imports.Into(r.Context(), []importing.Album{a}, present)
	if err != nil {
		return nil, err
	}
	a = a.In(library)
	files := []ImportFile{}
	for _, song := range a.Songs() {
		f := ImportFile{Format: song.Format, Bitrate: song.Bitrate, There: []ImportThere{}, TagFile: TagFile{ID: song.ID, AlbumID: a.ID, Path: song.Path, Revision: song.Revision,
			Duration: song.Duration, Fields: song.Fields, HasCover: song.HasCover, Locked: song.Locked}}
		if f.Fields == nil {
			f.Fields = map[string][]string{}
		}
		for library, there := range present {
			if t, has := there[song.ID]; has {
				f.There = append(f.There, ImportThere{Library: library, ID: t.SongID, Unheard: t.Unheard, Path: t.Path, Format: t.Format, Bitrate: t.Bitrate,
					Duration: t.Duration, Quality: qualities[t.Quality], OtherCut: t.OtherCut, Damaged: t.Damaged, Checking: t.Checking})
			}
		}
		slices.SortFunc(f.There, func(a, b ImportThere) int { return int(a.Library - b.Library) })
		files = append(files, f)
	}
	var release json.RawMessage
	if a.Match != nil {
		release = a.Match.Release
	}
	album := importAlbumOf(a, present, into)
	for i := range album.Akin {
		album.Akin[i].Songs = s.akinSongs(album.Akin[i].ID)
	}
	return map[string]any{"album": album, "release": release, "files": files, "beside": a.Beside()}, nil
}

// maxImported is how many albums one request takes in.
const maxImported = 1000

// keyNoLibrary: the library chosen was removed meanwhile.
const keyNoLibrary = "no_library"

// ImportTakeRequest is POST /import/take.
type ImportTakeRequest struct {
	Albums []struct {
		ID       string   `json:"id"`
		Revision string   `json:"revision"`
		Library  int64    `json:"library"`
		Matched  bool     `json:"matched"`
		Files    []string `json:"files"`
		// Replace names the library's song one of Files takes the place of,
		// both by id.
		Replace map[string]string `json:"replace"`
		// Better: with no Files named, better songs replace the library's.
		Better  bool `json:"better"`
		Changes []struct {
			ID       string              `json:"id"`
			Revision string              `json:"revision"`
			Fields   map[string][]string `json:"fields"`
			Loose    []string            `json:"loose"`
		} `json:"changes"`
		Cover     string `json:"cover"`
		CoverMode string `json:"coverMode"`
	} `json:"albums"`
}

// ImportRefused is an album of a request that is not taken in.
type ImportRefused struct {
	ID     string `json:"id"`
	Error  string `json:"error"`
	Detail string `json:"detail"`
}

func (s *Server) importTake(r *http.Request, _ *caller) (any, error) {
	var req ImportTakeRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Albums) == 0 || len(req.Albums) > maxImported {
		return nil, badBody("no albums, or too many")
	}
	if s.imports == nil {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	queued, refused := 0, []ImportRefused{}
	for _, a := range req.Albums {
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == a.Library })
		if i < 0 {
			refused = append(refused, ImportRefused{ID: a.ID, Error: keyNoLibrary})
			continue
		}
		take := importing.Take{ID: a.ID, Revision: a.Revision, Library: libs[i], Matched: a.Matched, Songs: a.Files, Replace: a.Replace, Better: a.Better,
			Cover: a.Cover, CoverMissing: a.CoverMode == "missing"}
		for _, c := range a.Changes {
			take.Changes = append(take.Changes, tagging.Change{ID: c.ID, Revision: c.Revision, Fields: c.Fields, Loose: c.Loose})
		}
		if err := s.imports.Take(r.Context(), take); err != nil {
			key := importing.ErrorKey(err)
			if key == tagging.KeyFailed {
				s.log.Error("an album cannot be taken in", "err", err)
			}
			refused = append(refused, ImportRefused{a.ID, key, importing.ErrorDetail(err)})
			continue
		}
		queued++
	}
	return map[string]any{"queued": queued, "refused": refused}, nil
}

// importStop is POST /import/stop: what waits in line stays.
func (s *Server) importStop(*http.Request, *caller) (any, error) {
	if s.imports != nil {
		s.imports.Stop()
	}
	return map[string]any{}, nil
}

// importedAlbums are the albums a request names.
func (s *Server) importedAlbums(r *http.Request) ([]string, error) {
	var req struct {
		Albums []string `json:"albums"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Albums) == 0 || len(req.Albums) > maxJoined {
		return nil, badBody("no albums, or too many")
	}
	if s.imports == nil {
		return nil, importRefusal(importing.ErrGone)
	}
	return req.Albums, nil
}

// importJoin is POST /import/join: albums made one by hand.
func (s *Server) importJoin(r *http.Request, _ *caller) (any, error) {
	albums, err := s.importedAlbums(r)
	if err != nil {
		return nil, err
	}
	id, err := s.imports.Join(r.Context(), albums)
	if err != nil {
		return nil, importRefusal(err)
	}
	return map[string]string{"id": id}, nil
}

// importApart is POST /import/apart: albums that are not one, whatever they
// look like.
func (s *Server) importApart(r *http.Request, _ *caller) (any, error) {
	albums, err := s.importedAlbums(r)
	if err != nil {
		return nil, err
	}
	if err := s.imports.Apart(r.Context(), albums); err != nil {
		return nil, importRefusal(err)
	}
	return map[string]any{}, nil
}

// maxJoined is how many albums can be made one.
const maxJoined = 100

// importSplit is POST /import/split: a joined album taken apart.
func (s *Server) importSplit(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Album string `json:"album"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.imports == nil {
		return nil, importRefusal(importing.ErrGone)
	}
	if err := s.imports.Split(r.Context(), req.Album); err != nil {
		return nil, importRefusal(err)
	}
	return map[string]any{}, nil
}

func importRefusal(err error) error {
	switch {
	case errors.Is(err, importing.ErrGone):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	case errors.Is(err, importing.ErrBusy), errors.Is(err, importing.ErrNothing), errors.Is(err, importing.ErrOverlap):
		return &Error{Status: http.StatusConflict, Key: importing.ErrorKey(err)}
	}
	return err
}
