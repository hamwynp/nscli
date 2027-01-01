package probe

import (
	"context"
	"encoding/json"
	"os"
	"testing"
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
			t.Log(r.OK, r.Ms, r.Detail)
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
