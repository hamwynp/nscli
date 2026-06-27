// Package scanstore persists the last known port-scan result for each host.
// The format is versioned JSON; adding new fields never breaks existing data
// because json.Unmarshal ignores unknown keys and omitempty fields are zero
// when absent.  If a breaking schema change is ever needed, increment V and
// add a migration branch in Load.
package scanstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const currentVersion = 1

type ScanPort struct {
	Port     int    `json:"port"`
	Protocol string `json:"proto"`
	Banner   string `json:"banner,omitempty"`
}

type ScanResult struct {
	V          int        `json:"v"`
	ScannedAt  time.Time  `json:"at"`
	Ports      []ScanPort `json:"ports,omitempty"`
	MaxPktSize int        `json:"maxPkt,omitempty"`
	MinPingNs  int64      `json:"minPingNs,omitempty"`
	IP         string     `json:"ip,omitempty"`
	ReverseDNS string     `json:"rdns,omitempty"`
	// Future monitoring namespaces (HTTP, TLS, DNS, …) can be added here
	// with omitempty and will not collide with existing data.
}

func scanDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(home, ".nscli", "scans")
	return d, os.MkdirAll(d, 0o755)
}

func safeFilename(host string) string {
	r := strings.NewReplacer(":", "-", "/", "-", "\\", "-", "*", "-")
	return r.Replace(host) + ".json"
}

func Load(host string) (*ScanResult, error) {
	d, err := scanDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(d, safeFilename(host)))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r ScanResult
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Save writes atomically (write to .tmp then rename).
func Save(host string, r *ScanResult) error {
	d, err := scanDir()
	if err != nil {
		return err
	}
	r.V = currentVersion
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dst := filepath.Join(d, safeFilename(host))
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
