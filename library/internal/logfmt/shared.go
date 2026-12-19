package logfmt

import (
	"os"
	"path/filepath"
	"sync"
)

// SharedFile appends to connect's log file (connect/core/paths.py,
// log_file), which the log view in Beacon's settings reads. connect owns
// it and rotates it, renaming it to `.1`: before each line the name is
// looked at again, and a new file there is opened, so at most one line
// lands in the old one.
type SharedFile struct {
	path string
	mu   sync.Mutex
	f    *os.File
}

// OpenShared opens path for appending, making its folder if need be.
func OpenShared(path string) (*SharedFile, error) {
	s := &SharedFile{path: path}
	if err := s.open(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SharedFile) open() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	// O_APPEND: each write lands at the end, whatever connect wrote since.
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if s.f != nil {
		s.f.Close()
	}
	s.f = f
	return nil
}

func (s *SharedFile) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if named, err := os.Stat(s.path); err != nil || !s.isOpen(named) {
		if err := s.open(); err != nil {
			return 0, err
		}
	}
	return s.f.Write(p)
}

func (s *SharedFile) isOpen(named os.FileInfo) bool {
	open, err := s.f.Stat()
	return err == nil && os.SameFile(open, named)
}

// Close closes the file.
func (s *SharedFile) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Close()
}
