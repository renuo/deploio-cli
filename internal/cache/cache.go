// Package cache keeps small JSON files on disk so that repeated commands
// (and shell completion) do not have to ask the API again.
package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type Store struct {
	Dir string
}

type entry struct {
	SavedAt time.Time       `json:"saved_at"`
	Stamp   string          `json:"stamp"`
	Data    json.RawMessage `json:"data"`
}

// Default returns the store in the user's cache directory, or nil when
// caching is turned off with DEPLOIO_NO_CACHE or no directory is available.
func Default() *Store {
	if os.Getenv("DEPLOIO_NO_CACHE") != "" {
		return nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	return &Store{Dir: filepath.Join(dir, "deploio")}
}

// Get loads key into v. It reports false when the entry is missing, older
// than maxAge, or was saved with a different stamp.
func (s *Store) Get(key, stamp string, maxAge time.Duration, v any) bool {
	if s == nil {
		return false
	}
	raw, err := os.ReadFile(s.path(key))
	if err != nil {
		return false
	}
	var e entry
	if json.Unmarshal(raw, &e) != nil || e.Stamp != stamp || time.Since(e.SavedAt) > maxAge {
		return false
	}
	return json.Unmarshal(e.Data, v) == nil
}

func (s *Store) Set(key, stamp string, v any) {
	if s == nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	raw, err := json.Marshal(entry{SavedAt: time.Now(), Stamp: stamp, Data: data})
	if err != nil {
		return
	}
	if os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	tmp := s.path(key) + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, s.path(key))
	}
}

func (s *Store) Delete(key string) {
	if s != nil {
		_ = os.Remove(s.path(key))
	}
}

func (s *Store) path(key string) string {
	return filepath.Join(s.Dir, key+".json")
}
