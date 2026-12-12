// Package artwork serves covers: the album's image file or the picture
// embedded in a song, scaled to the size asked and kept on disk scaled.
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

// Service finds and scales covers.
type Service struct {
	store    *store.Store
	cacheDir string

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
func (s *Service) Get(ctx context.Context, id string, size int, libs store.Libraries) (Image, error) {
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
	key := cacheKey(src, size)

	// One scaling per cover and size at a time; the others wait for it.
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
	c := &call{done: make(chan struct{})}
	s.pending[key] = c
	s.mu.Unlock()

	c.img, c.err = s.load(ctx, key, src, size)
	close(c.done)
	s.mu.Lock()
	delete(s.pending, key)
	s.mu.Unlock()
	return c.img, c.err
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

func (s *Service) load(ctx context.Context, key string, src store.CoverSource, size int) (Image, error) {
	cached := filepath.Join(s.cacheDir, key[:2], key)
	if data, err := os.ReadFile(cached); err == nil {
		return Image{Data: data, ContentType: http.DetectContentType(data)}, nil
	}

	select {
	case s.scaling <- struct{}{}:
		defer func() { <-s.scaling }()
	case <-ctx.Done():
		return Image{}, ctx.Err()
	}

	original, err := readSource(src)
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
