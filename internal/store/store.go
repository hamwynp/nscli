package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

type Store struct {
	Hosts  []string            `json:"hosts"`
	Groups map[string][]string `json:"groups,omitempty"`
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
		return &Store{Groups: make(map[string][]string)}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Groups == nil {
		s.Groups = make(map[string][]string)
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

func (s *Store) HasHost(host string) bool   { return slices.Contains(s.Hosts, host) }
func (s *Store) AddHost(host string)         { if !s.HasHost(host) { s.Hosts = append(s.Hosts, host) } }
func (s *Store) RemoveHost(host string) {
	s.Hosts = slices.DeleteFunc(s.Hosts, func(h string) bool { return h == host })
	for g := range s.Groups {
		s.RemoveFromGroup(host, g)
	}
}

func (s *Store) GroupNames() []string {
	names := make([]string, 0, len(s.Groups))
	for g := range s.Groups {
		names = append(names, g)
	}
	sort.Strings(names)
	return names
}

func (s *Store) AddToGroup(host, group string) {
	if !slices.Contains(s.Groups[group], host) {
		s.Groups[group] = append(s.Groups[group], host)
	}
}

func (s *Store) RemoveFromGroup(host, group string) {
	s.Groups[group] = slices.DeleteFunc(s.Groups[group], func(h string) bool { return h == host })
	if len(s.Groups[group]) == 0 {
		delete(s.Groups, group)
	}
}

func (s *Store) HostsInGroup(group string) []string { return s.Groups[group] }
