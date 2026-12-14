package subsonic

import (
	"reflect"
	"strings"
)

// Apps Navidrome answers differently by default, by the name they send as
// c, so they work against Beacon as they do against Navidrome: legacy ones
// get no OpenSubsonic fields, minimal ones (a watch) only what they need to
// play a song or open a playlist.
var (
	legacyClients  = []string{"DSub"}
	minimalClients = []string{"SubMusic"}
)

// forClient trims a finished answer for the app that asked; the marks are
// already on it.
func forClient(resp *Response, client string) {
	client = strings.TrimSpace(client)
	switch {
	case client == "":
	case contains(minimalClients, client):
		trim(reflect.ValueOf(resp), true)
	case contains(legacyClients, client):
		trim(reflect.ValueOf(resp), false)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	childType    = reflect.TypeFor[Child]()
	playlistType = reflect.TypeFor[Playlist]()
)

// trim walks the answer, drops every OpenSubsonic part and, for a minimal
// app, cuts songs and playlists down as Navidrome does.
func trim(v reflect.Value, minimal bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			trim(v.Elem(), minimal)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			trim(v.Index(i), minimal)
		}
	case reflect.Struct:
		if minimal && v.CanSet() {
			switch v.Type() {
			case childType:
				if c := v.Addr().Interface().(*Child); !c.IsDir {
					*c = Child{ID: c.ID, Title: c.Title}
					return
				}
			case playlistType:
				p := v.Addr().Interface().(*Playlist)
				*p = Playlist{ID: p.ID, Name: p.Name, SongCount: p.SongCount, Duration: p.Duration,
					Created: p.Created, Changed: p.Changed}
				return
			}
		}
		t := v.Type()
		for i := range v.NumField() {
			f, field := t.Field(i), v.Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Anonymous && f.Type.Kind() == reflect.Pointer && strings.HasPrefix(f.Type.Elem().Name(), "OpenSubsonic") {
				field.SetZero()
				continue
			}
			trim(field, minimal)
		}
	}
}
