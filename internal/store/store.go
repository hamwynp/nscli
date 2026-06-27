package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

type Store struct {
	Hosts []string `json:"hosts"`
}

func dataPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".nscli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, "data.json"), nil
}

func Load() (*Store, error) {
	path, err := dataPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Store{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Store) Save() error {
	path, err := dataPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (s *Store) HasHost(host string) bool {
	return slices.Contains(s.Hosts, host)
}

func (s *Store) AddHost(host string) {
	if !s.HasHost(host) {
		s.Hosts = append(s.Hosts, host)
	}
}

func (s *Store) RemoveHost(host string) {
	s.Hosts = slices.DeleteFunc(s.Hosts, func(h string) bool {
		return h == host
	})
}
