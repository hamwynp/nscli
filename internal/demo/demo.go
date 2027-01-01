// Package demo fills a database with a made-up month, to try the app and take screenshots without a daemon.
package demo

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/model"
)

type site struct {
	host, group, status, detail string
	layers                      []string
	rtt                         float64
	mine                        bool
}

var sites = []site{
	{"example-shop.ir", "mine", model.Open, "loads (200)", nil, 4, true},
	{"vps.example.net:22", "mine", model.Open, "port 22 answers", nil, 96, true},
	{"digikala.com", "iran", model.Open, "loads (301)", nil, 2.4, false},
	{"aparat.com", "iran", model.Open, "loads (301)", nil, 2.9, false},
	{"divar.ir", "iran", model.Open, "loads (200)", nil, 3.1, false},
	{"snapp.ir", "iran", model.Open, "loads (307)", nil, 5.2, false},
	{"irna.ir", "iran", model.Open, "loads (200)", nil, 2.2, false},
	{"torob.com", "iran", model.Open, "loads (200)", nil, 3.8, false},
	{"namava.ir", "iran", model.Unreachable, "the site has a fault (502)", nil, 3.3, false},
	{"google.com", "global", model.Open, "loads (301)", nil, 76, false},
	{"github.com", "dev", model.Open, "loads (200)", nil, 88, false},
	{"wikipedia.org", "global", model.Open, "loads (301)", nil, 101, false},
	{"youtube.com", "global", model.Filtered, "DNS gives a false answer, and connections that name it are cut", []string{"dns", "sni"}, 79, false},
	{"x.com", "global", model.Filtered, "DNS gives a false answer, and connections that name it are cut", []string{"dns", "sni"}, 17, false},
	{"instagram.com", "global", model.Filtered, "DNS gives a false answer, and connections that name it are cut", []string{"dns", "sni"}, 84, false},
	{"telegram.org", "global", model.Filtered, "DNS gives a false answer", []string{"dns"}, 0, false},
	{"discord.com", "global", model.Filtered, "connections that name it are cut", []string{"sni"}, 17, false},
	{"docker.com", "dev", model.Refused, "the site turns this address away (403)", nil, 78, false},
	{"gitlab.com", "dev", model.Open, "asks for a browser check first", nil, 16, false},
	{"npmjs.com", "dev", model.Open, "loads (200)", nil, 15, false},
	{"python.org", "dev", model.Open, "loads (301)", nil, 92, false},
	{"archlinux.org", "dev", model.Open, "loads (200)", nil, 109, false},
	{"adobe.com", "global", model.Refused, "the site turns this address away (403)", nil, 119, false},
	{"netflix.com", "global", model.Open, "loads (302)", nil, 104, false},
	{"bbc.com", "news", model.Filtered, "DNS gives a false answer", []string{"dns"}, 82, false},
	{"reuters.com", "news", model.Open, "loads (200)", nil, 90, false},
	{"openai.com", "global", model.Open, "loads (200)", nil, 15, false},
	{"microsoft.com", "global", model.Open, "loads (200)", nil, 122, false},
	{"amazon.com", "global", model.Open, "loads (200)", nil, 131, false},
	{"stackoverflow.com", "dev", model.Open, "asks for a browser check first", nil, 16, false},
}

const days = 30

// Fill expects an empty database.
func Fill(d *db.DB, now int64) error {
	r := rand.New(rand.NewPCG(7, 7))
	start := now - days*86400
	for k, v := range map[string]string{"country": "IR", "address": "203.0.113.24", "operator": "Example Telecom (AS64500)", "legacy": "demo"} {
		if err := d.SetMeta(k, v); err != nil {
			return err
		}
	}
	for _, s := range sites {
		if _, err := d.AddSites([]string{s.host}, s.group, s.mine); err != nil {
			return err
		}
	}

	// the connection: a shutdown eleven days ago, a shaky evening this week, one short outage today
	cuts := []struct {
		from, to int64
		state    string
	}{
		{now - 11*86400, now - 11*86400 + 31*3600, model.National},
		{now - 11*86400 + 31*3600, now - 11*86400 + 40*3600, model.Limited},
		{now - 3*86400 - 7200, now - 3*86400 + 9000, model.Limited},
		{now - 9*3600, now - 9*3600 + 1500, model.Offline},
	}
	stateAt := func(t int64) string {
		for _, c := range cuts {
			if t >= c.from && t < c.to {
				return c.state
			}
		}
		return model.Online
	}
	last := ""
	for t := start; t <= now; t += 300 {
		evening := math.Max(0, math.Sin(float64(t%86400)/86400*2*math.Pi-2.2))
		p := model.Pulse{At: t, State: stateAt(t), DomOK: 6, DomN: 6, IntlOK: 6, IntlN: 6, Gateway: true,
			DomRTT: 2.3 + evening*3 + r.Float64()*1.2, IntlRTT: 82 + evening*45 + r.Float64()*14}
		switch p.State {
		case model.National:
			p.IntlOK, p.IntlRTT = 0, 0
		case model.Limited:
			p.IntlOK, p.IntlRTT = 2, p.IntlRTT*2.1
		case model.Offline:
			p.DomOK, p.IntlOK, p.DomRTT, p.IntlRTT = 0, 0, 0, 0
		}
		if err := d.AddPulse(p); err != nil {
			return err
		}
		if p.State != last {
			if err := d.StartNet(t, p.State); err != nil {
				return err
			}
			last = p.State
		}
	}

	list, err := d.Sites()
	if err != nil {
		return err
	}
	ids := map[string]int64{}
	for _, s := range list {
		ids[s.Host] = s.ID
	}
	var samples []db.Sample
	for _, s := range sites {
		usable := s.status == model.Open || s.status == model.Refused
		step := int64(1800)
		for t := start; t <= now; t += step {
			if t > now-86400 {
				step = 600
			}
			st := stateAt(t)
			ok := usable && st != model.Offline && (s.group == "iran" || s.host == "example-shop.ir" || st == model.Online || st == model.Limited && r.Float64() < 0.5) && r.Float64() > 0.004
			if s.host == "discord.com" && t < now-5*86400 && st == model.Online {
				ok = true
			}
			samples = append(samples, db.Sample{Site: ids[s.host], At: t, OK: ok, RTT: s.rtt * (0.9 + r.Float64()*0.35)})
		}
	}
	if err := d.AddSamples(samples, start); err != nil {
		return err
	}
	for _, s := range sites {
		rep := model.Report{Host: s.host, At: start, Status: s.status, Layers: s.layers, Detail: s.detail, RTT: s.rtt, IPs: []string{"198.51.100.7"}}
		rep.Steps = steps(s)
		if s.host == "discord.com" {
			early := rep
			early.Status, early.Layers, early.Detail = model.Open, nil, "loads (200)"
			if err := d.SaveReport(ids[s.host], early, true); err != nil {
				return err
			}
			rep.At = now - 5*86400
		}
		if err := d.SaveReport(ids[s.host], rep, true); err != nil {
			return err
		}
		if err := d.SaveReport(ids[s.host], func() model.Report { x := rep; x.At = now - 240; return x }(), false); err != nil {
			return err
		}
	}

	for t := now - 86400*days; t <= now; t += 3600 {
		blocked := 5
		if t > now-5*86400 {
			blocked = 6
		}
		if err := d.AddCensus(t, "international", map[string]int{model.Open: 22 - blocked - 2, model.Filtered: blocked, model.Refused: 2}); err != nil {
			return err
		}
	}
	for t := now - 86400*days; t <= now; t += 4 * 3600 {
		if stateAt(t) != model.Online {
			continue
		}
		slow := math.Max(0, math.Sin(float64(t%86400)/86400*2*math.Pi-2.2))
		for k, v := range map[string]float64{"domestic": 88 - slow*12, "international": 46 - slow*24, "upload": 11 - slow*2} {
			if err := d.AddSpeed(model.Speed{At: t, Kind: k, Mbps: v * (0.92 + r.Float64()*0.16)}); err != nil {
				return err
			}
		}
	}
	bad := map[string]string{"dns-honest": "false answer 10.10.34.36 for youtube.com", "dot": "no answer in time", "smtp25": "no answer in time", "ipv6": "no answer in time", "telegram": "no answer in time"}
	for _, id := range []string{"dns-honest", "dns-udp", "doh", "dot", "http", "https", "quic", "stun", "ssh", "smtp", "smtp25", "ntp", "push", "telegram", "whatsapp", "signal", "tor", "ping", "ipv6"} {
		for t := now - 7*86400; t <= now; t += 1800 {
			p := model.Proto{ID: id, At: t, OK: bad[id] == "", Ms: 70 + r.Float64()*60, Detail: bad[id]}
			if id == "quic" && t > now-30*3600 && t < now-20*3600 {
				p.OK, p.Detail = false, "no answer in time"
			}
			if err := d.AddProto(p); err != nil {
				return err
			}
		}
	}

	shop := model.Limits{Host: "example-shop.ir", Full: true, IP: "198.51.100.7", RDNS: "srv7.example-host.ir", PingOK: true, RTTMin: 3.6, RTTAvg: 4.1, RTTMax: 6.9, Jitter: 0.7,
		MTU: 1492, MinPingMs: 5, Ports: []model.Port{{Port: 22, Name: "SSH", Banner: "SSH-2.0-OpenSSH_9.6"}, {Port: 80, Name: "HTTP"}, {Port: 443, Name: "HTTPS"}},
		MaxConns: 256, ConnsCap: true, MaxRate: 40, RateNote: "at 80/s answers turn into 503", MaxHeader: 16 << 10, MaxBody: 10 << 20,
		HTTPStatus: 200, TTFB: 38, Server: "nginx", HTTP2: true, Gzip: "gzip", ToHTTPS: true, HSTS: true,
		TLSVersions: []string{"1.2", "1.3"}, CertIssuer: "Let's Encrypt", CertNames: []string{"example-shop.ir", "www.example-shop.ir"}, CertExpires: now + 41*86400,
		Domain: "example-shop.ir", DomainUntil: now + 212*86400, NS: []string{"ns1.example-host.ir", "ns2.example-host.ir"}, MX: []string{"mail.example-shop.ir"},
		A: []string{"198.51.100.7"}, TTL: 3600, SPF: true}
	for i := int64(6); i >= 0; i-- {
		l := shop
		l.At = now - i*86400 - 5000
		if i > 2 {
			l.MaxRate, l.RateNote = 20, "at 40/s answers turn into 503"
		}
		if err := d.AddLimits(ids[l.Host], l); err != nil {
			return err
		}
	}
	vps := model.Limits{Host: "vps.example.net:22", Full: true, At: now - 7000, IP: "192.0.2.80", PingOK: true, RTTMin: 94, RTTAvg: 96, RTTMax: 103, Jitter: 2.1, MTU: 1420, MinPingMs: 10,
		Ports: []model.Port{{Port: 22, Name: "SSH", Banner: "SSH-2.0-OpenSSH_10.0"}}, MaxConns: 38, Domain: "example.net", DomainUntil: now + 19*86400, Registrar: "Example Registrar", A: []string{"192.0.2.80"}, TTL: 300}
	if err := d.AddLimits(ids[vps.Host], vps); err != nil {
		return err
	}

	if err := fillCountry(d, r, now); err != nil {
		return err
	}
	owners := []string{"Example Backbone", "Example Cloud", "Northern Transit"}
	for i, s := range sites {
		if err := d.SetOwner(ids[s.host], 64511+i%3, owners[i%3]); err != nil {
			return err
		}
		if err := d.SaveDossier(ids[s.host], dossier(s, owners[i%3], 64511+i%3, now)); err != nil {
			return err
		}
	}

	ev := func(at int64, kind, site, from, to, text string) model.Event {
		level := map[string]int{"net": model.Important, "proto": model.Important, "about": model.Minor}[kind]
		if level == 0 && kind != "about" {
			level = model.Normal
		}
		if site == "providers.64502" {
			level = model.Important
		}
		return model.Event{Level: level, At: at, Kind: kind, Site: site, From: from, To: to, Text: text}
	}
	events := []model.Event{
		ev(cuts[0].from, "net", "", model.Online, model.National, "Only the national network works: nothing abroad answers"),
		ev(cuts[1].from, "net", "", model.National, model.Limited, "The connection is limited: 2 of 6 references abroad and 6 of 6 inside answer"),
		ev(cuts[1].to, "net", "", model.Limited, model.Online, "The connection is back to normal"),
		ev(now-5*86400, "site", "discord.com", model.Open, model.Filtered, "discord.com went from open to filtered: connections that name it are cut"),
		ev(cuts[2].from, "net", "", model.Online, model.Limited, "The connection is limited: 2 of 6 references abroad and 6 of 6 inside answer"),
		ev(cuts[2].to, "net", "", model.Limited, model.Online, "The connection is back to normal"),
		ev(now-2*86400-4000, "limits", "example-shop.ir", "", "", "example-shop.ir: requests per second went from 20 to 40"),
		ev(now-3*86400, "country", "carriers.64513", model.Good, model.Odd, "Gulf Carrier: 2.1%, usually 9.4%"),
		ev(now-2*86400, "country", "hosting.digitalocean", model.Good, model.Bad, "DigitalOcean: no answer in time"),
		ev(now-31*3600, "about", "github.com", "Example Backbone", "Example Cloud", "github.com is on the network of Example Cloud now, before Example Backbone"),
		ev(now-30*3600, "proto", "", "works", "blocked", "HTTP/3 (QUIC) stopped working: no answer in time"),
		ev(now-20*3600, "proto", "", "blocked", "works", "HTTP/3 (QUIC) works again"),
		ev(now-14*3600, "address", "", "203.0.113.90", "203.0.113.24", "The public address changed from 203.0.113.90 to 203.0.113.24 (Example Telecom (AS64500))"),
		ev(now-9*3600-60, "country", "regions.india", model.Good, model.Odd, "India: 342 ms, usually 203 ms"),
		ev(cuts[3].from, "net", "", model.Online, model.Offline, "Offline: the router answers, the provider doesn't"),
		ev(cuts[3].to, "net", "", model.Offline, model.Online, "The connection is back to normal"),
	}
	for i, h := range []string{"docker.com", "adobe.com"} {
		events = append(events, ev(now-5*3600+int64(i)*60, "site", h, model.Open, model.Refused, h+" went from open to refused: the site turns this address away (403)"))
	}
	events = append(events, ev(now-5*3600+600, "country", "providers.64502", model.Good, model.Bad, "Second Mobile: 1,610 networks, usually 4,812 networks"))
	slices.SortStableFunc(events, func(a, b model.Event) int { return cmp.Compare(a.At, b.At) })
	for _, e := range events {
		if err := d.AddEvent(e); err != nil {
			return err
		}
	}
	return nil
}

func dayText(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02") }

func steps(s site) []model.Step {
	has := func(l string) bool { return len(s.layers) > 0 && (s.layers[0] == l || len(s.layers) > 1) }
	out := []model.Step{{Name: "DNS", OK: !has("dns"), Ms: 2.9, Detail: "198.51.100.7"}, {Name: "DNS over HTTPS", OK: true, Ms: 24, Detail: "198.51.100.7"}}
	if has("dns") {
		out[0].Detail = "false answer 10.10.34.36"
	}
	if s.rtt == 0 {
		return append(out, model.Step{Name: "Connect to port 443", Detail: "no answer in time"})
	}
	out = append(out, model.Step{Name: "Connect to port 443", OK: true, Ms: s.rtt})
	if has("sni") {
		return append(out, model.Step{Name: "Secure connection", Ms: 3, Detail: "cut off"}, model.Step{Name: "Same server, other name", OK: true, Detail: "answers, so the name is what gets cut"})
	}
	return append(out, model.Step{Name: "Secure connection", OK: true, Ms: s.rtt * 1.2}, model.Step{Name: "Page", OK: s.status == model.Open, Ms: s.rtt * 1.1, Detail: fmt.Sprint(map[string]string{model.Open: "200 OK", model.Refused: "403 Forbidden"}[s.status])})
}
