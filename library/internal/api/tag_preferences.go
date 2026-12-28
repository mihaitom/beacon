package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

// settingTagPreferences holds the TagPreferences as JSON.
const settingTagPreferences = "tag_preferences"

// releaseTypes are MusicBrainz' primary and secondary types, in its spelling,
// and Best-of: a compilation of one artist's songs, told apart by connect.
var releaseTypes = []string{
	"Album", "Single", "EP", "Broadcast", "Other",
	"Compilation", "Best-of", "Soundtrack", "Spokenword", "Interview", "Audiobook", "Audio drama", "Live",
	"Remix", "DJ-mix", "Mixtape/Street", "Demo", "Field recording",
}

// maxPreferredCountries is more than anybody ranks by hand.
const maxPreferredCountries = 50

var countryCode = regexp.MustCompile(`^[A-Z]{2}$`)

// TagPreferences order the releases MusicBrainz finds for an album; what
// uses them is connect (core/tag_match.py). A change replaces all three.
type TagPreferences struct {
	// Types and Countries are preferred, the first one most.
	Types      []string `json:"types"`
	AvoidTypes []string `json:"avoidTypes"`
	// Countries are MusicBrainz' codes: ISO 3166-1 and its own, XE for
	// Europe and XW for worldwide among them.
	Countries []string `json:"countries"`
}

// filled has no nil list: the app reads all three as arrays.
func (p TagPreferences) filled() TagPreferences {
	for _, list := range []*[]string{&p.Types, &p.AvoidTypes, &p.Countries} {
		if *list == nil {
			*list = []string{}
		}
	}
	return p
}

func (p TagPreferences) check() error {
	seen := map[string]bool{}
	for _, t := range slices.Concat(p.Types, p.AvoidTypes) {
		if !slices.Contains(releaseTypes, t) {
			return badBody(fmt.Sprintf("no release type: %q", t))
		}
		if seen[t] {
			return badBody(fmt.Sprintf("listed twice: %q", t))
		}
		seen[t] = true
	}
	if len(p.Countries) > maxPreferredCountries {
		return badBody("too many countries")
	}
	for _, c := range p.Countries {
		if !countryCode.MatchString(c) {
			return badBody(fmt.Sprintf("no country code: %q", c))
		}
		if seen[c] {
			return badBody(fmt.Sprintf("listed twice: %q", c))
		}
		seen[c] = true
	}
	return nil
}

func (s *Server) tagPreferences(ctx context.Context) (TagPreferences, error) {
	var p TagPreferences
	kept, err := s.store.Setting(ctx, settingTagPreferences, "{}")
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(kept), &p); err != nil {
		// They only order a list: no reason to lose the other settings.
		s.log.Warn("the tagging preferences cannot be read", "err", err)
		p = TagPreferences{}
	}
	return p.filled(), nil
}

func (s *Server) setTagPreferences(ctx context.Context, p TagPreferences) error {
	kept, err := json.Marshal(p.filled())
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, settingTagPreferences, string(kept))
}
