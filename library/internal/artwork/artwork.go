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
	"net/http"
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
)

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
	if data, err := os.ReadFile(original); err == nil {
		return data, nil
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
	if data, err := os.ReadFile(cached); err == nil {
		return Image{Data: data, ContentType: http.DetectContentType(data)}, nil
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
	data, err := scale(original, size)
	if err != nil {
		return Image{}, err
	}
	if err := writeAtomic(cached, data); err != nil {
		return Image{}, err
	}
	return Image{Data: data, ContentType: http.DetectContentType(data)}, nil
}

func readSource(src store.CoverSource) ([]byte, error) {
	if src.ImagePath != "" {
		data, err := os.ReadFile(ondisk.Path(src.LibraryPath, src.ImagePath))
		if err == nil {
			return data, nil
		}
		if src.SongPath == "" {
			return nil, err
		}
	}
	data, err := taglib.ReadImage(ondisk.Path(src.LibraryPath, src.SongPath))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrNoCover
	}
	return data, nil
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
