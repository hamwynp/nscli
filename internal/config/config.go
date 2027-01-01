// Package config is ~/.nscli/config.json and the paths next to it.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Version is stamped by the build scripts.
var Version = "1.0.0-dev"

type Config struct {
	// ---- the daemon ----
	// Listen is the web panel's address. Empty: no panel on the network, only over SSH.
	Listen string `json:"listen,omitempty"`
	// Password is a salted hash, set with `nscli passwd`.
	Password string `json:"password,omitempty"`
	// Country is a two-letter code. Empty: asked from Cloudflare once a day.
	Country string `json:"country,omitempty"`
	// DomesticGroups are groups whose sites count as the country's own, next to its top-level domain.
	DomesticGroups []string `json:"domesticGroups,omitempty"`
	// Reference points, host:port. Empty: the built-in ones.
	DomesticRefs      []string `json:"domesticRefs,omitempty"`
	InternationalRefs []string `json:"internationalRefs,omitempty"`
	// DomesticSpeedURL is a file of 4 MB or more on a server inside the country.
	DomesticSpeedURL string `json:"domesticSpeedUrl,omitempty"`

	// PublicRecords allows asking RIPE, IODA, OONI and Team Cymru about the country and who owns the
	// sites' networks, and registries, certificate logs and OONI about sites whose details are opened.
	PublicRecords bool `json:"publicRecords"`

	PulseSeconds int `json:"pulseSeconds"` // look at the reference points
	QuickMinutes int `json:"quickMinutes"` // DNS and connect, every site
	FullMinutes  int `json:"fullMinutes"`  // open the page, every site
	ProtoMinutes int `json:"protoMinutes"`
	SpeedHours   int `json:"speedHours"` // 0 turns speed tests off
	LimitsHours  int `json:"limitsHours"`
	KeepDays     int `json:"keepDays"` // single checks; hourly numbers and changes are kept forever

	// ---- the laptop ----
	// Remote is the ssh name of the machine the daemon runs on. Empty: this one.
	Remote    string `json:"remote,omitempty"`
	RemoteBin string `json:"remoteBin,omitempty"`
}

func Default() Config {
	return Config{PublicRecords: true, PulseSeconds: 30, QuickMinutes: 10, FullMinutes: 180, ProtoMinutes: 10,
		SpeedHours: 4, LimitsHours: 24, KeepDays: 30}
}

// Dir is ~/.nscli, or $NSCLI_HOME.
func Dir() (string, error) {
	d := os.Getenv("NSCLI_HOME")
	if d == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(home, ".nscli")
	}
	return d, os.MkdirAll(d, 0o700)
}

func Path(name string) (string, error) {
	d, err := Dir()
	return filepath.Join(d, name), err
}

// Load returns the defaults with the file's values on top.
func Load() (Config, error) {
	c := Default()
	p, err := Path("config.json")
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, errors.New(p + ": " + err.Error())
	}
	d := Default()
	for _, f := range []struct{ v, def *int }{{&c.PulseSeconds, &d.PulseSeconds}, {&c.QuickMinutes, &d.QuickMinutes},
		{&c.FullMinutes, &d.FullMinutes}, {&c.ProtoMinutes, &d.ProtoMinutes}, {&c.LimitsHours, &d.LimitsHours}, {&c.KeepDays, &d.KeepDays}} {
		if *f.v <= 0 {
			*f.v = *f.def
		}
	}
	return c, nil
}

func (c Config) Save() error {
	p, err := Path("config.json")
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(p, append(data, '\n'))
}

// WriteFile replaces a file in one step, readable by its owner only.
func WriteFile(path string, data []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
