package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hamwynp/nscli/internal/model"
)

const now = int64(1_800_000_000)

func open(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, d *DB, host string) model.Site {
	t.Helper()
	_, err := d.AddSites([]string{host}, "", false)
	must(t, err)
	l, err := d.Sites()
	must(t, err)
	for _, s := range l {
		if s.Host == host {
			return s
		}
	}
	t.Fatal(host, "wasn't added")
	return model.Site{}
}

func TestSitesAndGroups(t *testing.T) {
	d := open(t)
	n, err := d.AddSites([]string{"a.com", "b.com", "a.com"}, "g", false)
	must(t, err)
	if n != 2 {
		t.Error("added", n)
	}
	_, err = d.AddSites([]string{"a.com"}, "h", true)
	must(t, err)
	must(t, d.Ungroup([]string{"b.com"}, "g"))
	l, err := d.Sites()
	must(t, err)
	if len(l) != 2 || !l[0].Mine || len(l[0].Groups) != 2 || l[1].Mine || len(l[1].Groups) != 0 {
		t.Errorf("%+v", l)
	}
	must(t, d.AddSamples([]Sample{{l[0].ID, now, true, 5}}, 0))
	found, err := d.RemoveSite("a.com")
	must(t, err)
	if again, _ := d.RemoveSite("a.com"); !found || again {
		t.Error("remove")
	}
	if b, up, _ := d.SiteBuckets(l[0].ID, model.Ranges[1], now); up != -1 || b[len(b)-1].N != 0 {
		t.Error("the history should be gone too")
	}
}

func TestBuckets(t *testing.T) {
	d := open(t)
	s := add(t, d, "a.com")
	var list []Sample
	for i := range int64(200) { // ten-minute checks, every fourth one down
		list = append(list, Sample{s.ID, now - i*600, i%4 != 0, 10})
	}
	must(t, d.AddSamples(list, now-86400*30))
	for _, r := range model.Ranges {
		b, up, err := d.SiteBuckets(s.ID, r, now)
		must(t, err)
		if int64(len(b)) != r.Len/r.Step {
			t.Errorf("%s: %d slices", r.ID, len(b))
		}
		if last := b[len(b)-1]; last.N == 0 || last.T > now || last.T+r.Step <= now {
			t.Errorf("%s: the last slice should hold now: %+v", r.ID, last)
		}
		// an hour holds six checks, two of them down
		if want := map[bool]float64{true: 66.7, false: 75}[r.ID == "hour"]; up < want-2 || up > want+2 {
			t.Errorf("%s: uptime %v", r.ID, up)
		}
		for _, x := range b {
			if x.N > 0 && x.Up > 0 && x.RTT != 10 {
				t.Errorf("%s: failed checks must not count in the latency: %+v", r.ID, x)
			}
		}
	}
	one := []model.Site{s}
	must(t, d.Sparks(one, now))
	if one[0].Uptime < 70 || one[0].Uptime > 80 || len(one[0].Spark) != SparkSlots || one[0].Spark[0] != -1 || one[0].Spark[SparkSlots-1] < 0 {
		t.Errorf("%+v", one[0])
	}
}

func TestHoursOutliveSingleChecks(t *testing.T) {
	d := open(t)
	s := add(t, d, "a.com")
	old := now - 60*86400
	must(t, d.AddSamples([]Sample{{s.ID, old, true, 7}, {s.ID, now, true, 7}}, 0))
	must(t, d.Prune(now-30*86400, now-365*86400))
	b, _, err := d.SiteBuckets(s.ID, model.RangeByID("quarter"), now)
	must(t, err)
	n := 0
	for _, x := range b {
		n += x.N
	}
	if n != 2 {
		t.Error("the old check should still count in a long range, got", n)
	}
}

func TestPeriods(t *testing.T) {
	d := open(t)
	s := add(t, d, "a.com")
	must(t, d.SaveReport(s.ID, model.Report{At: 100, Status: model.Open}, true))
	must(t, d.SaveReport(s.ID, model.Report{At: 200, Status: model.Open, Detail: "x"}, false))
	must(t, d.SaveReport(s.ID, model.Report{At: 300, Status: model.Filtered, Layers: []string{"dns", "sni"}, IPs: []string{"1.2.3.4"}}, true))
	p, err := d.Periods(s.ID, 0, 10)
	must(t, err)
	if len(p) != 2 || p[0].Status != model.Filtered || p[0].End != 0 || p[1].End != 300 || p[1].Start != 100 {
		t.Errorf("%+v", p)
	}
	l, _ := d.Sites()
	if l[0].Since != 300 || len(l[0].Layers) != 2 || l[0].IPs[0] != "1.2.3.4" {
		t.Errorf("%+v", l[0])
	}
}

func TestNetBuckets(t *testing.T) {
	d := open(t)
	for i := range int64(120) {
		p := model.Pulse{At: now - i*30, State: model.Online, DomOK: 6, DomN: 6, IntlOK: 6, IntlN: 6, DomRTT: 2, IntlRTT: 80}
		if i == 60 {
			p.State, p.IntlOK, p.IntlRTT = model.National, 0, 0
		}
		must(t, d.AddPulse(p))
	}
	b, err := d.NetBuckets(model.Ranges[0], now)
	must(t, err)
	bad := 0
	for _, x := range b {
		if x.State == model.National {
			bad++
			if x.IntlRTT != 80 || x.Intl >= 100 {
				t.Errorf("%+v", x)
			}
		}
	}
	if bad != 1 {
		t.Error("slices that show the cut:", bad)
	}
}

func TestProtoSince(t *testing.T) {
	d := open(t)
	for i, ok := range []bool{true, false, true, true} {
		must(t, d.AddProto(model.Proto{ID: "x", At: now - 400 + int64(i)*100, OK: ok}))
	}
	p := model.Proto{ID: "x"}
	must(t, d.Proto(&p, model.Ranges[0], now))
	if !p.OK || p.Since != now-200 || len(p.Strip) != 48 {
		t.Errorf("%+v", p)
	}
}

func TestFold(t *testing.T) {
	ev := func(at int64, site, from, to string) model.Event {
		return model.Event{At: at, Kind: "site", Site: site, From: from, To: to, Text: site}
	}
	got := Fold([]model.Event{
		ev(1000, "a", "open", "filtered"), ev(990, "x", "open", "refused"), ev(980, "b", "open", "filtered"), ev(970, "c", "open", "filtered"),
		{At: 960, Kind: "net", Text: "n"}, ev(50, "d", "open", "filtered"),
	})
	if len(got) != 4 || len(got[0].Hosts) != 3 || got[0].Site != "" || got[1].Site != "x" || got[3].Site != "d" {
		t.Errorf("%+v", got)
	}
	if p := got[0].Parts; len(p) != 3 || p[0].Site != "a" || p[2].At != 970 || got[1].Parts != nil {
		t.Errorf("parts: %+v", p)
	}
}

func TestEventsPaging(t *testing.T) {
	d := open(t)
	for i := range int64(10) {
		must(t, d.AddEvent(model.Event{At: i, Kind: "net", Text: "Line 100%"}))
	}
	a, err := d.Events(Filter{Q: "line 100%", Limit: 4})
	must(t, err)
	b, err := d.Events(Filter{Kind: "net", Before: a[3].ID, Limit: 100})
	must(t, err)
	if len(a) != 4 || a[0].At != 9 || len(b) != 6 {
		t.Error(len(a), len(b))
	}
}

func TestLegacy(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "history"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"hosts":["a.com","b.com"],"groups":{"g":["b.com"]}}`), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "history", "a.com.jsonl"), []byte("{\"t\":1799999000,\"u\":true,\"r\":3.5}\nbroken\n{\"t\":1799999100,\"u\":false}\n"), 0o600))
	d := open(t)
	sites, checks, err := d.ImportLegacy(dir, now)
	must(t, err)
	if sites != 2 || checks != 2 {
		t.Error(sites, checks)
	}
	if sites, _, _ = d.ImportLegacy(dir, now); sites != 0 {
		t.Error("it should happen once")
	}
}

func TestUpgradeFromOneZero(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.db")
	w, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE sites (id INTEGER PRIMARY KEY, host TEXT UNIQUE NOT NULL, mine INT NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT '', layers TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '',
			since INT NOT NULL DEFAULT 0, checked INT NOT NULL DEFAULT 0, ips TEXT NOT NULL DEFAULT '', ok INT NOT NULL DEFAULT 0, rtt REAL NOT NULL DEFAULT 0, report TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE events (id INTEGER PRIMARY KEY, ts INT, kind TEXT, site TEXT, was TEXT, now TEXT, text TEXT)`,
		`INSERT INTO sites (host, status) VALUES ('a.com', 'open')`,
		`INSERT INTO events (ts, kind, site, was, now, text) VALUES (1, 'net', '', '', '', 'x'), (2, 'site', 'a.com', '', '', 'y')`,
	} {
		if _, err := w.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	for range 2 { // opening it a second time changes nothing
		d, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if l, err := d.Sites(); err != nil || len(l) != 1 || l[0].Status != "open" {
			t.Error("sites:", l, err)
		}
		if l, err := d.Events(Filter{Level: model.Important, Limit: 9}); err != nil || len(l) != 1 || l[0].Text != "x" {
			t.Error("only the connection's event is an important one:", l, err)
		}
		d.Close()
	}
}

func TestItems(t *testing.T) {
	d := open(t)
	var ps []model.Point
	for i := range int64(100) {
		ps = append(ps, model.Point{T: now - i*600, V: 50 + float64(i%3)})
	}
	if err := errors.Join(d.AddPoints("dns.x", "dns", ps), d.AddPoints("dns.x/up", "", ps[:3]), d.SaveItem(model.Item{ID: "dns.x", Group: "dns", Name: "X", Value: 50})); err != nil {
		t.Fatal(err)
	}
	if v, n, err := d.Usual("dns.x", now); err != nil || v != 51 || n != 99 {
		t.Error("usual:", v, n, err)
	}
	l, err := d.Items(now)
	if err != nil || len(l) != 1 || l[0].Name != "X" || l[0].Line[SparkSlots-1] < 50 || l[0].Line[0] != -1 {
		t.Error("the sides aren't things of their own:", l, err)
	}
	if p, err := d.Points("dns.x", model.RangeByID("hour"), now); err != nil || len(p) != 6 {
		t.Error("points of an hour:", p, err)
	}
	if err := d.Prune(now-3600*5, 0); err != nil {
		t.Fatal(err)
	}
	if _, n, _ := d.Usual("dns.x", now+1); n < 35 || n > 50 {
		t.Error("old values should be thinned out to one an hour, there are", n)
	}
	if err := d.RemoveItem("dns.x"); err != nil {
		t.Fatal(err)
	}
	if it, err := d.Item("dns.x"); it != nil || err != nil {
		t.Error("still there:", it, err)
	}
}

func TestFacts(t *testing.T) {
	d := open(t)
	for i, x := range []struct{ value, before string }{{"A", ""}, {"A", ""}, {"", ""}, {"B", "A"}, {"A", ""}, {"B", ""}, {"C", "B"}} {
		if got, err := d.Fact(1, "issuer", x.value, now+int64(i)); err != nil || got != x.before {
			t.Errorf("step %d: %q after %q, %v", i, got, x.before, err)
		}
	}
	if got, _ := d.Fact(1, "issuer", "A", now+40*86400); got != "C" {
		t.Errorf("after a month it is news again, got %q", got)
	}
}

func TestFoldCountry(t *testing.T) {
	var l []model.Event
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		l = append(l, model.Event{At: 100, Kind: "country", Site: "hosting." + n, From: "good", To: "bad", Level: 1, Text: n + ": no answer"})
	}
	l = append(l, model.Event{At: 100, Kind: "country", Site: "dns.A", From: "good", To: "bad", Text: "A: no answer"})
	f := Fold(l)
	if len(f) != 2 || len(f[0].Hosts) != 5 || f[0].Level != model.Important || f[0].Hosts[1] != "B" || f[1].Hosts != nil {
		t.Errorf("%+v", f)
	}
}
