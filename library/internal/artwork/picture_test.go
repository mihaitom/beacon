package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// A cover file is sent as the picture it is, or not at all: /rest/ is
// served at Beacon's own address, where a "cover" that is a page would run
// as one.
func TestACoverThatIsNoPictureIsNeverSent(t *testing.T) {
	s := New(nil, t.TempDir())
	for name, data := range map[string][]byte{
		"page":    []byte("<html><script>alert(1)</script>"),
		"svg":     []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"text":    []byte("just text"),
		"nothing": {},
	} {
		for _, size := range []int{0, 300} {
			img, err := s.cached(context.Background(), name+string(rune('a'+size%26)), size, func() ([]byte, error) { return data, nil })
			if !errors.Is(err, ErrNoCover) {
				t.Errorf("%s at %d: %q %q, %v", name, size, img.ContentType, img.Data, err)
			}
		}
	}
}

func TestACoverIsSentAsThePictureItIs(t *testing.T) {
	s := New(nil, t.TempDir())
	var p bytes.Buffer
	png.Encode(&p, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"jpeg": {withOrientation(t, 1), "image/jpeg"},
		"png":  {p.Bytes(), "image/png"},
	} {
		img, err := s.cached(context.Background(), name+"00", 0, func() ([]byte, error) { return c.data, nil })
		if err != nil || img.ContentType != c.want || !bytes.Equal(img.Data, c.data) {
			t.Errorf("%s: %q, %v", name, img.ContentType, err)
		}
	}
}

// What an older version cached unchecked is read again, not sent.
func TestACachedFileThatIsNoPictureIsReadAgain(t *testing.T) {
	s := New(nil, t.TempDir())
	key := "ab0123"
	if err := writeAtomic(s.cachePath(key), []byte("<html>")); err != nil {
		t.Fatal(err)
	}
	cover := withOrientation(t, 1)
	img, err := s.cached(context.Background(), key, 0, func() ([]byte, error) { return cover, nil })
	if err != nil || img.ContentType != "image/jpeg" || !bytes.Equal(img.Data, cover) {
		t.Errorf("%q, %v", img.ContentType, err)
	}
}

// Every size is answered at one of a few, so an account cannot make a
// cached file per cover for every number up to 3000.
func TestSizesAreCachedInAFewSteps(t *testing.T) {
	if cacheSize(0) != 0 {
		t.Errorf("as stored: %d", cacheSize(0))
	}
	steps := map[int]bool{}
	for n := 1; n <= 3000; n++ {
		got := cacheSize(n)
		if got < n {
			t.Fatalf("%d answered at %d, smaller than asked", n, got)
		}
		steps[got] = true
	}
	if len(steps) > 20 {
		t.Errorf("%d sizes cached", len(steps))
	}
}

// A cover file is read whole: one far larger than any picture is refused
// before it is read, rather than taking the memory of the service.
func TestAHugeCoverFileIsNotRead(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "cover.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write(withOrientation(t, 1))
	f.Truncate(maxSource + 1)
	f.Close()
	_, err = readSource(store.CoverSource{LibraryPath: dir, ImagePath: "cover.jpg"})
	if !errors.Is(err, ErrNoCover) {
		t.Errorf("read: %v", err)
	}
}

// A picture in the tags is held to the same bound once TagLib has read it.
func TestAHugeEmbeddedPictureIsRefused(t *testing.T) {
	testmusic.Require(t)
	dir := t.TempDir()
	testmusic.Write(t, dir, "song.mp3", testmusic.Song("Opening", "A", "B", 1))
	path := filepath.Join(dir, "song.mp3")
	huge := append(withOrientation(t, 1), make([]byte, maxSource)...)
	if err := taglib.WriteImage(path, huge); err != nil {
		t.Fatal(err)
	}
	if _, err := readSource(store.CoverSource{LibraryPath: dir, SongPath: "song.mp3"}); !errors.Is(err, ErrNoCover) {
		t.Errorf("read: %v", err)
	}
	if err := taglib.WriteImage(path, withOrientation(t, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := readSource(store.CoverSource{LibraryPath: dir, SongPath: "song.mp3"}); err != nil {
		t.Errorf("a picture of its size: %v", err)
	}
}

// A back cover that comes first is not the album's cover, unless it is all
// there is.
func TestTheFrontCoverIsShownWhereverItStands(t *testing.T) {
	testmusic.Require(t)
	dir := t.TempDir()
	testmusic.Write(t, dir, "song.mp3", testmusic.Song("Opening", "A", "B", 1))
	path := filepath.Join(dir, "song.mp3")
	back, front := withOrientation(t, 1), withOrientation(t, 6)
	read := func() []byte {
		t.Helper()
		data, err := readSource(store.CoverSource{LibraryPath: dir, SongPath: "song.mp3"})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := taglib.WriteImageOptions(path, back, 0, "Back Cover", "", "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read(), back) {
		t.Error("the only picture is not shown")
	}
	if err := taglib.WriteImageOptions(path, front, 1, "Front Cover", "", "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read(), front) {
		t.Error("the back cover is shown")
	}
}

// A fetched picture kept before pictures were checked is fetched again
// rather than leaving the artist without one for good.
func TestAFetchedPictureThatIsNoneIsFetchedAgain(t *testing.T) {
	s := New(nil, t.TempDir())
	url := "https://pictures.example/a.jpg"
	if err := writeAtomic(s.cachePath(pictureKey(url, 0)), []byte("<html>")); err != nil {
		t.Fatal(err)
	}
	cover, fetched := withOrientation(t, 1), 0
	s.Fetch = func(context.Context, string) ([]byte, error) { fetched++; return cover, nil }
	data, err := s.fetchPicture(context.Background(), url)
	if err != nil || !bytes.Equal(data, cover) || fetched != 1 {
		t.Errorf("%v, fetched %d times", err, fetched)
	}
	if data, _ := s.fetchPicture(context.Background(), url); !bytes.Equal(data, cover) || fetched != 1 {
		t.Errorf("not kept: fetched %d times", fetched)
	}
}
