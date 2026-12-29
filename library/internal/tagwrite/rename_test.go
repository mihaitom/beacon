package tagwrite

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
)

// copyBound is an MP3 whose next write has to go by copy: a tag far
// bigger than a write in place takes, which a new BPM shifts.
func copyBound(t *testing.T) string {
	t.Helper()
	bare := encode(t, "bare.mp3", "-write_id3v2", "0", "-map_metadata", "-1")
	audio, _ := os.ReadFile(bare)
	big := make([]byte, maxInPlace+1024)
	rng := rand.New(rand.NewPCG(7, 8))
	for i := range big {
		big[i] = byte(rng.Uint32())
	}
	tbpm := textFrame("TBPM", "", "82", 4, textStyle{3, true})
	priv := append([]byte("PRIV\x00\x00\x00\x00\x00\x00beacon\x00"), big...)
	putSyncsafe(priv[4:8], len(priv)-10)
	body := append(append(tbpm, priv...), make([]byte, 256)...)
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	putSyncsafe(tag[6:], len(body))
	p := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(p, append(append(tag, body...), audio...), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// renameAs puts f in place of the rename for one test.
func renameAs(t *testing.T, f func(from, to string) error) {
	t.Helper()
	t.Cleanup(func() { rename = fsmove.Rename })
	rename = f
}

// smbRename is the Linux SMB client renaming onto a name the server will
// not replace: it deletes the target, and the second try fails.
func smbRename(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		os.Remove(to)
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.ENOENT}
	}
	return os.Rename(from, to)
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestAWriteByCopyNeverRenamesOntoAFile(t *testing.T) {
	p := copyBound(t)
	renameAs(t, smbRename)
	j := newJournal()
	if res := write(t, j, p, []Field{{BPM, "128"}}, Options{Overwrite: true}); res.InPlace {
		t.Fatal("written in place, which this does not test")
	}
	wantTags(t, p, []Field{{BPM, "128"}})
	if got := leftovers(t, filepath.Dir(p)); !slices.Equal(got, []string{"a.mp3"}) {
		t.Errorf("left %v", got)
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}

func TestAFailedSwapLeavesTheOriginal(t *testing.T) {
	inUse := errors.New("in use")
	for name, refuse := range map[string]func(from, to string) error{
		// The server will not move a file someone else has open.
		"the original stays put": func(from, to string) error {
			if filepath.Ext(to) == ".old" {
				return inUse
			}
			return os.Rename(from, to)
		},
		// The copy cannot take the name: the original goes back.
		"the copy cannot take its name": func(from, to string) error {
			if filepath.Ext(from) == ".tmp" {
				return inUse
			}
			return os.Rename(from, to)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := copyBound(t)
			before, _ := os.ReadFile(p)
			renameAs(t, refuse)
			j := newJournal()
			_, err := Write(context.Background(), j, p, expectOf(t, p), []Field{{BPM, "128"}}, Options{Overwrite: true})
			if !errors.Is(err, inUse) {
				t.Fatalf("err = %v", err)
			}
			if after, _ := os.ReadFile(p); string(after) != string(before) {
				t.Error("the original changed")
			}
			if got := leftovers(t, filepath.Dir(p)); !slices.Equal(got, []string{"a.mp3"}) {
				t.Errorf("left %v", got)
			}
			if len(j.entries) != 0 {
				t.Errorf("%d entries left", len(j.entries))
			}
		})
	}
}

func TestAShortCopyNeverReplacesTheOriginal(t *testing.T) {
	// A share that reports success and keeps less than it was sent.
	t.Cleanup(func() { closeCopy = (*os.File).Close })
	closeCopy = func(f *os.File) error {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		if err := f.Truncate(fi.Size() - 4096); err != nil {
			return err
		}
		return f.Close()
	}
	p := copyBound(t)
	before, _ := os.ReadFile(p)
	j := newJournal()
	_, err := Write(context.Background(), j, p, expectOf(t, p), []Field{{BPM, "128"}}, Options{Overwrite: true})
	if !errors.Is(err, ErrShortCopy) {
		t.Fatalf("err = %v", err)
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("the original changed")
	}
	if got := leftovers(t, filepath.Dir(p)); !slices.Equal(got, []string{"a.mp3"}) {
		t.Errorf("left %v", got)
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}

func TestAnOriginalThatCannotGoBackWaitsForTheNextStart(t *testing.T) {
	p := copyBound(t)
	before, _ := os.ReadFile(p)
	renameAs(t, func(from, to string) error {
		if filepath.Ext(to) == ".old" {
			return os.Rename(from, to)
		}
		return errors.New("the share went away")
	})
	j := newJournal()
	if _, err := Write(context.Background(), j, p, expectOf(t, p), []Field{{BPM, "128"}}, Options{Overwrite: true}); err == nil {
		t.Fatal("no error")
	}
	if len(j.entries) != 1 {
		t.Fatalf("%d entries, want the write's", len(j.entries))
	}

	rename = fsmove.Rename
	if err := Recover(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("the original is not back")
	}
	if got := leftovers(t, filepath.Dir(p)); !slices.Equal(got, []string{"a.mp3"}) {
		t.Errorf("left %v", got)
	}
}

func TestRecoveryAfterAWriteByCopyKeepsAWholeFile(t *testing.T) {
	const temp, backup, at = ".beacon-write-1.tmp", ".beacon-write-1.old", "a.mp3"
	cases := map[string]struct {
		files []string // what a crash left, each holding its own name
		want  string   // what a.mp3 holds after
	}{
		"before the original stepped aside": {[]string{at, temp}, at},
		"with the original aside":           {[]string{backup, temp}, backup},
		"with the copy in its place":        {[]string{at, backup}, at},
		// What a Beacon that renamed onto the name left on SMB.
		"with only the copy left": {[]string{temp}, temp},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range c.files {
				if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			j := newJournal()
			j.Begin(context.Background(), JournalEntry{Path: filepath.Join(dir, at), Temp: filepath.Join(dir, temp)})
			if err := Recover(context.Background(), j, nil); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(filepath.Join(dir, at)); string(got) != c.want {
				t.Errorf("a.mp3 holds %q, want %q", got, c.want)
			}
			if got := leftovers(t, dir); !slices.Equal(got, []string{at}) {
				t.Errorf("left %v", got)
			}
		})
	}
}

// An original waits for its name, and an import or a download took it: neither
// file is lost.
func TestAnOriginalWhoseNameWasTakenGoesBesideIt(t *testing.T) {
	const temp, backup, at = ".beacon-write-1.tmp", ".beacon-write-1.old", "a.mp3"
	dir := t.TempDir()
	for _, f := range []string{at, "a_1.mp3", temp, backup} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	j := newJournal()
	j.Begin(context.Background(), JournalEntry{Path: filepath.Join(dir, at), Temp: filepath.Join(dir, temp)})
	// Told once, and over with that.
	if err := Recover(context.Background(), j, nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("err = %v", err)
	}
	if err := Recover(context.Background(), j, nil); err != nil || len(j.entries) != 0 {
		t.Errorf("err = %v, %d entries", err, len(j.entries))
	}
	for f, want := range map[string]string{at: at, "a_1.mp3": "a_1.mp3", "a_2.mp3": backup} {
		if got, _ := os.ReadFile(filepath.Join(dir, f)); string(got) != want {
			t.Errorf("%s holds %q, want %q", f, got, want)
		}
	}
	if got := leftovers(t, dir); len(got) != 3 {
		t.Errorf("left %v", got)
	}
}

// A start while the share is not mounted yet finds neither file: the
// writes wait for the music, instead of being forgotten with a file torn
// or the original left under its backup name.
func TestAWriteWaitsWhileItsMusicIsOutOfReach(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	root := filepath.Join(base, "music")
	dir := filepath.Join(root, "A")
	os.MkdirAll(dir, 0o755)
	const orig = "0123456789abcdefghij"
	torn := filepath.Join(dir, "torn.flac")
	os.WriteFile(torn, []byte("0123XYZW89abcdefghij"), 0o644) // one run of two through
	os.WriteFile(filepath.Join(dir, ".beacon-write-1.old"), []byte("original"), 0o644)
	j := newJournal()
	j.Begin(ctx, JournalEntry{Path: torn, Runs: []Run{
		{Offset: 4, Old: []byte("4567"), New: []byte("XYZW")},
		{Offset: 15, Old: []byte("fghi"), New: []byte("FGHI")},
	}})
	aside := filepath.Join(dir, "aside.mp3")
	j.Begin(ctx, JournalEntry{Path: aside, Temp: filepath.Join(dir, ".beacon-write-1.tmp")})

	// The mount point there, empty.
	if err := os.Rename(root, filepath.Join(base, "away")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(root, 0o755)
	if err := Recover(ctx, j, []string{root}); !errors.Is(err, ondisk.ErrOutOfReach) {
		t.Errorf("err = %v", err)
	}
	if len(j.entries) != 2 {
		t.Fatalf("%d entries left, want both", len(j.entries))
	}

	os.Remove(root)
	os.Rename(filepath.Join(base, "away"), root)
	if err := Recover(ctx, j, []string{root}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(torn); string(got) != orig {
		t.Errorf("torn.flac holds %q", got)
	}
	if got, _ := os.ReadFile(aside); string(got) != "original" {
		t.Errorf("aside.mp3 holds %q", got)
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}

// A server may report a rename as failed that it made all the same (a
// timeout over SMB): the original must not stay behind its backup name.
func TestAnOriginalMovedAsideDespiteAnErrorIsNotLost(t *testing.T) {
	p := copyBound(t)
	first := true
	renameAs(t, func(from, to string) error {
		err := os.Rename(from, to)
		if first {
			first = false
			return errors.Join(err, errors.New("timed out"))
		}
		return err
	})
	j := newJournal()
	Write(context.Background(), j, p, expectOf(t, p), []Field{{BPM, "128"}}, Options{Overwrite: true})
	rename = fsmove.Rename
	if err := Recover(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("the song is gone: %v", err)
	}
	if got := leftovers(t, filepath.Dir(p)); !slices.Equal(got, []string{"a.mp3"}) {
		t.Errorf("left %v", got)
	}
}
