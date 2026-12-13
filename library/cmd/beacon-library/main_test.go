package main

import (
	"path/filepath"
	"testing"
)

// Nothing about the library comes from the environment any more: the
// prototype's variables are ignored, the image's defaults hold, and the
// flags are for running it outside the image.
func TestTheLibraryTakesNothingFromTheEnvironment(t *testing.T) {
	for _, v := range []string{"LIBRARY_MUSIC_FOLDER", "LIBRARY_DATA_DIR", "LIBRARY_ADDRESS", "LIBRARY_PORT"} {
		t.Setenv(v, "/elsewhere")
	}
	t.Setenv("CONNECT_DATA_DIR", "")
	cfg, err := loadConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.musicFolder != "/music" || cfg.dataDir != "/data" || cfg.address != "127.0.0.1:7072" {
		t.Errorf("%+v", cfg)
	}

	// connect's data folder is the library's too, in the image as outside.
	t.Setenv("CONNECT_DATA_DIR", "/srv/beacon")
	if cfg, _ := loadConfig(nil); cfg.dataDir != "/srv/beacon" {
		t.Errorf("data %s", cfg.dataDir)
	}

	cfg, err = loadConfig([]string{"-music", "music", "-data", "/tmp/d", "-listen", "127.0.0.1:9"})
	if err != nil {
		t.Fatal(err)
	}
	if abs, _ := filepath.Abs("music"); cfg.musicFolder != abs || cfg.dataDir != "/tmp/d" || cfg.address != "127.0.0.1:9" {
		t.Errorf("%+v", cfg)
	}
	if _, err := loadConfig([]string{"-user", "x"}); err == nil {
		t.Error("an unknown flag was taken")
	}
}
