package defaults

import (
	"slices"
	"testing"

	"github.com/hamwynp/nscli/internal/probe"
)

func TestList(t *testing.T) {
	seen := map[string]string{}
	for _, g := range Groups() {
		if g.Name == "" || len(g.Hosts) < 5 {
			t.Errorf("group %q has %d sites", g.Name, len(g.Hosts))
		}
		for _, h := range g.Hosts {
			if probe.Clean(h) != h {
				t.Errorf("%q isn't a clean host name", h)
			}
			if in, ok := seen[h]; ok {
				t.Errorf("%s is in %s and in %s", h, in, g.Name)
			}
			seen[h] = g.Name
		}
		if g.Country != "" && !slices.Contains(probe.Countries[g.Country].Groups, "iran") {
			t.Errorf("%s: nscli doesn't know this country", g.Country)
		}
	}
	if len(For("")) != len(Groups())-1 || len(For("IR")) != len(Groups()) {
		t.Error("a country's own sites belong to that country only")
	}
}
