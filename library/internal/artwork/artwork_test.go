package artwork

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"
	"time"
)

// pngHeader is the start of a PNG of w x h: all a size check reads.
func pngHeader(w, h uint32) []byte {
	ihdr := make([]byte, 17)
	copy(ihdr, "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:], w)
	binary.BigEndian.PutUint32(ihdr[8:], h)
	ihdr[12], ihdr[13] = 8, 6 // 8 bits, RGBA
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	binary.Write(&b, binary.BigEndian, uint32(13))
	b.Write(ihdr)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	return b.Bytes()
}

func TestAnImageTooLargeIsNotDecoded(t *testing.T) {
	_, err := scale(pngHeader(100_000, 100_000), 300)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("decoded: %v", err)
	}
}

func TestOneLoadServesEveryoneWaitingThoughTheFirstLeaves(t *testing.T) {
	s := New(nil, t.TempDir())
	// No scaling free yet: the first leaves before its load could start.
	s.scaling = make(chan struct{}, 1)
	s.scaling <- struct{}{}
	release := make(chan struct{})
	first, leave := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.cached(first, "abcdef", 0, func() ([]byte, error) {
			<-release
			return withOrientation(t, 1), nil
		})
		done <- err
	}()
	for {
		s.mu.Lock()
		_, started := s.pending["abcdef"]
		s.mu.Unlock()
		if started {
			break
		}
		time.Sleep(time.Millisecond)
	}
	got := make(chan error, 1)
	go func() {
		img, err := s.cached(context.Background(), "abcdef", 0, nil)
		if err == nil && len(img.Data) == 0 {
			err = context.Canceled
		}
		got <- err
	}()
	leave()
	time.Sleep(10 * time.Millisecond)
	<-s.scaling
	close(release)
	if err := <-got; err != nil {
		t.Errorf("the one waiting: %v", err)
	}
	<-done
}
