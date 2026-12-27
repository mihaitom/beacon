package tagging

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/tags"
)

func stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

func suffixOf(p string) string { return strings.ToLower(strings.TrimPrefix(path.Ext(p), ".")) }

// tree is a library's folders as they are on disk, each listed once when
// first asked for, and changed along with the plan.
type tree struct {
	root string
	dirs map[string]map[string]entry
	dev  map[string]uint64
	// one: whether two names in different case are one (is).
	one map[[2]string]bool
}

type entry struct{ dir, regular bool }

func newTree(root string) *tree {
	return &tree{root: root, dirs: map[string]map[string]entry{}, dev: map[string]uint64{}, one: map[[2]string]bool{}}
}

// list is a folder's names, composed; nil where there is none.
func (t *tree) list(dir string) map[string]entry {
	if names, listed := t.dirs[dir]; listed {
		return names
	}
	if dir != "." {
		if e, there := t.list(path.Dir(dir))[path.Base(dir)]; !there || !e.dir {
			t.dirs[dir] = nil
			return nil
		}
	}
	names := namesIn(ondisk.Path(t.root, dir))
	t.dirs[dir] = names
	return names
}

func namesIn(abs string) map[string]entry {
	names := map[string]entry{}
	entries, _ := os.ReadDir(abs)
	for _, e := range entries {
		names[tags.NFC(e.Name())] = entry{dir: e.IsDir(), regular: e.Type().IsRegular()}
	}
	return names
}

func (t *tree) entry(rel string) (entry, bool) {
	e, there := t.list(path.Dir(rel))[path.Base(rel)]
	return e, there
}

// folded is the name among names that differs from name in case at most.
func folded(names map[string]entry, name string) (string, bool) {
	if _, there := names[name]; there {
		return name, true
	}
	found := ""
	for n := range names {
		if strings.EqualFold(n, name) && (found == "" || n < found) {
			found = n
		}
	}
	return found, found != ""
}

// spelled is rel with its folders written as those there are, where the
// disk or the plan has them in another case only: on many shares they are
// the same folder.
func (t *tree) spelled(rel string) string {
	dir := path.Dir(rel)
	if dir == "." {
		return rel
	}
	at := "."
	for _, part := range strings.Split(dir, "/") {
		names := t.list(at)
		if name, there := folded(names, part); there && names[name].dir && t.is(path.Join(at, part), path.Join(at, name)) {
			part = name
		}
		at = path.Join(at, part)
	}
	return path.Join(at, path.Base(rel))
}

// Spelled is a new file's path below root, with its folders written as those
// there are.
func Spelled(root, rel string) string { return newTree(root).spelled(rel) }

// is says whether the names rel and there, which differ in case, are one
// on disk. A folder only planned so far takes them as one.
func (t *tree) is(rel, there string) bool {
	if rel == there {
		return true
	}
	key := [2]string{rel, there}
	if one, known := t.one[key]; known {
		return one
	}
	one := t.compare(rel, there)
	t.one[key] = one
	return one
}

// compare does not go by the inodes: an SMB mount may make them up, another
// one for each way to write the name.
func (t *tree) compare(rel, there string) bool {
	if _, err := lstat(ondisk.Path(t.root, there)); err != nil {
		return true
	}
	if _, listed := t.entry(rel); listed {
		return false // both are there
	}
	_, err := lstat(filepath.Join(ondisk.Path(t.root, path.Dir(there)), path.Base(rel)))
	return err == nil
}

// lstat finds a file by its name in another case too where the disk does; a
// test puts such a disk in its place.
var lstat = os.Lstat

// taken: a file or folder other than from is at rel, in whatever case.
func (t *tree) taken(rel, from string) bool {
	at := path.Dir(rel)
	for d := at; d != "."; d = path.Dir(d) {
		// A file where a folder has to be.
		if e, there := t.entry(d); there && !e.dir {
			return true
		}
	}
	for name := range t.list(at) {
		if strings.EqualFold(name, path.Base(rel)) && path.Join(at, name) != from {
			return true
		}
	}
	return false
}

func (t *tree) move(from, to string) {
	delete(t.list(path.Dir(from)), path.Base(from))
	for d := path.Dir(to); d != "."; d = path.Dir(d) {
		if t.list(d) == nil {
			t.dirs[d] = map[string]entry{}
		}
		t.list(path.Dir(d)) // listed before the folder is added to it
	}
	for d := path.Dir(to); d != "."; d = path.Dir(d) {
		if up := path.Dir(d); t.dirs[up] != nil {
			t.dirs[up][path.Base(d)] = entry{dir: true}
		}
	}
	t.list(path.Dir(to))[path.Base(to)] = entry{regular: true}
}

// beside are the files that go with a song, named like it: "01 Song.lrc",
// "01 Song.en.lrc". One that fits several songs goes with the longest name.
func (t *tree) beside(song string) []string {
	dir, own := path.Dir(song), stem(path.Base(song))
	names := t.list(dir)
	var out []string
	for name, e := range names {
		if e.dir || !strings.HasPrefix(name, own+".") || scanner.AudioSuffixes[suffixOf(name)] {
			continue
		}
		closer := false
		for other, o := range names {
			if s := stem(other); !o.dir && scanner.AudioSuffixes[suffixOf(other)] && len(s) > len(own) && strings.HasPrefix(name, s+".") {
				closer = true
			}
		}
		if !closer {
			out = append(out, path.Join(dir, name))
		}
	}
	slices.Sort(out)
	return out
}

// hasMusic: a folder still holds music besides what the plan brings there.
func (t *tree) hasMusic(dir string, arrived map[string]bool) bool {
	for name, e := range t.list(dir) {
		p := path.Join(dir, name)
		if e.dir {
			if !scanner.SkipDir(name) && t.hasMusic(p, arrived) {
				return true
			}
		} else if !arrived[p] && IsMusic(name) {
			return true
		}
	}
	return false
}

// IsMusic takes in what the scanner does not read: such a file stays, and
// what is beside it is as much its own.
func IsMusic(name string) bool {
	switch s := suffixOf(name); s {
	case "dff", "tak", "tta", "shn", "mka", "mkv", "avi":
		return true
	default:
		return scanner.AudioSuffixes[s]
	}
}

// files are those below a folder, apart from the folders left out and what
// Beacon keeps for itself.
func (t *tree) files(dir string, leftOut func(string) bool) []string {
	var out []string
	for name, e := range t.list(dir) {
		p := path.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".beacon-") || (e.dir && leftOut(p)):
		case e.dir && !scanner.SkipDir(name):
			out = append(out, t.files(p, leftOut)...)
		case !e.dir:
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// device is the disk a folder is on, or will be.
func (t *tree) device(dir string) uint64 {
	if d, known := t.dev[dir]; known {
		return d
	}
	var d uint64
	// Not looked for on disk where the tree has nothing: that reads the
	// whole folder above it, for every new one. A link to a folder is no
	// folder to the tree, but can lead to another disk.
	if _, there := t.entry(dir); there || dir == "." {
		d = deviceAt(ondisk.Path(t.root, dir))
	}
	if d == 0 && dir != "." {
		d = t.device(path.Dir(dir))
	}
	t.dev[dir] = d
	return d
}

func deviceAt(abs string) uint64 {
	if fi, err := os.Stat(abs); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return uint64(st.Dev)
		}
	}
	return 0
}

// readers is how many folders are read at once: over a network share most
// of the time is waiting.
const readers = 16

// read lists folders and those above them ahead of time, several at once.
func (t *tree) read(ctx context.Context, dirs map[string]bool) {
	levels := map[int]map[string]bool{}
	for dir := range dirs {
		for d := dir; d != "."; d = path.Dir(d) {
			depth := strings.Count(d, "/")
			if levels[depth] == nil {
				levels[depth] = map[string]bool{}
			}
			levels[depth][d] = true
		}
	}
	for _, depth := range slices.Sorted(maps.Keys(levels)) {
		var wanted []string
		for d := range levels[depth] {
			if _, listed := t.dirs[d]; listed {
				continue
			}
			if e, there := t.entry(d); there && e.dir {
				wanted = append(wanted, d)
			}
		}
		names, devs := make([]map[string]entry, len(wanted)), make([]uint64, len(wanted))
		var next atomic.Int64
		var wg sync.WaitGroup
		for range min(readers, len(wanted)) {
			wg.Go(func() {
				for ctx.Err() == nil {
					i := int(next.Add(1)) - 1
					if i >= len(wanted) {
						return
					}
					abs := ondisk.Path(t.root, wanted[i])
					names[i], devs[i] = namesIn(abs), deviceAt(abs)
				}
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		for i, d := range wanted {
			t.dirs[d] = names[i]
			if devs[i] != 0 {
				t.dev[d] = devs[i]
			}
		}
	}
}
