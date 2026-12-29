package smart

import (
	"errors"
	"testing"
	"time"
)

// What the songs are chosen by is tested on a real database in
// store/smart_test.go; here only what is refused before.
func TestRulesThatCannotRunAreRefused(t *testing.T) {
	for _, rules := range []string{
		`[]`,
		`{}`,
		`{"all": [], "any": []}`,
		`{"all": {}}`,
		`{"all": [{"is": {"nonsense": 1}}]}`,
		`{"all": [{"is": {"title": "a", "album": "b"}}]}`,
		`{"all": [{"is": {"title": "a"}, "isNot": {"title": "b"}}]}`,
		`{"all": [{"frobnicate": {"title": "a"}}]}`,
		// Navidrome refuses these as well.
		`{"all": [{"isMissing": {"loved": true}}]}`,
		`{"all": [{"isMissing": {"lastplayed": true}}]}`,
		`{"all": [{"isMissing": {"releasedate": true}}]}`,
		`{"all": [{"contains": {"albumdateadded": "2020"}}]}`,
		`{"all": [{"contains": {"dateadded": "2020"}}]}`,
		`{"all": [{"inTheLast": {"year": 3}}]}`,
		`{"all": [{"before": {"dateadded": "yesterday"}}]}`,
		`{"all": [{"inTheRange": {"year": [1990]}}]}`,
		`{"all": [{"gt": {"year": "many"}}]}`,
		`{"all": [{"is": {"loved": "perhaps"}}]}`,
		`{"all": [{"inPlaylist": {"name": "x"}}]}`,
		`{"all": [{"all": []}], "limit": -1}`,
		`{"all": [{"all": []}], "refreshDelay": "soon"}`,
		// Rules that choose by nothing, as Navidrome refuses them.
		`{"all": []}`,
		`{"any": []}`,
		`{"all": null}`,
		`{"all": [{"isMissing": {"genre": "perhaps"}}]}`,
		`{"all": [{"isPresent": {"genre": 1}}]}`,
		`{"all": [{"isMissing": {"genre": "true"}}]}`,
		`{"all": [{"inTheLast": {"lastplayed": 30.5}}]}`,
		`{"all": [{"inTheLast": {"lastplayed": -1}}]}`,
		// null is no value, not "", 0 or false.
		`{"all": [{"contains": {"genre": null}}]}`,
		`{"all": [{"is": {"loved": null}}]}`,
		`{"all": [{"isMissing": {"genre": null}}]}`,
		`{"all": [{"inTheRange": {"genre": [null, "Z"]}}]}`,
		`{"all": [{"inTheRange": {"year": [null, 1990]}}]}`,
		`{"all": [{"gt": {"year": null}}]}`,
	} {
		_, err := Parse([]byte(rules))
		var refused *Error
		if !errors.As(err, &refused) {
			t.Errorf("%s: %v", rules, err)
		}
	}
}

func TestRulesAreReadAsNavidromeWritesThem(t *testing.T) {
	c, err := Parse([]byte(`{"All": [{"IS": {"Genre": "Jazz"}}, {"inTheLast": {"DateAdded": "30"}},
		{"is": {"albumtype": "live"}}, {"isMissing": {"genre": true}}, {"inPlaylist": {"id": "p1"}},
		{"any": [{"after": {"lastplayed": "2024-05"}}, {"before": {"dateloved": "2024-05-01T10:00:00Z"}}]}],
		"sort": "-random", "limitPercent": 150, "refreshDelay": "1.5d", "unknownKey": true}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.RefreshDelay != 36*time.Hour {
		t.Errorf("refreshDelay: %v", c.RefreshDelay)
	}
	if limit, _ := c.Limit(10); limit != 10 {
		t.Errorf("a percentage over 100 counts as 100: %d", limit)
	}
	if got := c.Playlists(); len(got) != 1 || got[0] != "p1" {
		t.Errorf("playlists named: %v", got)
	}
}

func TestDurationsTakeDaysAndWeeks(t *testing.T) {
	for in, want := range map[string]time.Duration{"1d": 24 * time.Hour, "2w": 14 * 24 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-1d", "d", "1y"} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("%q taken", in)
		}
	}
}

func TestInTheLastCountsWholeDays(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 30, 0, 0, time.Local)
	want := time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local).UnixMilli()
	if got := startOfDay(now, 1); got != want {
		t.Errorf("in the last day starts %v, want yesterday's midnight", time.UnixMilli(got))
	}
}

func TestIsMissingAndIsPresentGoBothWays(t *testing.T) {
	where := func(rules string) string {
		t.Helper()
		c, err := Parse([]byte(rules))
		if err != nil {
			t.Fatal(err)
		}
		w, _ := c.Where("", time.Now())
		return w.Where
	}
	missing := where(`{"all": [{"isMissing": {"bpm": true}}]}`)
	present := where(`{"all": [{"isPresent": {"bpm": true}}]}`)
	if missing == present {
		t.Fatal("isMissing and isPresent read the same")
	}
	if got := where(`{"all": [{"isMissing": {"bpm": false}}]}`); got != present {
		t.Errorf("isMissing false is not present: %s", got)
	}
	if got := where(`{"all": [{"isPresent": {"bpm": false}}]}`); got != missing {
		t.Errorf("isPresent false is not missing: %s", got)
	}
}
