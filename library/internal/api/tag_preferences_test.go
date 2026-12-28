package api

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestTagPreferences(t *testing.T) {
	e := newEnv(t)
	none := TagPreferences{Types: []string{}, AvoidTypes: []string{}, Countries: []string{}}
	get := func() Settings {
		t.Helper()
		status, got := as[Settings](e, http.MethodGet, "/settings", admin, adminPw, "")
		if status != http.StatusOK {
			t.Fatalf("GET: %d", status)
		}
		return got
	}
	if got := get(); !reflect.DeepEqual(got.TagPreferences, none) {
		t.Errorf("at first %+v", got.TagPreferences)
	}

	want := TagPreferences{Types: []string{"EP", "Album", "Best-of"}, AvoidTypes: []string{"Mixtape/Street"}, Countries: []string{"XE", "DE"}}
	body := `{"tagPreferences": {"types": ["EP", "Album", "Best-of"], "avoidTypes": ["Mixtape/Street"], "countries": ["XE", "DE"]}}`
	if _, got := as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, body); !reflect.DeepEqual(got.TagPreferences, want) || !got.ExternalInfo {
		t.Errorf("answered %+v", got)
	}

	// Neither setting touches the other.
	as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, `{"externalInfo": false}`)
	if got := get(); !reflect.DeepEqual(got.TagPreferences, want) || got.ExternalInfo {
		t.Errorf("after another change %+v", got)
	}

	var many []string
	for i := range maxPreferredCountries + 1 {
		many = append(many, fmt.Sprintf(`"%c%c"`, 'A'+i/26, 'A'+i%26))
	}
	for _, bad := range []string{
		`{"types": ["Vinyl"]}`,
		`{"avoidTypes": ["live"]}`,
		`{"types": ["Live", "Live"]}`,
		`{"types": ["Live"], "avoidTypes": ["Live"]}`,
		`{"countries": ["de"]}`,
		`{"countries": ["DEU"]}`,
		`{"countries": ["DE", "DE"]}`,
		`{"countries": [` + strings.Join(many, ",") + `]}`,
	} {
		if status, got := as[Error](e, http.MethodPatch, "/settings", admin, adminPw, `{"externalInfo": true, "tagPreferences": `+bad+`}`); status != http.StatusBadRequest || got.Key != KeyBadBody {
			t.Errorf("%s: %d %+v", bad, status, got)
		}
	}
	if status, _ := as[Error](e, http.MethodPatch, "/settings", member, memberPw, `{"tagPreferences": {}}`); status != http.StatusForbidden {
		t.Errorf("a member changed them: %d", status)
	}
	if got := get(); !reflect.DeepEqual(got.TagPreferences, want) || got.ExternalInfo {
		t.Errorf("a refused change left %+v", got)
	}

	if _, got := as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, `{"tagPreferences": {}}`); !reflect.DeepEqual(got.TagPreferences, none) {
		t.Errorf("emptied: %+v", got.TagPreferences)
	}
}

func TestUnreadableTagPreferencesAreNone(t *testing.T) {
	e := newEnv(t)
	if err := e.store.SetSetting(t.Context(), settingTagPreferences, "not JSON"); err != nil {
		t.Fatal(err)
	}
	if status, got := as[Settings](e, http.MethodGet, "/settings", admin, adminPw, ""); status != http.StatusOK || len(got.TagPreferences.Types) != 0 {
		t.Errorf("%d %+v", status, got)
	}
}
