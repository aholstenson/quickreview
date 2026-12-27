package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings are the layout choices that the program remembers.
type Settings struct {
	TopPanel  bool `json:"top_panel"`
	SideWidth int  `json:"side_width,omitempty"`
	TopHeight int  `json:"top_height,omitempty"`

	path string
}

// LoadSettings reads the saved settings. It uses the defaults when the file is
// missing or damaged.
func LoadSettings() Settings {
	var s Settings
	dir, err := os.UserConfigDir()
	if err != nil {
		return s
	}
	path := filepath.Join(dir, "quickreview", "settings.json")
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &s) != nil {
		s = Settings{}
	}
	s.path = path
	return s
}

// save writes the settings. A failure is not important enough to stop the
// review, so there is no error.
func (s Settings) save() {
	if s.path == "" {
		return
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(s.path), 0o755) != nil {
		return
	}
	_ = os.WriteFile(s.path, append(raw, '\n'), 0o644)
}
