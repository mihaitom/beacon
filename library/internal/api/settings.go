package api

import (
	"net/http"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Settings are what an administrator sets for the whole library.
type Settings struct {
	// ExternalInfo lets the library ask Deezer and ListenBrainz for similar
	// songs and artists, top songs and artist pictures, sending them artist
	// names and MusicBrainz ids.
	ExternalInfo bool `json:"externalInfo"`
	// LibrariesApart: a song in two libraries is no duplicate.
	LibrariesApart bool           `json:"librariesApart"`
	TagPreferences TagPreferences `json:"tagPreferences"`
}

// SettingsUpdate is PATCH /library/v1/settings: what is left out stays.
type SettingsUpdate struct {
	ExternalInfo   *bool           `json:"externalInfo"`
	LibrariesApart *bool           `json:"librariesApart"`
	TagPreferences *TagPreferences `json:"tagPreferences"`
}

// OnSettingsChanged is told after an administrator changed the settings.
func (s *Server) OnSettingsChanged(f func()) *Server {
	s.settingsChanged = f
	return s
}

func (s *Server) settings(r *http.Request, _ *caller) (any, error) {
	preferences, err := s.tagPreferences(r.Context())
	if err != nil {
		return nil, err
	}
	return Settings{ExternalInfo: s.store.ExternalInfoOn(r.Context()),
		LibrariesApart: s.store.LibrariesApart(r.Context()), TagPreferences: preferences}, nil
}

func (s *Server) changeSettings(r *http.Request, c *caller) (any, error) {
	var req SettingsUpdate
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.TagPreferences != nil {
		if err := req.TagPreferences.check(); err != nil {
			return nil, err
		}
		if err := s.setTagPreferences(r.Context(), *req.TagPreferences); err != nil {
			return nil, err
		}
		s.log.Info("settings changed", "by", c.user.Username, "tag_preferences", *req.TagPreferences)
	}
	for key, on := range map[string]*bool{store.SettingExternalInfo: req.ExternalInfo, store.SettingLibrariesApart: req.LibrariesApart} {
		if on == nil {
			continue
		}
		value := "off"
		if *on {
			value = "on"
		}
		if err := s.store.SetSetting(r.Context(), key, value); err != nil {
			return nil, err
		}
		s.log.Info("settings changed", "by", c.user.Username, key, value)
	}
	if s.settingsChanged != nil {
		s.settingsChanged()
	}
	return s.settings(r, c)
}
