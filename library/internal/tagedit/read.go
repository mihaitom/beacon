// Package tagedit writes any tag and the front cover into a music file, for
// tagging (docs/plans/tagging.md, "Writing, the risky part"). TagLib writes
// into a copy beside the original; the copy is read back and compared, and
// only then takes the original's place, by tagwrite's rename and journal.
//
// Measured values stay with tagwrite, which changes a few bytes in place.
package tagedit

import (
	"fmt"
	"strings"

	"go.senan.xyz/taglib"
)

// File is what a file's tags hold.
type File struct {
	Tags   map[string][]string // as TagLib keys them, complete
	Fields map[string][]string // by the names Edit.Fields has, only those present
	Images []taglib.ImageDesc
}

const frontCover = "Front Cover"

// Read reads a file's tags.
func Read(path string) (File, error) {
	raw, err := readTags(path)
	if err != nil {
		return File{}, err
	}
	images, err := readImageDescs(path)
	if err != nil {
		return File{}, err
	}
	return File{Tags: raw, Fields: FieldsOf(path, raw), Images: images}, nil
}

// HasFront is whether there is a front cover; a back cover alone is none.
func (f File) HasFront() bool { return frontIndex(f.Images) >= 0 }

// FrontCover is the picture of the front cover, nil without one.
func FrontCover(path string) ([]byte, error) {
	images, err := readImageDescs(path)
	if err != nil {
		return nil, err
	}
	i := frontIndex(images)
	if i < 0 {
		return nil, nil
	}
	return readImage(path, i)
}

// frontIndex is which picture is the front cover, or -1. Where none says
// so, one that does not say what it is counts: MP4 has no types, and many
// taggers write "Other".
func frontIndex(images []taglib.ImageDesc) int {
	for i, img := range images {
		if img.Type == frontCover {
			return i
		}
	}
	for i, img := range images {
		if img.Type == "" || img.Type == "Other" {
			return i
		}
	}
	return -1
}

// guarded turns a panic of the TagLib binding, which it has for a module
// out of memory, into an error: one odd file must not end the library.
func guarded[T any](f func() (T, error)) (out T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("taglib: %v", r)
		}
	}()
	return f()
}

func readTags(path string) (map[string][]string, error) {
	return guarded(func() (map[string][]string, error) { return taglib.ReadTags(path) })
}

func readImageDescs(path string) ([]taglib.ImageDesc, error) {
	p, err := guarded(func() (taglib.Properties, error) { return taglib.ReadProperties(path) })
	return p.Images, err
}

func readImage(path string, index int) ([]byte, error) {
	return guarded(func() ([]byte, error) { return taglib.ReadImageOptions(path, index) })
}

// writeTags sets keys (an empty list removes one); every other stays.
func writeTags(path string, keys map[string][]string) error {
	_, err := guarded(func() (struct{}, error) { return struct{}{}, taglib.WriteTags(path, keys, 0) })
	return err
}

func writeImage(path string, data []byte, index int, kind, description string) error {
	_, err := guarded(func() (struct{}, error) {
		return struct{}{}, taglib.WriteImageOptions(path, data, index, kind, description, "")
	})
	return err
}

func asciiUpper(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, s)
}
