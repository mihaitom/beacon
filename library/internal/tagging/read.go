package tagging

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// File is a song's file as the editor gets it.
type File struct {
	store.TagSong
	Revision string
	Fields   map[string][]string
	HasCover bool
	Locked   string
	// Links is how many names the file has.
	Links uint64
	// Sound is what was heard in it before, if anything.
	Sound store.Sound
}

// revision is a file's state: another one means somebody else wrote it.
func revision(fi os.FileInfo) string { return fmt.Sprintf("%d-%d", fi.ModTime().UnixNano(), fi.Size()) }

// Read reads the files of songs, and of albums, as they are on disk.
func (j *Job) Read(ctx context.Context, songs, albums []string) ([]File, error) {
	rows, err := j.store.TagSongs(ctx, songs, albums)
	if err != nil {
		return nil, err
	}
	sounds, err := j.store.Sounds(ctx, idsOf(rows))
	if err != nil {
		return nil, err
	}
	out := make([]File, len(rows))
	readOnly := map[string]bool{}
	for _, r := range rows {
		if _, known := readOnly[r.LibraryPath]; !known {
			ro, err := tagwrite.ReadOnly(r.LibraryPath)
			readOnly[r.LibraryPath] = err != nil || ro
		}
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, r := range rows {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			if ctx.Err() != nil {
				return
			}
			out[i] = j.readOne(r, readOnly[r.LibraryPath])
			out[i].Sound = sounds[r.ID]
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

func idsOf(songs []store.TagSong) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.ID
	}
	return out
}

func (j *Job) readOne(r store.TagSong, readOnly bool) File {
	f := File{TagSong: r, Fields: map[string][]string{}}
	abs := ondisk.Path(r.LibraryPath, r.Path)
	fi, err := os.Lstat(abs)
	if err == nil {
		f.Revision, f.Links = revision(fi), tagwrite.Links(fi)
		var read tagedit.File
		if read, err = tagedit.Read(abs); err == nil {
			f.Fields, f.HasCover = read.Fields, read.HasFront()
		}
	}
	switch {
	case err != nil:
		j.log.Warn("file not readable for the tag editor", "path", r.Path, "err", err)
		f.Locked = LockedUnreadable
	case readOnly:
		f.Locked = LockedReadOnly
	case !tagedit.Supported(r.Path):
		f.Locked = LockedUnsupported
	case tagwrite.Broken(abs):
		f.Locked = LockedBroken
	case tagwrite.Links(fi) > 1:
		f.Locked = LockedHardlinked
	}
	return f
}
