package smart

// Fields are the names a rule may use, by kind, and whether isMissing
// works on them, for the test that runs every one of them.
func Fields() map[string]struct {
	Kind     string
	Presence bool
} {
	names := map[kind]string{text: "text", number: "number", boolean: "boolean", timestamp: "timestamp", date: "date", multi: "multi"}
	out := map[string]struct {
		Kind     string
		Presence bool
	}{}
	for name := range fields {
		f, _ := lookup(name)
		out[name] = struct {
			Kind     string
			Presence bool
		}{names[f.kind], f.missing != ""}
	}
	for alias := range aliases {
		f, _ := lookup(alias)
		out[alias] = struct {
			Kind     string
			Presence bool
		}{names[f.kind], f.missing != ""}
	}
	return out
}

// Expr is a field's SQL, for the test that checks its query plan.
func Expr(name string) string {
	f, _ := lookup(name)
	return f.expr
}
