package tagedit

import (
	"errors"
	"maps"
	"slices"
)

// credits are names and their ids, which only make sense all together.
var credits = map[string]bool{"artists": true, "albumartists": true, "mb_artist": true, "mb_albumartist": true}

// Fitted is a field that was changed to what the format holds.
type Fitted struct {
	Field string
	// Values are what is written now, nil where the field is left alone.
	Values []string
}

// Fit makes the fields named in loose, which nobody typed, hold what the
// format can: of several values the first, and nothing where that would be
// half a credit, or where it cannot hold even one. What does not fit among
// the others is left for Prepare to refuse.
func Fit(path string, current, fields map[string][]string, loose []string) (map[string][]string, []Fitted) {
	out := maps.Clone(fields)
	var changed []Fitted
	note := func(field string, values []string) {
		if i := slices.IndexFunc(changed, func(f Fitted) bool { return f.Field == field }); i >= 0 {
			changed[i].Values = values
		} else {
			changed = append(changed, Fitted{field, values})
		}
	}
	for {
		_, err := Result(path, current, Edit{Fields: out})
		var bad *FieldError
		if !errors.As(err, &bad) || !slices.Contains(loose, bad.Field) {
			return out, changed
		}
		values, there := out[bad.Field]
		switch {
		case !there:
			return out, changed
		case credits[bad.Field] && len(values) > 0:
			// The old names would stand beside the new artist.
			out[bad.Field] = []string{}
			note(bad.Field, []string{})
		case len(values) > 1:
			out[bad.Field] = values[:1:1]
			note(bad.Field, out[bad.Field])
		default:
			delete(out, bad.Field)
			note(bad.Field, nil)
		}
	}
}
