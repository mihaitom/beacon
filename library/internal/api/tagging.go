package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// The keys of a refused tag change, besides tagging's own.
const (
	KeyConfirm   = "confirm"
	KeyUndone    = "undone"
	KeyCancelled = "cancelled"
	// KeyCallLost: what became of a call asked for again is not known.
	KeyCallLost = "call_lost"
	// KeyListChanged: there are other songs than the ones agreed to.
	KeyListChanged = "list_changed"
	KeyNothingLeft = "nothing_left"
	KeyCover       = "cover"
	KeyNoCover     = "cover_gone"

	tagSongsMax    = 2000
	tagChangesPage = 100
)

// WithTagging gives the API editing tags.
func (s *Server) WithTagging(j *tagging.Job) *Server {
	s.tagging = j
	return s
}

// TagFile is a file in the answer of POST /tagging/read.
type TagFile struct {
	ID        string              `json:"id"`
	AlbumID   string              `json:"albumId"`
	Path      string              `json:"path"`
	Library   string              `json:"library"`
	LibraryID int64               `json:"libraryId"`
	Revision  string              `json:"revision"`
	Duration  float64             `json:"duration"`
	Fields    map[string][]string `json:"fields"`
	HasCover  bool                `json:"hasCover"`
	Locked    string              `json:"locked"`
	// What was heard in it before, absent for nothing.
	Sound *store.Sound `json:"sound,omitempty"`
}

func (s *Server) tagsRead(r *http.Request, _ *caller) (any, error) {
	var req DeleteRequest // songs and albums, as for deleting
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	songs, err := s.store.TagSongs(r.Context(), req.Songs, req.Albums)
	if err != nil {
		return nil, err
	}
	if len(songs) == 0 {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	if len(songs) > tagSongsMax {
		return nil, badBody("too many songs")
	}
	files, err := s.tagging.Read(r.Context(), req.Songs, req.Albums)
	if err != nil {
		return nil, err
	}
	out := make([]TagFile, len(files))
	for i, f := range files {
		out[i] = TagFile{ID: f.ID, AlbumID: f.AlbumID, Path: f.Path, Library: f.LibraryName, LibraryID: f.LibraryID,
			Revision: f.Revision, Duration: f.Duration, Fields: f.Fields, HasCover: f.HasCover, Locked: f.Locked}
		if f.Sound.ID != "" {
			out[i].Sound = &f.Sound
		}
	}
	return map[string]any{"files": out}, nil
}

// TagRequest is the body of POST /tagging/preview and /tagging/save.
type TagRequest struct {
	Name    string `json:"name"`
	Changes []struct {
		ID       string              `json:"id"`
		Revision string              `json:"revision"`
		Fields   map[string][]string `json:"fields"`
		Loose    []string            `json:"loose"`
		Whole    bool                `json:"whole"`
	} `json:"changes"`
	Cover     string   `json:"cover"`
	CoverMode string   `json:"coverMode"`
	Hardlinks bool     `json:"hardlinks"`
	Confirm   []string `json:"confirm"`
	// Decided: somebody chose the track of each song, so that nobody is asked
	// about it by its sound again.
	Decided bool `json:"decided"`
}

// settling are the tracks the songs get, "" for one that keeps its own.
func (r TagRequest) settling() map[string]string {
	tracks := map[string]string{}
	for _, c := range r.Changes {
		if track, changes := c.Fields["mb_releasetrack"]; !changes {
			tracks[c.ID] = ""
		} else if len(track) > 0 {
			tracks[c.ID] = track[0]
		}
	}
	return tracks
}

func tagRequest(r *http.Request) (tagging.Request, map[string]string, error) {
	var req TagRequest
	if err := decode(r, &req); err != nil {
		return tagging.Request{}, nil, err
	}
	if len(req.Changes) == 0 || len(req.Changes) > tagSongsMax {
		return tagging.Request{}, nil, badBody("no songs, or too many")
	}
	out := tagging.Request{Name: req.Name, Cover: req.Cover, CoverMissing: req.CoverMode == "missing",
		CoverRemove: req.Cover == "" && req.CoverMode == "remove",
		Hardlinks:   req.Hardlinks, Confirm: req.Confirm}
	seen := map[string]bool{}
	for _, c := range req.Changes {
		if seen[c.ID] {
			return tagging.Request{}, nil, badBody("a song twice")
		}
		seen[c.ID] = true
		out.Changes = append(out.Changes, tagging.Change{ID: c.ID, Revision: c.Revision, Fields: c.Fields, Loose: c.Loose, Whole: c.Whole})
	}
	if !req.Decided {
		return out, nil, nil
	}
	return out, req.settling(), nil
}

// TagWarning is what saving would do to an album (tagging.Warning).
type TagWarning struct {
	Kind  string `json:"kind"`
	Album string `json:"album"`
}

// TagFitted is a field nobody typed that a song's format does not hold as it
// is: what is written instead, null where the field stays as it was.
type TagFitted struct {
	Song   string   `json:"song"`
	Field  string   `json:"field"`
	Values []string `json:"values"`
}

func (s *Server) tagsPreview(r *http.Request, _ *caller) (any, error) {
	req, _, err := tagRequest(r)
	if err != nil {
		return nil, err
	}
	preview, err := s.tagging.Preview(r.Context(), req)
	if err != nil {
		return nil, tagRefusal(err)
	}
	warnings := make([]TagWarning, len(preview.Warnings))
	for i, w := range preview.Warnings {
		warnings[i] = TagWarning(w)
	}
	fitted := []TagFitted{}
	for id, fields := range preview.Fitted {
		for _, f := range fields {
			fitted = append(fitted, TagFitted{Song: id, Field: f.Field, Values: f.Values})
		}
	}
	return map[string]any{"files": preview.Files, "warnings": warnings, "fitted": fitted}, nil
}

// TagStarted answers a save or an undo: written in the background, asked
// after at GET /tagging/changes/{id}.
type TagStarted struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

func (s *Server) tagsSave(r *http.Request, _ *caller) (any, error) {
	req, tracks, err := tagRequest(r)
	if err != nil {
		return nil, err
	}
	// Before writing: tags that are right already are refused as nothing to do.
	if len(tracks) > 0 {
		if err := s.store.SettleTracks(r.Context(), tracks); err != nil {
			return nil, err
		}
	}
	return s.inTurn(r, s.tagGuard, tagRefusal, func(asked context.Context, guard tagging.Guard) (any, error) {
		id, err := s.tagging.Save(s.ctx, asked, guard, req)
		return TagStarted{ID: id, State: store.TagRunning}, err
	})
}

// tagGuard is decide with no album being measured beside it: that writes into
// the same files.
func (s *Server) tagGuard(f func() error) error {
	return s.decide(func() error { return s.measure.Aside(f) })
}

func (s *Server) tagUndo(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Confirm []string `json:"confirm"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	target := r.PathValue("id")
	return s.inTurn(r, s.tagGuard, tagRefusal, func(asked context.Context, guard tagging.Guard) (any, error) {
		id, err := s.tagging.Undo(s.ctx, asked, guard, target, req.Confirm, "", false)
		return TagStarted{ID: id, State: store.TagRunning}, err
	})
}

func tagRefusal(err error) error {
	conflict := func(key, detail string) error {
		return &Error{Status: http.StatusConflict, Key: key, Detail: detail}
	}
	var confirm *tagging.ConfirmError
	switch {
	case errors.As(err, &confirm):
		names := make([]string, len(confirm.Warnings))
		for i, w := range confirm.Warnings {
			names[i] = w.Kind + ": " + w.Album
		}
		return conflict(KeyConfirm, strings.Join(names, "\n"))
	case isBusy(err), errors.Is(err, tagging.ErrRunning):
		return conflict(KeyBusy, "")
	case errors.Is(err, context.Canceled):
		return errCancelled
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	case errors.Is(err, tagging.ErrNothing):
		return conflict(KeyNothing, "")
	case errors.Is(err, tagging.ErrNothingLeft):
		return conflict(KeyNothingLeft, "")
	case errors.Is(err, tagging.ErrUndone):
		return conflict(KeyUndone, "")
	case errors.Is(err, tagging.ErrNoCover):
		return conflict(KeyNoCover, "")
	}
	if key := tagging.ErrorKey(err); key != tagging.KeyFailed {
		var file *tagging.FileError
		if errors.As(err, &file) {
			return conflict(key, tagging.Detail(err))
		}
		return conflict(key, "")
	}
	return err
}

// TagChange is one change of GET /tagging/changes.
type TagChange struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	What      string `json:"what"` // "tags" or "paths"
	CreatedAt int64  `json:"createdAt"`
	State     string `json:"state"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	Undoable  bool   `json:"undoable"`
	Undone    bool   `json:"undone"`
	Error     string `json:"error"`
	Detail    string `json:"detail"`
	// The cover of the album it is about, "" for a renaming.
	CoverArt string `json:"coverArt"`
	// How many files it left alone, all or in part; only of a single change.
	Skipped int `json:"skipped"`
	// How many files are listed (tagChangeFiles). Total leaves out those an
	// undo skips while it runs.
	Listed int `json:"listed"`
	// All saves or undos of one run of many albums, listed with ?batch= and
	// ?kind=: when the first was made, how many albums were written, and how
	// often one was not or not in full. Absent for a single change.
	Batch *TagBatch `json:"batch,omitempty"`
}

// TagBatch is what a TagChange stands for that is many.
type TagBatch struct {
	Run    string `json:"run"`
	Since  int64  `json:"since"`
	Albums int    `json:"albums"`
	Failed int    `json:"failed"`
}

// TagChangeFile is what a change did to one file.
type TagChangeFile struct {
	Path string `json:"path"`
	// Where it was moved to, "" for a change of tags.
	ToPath  string           `json:"toPath"`
	Title   string           `json:"title"`
	Fields  []TagFieldChange `json:"fields"`
	Cover   bool             `json:"cover"`
	Skipped []string         `json:"skipped"`
}

// TagFieldChange is one field's old and new values.
type TagFieldChange struct {
	Name   string   `json:"name"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

func (s *Server) tagChangeOf(c store.TagChange) TagChange {
	out := TagChange{ID: c.ID, Name: c.Name, Kind: c.Kind, What: c.What, CreatedAt: c.CreatedAt, State: c.State,
		Done: c.Written, Total: c.Files, Undone: c.Undone, Error: c.Error, Detail: c.Detail, CoverArt: c.CoverArt,
		Undoable: c.State != store.TagRunning && (!c.Undone || c.Rest) && c.Written > 0}
	if p, running := s.tagging.Progress(c.ID); running {
		out.Done, out.Total = p.Done, p.Total
	}
	return out
}

func (s *Server) tagChange(r *http.Request, _ *caller) (any, error) {
	c, err := s.store.TagChangeByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, tagRefusal(err)
	}
	out := s.tagChangeOf(c)
	out.Listed = c.Files
	out.Skipped, err = s.store.TagChangeSkipped(r.Context(), c.ID)
	return out, err
}

// tagChangeFiles is GET /tagging/changes/{id}/files: a page of what a
// change does to its files. Apart from the change, which is asked for every
// second while it runs and can have tens of thousands.
func (s *Server) tagChangeFiles(r *http.Request, _ *caller) (any, error) {
	c, err := s.store.TagChangeByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, tagRefusal(err)
	}
	offset, limit := pageOf(r)
	files, err := s.store.TagChangeFilePage(r.Context(), c.ID, offset, limit)
	if err != nil {
		return nil, err
	}
	out := make([]TagChangeFile, len(files))
	for i, f := range files {
		out[i] = TagChangeFile{Path: f.Path, ToPath: f.ToPath, Title: f.Title, Cover: f.Cover,
			Fields: fieldChanges(f), Skipped: skippedNames(f)}
	}
	return map[string]any{"files": out, "total": c.Files}, nil
}

// rowsPage is how many rows of a list one answer has at most.
const rowsPage = 500

func pageOf(r *http.Request) (offset, limit int) {
	q := r.URL.Query()
	offset, _ = strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > rowsPage {
		limit = rowsPage
	}
	return max(offset, 0), limit
}

// fieldChanges names a file's changed keys as the editor does. A key the
// editor has no name for keeps its own.
func fieldChanges(f store.TagChangeFile) []TagFieldChange {
	before, after := tagedit.FieldsOf(f.Path, f.Before), tagedit.FieldsOf(f.Path, f.After)
	out := []TagFieldChange{}
	seen := map[string]bool{}
	for _, m := range []map[string][]string{before, after} {
		for name := range m {
			if seen[name] || slices.Equal(before[name], after[name]) {
				continue
			}
			seen[name] = true
			out = append(out, TagFieldChange{Name: name, Before: list(before[name]), After: list(after[name])})
		}
	}
	slices.SortFunc(out, func(a, b TagFieldChange) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func list(v []string) []string { return append([]string{}, v...) }

func skippedNames(f store.TagChangeFile) []string {
	out := []string{}
	for _, key := range f.Skipped {
		names := []string{key}
		if fields := tagedit.FieldsOf(f.Path, map[string][]string{key: {"1"}}); len(fields) > 0 {
			names = names[:0]
			for name := range fields {
				names = append(names, name)
			}
			slices.Sort(names)
		}
		for _, n := range names {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

func (s *Server) tagChanges(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > tagChangesPage {
		limit = tagChangesPage
	}
	out := []TagChange{}
	var total int
	if q.Get("album") == "" && q.Get("song") == "" && q.Get("batch") == "" {
		entries, n, err := s.store.TagHistory(r.Context(), max(offset, 0), limit)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			c := s.tagChangeOf(e.TagChange)
			if e.Since > 0 {
				c.Batch = &TagBatch{Run: e.TagChange.Batch, Since: e.Since, Albums: e.Albums, Failed: e.Failed}
			}
			out = append(out, c)
		}
		total = n
	} else {
		changes, n, err := s.store.TagChanges(r.Context(), store.TagChangeFilter{Album: q.Get("album"), Song: q.Get("song"),
			Batch: q.Get("batch"), Kind: q.Get("kind"), Failed: q.Get("failed") != "", Offset: max(offset, 0), Limit: limit})
		if err != nil {
			return nil, err
		}
		for _, c := range changes {
			out = append(out, s.tagChangeOf(c))
		}
		total = n
	}
	return map[string]any{"total": total, "keptDays": int(tagging.Kept / (24 * time.Hour)), "changes": out}, nil
}

func (s *Server) tagsCover(r *http.Request, _ *caller) (any, error) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, tagging.MaxCover))
	if err != nil {
		return nil, &Error{Status: http.StatusRequestEntityTooLarge, Key: KeyCover}
	}
	id, err := s.tagging.KeepCover(data)
	if errors.Is(err, tagging.ErrCover) {
		return nil, &Error{Status: http.StatusBadRequest, Key: KeyCover, Detail: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": id}, nil
}

// TagFingerprint is a song's fingerprint as AcoustID takes it.
type TagFingerprint struct {
	ID          string  `json:"id"`
	Fingerprint string  `json:"fingerprint"`
	Duration    float64 `json:"duration"`
}

// tagsFingerprints leaves out a song that cannot be fingerprinted.
func (s *Server) tagsFingerprints(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs []string `json:"songs"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Songs) == 0 || len(req.Songs) > 200 {
		return nil, badBody("no songs, or too many")
	}
	songs, err := s.toFingerprint(r.Context(), req.Songs)
	if err != nil {
		return nil, err
	}
	out := []TagFingerprint{}
	for _, song := range songs {
		value, err := duplicates.LookupFingerprint(r.Context(), loudness.FFmpeg(), song.path)
		if r.Context().Err() != nil {
			return nil, r.Context().Err()
		}
		if err == nil {
			out = append(out, TagFingerprint{ID: song.id, Fingerprint: value, Duration: song.duration})
		} else {
			s.log.Warn("no fingerprint for a song", "path", song.path, "err", err)
		}
	}
	return map[string]any{"songs": out}, nil
}

// tagsSounds keeps what connect heard in songs. Those of the import folder,
// and any that are gone, are passed over.
func (s *Server) tagsSounds(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs []struct {
			ID       string      `json:"id"`
			Duration float64     `json:"duration"`
			Sound    store.Sound `json:"sound"`
		} `json:"songs"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	songs := make([]store.HeardSong, len(req.Songs))
	for i, song := range req.Songs {
		songs[i] = store.HeardSong{ID: song.ID, Duration: song.Duration, Sound: song.Sound}
	}
	return map[string]any{}, s.store.SaveSounds(r.Context(), songs)
}

// tagsEditions tells connect which of the releases it found the library has
// albums of already, beside the songs being tagged.
func (s *Server) tagsEditions(r *http.Request, _ *caller) (any, error) {
	var req struct {
		// Library is that of the Songs being tagged, where they are in none yet.
		Songs    []string `json:"songs"`
		Library  int64    `json:"library"`
		Releases []string `json:"releases"`
		Groups   []string `json:"groups"`
		Without  []string `json:"without"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	there, err := s.store.EditionsThere(r.Context(), store.Beside{Songs: req.Songs, Library: req.Library}, req.Releases, req.Groups, req.Without)
	return map[string]any{"editions": there}, err
}

// tagsEditionSongs are the songs the library has of one release, beside those
// being tagged.
func (s *Server) tagsEditionSongs(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs   []string `json:"songs"`
		Library int64    `json:"library"`
		Release string   `json:"release"`
		Without []string `json:"without"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	songs, err := s.store.EditionSongs(r.Context(), store.Beside{Songs: req.Songs, Library: req.Library}, req.Release, req.Without)
	return map[string]any{"songs": songs}, err
}

// tagsLibraries tells connect which songs are in one library: only those can
// be of one album.
func (s *Server) tagsLibraries(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs []string `json:"songs"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	libraries, err := s.store.LibrariesOf(r.Context(), req.Songs)
	return map[string]any{"libraries": libraries}, err
}

// tagsHeardThere tells connect which songs the library has other files of, by
// what they sound like.
func (s *Server) tagsHeardThere(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs []store.HeardAs `json:"songs"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	there, err := s.store.HeardThere(r.Context(), req.Songs)
	if err != nil {
		return nil, err
	}
	var ids []string
	for id, files := range there {
		ids = append(ids, id)
		for _, f := range files {
			ids = append(ids, f.ID)
		}
	}
	songs, err := s.store.CandidatesOf(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]store.DuplicateCandidate{}
	for _, song := range songs {
		byID[song.ID] = song
	}
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, l := range libs {
		names[l.ID] = l.Name
	}
	reach := reachCache{store: s.store, known: map[[2]int64][]string{}}
	out := map[string]HeardThere{}
	for id, files := range there {
		mine, ok := byID[id]
		if !ok {
			continue
		}
		all := append([]store.SongThere{{ID: id, Title: mine.Title, Artist: mine.Artist, Path: mine.Path, Tags: store.TagsWrong,
			Library: names[mine.LibraryID]}}, files...)
		if out[id], err = heardThere(r.Context(), all, byID, reach); err != nil {
			return nil, err
		}
	}
	return map[string]any{"there": out}, nil
}

// heardThere compares the files of a song.
func heardThere(ctx context.Context, files []store.SongThere, byID map[string]store.DuplicateCandidate, reach reachCache) (HeardThere, error) {
	first := func(songs []store.SongThere) store.SongThere {
		return slices.MinFunc(songs, func(a, b store.SongThere) int {
			if duplicates.Better(byID[a.ID], byID[b.ID]) {
				return -1
			}
			return 1
		})
	}
	top := byID[first(files).ID]
	var out HeardThere
	var good, right []store.SongThere
	for _, f := range files {
		song := byID[f.ID]
		shown := HeardFile{SongThere: f, FileQuality: qualityOf(song), Losing: []string{}, Duration: song.Duration,
			Worse: f.ID != top.ID && duplicates.Quality(top, song) > 0}
		if !shown.Worse {
			good = append(good, f)
			if f.Tags == store.TagsRight {
				right = append(right, f)
			}
		}
		for _, other := range files {
			names, err := reach.losing(ctx, byID[other.ID].LibraryID, song.LibraryID)
			if err != nil {
				return out, err
			}
			for _, name := range names {
				if !slices.Contains(shown.Losing, name) {
					shown.Losing = append(shown.Losing, name)
				}
			}
		}
		out.Files = append(out.Files, shown)
	}
	// Of those about as good, one that needs no writing.
	if len(right) > 0 {
		good = right
	}
	out.Best = first(good).ID
	return out, nil
}

// HeardThere are all files of a song, the one asked about first.
type HeardThere struct {
	Files []HeardFile `json:"files"`
	// The one to keep, going by quality.
	Best string `json:"best"`
}

// HeardFile is one of them.
type HeardFile struct {
	store.SongThere
	FileQuality
	Duration float64 `json:"duration"`
	Worse    bool    `json:"worse"` // than the best
	// The accounts that see another one of the files but not this one.
	Losing []string `json:"losing"`
}

// FileQuality is what tells how good a file sounds.
type FileQuality struct {
	Format  string `json:"format"`
	Bitrate int    `json:"bitrate"`
}

func qualityOf(song store.DuplicateCandidate) FileQuality {
	return FileQuality{Format: strings.ToUpper(song.Suffix), Bitrate: song.Bitrate}
}

type soundFile struct {
	id, path string
	duration float64
}

// toFingerprint finds songs of the libraries and of the import folder.
func (s *Server) toFingerprint(ctx context.Context, ids []string) ([]soundFile, error) {
	var out []soundFile
	var known []string
	for _, id := range ids {
		if !strings.HasPrefix(id, importing.IDPrefix) {
			known = append(known, id)
		} else if s.imports != nil {
			if path, duration, there := s.imports.SongPath(id); there {
				out = append(out, soundFile{id, path, duration})
			}
		}
	}
	if len(known) == 0 {
		return out, nil
	}
	songs, err := s.store.TagSongs(ctx, known, nil)
	for _, song := range songs {
		out = append(out, soundFile{song.ID, ondisk.Path(song.LibraryPath, song.Path), song.Duration})
	}
	return out, err
}
