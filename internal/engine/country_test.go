package engine

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/probe"
)

func value(id string, at int64, v float64) probe.Look {
	group, _, _ := strings.Cut(id, ".")
	return probe.Look{Item: model.Item{ID: id, Group: group, Name: "Thing", Unit: "networks", Value: v, At: at}, Limits: probe.Limits{LowOdd: 0.9, LowBad: 0.6}}
}

func TestUnusualValues(t *testing.T) {
	r := newRig(t)
	put := func(v float64) {
		r.clock += 600
		r.takeLooks("world", []probe.Look{value("world.bgp", r.clock, v)})
	}
	for range 30 {
		put(1000)
	}
	put(100)
	if e := r.events(t); len(e) != 0 {
		t.Error("once isn't a change:", e)
	}
	put(1000)
	put(100)
	r.takeLooks("world", []probe.Look{value("world.bgp", r.clock, 100)}) // the same value again, not a new one
	if e := r.events(t); len(e) != 0 {
		t.Error("the source had nothing newer:", e)
	}
	put(100)
	if e := r.events(t); len(e) != 1 || e[0] != "Thing: 100 networks, usually 1,000 networks" {
		t.Error(e)
	}
	c, err := r.CountryView()
	if err != nil || len(c.Unusual) != 1 || c.Groups[0].Items[0].State != model.Bad {
		t.Errorf("%+v %v", c, err)
	}
	put(990)
	put(990)
	if e := r.events(t); len(e) != 2 || e[0] != "Thing: back to the usual 990 networks" {
		t.Error(e)
	}
}

func TestCarrierGoesAndComes(t *testing.T) {
	r := newRig(t)
	share := func(id, name string, v float64) probe.Look {
		l := value(id, r.clock, v)
		l.Name, l.Unit, l.Limits = name, "%", probe.Limits{LowOdd: 0.4, LowBad: 0.1}
		return l
	}
	for range 25 {
		r.clock += 21600
		r.takeLooks("carriers", []probe.Look{share("carriers.1", "Big", 60), share("carriers.2", "Small", 40)})
	}
	for range 2 {
		r.clock += 21600
		r.takeLooks("carriers", []probe.Look{share("carriers.1", "Big", 80), share("carriers.3", "New", 20)})
	}
	got := strings.Join(r.events(t), "\n")
	if !strings.Contains(got, "New: carries 20% of the country's traffic abroad now") || !strings.Contains(got, "Small: 0%, usually 40%") || strings.Contains(got, "Big") {
		t.Error(got)
	}
}

func TestExitChange(t *testing.T) {
	r := newRig(t)
	r.country = "IR"
	way := func(carrier string) {
		r.clock += 1200
		l := value("paths.google", r.clock, 80)
		l.State, l.Limits = model.Good, probe.Limits{}
		l.Hops = []model.Hop{{N: 1, AS: 1, Name: "Home", CC: "IR"}, {N: 2, AS: 2, Name: carrier, CC: "AZ"}}
		r.takeLooks("paths", []probe.Look{l})
	}
	for _, c := range []string{"East", "East", "North", "East", "North"} {
		way(c)
	}
	if e := r.events(t); len(e) != 0 {
		t.Error("never twice in a row:", e)
	}
	way("North")
	way("East") // both are in use, that isn't news
	way("East")
	if e := r.events(t); len(e) != 1 || e[0] != "Thing: the way there leaves the country through North now, before through East" {
		t.Error(e)
	}
}

func TestNoticeSite(t *testing.T) {
	r := newRig(t)
	owner := "First Host"
	asked := 0
	r.lookup = func(_ context.Context, ip netip.Addr) (probe.Network, error) {
		asked++
		if ip.As4()[3] != 0 {
			t.Error("the exact address was given away:", ip)
		}
		as := 1
		if owner != "First Host" {
			as = 2
		}
		p, _ := ip.Prefix(24)
		return probe.Network{AS: as, Name: owner, Prefix: p, CC: "DE"}, nil
	}
	ip, issuer, trust := "198.51.100.7", "Good CA", ""
	r.check = func(_ context.Context, host string, _ []netip.Addr) model.Report {
		return model.Report{Host: host, At: r.clock, Status: model.Open, IPs: []string{ip}, Issuer: issuer, Trust: trust}
	}
	_, _ = r.DB.AddSites([]string{"a.com"}, "", false)
	r.look(t, "a.com")
	r.look(t, "a.com")
	if asked != 1 || len(r.events(t)) != 0 {
		t.Error("the owner of a block is asked for once:", asked, r.events(t))
	}
	r.cfg.PublicRecords = false
	if n := r.who(t.Context(), netip.MustParseAddr("192.0.2.1")); n.AS != 0 || asked != 1 {
		t.Error("public records are switched off, and it was asked anyway:", n, asked)
	}
	r.cfg.PublicRecords = true
	if s, _ := r.site("a.com"); s.AS != 1 || s.Owner != "First Host" {
		t.Errorf("%+v", s)
	}
	ip, owner = "203.0.113.9", "Second Host"
	r.look(t, "a.com")
	issuer, trust = "Nobody", "its certificate isn't from a known issuer"
	r.look(t, "a.com")
	got := strings.Join(r.events(t), "\n")
	for _, w := range []string{"a.com is on the network of Second Host now, before First Host", "certificate from Nobody now, before from Good CA", "Someone may be listening"} {
		if !strings.Contains(got, w) {
			t.Error("missing:", w, "in", got)
		}
	}
}

func TestLook(t *testing.T) {
	r := newRig(t)
	r.investigate = func(_ context.Context, host, _ string, _ []netip.Addr, public bool) model.Dossier {
		if !public {
			t.Error("public records are on unless switched off")
		}
		return model.Dossier{Host: host, At: r.clock, Records: []model.Record{{Type: "NS", Value: "ns1.b.net"}}}
	}
	_, _ = r.DB.AddSites([]string{"a.com"}, "", false)
	if _, err := r.Look(t.Context(), "a.com"); err != nil {
		t.Fatal(err)
	}
	s, _ := r.site("a.com")
	if d := r.DB.Dossier(s.ID); d == nil || d.Records[0].Value != "ns1.b.net" {
		t.Error("not saved:", d)
	}
	days := []model.Elsewhere{{Key: "2026-12-30", OK: 5}}
	d := model.Dossier{Missing: []string{"volunteers", "page"}}
	if keepKnown(&d, &model.Dossier{Days: days}); len(d.Days) != 1 || len(d.Missing) != 1 {
		t.Errorf("what was known is gone: %+v", d)
	}
	if d, err := r.Look(t.Context(), "other.com"); err != nil || d.Host != "other.com" {
		t.Error("one that isn't listed is looked at too:", d, err)
	}
}

func TestAmount(t *testing.T) {
	for _, x := range []struct {
		v    float64
		unit string
		want string
	}{{41425, "networks", "41,425 networks"}, {1234567, "", "1,234,567"}, {3.84, "ms", "3.8 ms"}, {82.4, "ms", "82 ms"}, {0, "%", "0%"}, {38.1, "% blocked", "38% blocked"}} {
		if got := Amount(x.v, x.unit); got != x.want {
			t.Errorf("%v %q: %q, want %q", x.v, x.unit, got, x.want)
		}
	}
}
