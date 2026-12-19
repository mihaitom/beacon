package duplicates

import (
	"context"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// remembers matches the songs it is told to, as Chromaprint does for a
// missing song whose fingerprint it kept.
type remembers map[string]bool

func (r remembers) MatchRemembered(_ context.Context, _, b store.DuplicateCandidate) bool {
	return r[b.ID]
}

func suggested(missing store.DuplicateCandidate, added []store.DuplicateCandidate, fp fingerprintCache) []Suggestion {
	return successors(context.Background(), missing, added, fp)
}

func TestASuccessorIsSuggestedByTheDuplicateSearchsRules(t *testing.T) {
	missing := song("old", "a/Song.mp3", "mp3", "Artist", "Song", 200)
	missing.Recording = "rec"
	byRecording := song("rec", "b/Renamed.opus", "opus", "Someone", "Song", 200.5)
	byRecording.Recording = "rec"
	got := suggested(missing, []store.DuplicateCandidate{
		song("mp3", "c/Song.mp3", "mp3", "Artist", "Song", 201),
		song("flac", "c/Song.flac", "flac", "ARTIST", "Söng", 199),
		byRecording,
		song("live", "c/Song (Live).flac", "flac", "Artist", "Song (Live)", 200),
		song("long", "c/Song long.flac", "flac", "Artist", "Song", 260),
		song("other", "c/Other.flac", "flac", "Artist", "Other", 200),
	}, nil)
	want := []Suggestion{{"rec", ReasonRecording}, {"flac", ReasonTags}, {"mp3", ReasonTags}}
	if !slices.Equal(got, want) {
		t.Errorf("suggested %v, want %v", got, want)
	}
}

func TestARetaggedSuccessorIsFoundByARememberedFingerprint(t *testing.T) {
	missing := song("old", "a/Song.mp3", "mp3", "Artist", "Song", 200)
	added := []store.DuplicateCandidate{
		song("retagged", "b/Track 01.flac", "flac", "Unknown", "Track 01", 200.4),
		song("far", "b/Track 02.flac", "flac", "Unknown", "Track 02", 230),
	}
	// Remembered matches the far one too: length still rules it out.
	if got := suggested(missing, added, remembers{"retagged": true, "far": true}); !slices.Equal(got,
		[]Suggestion{{"retagged", ReasonFingerprint}}) {
		t.Errorf("suggested %v", got)
	}
	if got := suggested(missing, added, nil); len(got) != 0 {
		t.Errorf("without fingerprints %v", got)
	}
}
