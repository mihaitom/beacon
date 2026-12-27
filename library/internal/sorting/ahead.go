package sorting

import (
	"context"
	"errors"
)

// aheadAtOnce is how many albums are asked about while others are written.
// MusicBrainz and archive.org took 10 to 16 seconds an album, writing its
// song less than one (2026-12-27).
const aheadAtOnce = 4

// fetched is the cover of an album to come.
type fetched struct {
	cancel  context.CancelFunc
	done    chan struct{}
	picture []byte
	err     error
}

var errNotFetched = errors.New("not asked for")

// upcoming are the albums after b, by release, with their songs.
func (j *Job) upcoming(b *batch) map[string]map[string]Chosen {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := map[string]map[string]Chosen{}
	if j.run == nil || j.run.State != Writing {
		return out
	}
	for _, s := range j.run.Songs {
		_, target := s.goal()
		if s.State != Queued || target == nil || target.Release == b.release {
			continue
		}
		if out[target.Release] == nil {
			if len(out) == aheadAtOnce {
				continue
			}
			out[target.Release] = map[string]Chosen{}
		}
		out[target.Release][s.ID] = Chosen{Track: target.Track, Title: s.Title, Duration: s.Duration}
	}
	return out
}

// fetchAhead asks for the albums after b. Of the tags connect keeps what
// MusicBrainz said, so asking again is quick; the cover is kept here.
func (j *Job) fetchAhead(ctx context.Context, b *batch) {
	for release, songs := range j.upcoming(b) {
		if j.ahead[release] != nil {
			continue
		}
		asking, cancel := context.WithCancel(ctx)
		f := &fetched{cancel: cancel, done: make(chan struct{})}
		j.ahead[release] = f
		go func() {
			defer close(f.done)
			var fields *Fields
			if fields, f.err = j.sorter.Fields(asking, release, songs); f.err == nil {
				f.picture, f.err = j.coverOf(asking, fields)
			}
		}()
	}
}

func (j *Job) coverOf(ctx context.Context, f *Fields) ([]byte, error) {
	r := f.Release
	return j.sorter.Cover(ctx, r.ID, r.ReleaseGroup, r.Artist, r.Title)
}

// fetchedCover is the cover asked for ahead, waited for if need be. After
// an error it is to be asked for now.
func (j *Job) fetchedCover(asking context.Context, release string) ([]byte, error) {
	f := j.ahead[release]
	if f == nil {
		return nil, errNotFetched
	}
	select {
	case <-f.done:
		return f.picture, f.err
	case <-asking.Done():
		return nil, asking.Err()
	}
}

func (j *Job) forgetAlbum(release string) {
	if f := j.ahead[release]; f != nil {
		f.cancel()
		delete(j.ahead, release)
	}
}

// forgetAhead calls off what is asked for ahead: the writing stopped or is
// over.
func (j *Job) forgetAhead() {
	for _, f := range j.ahead {
		f.cancel()
	}
	clear(j.ahead)
}
