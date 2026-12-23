package importing

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
)

// overlap: one of two folders is, or is in, the other: as they are named, or
// through mounts of the same disk. An import folder below the music under a
// second name would have every song removed from the library as it is taken
// in.
func overlap(mountInfo, a, b string) bool {
	if either(real(a), real(b)) {
		return true
	}
	table, err := os.ReadFile(mountInfo)
	if err != nil {
		return false
	}
	mounts := parseMounts(string(table))
	diskA, onA := onDisk(mounts, real(a))
	diskB, onB := onDisk(mounts, real(b))
	return diskA != "" && diskA == diskB && either(onA, onB)
}

func either(a, b string) bool { return store.Within(a, b) || store.Within(b, a) }

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// mount is a line of mountinfo: which folder of which disk is where.
type mount struct{ disk, folder, at string }

func parseMounts(table string) []mount {
	var out []mount
	for _, line := range strings.Split(table, "\n") {
		if f := strings.Fields(line); len(f) > 4 {
			out = append(out, mount{disk: f[2], folder: unescape(f[3]), at: unescape(f[4])})
		}
	}
	return out
}

// onDisk is the disk a path is on and its path there. Of mounts over each
// other the last one counts.
func onDisk(mounts []mount, p string) (disk, rel string) {
	best := -1
	for _, m := range mounts {
		if store.Within(p, m.at) && len(m.at) >= best {
			below, _ := filepath.Rel(m.at, p)
			best, disk, rel = len(m.at), m.disk, filepath.Join(m.folder, below)
		}
	}
	return disk, rel
}

// unescape undoes mountinfo's octal escapes: a space is \040.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
