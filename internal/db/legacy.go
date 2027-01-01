package db

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Legacy is the host list nstui kept in data.json before version 1.
type Legacy struct {
	Hosts  []string            `json:"hosts"`
	Groups map[string][]string `json:"groups"`
}

func ReadLegacy(path string) (Legacy, error) {
	var l Legacy
	data, err := os.ReadFile(path)
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(data, &l)
}

// ImportLegacy takes over the host list and the ping history from before version 1. It happens once;
// the old files stay where they are.
func (d *DB) ImportLegacy(dir string, now int64) (sites, checks int, err error) {
	if d.Meta("legacy") != "" {
		return 0, 0, nil
	}
	l, err := ReadLegacy(filepath.Join(dir, "data.json"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, d.SetMeta("legacy", "none")
	}
	if err != nil {
		return 0, 0, err
	}
	if sites, err = d.AddSites(l.Hosts, "", false); err != nil {
		return sites, 0, err
	}
	for g, hosts := range l.Groups {
		if _, err := d.AddSites(hosts, g, false); err != nil {
			return sites, 0, err
		}
	}
	list, err := d.Sites()
	if err != nil {
		return sites, 0, err
	}
	safe := strings.NewReplacer(":", "-", "/", "_", "\\", "_")
	var all []Sample
	for _, s := range list {
		f, err := os.Open(filepath.Join(dir, "history", safe.Replace(s.Host)+".jsonl"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var r struct {
				T int64   `json:"t"`
				U bool    `json:"u"`
				R float64 `json:"r"`
			}
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.T > 0 && r.T <= now {
				all = append(all, Sample{s.ID, r.T, r.U, r.R})
			}
		}
		f.Close()
	}
	if err := d.AddSamples(all, now-30*86400); err != nil {
		return sites, 0, err
	}
	return sites, len(all), d.SetMeta("legacy", "done")
}
