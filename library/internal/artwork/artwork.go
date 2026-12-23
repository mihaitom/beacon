// Package artwork serves covers: the album's image file or the picture
// embedded in a song, or an artist's picture looked up on Deezer, scaled
// to the size asked and kept on disk scaled.
// Apps fetch thousands at once when they sync, so the scaled copies are
// kept; this is the cache Navidrome has behind Beacon's own three, not a
// fourth one in front of them.
package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "image/gif"
	_ "image/png"

	"go.senan.xyz/taglib"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
)

// ErrNoCover is an album, song or artist without a picture.
var ErrNoCover = errors.New("no cover")

// Image is a cover ready to send.
type Image struct {
	Data        []byte
	ContentType string
}

const (
	// maxPixels bounds what is decoded to scale: 40 megapixels, 160 MB
	// decoded, is beyond any scan of a cover and short of a crafted file.
	maxPixels = 40_000_000
	// loadFor bounds one load, which no request's end cancels.
	loadFor = time.Minute
	// maxSource bounds a cover file read whole into memory: far above any
	// real cover, far below what would take the service down.
	maxSource = 32 << 20
)

// sizes are the sizes a cover is scaled to and cached at, a size asked
// for rounded up to the next: any other number would be a file of its own
// for every cover. Beacon asks 64, 112, 160, 300, 320, 640 and 1280.
var sizes = []int{32, 64, 128, 160, 256, 300, 320, 400, 512, 600, 640, 800, 1024, 1280, 1600, 2000, 3000}

// cacheSize is the step a requested size is answered at; 0 stays the
// cover as stored.
func cacheSize(size int) int {
	if size <= 0 {
		return 0
	}
	for _, s := range sizes {
		if size <= s {
			return s
		}
	}
	return sizes[len(sizes)-1]
}

// imageTypes are the formats a cover is sent as, by image's format name.
var imageTypes = map[string]string{"jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp"}

// errNotAPicture is a cover file that is no picture this service reads.
var errNotAPicture = fmt.Errorf("%w: not a picture", ErrNoCover)

// pictureType is the content type of a picture, read from its header, or
// errNotAPicture. Never guessed from the bytes: a "cover" that is a page
// would otherwise be served as one, on Beacon's own address.
func pictureType(data []byte) (string, error) {
	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	if t, ok := imageTypes[format]; err == nil && ok {
		return t, nil
	}
	return "", errNotAPicture
}

// Service finds and scales covers.
type Service struct {
	store    *store.Store
	cacheDir string
	// Fetch gets an artist's looked-up picture; nil leaves artists with an
	// album's cover.
	Fetch func(ctx context.Context, url string) ([]byte, error)

	scaling chan struct{} // bounds decoding to the cores there are
	mu      sync.Mutex
	pending map[string]*call
}

type call struct {
	done chan struct{}
	img  Image
	err  error
}

// New keeps scaled covers under cacheDir.
func New(s *store.Store, cacheDir string) *Service {
	return &Service{
		store:    s,
		cacheDir: cacheDir,
		scaling:  make(chan struct{}, max(runtime.NumCPU(), 1)),
		pending:  map[string]*call{},
	}
}

// Get answers getCoverArt for an id the API handed out ("al-", "mf-",
// "ar-") or a bare album, song or artist id, at a size (0 = as stored).
// An artist with a looked-up picture gets it; one that cannot be fetched
// falls back to an album's cover.
func (s *Service) Get(ctx context.Context, id string, size int, libs store.Libraries) (Image, error) {
	size = cacheSize(size)
	if url, err := s.artistPicture(ctx, id, libs); err == nil && url != "" {
		img, err := s.cached(ctx, pictureKey(url, size), size, func() ([]byte, error) {
			return s.fetchPicture(ctx, url)
		})
		if err == nil {
			return img, nil
		}
	}
	albumID, err := s.albumFor(ctx, id, libs)
	if err != nil {
		return Image{}, err
	}
	src, err := s.store.AlbumCover(ctx, albumID, libs)
	if err != nil {
		return Image{}, err
	}
	if src.ImagePath == "" && src.SongPath == "" {
		return Image{}, ErrNoCover
	}
	return s.cached(ctx, cacheKey(src, size), size, func() ([]byte, error) { return readSource(src) })
}

// cached answers a cover from the disk, or reads and scales it once: one
// scaling per cover and size at a time, the others wait for it.
func (s *Service) cached(ctx context.Context, key string, size int, read func() ([]byte, error)) (Image, error) {
	s.mu.Lock()
	if c, ok := s.pending[key]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.img, c.err
		case <-ctx.Done():
			return Image{}, ctx.Err()
		}
	}
	c := &call{done: make(chan struct{}), err: errors.New("cover not loaded")}
	s.pending[key] = c
	s.mu.Unlock()
	defer func() {
		close(c.done)
		s.mu.Lock()
		delete(s.pending, key)
		s.mu.Unlock()
	}()

	// Loaded for everyone waiting, so not given up when this one is.
	loading, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadFor)
	defer cancel()
	c.img, c.err = s.load(loading, key, size, read)
	return c.img, c.err
}

// artistPicture is the looked-up picture of an artist id ("ar-..."), ""
// for any other id or an artist without one.
func (s *Service) artistPicture(ctx context.Context, id string, libs store.Libraries) (string, error) {
	rest, ok := strings.CutPrefix(id, "ar-")
	if !ok || s.Fetch == nil {
		return "", nil
	}
	bare, _, _ := strings.Cut(rest, "_")
	return s.store.ArtistPicture(ctx, bare, libs)
}

// fetchPicture is a picture as fetched, kept on disk so every size scales
// from the one download.
func (s *Service) fetchPicture(ctx context.Context, url string) ([]byte, error) {
	original := s.cachePath(pictureKey(url, 0))
	if data, err := readAtMost(original, maxSource); err == nil {
		if _, err := pictureType(data); err == nil {
			return data, nil
		}
		// Kept before pictures were checked: fetched again.
		os.Remove(original)
	}
	data, err := s.Fetch(ctx, url)
	if err != nil {
		return nil, err
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("picture not readable: %w", err)
	}
	if err := writeAtomic(original, data); err != nil {
		return nil, err
	}
	return data, nil
}

func pictureKey(url string, size int) string {
	h := sha256.Sum256(fmt.Appendf(nil, "picture|%s|%d", url, size))
	return hex.EncodeToString(h[:])
}

func (s *Service) cachePath(key string) string {
	return filepath.Join(s.cacheDir, key[:2], key)
}

func (s *Service) albumFor(ctx context.Context, id string, libs store.Libraries) (string, error) {
	kind, rest, ok := strings.Cut(id, "-")
	if ok && (kind == "al" || kind == "mf" || kind == "ar") {
		bare, _, _ := strings.Cut(rest, "_")
		switch kind {
		case "al":
			return bare, nil
		case "mf":
			return s.store.AlbumOf(ctx, bare, libs)
		case "ar":
			return s.store.ArtistCoverAlbum(ctx, bare, libs)
		}
	}
	if _, err := s.store.AlbumCover(ctx, id, libs); err == nil {
		return id, nil
	}
	if albumID, err := s.store.AlbumOf(ctx, id, libs); err == nil {
		return albumID, nil
	}
	return s.store.ArtistCoverAlbum(ctx, id, libs)
}

func (s *Service) load(ctx context.Context, key string, size int, read func() ([]byte, error)) (Image, error) {
	cached := s.cachePath(key)
	if data, err := readAtMost(cached, maxSource); err == nil {
		if kind, err := pictureType(data); err == nil {
			return Image{Data: data, ContentType: kind}, nil
		}
		// Cached before pictures were checked: read again.
		os.Remove(cached)
	}

	select {
	case s.scaling <- struct{}{}:
		defer func() { <-s.scaling }()
	case <-ctx.Done():
		return Image{}, ctx.Err()
	}

	original, err := read()
	if err != nil {
		return Image{}, err
	}
	if _, err := pictureType(original); err != nil {
		return Image{}, err
	}
	data, err := scale(original, size)
	if err != nil {
		return Image{}, err
	}
	kind, err := pictureType(data)
	if err != nil {
		return Image{}, err
	}
	if err := writeAtomic(cached, data); err != nil {
		return Image{}, err
	}
	return Image{Data: data, ContentType: kind}, nil
}

func readSource(src store.CoverSource) ([]byte, error) {
	if src.ImagePath != "" {
		data, err := readAtMost(ondisk.Path(src.LibraryPath, src.ImagePath), maxSource)
		if err == nil {
			// One that is no picture leaves the song's own, if it has one.
			_, err = pictureType(data)
		}
		if err == nil {
			return data, nil
		}
		if src.SongPath == "" {
			return nil, err
		}
	}
	// TagLib reads the picture whole; what it read is held to the same
	// bound as a folder's before going further.
	path := ondisk.Path(src.LibraryPath, src.SongPath)
	data, err := tagedit.FrontCover(path)
	if err == nil && len(data) == 0 {
		// A back cover, say, is better than none.
		data, err = taglib.ReadImage(path)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrNoCover
	}
	if len(data) > maxSource {
		return nil, fmt.Errorf("%w: %d bytes", errNotAPicture, len(data))
	}
	return data, nil
}

// readAtMost reads a file of at most limit bytes, refusing a larger one
// before reading it.
func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if info.Size() > limit {
		return nil, fmt.Errorf("%w: %d bytes", errNotAPicture, info.Size())
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%w: more than %d bytes", errNotAPicture, limit)
	}
	return data, err
}

// scale fits the picture into size x size, upright. Smaller upright
// pictures, and size 0, keep their bytes as they are.
func scale(original []byte, size int) ([]byte, error) {
	if size <= 0 {
		return original, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(original))
	if err != nil {
		return nil, fmt.Errorf("cover not readable: %w", err)
	}
	orientation := exifOrientation(original)
	if orientation == 1 && cfg.Width <= size && cfg.Height <= size {
		return original, nil
	}
	// Decoding takes four bytes a pixel whatever the file's size.
	if cfg.Width*cfg.Height > maxPixels {
		return nil, fmt.Errorf("cover too large to scale: %dx%d", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(original))
	if err != nil {
		return nil, fmt.Errorf("cover not readable: %w", err)
	}
	img = orient(img, orientation)
	iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
	w, h := min(size, iw), min(size, ih)
	if iw > size || ih > size {
		w, h = size, size
		if iw > ih {
			h = max(1, ih*size/iw)
		} else {
			w = max(1, iw*size/ih)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// cacheKey names a scaled cover by its source and the source's version, so
// a new picture never meets an old scaled copy.
func cacheKey(src store.CoverSource, size int) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%s|%s|%d", src.LibraryPath, src.ImagePath, src.SongPath, src.Version, size))
	return hex.EncodeToString(h[:])
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
