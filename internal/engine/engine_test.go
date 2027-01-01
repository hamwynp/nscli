package engine

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/probe"
)

type rig struct {
	*Engine
	clock  int64
	status string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r := &rig{Engine: New(d, config.Default()), clock: 1_800_000_000, status: model.Open}
	r.now = func() int64 { return r.clock }
	r.check = func(_ context.Context, host string, _ []netip.Addr) model.Report {
		return model.Report{Host: host, At: r.clock, Status: r.status, Detail: "because", RTT: 5}
	}
	return r
}

func (r *rig) look(t *testing.T, host string) {
	t.Helper()
	r.clock += 60
	if _, err := r.Check(t.Context(), host); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) events(t *testing.T) []string {
	t.Helper()
	l, err := r.DB.Events(db.Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range l {
		out = append(out, e.Text)
	}
	return out
}

func TestChangeNeedsTwoLooks(t *testing.T) {
	r := newRig(t)
	_, _ = r.DB.AddSites([]string{"a.com"}, "", false)
	r.look(t, "a.com")
	if len(r.events(t)) != 0 {
		t.Error("the first look isn't a change")
	}
	r.status = model.Filtered
	r.look(t, "a.com")
	r.status = model.Open
	r.look(t, "a.com")
	if e := r.events(t); len(e) != 0 {
		t.Error("a single odd look isn't a change:", e)
	}
	r.status = model.Filtered
	r.look(t, "a.com")
	if s, _ := r.site("a.com"); s.Status != model.Open {
		t.Error("changed too early")
	}
	r.look(t, "a.com")
	s, _ := r.site("a.com")
	if e := r.events(t); len(e) != 1 || s.Status != model.Filtered || !strings.Contains(e[0], "from open to filtered") {
		t.Error(s.Status, e)
	}
}

func TestPulseStates(t *testing.T) {
	r := newRig(t)
	send := func(state string) bool {
		r.clock += 30
		return r.takePulse(model.Pulse{At: r.clock, State: state, Gateway: true})
	}
	send(model.Online)
	if !send(model.National) {
		t.Error("a change should ask for a second look")
	}
	send(model.Online)
	if len(r.events(t)) != 0 {
		t.Error("one bad look isn't a shutdown")
	}
	send(model.National)
	send(model.National)
	send(model.Online)
	send(model.Online)
	p, _ := r.DB.Periods(db.NetSite, 0, 10)
	if len(p) != 3 || p[0].Status != model.Online || p[1].Status != model.National || p[1].End != p[0].Start {
		t.Errorf("%+v", p)
	}
	if e := r.events(t); len(e) != 2 {
		t.Error(e)
	}
}

func TestProtoEvents(t *testing.T) {
	r := newRig(t)
	for _, ok := range []bool{true, false, true, false, false, false, true, true} {
		r.clock += 600
		r.takeProto(model.Proto{ID: "quic", Name: "QUIC", OK: ok, At: r.clock, Detail: "no answer in time"})
	}
	if e := r.events(t); len(e) != 2 || e[1] != "QUIC stopped working: no answer in time" || e[0] != "QUIC works again" {
		t.Error(e)
	}
}

func TestQuickTriggersFullCheck(t *testing.T) {
	r := newRig(t)
	_, _ = r.DB.AddSites([]string{"a.com"}, "", false)
	r.look(t, "a.com")
	s, _ := r.site("a.com")
	p := r.plan["a.com"]
	p.nextFull = r.clock + 9999
	r.takeQuick(s, p, probe.Quick{OK: true, RTT: 4})
	if p.nextFull <= r.clock {
		t.Error("nothing changed, no need to look")
	}
	r.takeQuick(s, p, probe.Quick{False: true})
	if p.nextFull > r.clock {
		t.Error("a false DNS answer should lead to a full check")
	}
}

func TestLoadTestsOnlyOnOwnServers(t *testing.T) {
	r := newRig(t)
	loads := map[string]bool{}
	r.measure = func(_ context.Context, host string, load bool, _ func(string)) (model.Limits, error) {
		loads[host] = load
		return model.Limits{Host: host, At: r.clock}, nil
	}
	_, _ = r.DB.AddSites([]string{"google.com"}, "", false)
	_, _ = r.DB.AddSites([]string{"mine.com"}, "", true)
	for _, h := range []string{"google.com", "mine.com", "stranger.com"} {
		if _, err := r.Measure(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	if loads["google.com"] || loads["stranger.com"] || !loads["mine.com"] {
		t.Error(loads)
	}
}

func TestIsDomestic(t *testing.T) {
	for _, c := range []struct {
		s    model.Site
		want bool
	}{{model.Site{Host: "irna.ir"}, true}, {model.Site{Host: "x.ir:8080"}, true}, {model.Site{Host: "aparat.com", Groups: []string{"Iran"}}, true}, {model.Site{Host: "google.com", Groups: []string{"global"}}, false}, {model.Site{Host: "fir"}, false}} {
		if IsDomestic(c.s, "IR", nil) != c.want {
			t.Error(c.s.Host)
		}
	}
	if IsDomestic(model.Site{Host: "irna.ir"}, "", nil) {
		t.Error("unknown country")
	}
}

func TestChanges(t *testing.T) {
	day := int64(86400)
	a := model.Limits{At: 0, Ports: []model.Port{{Port: 22, Name: "SSH"}, {Port: 80, Name: "HTTP"}}, CertExpires: 31 * day, MaxRate: 40, NS: []string{"a"}, MTU: 1500}
	b := model.Limits{At: 2 * day, Ports: []model.Port{{Port: 22, Name: "SSH"}, {Port: 443, Name: "HTTPS"}}, CertExpires: 31 * day, MaxRate: 10, NS: []string{"a"}, MTU: 1492}
	got := strings.Join(Changes(a, b), "\n")
	for _, want := range []string{"port 443 (HTTPS) is open now", "port 80 (HTTP) is closed now", "largest packet changed from 1500 to 1492", "certificate ends in 29 days", "requests per second went from 40 to 10"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if c := Changes(b, b); len(c) != 0 {
		t.Error("nothing changed:", c)
	}
}

func TestSpan(t *testing.T) {
	for s, want := range map[int64]string{5: "5s", 65: "1m", 3600: "1h", 5400: "1h 30m", 86400: "1d", 90000: "1d 1h", -3: "0s"} {
		if Span(s) != want {
			t.Error(s, Span(s))
		}
	}
}

func TestDefaultSites(t *testing.T) {
	r := newRig(t)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	first, _ := r.DB.Sites()
	if len(first) < 100 || r.DB.Meta("defaults") != "country" {
		t.Error(len(first), r.DB.Meta("defaults"))
	}
	_, _ = r.DB.RemoveSite("google.com")
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.DB.Sites(); len(again) != len(first)-1 {
		t.Error("a removed site came back")
	}
	used := newRig(t)
	_, _ = used.DB.AddSites([]string{"a.com"}, "", false)
	if err := used.Start(); err != nil {
		t.Fatal(err)
	}
	if l, _ := used.DB.Sites(); len(l) != 1 {
		t.Error("someone with a list of their own doesn't need ours")
	}
}
