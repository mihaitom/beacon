package artwork

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// withOrientation is a 40x20 JPEG, red on the left and blue on the right,
// carrying an EXIF orientation as a phone writes it.
func withOrientation(t *testing.T, orientation uint16) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 20 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	// TIFF, big endian: header, one IFD entry (0x0112, SHORT, 1, value).
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(tiff[18:], orientation)
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(app1)+2))
	segment = append(segment, app1...)
	b := plain.Bytes()
	return append(append(append([]byte{}, b[:2]...), segment...), b[2:]...)
}

func TestACoverStoredSidewaysIsScaledUpright(t *testing.T) {
	data := withOrientation(t, 6) // turn 90° clockwise to show
	if got := exifOrientation(data); got != 6 {
		t.Fatalf("orientation %d", got)
	}
	out, err := scale(data, 100)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 20 || b.Dy() != 40 {
		t.Fatalf("size %v", b)
	}
	// The left (red) half is now on top.
	if r, _, bl, _ := img.At(10, 5).RGBA(); r < bl {
		t.Fatalf("top is not red")
	}
	if r, _, bl, _ := img.At(10, 35).RGBA(); bl < r {
		t.Fatalf("bottom is not blue")
	}
}

func TestEveryOrientationEndsUpright(t *testing.T) {
	// A 3x2 picture with one marked corner: where it must end up, shown.
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, color.White)
	want := map[int]image.Point{
		1: {0, 0}, 2: {2, 0}, 3: {2, 1}, 4: {0, 1},
		5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2},
	}
	for o, at := range want {
		got := orient(src, o)
		if r, _, _, _ := got.At(at.X, at.Y).RGBA(); r == 0 {
			t.Errorf("orientation %d: corner not at %v", o, at)
		}
	}
}

func TestAPictureWithoutExifIsAsStored(t *testing.T) {
	if got := exifOrientation([]byte{0xff, 0xd8, 0xff, 0xda, 0, 2}); got != 1 {
		t.Fatalf("%d", got)
	}
	if got := exifOrientation([]byte("\x89PNG")); got != 1 {
		t.Fatalf("%d", got)
	}
}
