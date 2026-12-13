package api

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// mountInfo is where the mounts are read from; a test points it elsewhere.
var mountInfo = "/proc/self/mountinfo"

// mountPoints are the folders something is mounted at. None where the
// system does not say (not Linux): the setup then offers what it always did.
func mountPoints() map[string]bool {
	f, err := os.Open(mountInfo)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) > 4 {
			out[filepath.Clean(unescapeMount(fields[4]))] = true
		}
	}
	return out
}

// unescapeMount undoes mountinfo's octal escapes: a space is \040.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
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
