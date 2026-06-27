package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Record is a single ping check result persisted on disk.
type Record struct {
	Ts  int64   `json:"t"`           // Unix timestamp
	Up  bool    `json:"u"`           // host was reachable
	RTT float64 `json:"r,omitempty"` // avg RTT in milliseconds
}

const retention = 30 * 24 * time.Hour

func hostPath(host string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".nscli", "history")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	safe := strings.NewReplacer(":", "-", "/", "_", "\\", "_").Replace(host)
	return filepath.Join(dir, safe+".jsonl"), nil
}

// Append writes one record to the host's JSONL history file.
// Each line is a self-contained JSON object, so concurrent appends are safe
// for writes smaller than PIPE_BUF (4 096 bytes on Linux).
func Append(host string, r Record) error {
	path, err := hostPath(host)
	if err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	return errors.Join(f.Close(), writeErr)
}

// Get returns up to limit records for host, newest last (limit=0 → all).
func Get(host string, limit int) ([]Record, error) {
	path, err := hostPath(host)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var records []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) == 0 {
			continue
		}
		var r Record
		if json.Unmarshal(b, &r) == nil {
			records = append(records, r)
		}
	}
	if limit > 0 && len(records) > limit {
		return records[len(records)-limit:], nil
	}
	return records, nil
}

// UptimePercent returns the fraction of checks within window where the host
// was up. Falls back to all available records when the window is empty.
func UptimePercent(records []Record, window time.Duration) float64 {
	if len(records) == 0 {
		return 0
	}
	cutoff := time.Now().Add(-window).Unix()
	var total, up int
	for _, r := range records {
		if r.Ts >= cutoff {
			total++
			if r.Up {
				up++
			}
		}
	}
	if total == 0 {
		for _, r := range records {
			total++
			if r.Up {
				up++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(up) / float64(total) * 100
}

// Compact rewrites the file, dropping records older than 30 days.
// Call from the daemon only; do not call concurrently with Append.
func Compact(host string) error {
	records, err := Get(host, 0)
	if err != nil || len(records) == 0 {
		return err
	}
	cutoff := time.Now().Add(-retention).Unix()
	var kept []Record
	for _, r := range records {
		if r.Ts >= cutoff {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(records) {
		return nil
	}
	path, err := hostPath(host)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, r := range kept {
		line, _ := json.Marshal(r)
		w.Write(append(line, '\n'))
	}
	if err := errors.Join(w.Flush(), f.Close()); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
