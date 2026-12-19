package subsonic

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"sync"
)

// getAvatar answers every account with the same placeholder, as Navidrome
// does without Gravatar: Beacon keeps no pictures of people.
func (s *Server) getAvatar(_ context.Context, r *request) (*Response, error) {
	if _, err := r.required("username"); err != nil {
		return nil, err
	}
	r.w.Header().Set("Content-Type", "image/png")
	r.w.Header().Set("Cache-Control", "public, max-age=86400")
	r.w.Write(placeholderAvatar())
	return nil, errAnswered
}

// placeholderAvatar is a head and shoulders, light on grey, drawn once.
var placeholderAvatar = sync.OnceValue(func() []byte {
	const size = 256
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	bg, fg := color.NRGBA{0x5f, 0x63, 0x68, 0xff}, color.NRGBA{0xc4, 0xc7, 0xcc, 0xff}
	inCircle := func(x, y, cx, cy, r int) bool { return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r }
	for y := range size {
		for x := range size {
			c := bg
			if inCircle(x, y, 128, 100, 48) || (y > 160 && inCircle(x, y, 128, 250, 96)) {
				c = fg
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
})
