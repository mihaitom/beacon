package tagedit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"go.senan.xyz/taglib"
)

// ErrCheck: the copy did not read back as planned. The original was not
// touched.
var ErrCheck = errors.New("the written copy is not as planned")

// Edit is what to change. An empty list removes a field or key.
type Edit struct {
	Fields map[string][]string // by the names in specs and numbers
	Raw    map[string][]string // by TagLib key, for undo; not both for one key
	Cover  *Cover              // nil: untouched
}

// Cover is a new front cover; empty Data removes the one there.
type Cover struct {
	Data []byte
	// Undo allows any kind of picture, as what is put back may have been
	// neither JPEG nor PNG.
	Undo bool
	// All removes every picture that would count as the front cover, not only
	// the first: of several that do not say what they are, the next would
	// take its place.
	All bool
	// More are put in after it: what a removal of all took out.
	More []Picture
}

// Picture is an embedded picture beside the front cover.
type Picture struct {
	Data              []byte
	Type, Description string
}

// Options for a write.
type Options struct {
	// Hardlinks allows writing a file with other names, which then keep the
	// old version.
	Hardlinks bool
}

// Prepared is a checked copy waiting to take its original's place. Either
// Commit or Discard has to follow, or it lies there until the next start.
type Prepared struct {
	// Changed is false when the file has all of it already; Commit then
	// does nothing.
	Changed bool
	// Before and After are the TagLib keys that change, all of them in
	// both; one the file lacks has a nil list, so Edit{Raw: Before} undoes
	// the write.
	Before, After map[string][]string
	CoverChanged  bool
	CoverBefore   []byte    // nil without one
	CoverMore     []Picture // removed with it, see Cover.All

	path   string
	expect tagwrite.Expect
	opts   Options
	copy   *tagwrite.Copy
	result *tagwrite.Result
}

// Prepare writes the edit into a checked copy beside the file. The original
// is untouched until Commit.
func Prepare(ctx context.Context, j tagwrite.Journal, path string, expect tagwrite.Expect, e Edit, o Options) (_ *Prepared, err error) {
	defer caught(&err)
	fam, err := familyOf(path)
	if err != nil {
		return nil, err
	}
	fi, err := look(path, expect)
	if err != nil {
		return nil, err
	}
	// Whatever went wrong with a file someone else wrote meanwhile, that is
	// the reason.
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			if _, lookErr := look(path, expect); errors.Is(lookErr, tagwrite.ErrChanged) {
				err = lookErr
			}
		}
	}()

	current, err := readTags(path)
	if err != nil {
		return nil, err
	}
	after, err := Result(path, current, e)
	if err != nil {
		return nil, err
	}
	p := &Prepared{path: path, expect: expect, opts: o, Before: map[string][]string{}, After: map[string][]string{}}
	keys := changedKeys(current, after)
	for _, k := range keys {
		p.Before[k], p.After[k] = slices.Clone(current[k]), slices.Clone(after[k])
	}
	pictures, err := readPictures(path)
	if err != nil {
		return nil, err
	}
	cover := coverPlan{want: pictures}
	if e.Cover != nil {
		if cover, err = planCover(path, fam, pictures, *e.Cover); err != nil {
			return nil, err
		}
	}
	p.CoverChanged = cover.changed
	if cover.changed && cover.old {
		if p.CoverBefore, err = readImage(path, cover.index); err != nil {
			return nil, err
		}
	}
	for _, i := range cover.with {
		data, err := readImage(path, i)
		if err != nil {
			return nil, err
		}
		p.CoverMore = append(p.CoverMore, Picture{data, pictures[i].Type, pictures[i].Description})
	}
	p.Changed = len(keys) > 0 || cover.changed
	if !p.Changed {
		return p, nil
	}

	if tagwrite.Links(fi) > 1 && !o.Hardlinks {
		return nil, tagwrite.ErrHardlinked
	}
	shown := maps.Clone(after)
	maps.Copy(shown, current)
	before, err := readContent(path, shown)
	if err != nil {
		return nil, tagwrite.AsBroken(path, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	copied, err := newCopy(ctx, j, path, fi)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, copied.Discard(context.WithoutCancel(ctx)))
		}
	}()
	defer caught(&err) // before the copy is discarded
	attach, err := detachRest(copied.Name(), path)
	if err != nil {
		return nil, err
	}
	if err := writeInto(copied.Name(), fam, current, after, keys, len(pictures), cover); err != nil {
		return nil, err
	}
	if err := attach(); err != nil {
		return nil, err
	}
	if strings.EqualFold(filepath.Ext(path), ".mp3") {
		if err := restoreMP3(copied.Name(), path, after, keys); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := check(copied.Name(), after, cover, before, shown); err != nil {
		return nil, err
	}
	if err := finish(copied, fi); err != nil {
		return nil, err
	}
	if _, err := look(path, expect); err != nil {
		return nil, err
	}
	p.copy = copied
	return p, nil
}

// caught turns a panic into an error: one odd file fails its change, and does
// not end the library, which would try it again after every start.
func caught(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("the file could not be taken apart: %v", r)
	}
}

// look is the file as it should be: a regular one, as the caller read it.
func look(path string, expect tagwrite.Expect) (os.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, unsupported("not a regular file")
	}
	return fi, tagwrite.CheckSame(fi, expect)
}

// newCopy is the file copied as it is. It keeps the extension, by which
// TagLib tells most formats, as the scan does with the original.
func newCopy(ctx context.Context, j tagwrite.Journal, path string, fi os.FileInfo) (_ *tagwrite.Copy, err error) {
	// Opened for writing although only read: a file that may not be written
	// is not replaced either.
	from, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, syscall.EROFS) {
			return nil, tagwrite.ErrReadOnly
		}
		return nil, err
	}
	defer from.Close()
	c, to, err := tagwrite.NewCopy(ctx, j, path, filepath.Ext(path))
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(to, from)
	err = errors.Join(err, to.Close())
	if err == nil && n != fi.Size() {
		err = tagwrite.ErrChanged
	}
	if err != nil {
		return nil, errors.Join(err, c.Discard(context.WithoutCancel(ctx)))
	}
	return c, nil
}

// finish puts the checked copy on the disk, with the original's attributes.
func finish(c *tagwrite.Copy, fi os.FileInfo) error {
	f, err := os.OpenFile(c.Name(), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	written, err := f.Stat()
	if err != nil {
		return err
	}
	return c.Finish(f, fi, written.Size())
}

func writeInto(path string, fam family, current, after map[string][]string, keys []string, pictures int, cover coverPlan) error {
	set := map[string][]string{}
	for _, k := range keys {
		set[k] = after[k]
	}
	if fam == asf {
		return writeASF(path, set, after, pictures, cover)
	}
	if len(set) > 0 {
		restore := func() error { return nil }
		if fam == mp4 {
			var err error
			if restore, err = freeformNames(path, current, keys); err != nil {
				return err
			}
		}
		if err := writeTags(path, set); err != nil {
			return err
		}
		if err := restore(); err != nil {
			return err
		}
	}
	return cover.write(path)
}

// writeASF: every time TagLib saves a WMA file, the first of several values
// goes behind the others, and the first of several pictures too.
func writeASF(path string, set, after map[string][]string, pictures int, cover coverPlan) error {
	if err := cover.write(path); err != nil { // one picture at most, see planCover
		return err
	}
	for k, v := range after {
		if n := len(v); n > 1 {
			set[k] = append([]string{v[n-1]}, v[:n-1]...)
		}
	}
	if len(set) == 0 {
		return nil
	}
	if !cover.changed {
		// As many saves as pictures bring them back into their order.
		for range pictures - 1 {
			if err := writeTags(path, nil); err != nil {
				return err
			}
		}
	}
	return writeTags(path, set)
}

func check(path string, want map[string][]string, cover coverPlan, before *content, shown map[string][]string) error {
	got, err := readTags(path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCheck, err)
	}
	for _, m := range []map[string][]string{got, want} {
		// An empty value says as much as none, and not every format keeps it.
		for k, v := range m {
			if v = slices.DeleteFunc(slices.Clone(v), func(s string) bool { return s == "" }); len(v) == 0 {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		k := changedKeys(got, want)[0]
		return fmt.Errorf("%w: %s reads %q instead of %q", ErrCheck, fieldName(k), got[k], want[k])
	}
	gotPictures, err := readPictures(path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCheck, err)
	}
	pictures := cover.want
	if cover.several && strings.EqualFold(filepath.Ext(path), ".wma") {
		// Every save turns their order, see writeASF.
		gotPictures, pictures = inAnyOrder(gotPictures), inAnyOrder(pictures)
	}
	if !slices.Equal(gotPictures, pictures) {
		return fmt.Errorf("%w: the pictures are not the ones expected", ErrCheck)
	}
	after, err := readContent(path, shown)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCheck, err)
	}
	if cover.changed {
		// An MP3 can have a second front cover in an APE tag. TagLib replaces or
		// removes it with the one shown, or the old one would still turn up.
		maps.DeleteFunc(before.kept, func(name string, _ int) bool { return strings.HasPrefix(name, "APE "+apeFront+" ") })
	}
	return before.compare(after)
}

// picture is an embedded picture, comparable.
type picture struct {
	taglib.ImageDesc
	sum [sha256.Size]byte
}

func inAnyOrder(pictures []picture) []picture {
	return slices.SortedFunc(slices.Values(pictures), func(a, b picture) int { return bytes.Compare(a.sum[:], b.sum[:]) })
}

func readPictures(path string) ([]picture, error) {
	descs, err := readImageDescs(path)
	if err != nil {
		return nil, err
	}
	var out []picture
	for i, d := range descs {
		data, err := readImage(path, i)
		if err != nil {
			return nil, err
		}
		out = append(out, picture{d, sha256.Sum256(data)})
	}
	return out, nil
}

// coverPlan is what becomes of the pictures: the one at index is written,
// or removed without data.
type coverPlan struct {
	changed     bool
	old         bool // there is one at index already
	index       int
	data        []byte
	kind        string
	description string
	want        []picture // after the write
	with        []int     // the others removed, for Cover.All
	more        []Picture // put in behind
	several     bool      // more than one is removed or put in
}

func (p coverPlan) write(path string) error {
	if !p.changed {
		return nil
	}
	if len(p.with) > 0 {
		// Looked for each time, as a save may turn their order.
		for range len(p.with) + 1 {
			images, err := readImageDescs(path)
			if err != nil {
				return err
			}
			if err := writeImage(path, nil, frontIndex(images), "", ""); err != nil {
				return err
			}
		}
		return nil
	}
	if err := writeImage(path, p.data, p.index, p.kind, p.description); err != nil {
		return err
	}
	for i, m := range p.more {
		if err := writeImage(path, m.Data, len(p.want)-len(p.more)+i, m.Type, m.Description); err != nil {
			return err
		}
	}
	return nil
}

// asKept is a picture as the format gives it back.
func asKept(fam family, data []byte, kind, description string) picture {
	mime := imageType(data)
	switch fam {
	case mp4: // knows neither
		kind, description = "", ""
		if mime == "" {
			mime = "image/" // how a kind it does not know reads back
		}
	case ape:
		mime = ""
	}
	return picture{taglib.ImageDesc{Type: kind, Description: description, MIMEType: mime}, sha256.Sum256(data)}
}

// maxFLACPicture is what a FLAC block holds; TagLib would write a longer one
// with a wrong length, and the audio would not be found any more.
const maxFLACPicture = 1<<24 - 1

func planCover(path string, fam family, pictures []picture, c Cover) (coverPlan, error) {
	refuse := func(reason string) (coverPlan, error) { return coverPlan{}, &FieldError{"cover", reason} }
	descs := make([]taglib.ImageDesc, len(pictures))
	for i, p := range pictures {
		descs[i] = p.ImageDesc
	}
	at := frontIndex(descs)
	p := coverPlan{old: at >= 0, index: at, want: pictures}
	if len(c.Data) == 0 {
		if at < 0 {
			return p, nil
		}
		if c.All {
			for i, d := range descs {
				if i != at && frontIndex([]taglib.ImageDesc{d}) >= 0 {
					p.with = append(p.with, i)
				}
			}
			p.changed, p.several, p.want = true, len(p.with) > 0, nil
			for i, picture := range pictures {
				if i != at && !slices.Contains(p.with, i) {
					p.want = append(p.want, picture)
				}
			}
			return p, nil
		}
		// It would be the front cover from then on, and an undo would put
		// the old one over it.
		if frontIndex(slices.Delete(descs, at, at+1)) >= 0 {
			return refuse("another picture would take its place")
		}
		p.changed = true
		p.want = slices.Delete(slices.Clone(pictures), at, at+1)
		return p, nil
	}

	mime := imageType(c.Data)
	if mime != "image/jpeg" && mime != "image/png" && !c.Undo {
		return refuse("neither JPEG nor PNG")
	}
	p.data, p.kind = c.Data, frontCover
	if at >= 0 {
		if pictures[at].sum == sha256.Sum256(c.Data) {
			return p, nil
		}
		p.description = pictures[at].Description
		if pictures[at].Type != "" {
			p.kind = pictures[at].Type
		}
	} else {
		p.index = len(pictures)
	}
	// Put behind the others by an undo, it does not matter which is where.
	behind := c.Undo && at < 0
	if fam == asf && !behind && (len(pictures) > 1 || len(pictures) == 1 && at < 0) {
		return refuse("WMA files keep several pictures in no order")
	}
	if strings.EqualFold(filepath.Ext(path), ".flac") && 32+len(mime)+len(p.description)+len(c.Data) > maxFLACPicture {
		return refuse("larger than the 16 MiB a FLAC file holds")
	}
	p.changed = true
	written := asKept(fam, c.Data, p.kind, p.description)
	p.want = slices.Clone(pictures)
	if p.index < len(pictures) {
		p.want[p.index] = written
	} else {
		p.want = append(p.want, written)
	}
	p.more, p.several = c.More, len(c.More) > 0 || behind && len(pictures) > 0
	for _, m := range c.More {
		p.want = append(p.want, asKept(fam, m.Data, m.Type, m.Description))
	}
	return p, nil
}

func imageType(data []byte) string {
	if t := http.DetectContentType(data); strings.HasPrefix(t, "image/") {
		return t
	}
	return ""
}

// Commit puts the copy in the original's place, unless someone else wrote
// the original since (ErrChanged). After an error the original is as it was
// and the copy gone, or both wait for tagwrite.Recover.
func (p *Prepared) Commit(ctx context.Context) (tagwrite.Result, error) {
	if p.result != nil {
		return *p.result, nil
	}
	if !p.Changed {
		return tagwrite.Result{ModTime: p.expect.ModTime, Size: p.expect.Size}, nil
	}
	if p.copy == nil {
		return tagwrite.Result{}, errors.New("this edit was given up")
	}
	res, err := swap(ctx, p.copy, p.path, p.expect, p.opts.Hardlinks)
	if err != nil {
		p.copy = nil
		return tagwrite.Result{}, err
	}
	p.result = &res
	return res, nil
}

func swap(ctx context.Context, c *tagwrite.Copy, path string, expect tagwrite.Expect, hardlinks bool) (tagwrite.Result, error) {
	// From here on it is done or undone as a whole.
	whole := context.WithoutCancel(ctx)
	err := ctx.Err()
	if err == nil {
		var fi os.FileInfo
		if fi, err = look(path, expect); err == nil && tagwrite.Links(fi) > 1 && !hardlinks {
			err = tagwrite.ErrHardlinked
		}
	}
	copied, statErr := os.Lstat(c.Name())
	if err = errors.Join(err, statErr); err == nil {
		err = c.Swap(whole, expect)
	}
	fi, statErr := os.Lstat(path)
	// An error after the copy took the name is only the journal's, whose
	// entry the next start clears: the file is written all the same.
	inPlace := err != nil && copied != nil && statErr == nil &&
		fi.Size() == copied.Size() && fi.ModTime().Equal(copied.ModTime()) && tagwrite.CheckSame(fi, expect) != nil
	if err != nil && !inPlace {
		return tagwrite.Result{}, errors.Join(err, c.Discard(whole))
	}
	if statErr != nil {
		return tagwrite.Result{}, statErr
	}
	return tagwrite.Result{Written: true, ModTime: fi.ModTime(), Size: fi.Size()}, nil
}

// Discard gives the copy up. Safe after Commit, and more than once.
func (p *Prepared) Discard(ctx context.Context) error {
	if p.copy == nil {
		return nil
	}
	if err := p.copy.Discard(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	p.copy = nil
	return nil
}

// PrepareImage is Prepare for an existing image file: its next content in
// a checked copy, to be put in its place by Commit.
func PrepareImage(ctx context.Context, j tagwrite.Journal, path string, expect tagwrite.Expect, c Cover, o Options) (*Prepared, error) {
	fi, err := look(path, expect)
	if err != nil {
		return nil, err
	}
	if len(c.Data) == 0 || imageType(c.Data) == "" && !c.Undo {
		return nil, &FieldError{"cover", "not a picture"}
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, syscall.EROFS) {
			return nil, tagwrite.ErrReadOnly
		}
		return nil, err
	}
	old, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	p := &Prepared{path: path, expect: expect, opts: o, Before: map[string][]string{}, After: map[string][]string{}}
	if bytes.Equal(old, c.Data) {
		return p, nil
	}
	p.Changed, p.CoverChanged, p.CoverBefore = true, true, old
	if tagwrite.Links(fi) > 1 && !o.Hardlinks {
		return nil, tagwrite.ErrHardlinked
	}
	copied, tmp, err := tagwrite.NewCopy(ctx, j, path, "")
	if err != nil {
		return nil, err
	}
	if _, err = tmp.Write(c.Data); err == nil {
		err = copied.Finish(tmp, fi, int64(len(c.Data)))
	}
	if err == nil {
		_, err = look(path, expect) // what was read is what is replaced
	}
	if err != nil {
		tmp.Close()
		return nil, errors.Join(err, copied.Discard(context.WithoutCancel(ctx)))
	}
	p.copy = copied
	return p, nil
}
