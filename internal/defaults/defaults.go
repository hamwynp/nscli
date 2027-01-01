// Package defaults is the list of sites worth watching for anyone.
package defaults

import (
	_ "embed"
	"strings"
)

//go:embed sites.txt
var file string

type Group struct {
	Country string // "" means everywhere
	Name    string
	Hosts   []string
}

// Groups reads the whole list.
func Groups() []Group {
	var out []Group
	for line := range strings.Lines(file) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#':
		case line[0] == '[':
			g := Group{Name: strings.Trim(line, "[]")}
			if c, name, ok := strings.Cut(g.Name, " "); ok && len(c) == 2 && c == strings.ToUpper(c) {
				g.Country, g.Name = c, name
			}
			out = append(out, g)
		default:
			g := &out[len(out)-1]
			g.Hosts = append(g.Hosts, strings.Fields(line)...)
		}
	}
	return out
}

// For gives the groups for one country: the ones for everybody, and its own.
func For(country string) []Group {
	var out []Group
	for _, g := range Groups() {
		if g.Country == "" || g.Country == country {
			out = append(out, g)
		}
	}
	return out
}
