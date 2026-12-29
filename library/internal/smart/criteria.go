// Package smart reads a smart playlist's rules and turns them into SQL.
//
// The rules are Navidrome's JSON (its model/criteria), so the editor
// Beacon already has for Navidrome works unchanged and an .nsp file reads
// the same. The JSON is kept as it came; this package only reads it.
//
// Where it differs from Navidrome: text compares ignore case for is and
// isNot too (Navidrome's are exact there, its LIKE is not), as Beacon's
// preview in the editor does.
package smart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Error is rules that cannot be run, worded for whoever wrote them.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errorf(format string, args ...any) error { return &Error{fmt.Sprintf(format, args...)} }

// Criteria are parsed rules.
type Criteria struct {
	root         node
	sorts        []sortKey
	limit        int
	limitPercent int
	offset       int
	// RefreshDelay is how long a result is kept; 0 for the default.
	RefreshDelay time.Duration
}

// node is a group (children) or a rule (op).
type node struct {
	any      bool
	children []node
	op       string
	name     string
	value    json.RawMessage
}

// sortKey is one sort field: the columns it orders by, all in its direction.
type sortKey struct {
	columns []string
	desc    bool
}

// Parse reads rules and checks that every one of them can run.
func Parse(raw []byte) (*Criteria, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, errorf("the rules are not a JSON object")
	}
	keys := lowerKeys(top)
	c := &Criteria{}
	var err error
	if c.root, err = parseGroup(keys); err != nil {
		return nil, err
	}
	if len(c.root.children) == 0 {
		// As Navidrome: rules that choose by nothing are a mistake, not
		// every song.
		return nil, errorf("there are no rules")
	}
	if c.sorts, err = parseSort(keys["sort"], keys["order"]); err != nil {
		return nil, err
	}
	if c.limit, err = intKey(keys, "limit"); err != nil {
		return nil, err
	}
	if c.limitPercent, err = intKey(keys, "limitpercent"); err != nil {
		return nil, err
	}
	c.limitPercent = min(max(c.limitPercent, 0), 100)
	if c.offset, err = intKey(keys, "offset"); err != nil {
		return nil, err
	}
	if v, ok := keys["refreshdelay"]; ok && string(v) != "null" {
		var s string
		if json.Unmarshal(v, &s) != nil {
			return nil, errorf("refreshDelay is not a duration")
		}
		if c.RefreshDelay, err = ParseDuration(s); err != nil {
			return nil, err
		}
	}
	// Checks every rule's field, operator and value, which only building
	// the SQL does.
	if _, err := c.Where("", time.Now()); err != nil {
		return nil, err
	}
	return c, nil
}

func lowerKeys(m map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = v
	}
	return out
}

func intKey(keys map[string]json.RawMessage, key string) (int, error) {
	v, ok := keys[key]
	if !ok || string(v) == "null" {
		return 0, nil
	}
	var f float64
	if json.Unmarshal(v, &f) != nil || f < 0 || f != math.Trunc(f) {
		return 0, errorf("%s is not a whole number", key)
	}
	return int(f), nil
}

// parseGroup reads {"all": [...]} or {"any": [...]}, exactly one of them.
func parseGroup(keys map[string]json.RawMessage) (node, error) {
	all, hasAll := keys["all"]
	anyOf, hasAny := keys["any"]
	if hasAll == hasAny {
		return node{}, errorf("a group needs exactly one of all or any")
	}
	list := all
	if hasAny {
		list = anyOf
	}
	var items []json.RawMessage
	if err := json.Unmarshal(list, &items); err != nil {
		return node{}, errorf("all and any take a list of rules")
	}
	g := node{any: hasAny}
	for _, item := range items {
		child, err := parseNode(item)
		if err != nil {
			return node{}, err
		}
		g.children = append(g.children, child)
	}
	return g, nil
}

func parseNode(raw json.RawMessage) (node, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return node{}, errorf("a rule is an object with one operator")
	}
	keys := lowerKeys(m)
	if _, ok := keys["all"]; ok {
		return parseGroup(keys)
	}
	if _, ok := keys["any"]; ok {
		return parseGroup(keys)
	}
	if len(keys) != 1 {
		return node{}, errorf("a rule has exactly one operator")
	}
	for op, inner := range keys {
		var fm map[string]json.RawMessage
		if err := json.Unmarshal(inner, &fm); err != nil || len(fm) != 1 {
			return node{}, errorf("%s takes exactly one field", op)
		}
		for name, value := range fm {
			return node{op: op, name: strings.ToLower(name), value: value}, nil
		}
	}
	panic("unreachable")
}

// parseSort reads "-playcount,title" and order. Navidrome skips a field
// it does not know; so does this, and with none left sorts by title.
func parseSort(sortRaw, orderRaw json.RawMessage) ([]sortKey, error) {
	var sortStr, order string
	if len(sortRaw) > 0 && string(sortRaw) != "null" && json.Unmarshal(sortRaw, &sortStr) != nil {
		return nil, errorf("sort is not text")
	}
	if len(orderRaw) > 0 && string(orderRaw) != "null" && json.Unmarshal(orderRaw, &order) != nil {
		return nil, errorf("order is not text")
	}
	flip := strings.EqualFold(strings.TrimSpace(order), "desc")
	var out []sortKey
	for _, part := range strings.Split(sortStr, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		desc := false
		switch {
		case strings.HasPrefix(part, "-"):
			desc, part = true, part[1:]
		case strings.HasPrefix(part, "+"):
			part = part[1:]
		}
		if part == "" {
			continue
		}
		if part == "random" {
			out = append(out, sortKey{columns: []string{"random()"}})
			continue
		}
		f, ok := lookup(part)
		if !ok {
			continue
		}
		expr := f.expr
		if f.sort != "" {
			expr = f.sort
		}
		if f.kind == text {
			expr += " COLLATE NOCASE"
		}
		columns := []string{expr}
		if f.order != nil {
			columns = f.order
		}
		out = append(out, sortKey{columns: columns, desc: desc != flip})
	}
	if len(out) == 0 {
		out = []sortKey{{columns: titleOrder, desc: flip}}
	}
	for i := range out[:len(out)-1] {
		out[i].columns = out[i].columns[:1]
	}
	return out, nil
}

// OrderBy is the ORDER BY list, ties broken by the song's id so the same
// rules give the same order.
func (c *Criteria) OrderBy() string {
	var parts []string
	for _, k := range c.sorts {
		for _, column := range k.columns {
			if k.desc {
				column += " DESC"
			}
			parts = append(parts, column)
		}
	}
	return strings.Join(append(parts, "s.id"), ", ")
}

// Limit is how many of the matching songs to keep (0 for all) and how
// many to skip first: limit wins over limitPercent, a percentage of
// anything is at least one song.
func (c *Criteria) Limit(matching int) (limit, offset int) {
	switch {
	case c.limit > 0:
		limit = c.limit
	case c.limitPercent > 0 && matching > 0:
		limit = max(matching*c.limitPercent/100, 1)
	}
	return limit, c.offset
}

// Playlists are the ids of the playlists the rules name, for refreshing
// those first.
func (c *Criteria) Playlists() []string {
	var out []string
	var walk func(n node)
	walk = func(n node) {
		if n.op == "inplaylist" || n.op == "notinplaylist" {
			var id string
			if json.Unmarshal(n.value, &id) == nil {
				out = append(out, id)
			}
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(c.root)
	return out
}

// NamesMissing reports whether a rule asks about missing: only then may
// the songs be missing ones.
func (c *Criteria) NamesMissing() bool {
	var in func(n node) bool
	in = func(n node) bool { return n.name == "missing" || slices.ContainsFunc(n.children, in) }
	return in(c.root)
}

// Where is the condition on a song, run as Query describes. ownerID is
// whose playlists the rules may name besides public ones.
func (c *Criteria) Where(ownerID string, now time.Time) (*SQL, error) {
	b := &builder{owner: ownerID, now: now}
	where, err := b.node(c.root)
	if err != nil {
		return nil, err
	}
	return &SQL{Where: where, Args: b.args}, nil
}

// SQL is a condition and its arguments.
type SQL struct {
	Where string
	Args  []any
}

type builder struct {
	owner string
	now   time.Time
	args  []any
}

func (b *builder) node(n node) (string, error) {
	if n.op != "" {
		return b.rule(n)
	}
	if len(n.children) == 0 {
		// A group inside with nothing in it, as Navidrome reads it: all
		// of nothing holds, any of nothing does not.
		if n.any {
			return "0", nil
		}
		return "1", nil
	}
	parts := make([]string, 0, len(n.children))
	for _, ch := range n.children {
		p, err := b.node(ch)
		if err != nil {
			return "", err
		}
		parts = append(parts, "("+p+")")
	}
	join := " AND "
	if n.any {
		join = " OR "
	}
	return strings.Join(parts, join), nil
}

func (b *builder) arg(v any) string {
	b.args = append(b.args, v)
	return "?"
}

func (b *builder) rule(n node) (string, error) {
	if isNull(n.value) {
		// Go would read it as "", 0 or false, and match by that.
		return "", errorf("%s on %s has no value", n.op, n.name)
	}
	switch n.op {
	case "inplaylist", "notinplaylist":
		if n.name != "id" {
			return "", errorf("%s names a playlist by its id", n.op)
		}
		var id string
		if json.Unmarshal(n.value, &id) != nil || id == "" {
			return "", errorf("%s names a playlist by its id", n.op)
		}
		// Only a playlist the owner may see: public, or the owner's own.
		in := "s.id IN (SELECT ps.song_id FROM playlist_song ps JOIN playlist p ON p.id = ps.playlist_id" +
			" WHERE ps.playlist_id = " + b.arg(id) + " AND (p.public = 1 OR p.owner_id = " + b.arg(b.owner) + "))"
		if n.op == "notinplaylist" {
			return "NOT " + in, nil
		}
		return in, nil
	}
	f, ok := lookup(n.name)
	if !ok {
		return "", errorf("there is no field %q", n.name)
	}
	switch n.op {
	case "ismissing", "ispresent":
		if f.missing == "" {
			return "", errorf("%s is not possible on %s", n.op, n.name)
		}
		// The value says which way: isMissing false is present, as on
		// Navidrome, which takes nothing but true and false here.
		var b bool
		if json.Unmarshal(n.value, &b) != nil {
			return "", errorf("%s on %s takes true or false", n.op, n.name)
		}
		if (n.op == "ismissing") == b {
			return f.missing, nil
		}
		return "NOT (" + f.missing + ")", nil
	}
	if f.kind == multi {
		return b.multi(n, f)
	}
	return b.column(n, f)
}

// column is a rule on a field with one value per song.
func (b *builder) column(n node, f field) (string, error) {
	e := f.expr
	value := func() (any, error) { return b.value(n, f) }
	collate := ""
	if f.kind == text {
		collate = " COLLATE NOCASE"
	}
	switch n.op {
	case "is", "isnot":
		v, err := value()
		if err != nil {
			return "", err
		}
		if n.op == "is" {
			return e + " = " + b.arg(v) + collate, nil
		}
		// As on Navidrome, a time that never was is not counted (NULL != x),
		// but a date the tags do not have is ('' != x).
		return e + " != " + b.arg(v) + collate, nil
	case "gt", "lt", "after", "before":
		if f.kind == boolean {
			return "", errorf("%s is not possible on %s", n.op, n.name)
		}
		if (n.op == "after" || n.op == "before") && f.kind != timestamp && f.kind != date {
			return "", errorf("%s is only for dates", n.op)
		}
		v, err := value()
		if err != nil {
			return "", err
		}
		cmp := " > "
		if n.op == "lt" || n.op == "before" {
			cmp = " < "
		}
		return e + cmp + b.arg(v) + collate, nil
	case "contains", "notcontains", "startswith", "endswith":
		if f.kind != text && f.kind != number && f.kind != date {
			return "", errorf("%s is only for text", n.op)
		}
		s, err := textValue(n)
		if err != nil {
			return "", err
		}
		like := b.arg(likePattern(n.op, s))
		if n.op == "notcontains" {
			return e + " NOT LIKE " + like + " ESCAPE '\\'", nil
		}
		return e + " LIKE " + like + " ESCAPE '\\'", nil
	case "intherange":
		if f.kind != number && f.kind != timestamp && f.kind != date {
			return "", errorf("inTheRange is only for numbers and dates")
		}
		loNode, hiNode, err := rangeOf(n)
		if err != nil {
			return "", err
		}
		lo, err := b.value(loNode, f)
		if err != nil {
			return "", err
		}
		hi, err := b.value(hiNode, f)
		if err != nil {
			return "", err
		}
		return "(" + e + " >= " + b.arg(lo) + " AND " + e + " <= " + b.arg(hi) + ")", nil
	case "inthelast", "notinthelast":
		if f.kind != timestamp && f.kind != date {
			return "", errorf("%s is only for dates", n.op)
		}
		days, err := numberValue(n)
		if err != nil || days != math.Trunc(days) || days < 0 {
			return "", errorf("%s on %s takes a whole number of days", n.op, n.name)
		}
		since := startOfDay(b.now, days)
		cutoff := b.arg(since)
		if f.kind == date {
			b.args[len(b.args)-1] = time.UnixMilli(since).In(b.now.Location()).Format(time.DateOnly)
		}
		if n.op == "inthelast" {
			return e + " >= " + cutoff, nil
		}
		// Never played is not played in the last days either.
		return "(" + e + " IS NULL OR " + e + " < " + cutoff + ")", nil
	}
	return "", errorf("there is no operator %q", n.op)
}

// multi is a rule on a field with a list per song: it holds when one value
// does; isNot and notContains when none does.
func (b *builder) multi(n node, f field) (string, error) {
	var cond string
	negate := false
	switch n.op {
	case "is", "isnot":
		s, err := textValue(n)
		if err != nil {
			return "", err
		}
		cond = "v = " + b.arg(s) + " COLLATE NOCASE"
		negate = n.op == "isnot"
	case "contains", "notcontains", "startswith", "endswith":
		s, err := textValue(n)
		if err != nil {
			return "", err
		}
		cond = "v LIKE " + b.arg(likePattern(n.op, s)) + " ESCAPE '\\'"
		negate = n.op == "notcontains"
	case "gt", "lt":
		s, err := textValue(n)
		if err != nil {
			return "", err
		}
		cmp := " > "
		if n.op == "lt" {
			cmp = " < "
		}
		cond = "v" + cmp + b.arg(s) + " COLLATE NOCASE"
	case "intherange":
		loNode, hiNode, err := rangeOf(n)
		if err != nil {
			return "", err
		}
		lo, err := textValue(loNode)
		if err != nil {
			return "", err
		}
		hi, err := textValue(hiNode)
		if err != nil {
			return "", err
		}
		cond = "v >= " + b.arg(lo) + " COLLATE NOCASE AND v <= " + b.arg(hi) + " COLLATE NOCASE"
	default:
		return "", errorf("%s is not possible on %s", n.op, n.name)
	}
	exists := "EXISTS (SELECT 1 FROM (" + f.expr + ") WHERE " + cond + ")"
	if negate {
		return "NOT " + exists, nil
	}
	return exists, nil
}

func isNull(v json.RawMessage) bool {
	return len(v) == 0 || string(bytes.TrimSpace(v)) == "null"
}

// rangeOf is inTheRange's two values, neither of them null.
func rangeOf(n node) (lo, hi node, err error) {
	var pair []json.RawMessage
	if json.Unmarshal(n.value, &pair) != nil || len(pair) != 2 || isNull(pair[0]) || isNull(pair[1]) {
		return node{}, node{}, errorf("inTheRange on %s takes two values", n.name)
	}
	return node{op: n.op, name: n.name, value: pair[0]}, node{op: n.op, name: n.name, value: pair[1]}, nil
}

func likePattern(op, s string) string {
	s = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
	switch op {
	case "startswith":
		return s + "%"
	case "endswith":
		return "%" + s
	}
	return "%" + s + "%"
}

// value is a rule's value as the field's column holds it.
func (b *builder) value(n node, f field) (any, error) {
	switch f.kind {
	case text, date:
		return textValue(n)
	case number:
		return numberValue(n)
	case boolean:
		return boolValue(n)
	case timestamp:
		var s string
		if json.Unmarshal(n.value, &s) != nil {
			return nil, errorf("%s on %s takes a date", n.op, n.name)
		}
		t, err := parseDate(s)
		if err != nil {
			return nil, errorf("%q is not a date", s)
		}
		return t.UnixMilli(), nil
	}
	return nil, errorf("%s is not possible on %s", n.op, n.name)
}

func textValue(n node) (string, error) {
	var s string
	if json.Unmarshal(n.value, &s) == nil {
		return s, nil
	}
	var f json.Number
	d := json.NewDecoder(bytes.NewReader(n.value))
	d.UseNumber()
	if d.Decode(&f) == nil {
		return f.String(), nil
	}
	return "", errorf("%s on %s takes text", n.op, n.name)
}

func numberValue(n node) (float64, error) {
	var f float64
	if json.Unmarshal(n.value, &f) == nil {
		return f, nil
	}
	var s string
	if json.Unmarshal(n.value, &s) == nil {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return f, nil
		}
	}
	return 0, errorf("%s on %s takes a number", n.op, n.name)
}

func boolValue(n node) (bool, error) {
	var v bool
	if json.Unmarshal(n.value, &v) == nil {
		return v, nil
	}
	var s string
	if json.Unmarshal(n.value, &s) == nil {
		if v, err := strconv.ParseBool(s); err == nil {
			return v, nil
		}
	}
	var f float64
	if json.Unmarshal(n.value, &f) == nil {
		return f != 0, nil
	}
	return false, errorf("%s on %s takes true or false", n.op, n.name)
}

// parseDate reads the forms Navidrome takes, in the server's time zone.
func parseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02", "2006-01", "2006"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errorf("%q is not a date", s)
}

// startOfDay is local midnight the given days before now, in Unix
// milliseconds: "in the last 1 day" is since yesterday's start, as
// Navidrome counts.
func startOfDay(now time.Time, days float64) int64 {
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	return midnight.AddDate(0, 0, -int(days)).UnixMilli()
}

// ParseDuration reads Go's durations plus d (days) and w (weeks), as
// Navidrome's refreshDelay does ("1d", "12h", "1.5w").
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	for suffix, unit := range map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour} {
		if n, ok := strings.CutSuffix(s, suffix); ok {
			f, err := strconv.ParseFloat(n, 64)
			if err != nil || f < 0 {
				return 0, errorf("%q is not a duration", s)
			}
			return time.Duration(f * float64(unit)), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, errorf("%q is not a duration", s)
	}
	return d, nil
}
