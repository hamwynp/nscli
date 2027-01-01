package probe

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The live tests need the real network, so they only run when asked:
//
//	LIVE=1 go test -v -run Live ./internal/probe
func live(t *testing.T) context.Context {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1 to measure the real network")
	}
	t.Parallel()
	return t.Context()
}

func TestLiveProtocols(t *testing.T) {
	live(t)
	for _, p := range Protocols {
		t.Run(p.ID, func(t *testing.T) {
			ctx := live(t)
			r := p.Run(ctx)
			t.Log(p.ID, r.OK, r.Ms, r.Detail)
		})
	}
}

func TestLiveSites(t *testing.T) {
	live(t)
	for _, h := range []string{"youtube.com", "telegram.org", "github.com", "digikala.com", "openai.com", "docker.com", "nosuch-zz.com", "1.1.1.1", "github.com:22"} {
		t.Run(h, func(t *testing.T) {
			ctx := live(t)
			r := CheckSite(ctx, h, nil)
			steps, _ := json.Marshal(r.Steps)
			t.Log(r.Status, r.Layers, r.Detail, string(steps))
		})
	}
}

func TestLiveNetwork(t *testing.T) {
	ctx := live(t)
	t.Logf("%+v", Pulse(ctx, &AddrBook{}, Countries["IR"].Refs, InternationalRefs, 0))
	country, address, err := Where(ctx)
	t.Log(country, Operator(ctx, address), err)
}

func TestLiveLimits(t *testing.T) {
	ctx := live(t)
	l, err := MeasureLimits(ctx, "github.com", false, func(s string) { t.Log(s) })
	out, _ := json.Marshal(l)
	t.Log(string(out), err)
}

func TestLiveCountry(t *testing.T) {
	live(t)
	for _, g := range Groups {
		t.Run(g.ID, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			l, err := g.Run(t.Context(), "IR", time.Now().Unix()-6*3600)
			t.Log(g.ID, err, time.Since(start).Round(100*time.Millisecond))
			for _, x := range l {
				t.Logf("  %-22s %-34s %-5s %9.1f %-10s %s (%d points)", x.ID, x.Name+" ["+x.Note+"]", x.State, x.Value, x.Unit, x.Detail, len(x.Past))
			}
		})
	}
}

func TestLiveDossier(t *testing.T) {
	live(t)
	for _, h := range []string{"digikala.com", "github.com", "youtube.com", "irna.ir"} {
		t.Run(h, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			d := Investigate(t.Context(), h, "IR", nil, true)
			data, _ := json.Marshal(d)
			t.Log(h, time.Since(start).Round(100*time.Millisecond), "missing:", d.Missing, len(data), "bytes\n"+string(data[:min(len(data), 9000)]))
		})
	}
}
