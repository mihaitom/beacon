package tagging

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Files are moved to where their library's pattern (internal/naming) puts
// them, one by one: each is recorded before it moves and its song's path
// changes with it, so a stop in between leaves every song where the
// library says it is.

// Naming is which songs to move: a library's, or albums'.
type Naming struct {
	LibraryID int64
	Albums    []string
	// Name is what the history calls it.
	Name string
	// Token is the plan agreed to, as PreviewPaths gave it.
	Token string
}

// Why a file stays where it is.
const (
	StaysMissing = "missing" // a value the pattern needs; Detail names it
	StaysTaken   = "taken"   // another file is there, or a song that was
	StaysGone    = "gone"    // not on disk any more
	StaysLink    = "link"    // a symbolic link, which may point nowhere from elsewhere
	StaysDisk    = "disk"    // the folder lies on another disk
	StaysAlbum   = "album"   // another album has that folder, say another edition
)

// FileMove is a file to move, both paths below its library.
type FileMove struct {
	SongID    string // "" for a file beside the songs
	LibraryID int64
	Title     string
	From, To  string
	// skipped: an undo leaves it alone, To is "".
	skipped bool
	// album is a song's. with is the song or folder a file beside it moves
	// with: it stays when nothing of that could be moved.
	album, with string
	// aside: only out of the way, under a name of its own, until the file it
	// swaps places with has moved. origin is where such a one was before.
	aside  bool
	origin string
}

// Stays is a file the pattern has another place for that is not moved.
type Stays struct{ Path, Reason, Detail string }

// PathPlan is what a renaming would do.
type PathPlan struct {
	Moves []FileMove
	// steps are Moves as they are made, with those out of the way.
	steps []FileMove
	Stays []Stays
	// Right are the songs that are where they belong.
	Right int
	// Fits are their ids, of Songs looked at.
	Fits  []string
	Songs int
	// Numbered are the songs that get a number behind their name, as another
	// file has the one the pattern gives them.
	Numbered int
	// Editions: a song stays as another edition of its album has the folder.
	Editions bool
	Token    string
}

// PreviewPaths moves nothing.
func (j *Job) PreviewPaths(ctx context.Context, n Naming) (PathPlan, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return PathPlan{}, err
	}
	var plan PathPlan
	for _, lib := range libs {
		if n.LibraryID != 0 && lib.ID != n.LibraryID {
			continue
		}
		songs, err := j.store.SongsToName(ctx, lib.ID, n.Albums)
		if err != nil {
			return PathPlan{}, err
		}
		if len(songs) == 0 {
			continue
		}
		if err := writable(lib); err != nil {
			return PathPlan{}, err
		}
		all := songs
		if len(n.Albums) > 0 {
			if all, err = j.store.SongsToName(ctx, lib.ID, nil); err != nil {
				return PathPlan{}, err
			}
		}
		p, err := j.planPaths(ctx, lib, songs, all)
		if err != nil {
			return PathPlan{}, err
		}
		plan.Moves = append(plan.Moves, p.Moves...)
		plan.steps = append(plan.steps, p.steps...)
		plan.Stays = append(plan.Stays, p.Stays...)
		plan.Right += p.Right
		plan.Fits = append(plan.Fits, p.Fits...)
		plan.Songs += p.Songs
		plan.Numbered += p.Numbered
		plan.Editions = plan.Editions || p.Editions
	}
	sum := sha256.New()
	for _, m := range plan.Moves {
		fmt.Fprintf(sum, "%d\x00%s\x00%s\n", m.LibraryID, m.From, m.To)
	}
	plan.Token = hex.EncodeToString(sum.Sum(nil))
	return plan, nil
}

func writable(lib store.Library) error {
	if !ondisk.Reachable(lib.Path) {
		return &FileError{lib.Name, ondisk.ErrOutOfReach}
	}
	if ro, err := tagwrite.ReadOnly(lib.Path); err != nil || ro {
		return tagwrite.ErrReadOnly
	}
	return nil
}

// MovePaths starts what PreviewPaths planned, and refuses with
// tagwrite.ErrChanged when it would be something else by now.
// Planning ends with asked, the renaming itself with ctx.
func (j *Job) MovePaths(ctx, asked context.Context, guard Guard, n Naming) (string, error) {
	return j.begin(ctx, asked, guard, store.TagChange{Kind: store.TagSave, What: store.ChangePaths, Name: n.Name},
		func(c store.TagChange) (int, func(), error) {
			plan, err := j.PreviewPaths(asked, n)
			if err == nil && plan.Token != n.Token {
				err = tagwrite.ErrChanged
			}
			return j.moving(ctx, c, plan.steps, err)
		})
}

func (j *Job) moving(ctx context.Context, c store.TagChange, moves []FileMove, err error) (int, func(), error) {
	if err != nil {
		return 0, nil, err
	}
	total := 0
	for _, m := range moves {
		if !m.skipped {
			total++
		}
	}
	return total, func() { j.move(ctx, c.ID, moves, total) }, nil
}

// ValuesOf are a song's for its library's pattern.
func ValuesOf(s store.NamedSong) naming.Values {
	if s.Untitled {
		// Its title is the file's name, which would get longer every time.
		s.Title = ""
	}
	return naming.Values{
		naming.MainArtist:   cmp.Or(s.MainArtist, s.GroupedArtist, s.AlbumArtist),
		naming.AlbumArtist:  cmp.Or(s.GroupedArtist, s.AlbumArtist),
		naming.Artist:       s.Artist,
		naming.Album:        s.Album,
		naming.Version:      s.Version,
		naming.Year:         naming.Number(s.Year),
		naming.OriginalYear: naming.Number(s.OriginalYear),
		naming.Disc:         naming.Number(s.Disc),
		naming.Track:        naming.TrackNumber(s.Track),
		naming.Title:        s.Title,
		naming.Genre:        s.Genre,
		naming.Type:         s.ReleaseType,
		naming.Format:       strings.ToUpper(s.Suffix),
	}
}

// planUndoPaths puts a renaming's files back, last first. One that has
// gone elsewhere since, or whose old place is taken, is left alone.
func (j *Job) planUndoPaths(ctx context.Context, id string) ([]FileMove, error) {
	files, err := j.store.TagChangeFiles(ctx, id)
	if err != nil {
		return nil, err
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	planners := map[int64]*planner{}
	folders := map[int64]map[string]bool{}
	for _, f := range files {
		if f.Written && f.ToPath != "" {
			if folders[f.LibraryID] == nil {
				folders[f.LibraryID] = map[string]bool{}
			}
			folders[f.LibraryID][path.Dir(f.Path)], folders[f.LibraryID][path.Dir(f.ToPath)] = true, true
		}
	}
	var out []FileMove
	for _, f := range slices.Backward(files) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !f.Written || f.ToPath == "" {
			continue
		}
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if i < 0 {
			continue
		}
		p := planners[f.LibraryID]
		if p == nil {
			if err := writable(libs[i]); err != nil {
				return nil, err
			}
			if p, err = j.newPlanner(ctx, libs[i]); err != nil {
				return nil, err
			}
			planners[f.LibraryID] = p
			p.tree.read(ctx, folders[f.LibraryID])
		}
		m := FileMove{SongID: f.SongID, LibraryID: f.LibraryID, Title: f.Title, From: f.ToPath, To: f.Path}
		e, there := p.tree.entry(f.ToPath)
		// A song gone from the library since: its id is, and its file may be
		// anybody's.
		song := scanner.AudioSuffixes[suffixOf(f.ToPath)]
		if !there || !e.regular || song != (f.SongID != "") || p.at[f.ToPath] != f.SongID || !p.free(f.Path, f.ToPath) {
			m.To, m.skipped = "", true
		} else {
			p.move(m)
		}
		out = append(out, m)
	}
	return out, nil
}

// SkippedBeside: a file stayed because nothing it goes with was moved. The
// other reasons a renaming skips a file are the keys of errorKey.
const SkippedBeside = "beside"
