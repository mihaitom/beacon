package api

import (
	"net/http"
	"os"
)

// audioFile answers with the file itself in place of JSON.
type audioFile struct{ path string }

// serve sends it with Range, as a player skips to where it starts.
func (f audioFile) serve(w http.ResponseWriter, r *http.Request) error {
	file, err := os.Open(f.path)
	if err != nil {
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), file)
	return nil
}

// importAudio is GET /import/songs/{id}/audio: a song that waits in the
// import folder, to listen to before it is added.
func (s *Server) importAudio(r *http.Request, _ *caller) (any, error) {
	if s.imports != nil {
		if path, _, ok := s.imports.SongPath(r.PathValue("id")); ok {
			return audioFile{path}, nil
		}
	}
	return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
}
