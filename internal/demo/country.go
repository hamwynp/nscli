package demo

import (
	"math"
	"math/rand/v2"

	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/model"
)

type thing struct {
	id, group, name, note, state, detail, unit string
	value                                      float64
}

var things = []thing{
	{"bgp", "world", "Networks the world has a way to", "blocks of 256 addresses", model.Good, "", "networks", 41425},
	{"up", "world", "Networks that answer pings", "blocks of 256 addresses", model.Good, "", "networks", 11376},
	{"latency", "world", "Delay from abroad", "to addresses inside", model.Good, "", "ms", 228},
	{"loss", "world", "Packets lost from abroad", "pings to addresses inside", model.Good, "", "%", 37},
	{"google", "world", "Google searches", "compared with what this hour usually brings", model.Good, "", "%", 104},
	{"64500", "providers", "Example Telecom", "home lines", model.Good, "AS64500, signs of blocking on 36% of the pages volunteers tried", "networks", 12464},
	{"64501", "providers", "Example Mobile", "mobile", model.Good, "AS64501, signs of blocking on 41% of the pages volunteers tried", "networks", 9064},
	{"64502", "providers", "Second Mobile", "mobile", model.Bad, "AS64502, signs of blocking on 43% of the pages volunteers tried", "networks", 1610},
	{"64503", "providers", "Example Fiber", "home lines", model.Good, "AS64503", "networks", 1070},
	{"64504", "providers", "Example Cloud", "cloud, CDN", model.Good, "AS64504", "networks", 205},
	{"networks", "carriers", "Networks on the internet", "of 863 registered in the country", model.Good, "", "networks", 600},
	{"64510", "carriers", "Northern Transit", "AZ", model.Good, "AS64510", "%", 41.2},
	{"64511", "carriers", "Example Backbone", "DE", model.Good, "AS64511", "%", 24.6},
	{"64512", "carriers", "Sea Cable Group", "IT", model.Good, "AS64512", "%", 18.3},
	{"64513", "carriers", "Gulf Carrier", "OM", model.Odd, "AS64513", "%", 2.1},
	{"cloudflare", "paths", "Cloudflare", "1.1.1.1", model.Good, "Example Telecom › Northern Transit › Cloudflare", "ms", 17},
	{"google", "paths", "Google", "8.8.8.8", model.Good, "Example Telecom › Example Backbone › Google", "ms", 87},
	{"russia", "regions", "Russia", "Moscow", model.Good, "varies by 1 ms", "ms", 56},
	{"germany", "regions", "Germany", "Frankfurt", model.Good, "varies by 1 ms", "ms", 83},
	{"india", "regions", "India", "Mumbai", model.Odd, "varies by 24 ms, 20% lost", "ms", 342},
	{"us-east", "regions", "United States, east", "New Jersey", model.Good, "varies by 2 ms", "ms", 153},
	{"japan", "regions", "Japan", "Tokyo", model.Good, "varies by 1 ms", "ms", 314},
	{"cloudflare", "hosting", "Cloudflare", "CDN", model.Good, "", "ms", 81},
	{"aws", "hosting", "Amazon AWS", "cloud", model.Good, "", "ms", 82},
	{"google", "hosting", "Google Cloud", "cloud", model.Good, "", "ms", 106},
	{"hetzner", "hosting", "Hetzner", "servers", model.Good, "", "ms", 82},
	{"digitalocean", "hosting", "DigitalOcean", "servers", model.Bad, "no answer in time", "ms", 0},
	{"docker", "hosting", "Docker Hub", "software", model.Good, "", "ms", 170},
	{"web_connectivity", "apps", "Websites", "all pages that volunteers tried", model.Odd, "26266 of 68921 tests in 3 days", "% blocked", 38.1},
	{"telegram", "apps", "Telegram", "messenger", model.Bad, "526 of 605 tests in 3 days", "% blocked", 86.9},
	{"whatsapp", "apps", "WhatsApp", "messenger", model.Bad, "475 of 554 tests in 3 days", "% blocked", 85.7},
	{"tor", "apps", "Tor", "way around blocking", model.Good, "65 of 569 tests in 3 days", "% blocked", 11.4},
	{"192.0.2.53", "dns", "Example Telecom", "inside", model.Odd, "false answer 10.10.34.x for www.youtube.com", "ms", 12},
	{"192.0.2.54", "dns", "Example DNS", "inside", model.Odd, "the restricted version for www.youtube.com", "ms", 12},
	{"8.8.8.8", "dns", "Google", "abroad", model.Odd, "false answer 10.10.34.x for www.youtube.com, put in on the way", "ms", 120},
	{"a.nic.ir", "names", "a.nic.ir", "knows every domain under .ir", model.Good, "", "ms", 3.8},
	{"root-k", "names", "Root K", "root server", model.Good, "the copy ns3.ir-thr.k.ripe.net", "ms", 2.6},
	{"root-a", "names", "Root A", "root server", model.Good, "the copy nnn1-nlams-6a", "ms", 84},
	{"22", "ports", "SSH", "port 22", model.Good, "", "ms", 160},
	{"25", "ports", "Mail servers", "port 25", model.Bad, "no answer in time", "ms", 0},
	{"80", "ports", "Web", "port 80", model.Odd, "something nearer answers in its place: the server itself takes 169 ms", "ms", 2.1},
	{"443", "ports", "Secure web", "port 443", model.Good, "", "ms", 165},
	{"51820", "ports", "WireGuard's port", "port 51820", model.Good, "", "ms", 169},
}

// what the unusual ones were before, and since when they aren't
var broke = map[string]struct {
	before float64
	ago    int64
}{
	"providers.64502":      {4812, 5 * 3600},
	"regions.india":        {203, 9 * 3600},
	"carriers.64513":       {9.4, 3 * 86400},
	"hosting.digitalocean": {88, 2 * 86400},
}

var hops = []model.Hop{
	{N: 1, IP: "192.168.1.1", MS: 0.6}, {N: 2, IP: "203.0.113.1", MS: 2.4, AS: 64500, Name: "Example Telecom", CC: "IR"}, {N: 3},
	{N: 4, IP: "10.20.0.9", MS: 3.7}, {N: 5, IP: "198.51.100.33", MS: 16.1, AS: 64510, Name: "Northern Transit", CC: "AZ"}, {N: 6, IP: "1.1.1.1", MS: 16.8, AS: 13335, Name: "Cloudflare", CC: "US"},
}

func fillCountry(d *db.DB, r *rand.Rand, now int64) error {
	for _, x := range things {
		it := model.Item{ID: x.group + "." + x.id, Group: x.group, Name: x.name, Note: x.note, State: x.state, Value: x.value, Unit: x.unit, Usual: x.value, Detail: x.detail, At: now - 300}
		b, changed := broke[it.ID]
		if changed {
			it.Usual, it.Since = b.before, now-b.ago
		}
		if x.group == "paths" {
			it.Hops = hops
		}
		var points []model.Point
		for t := now - days*86400; t <= now; t += 3600 {
			v := x.value
			if changed && t < it.Since {
				v = b.before
			}
			wobble := 0.01
			if x.unit == "ms" {
				wobble = 0.06
			}
			if x.id == "up" || x.id == "google" && x.group == "world" {
				wobble = 0.05
				v *= 1 + 0.06*math.Sin(float64(t%86400)/86400*2*math.Pi)
			}
			if x.group == "world" && x.id != "latency" && x.id != "loss" && t > now-11*86400 && t < now-11*86400+31*3600 {
				v *= 0.22 // the shutdown
			}
			if v = v * (1 + wobble*(r.Float64()*2-1)); v > 0 {
				points = append(points, model.Point{T: t, V: v})
			}
		}
		if err := d.AddPoints(it.ID, it.Group, points); err != nil {
			return err
		}
		if err := d.SaveItem(it); err != nil {
			return err
		}
	}
	return nil
}

func dossier(s site, owner string, as int, now int64) model.Dossier {
	blocked := s.status == model.Filtered
	status, verdict, ips := model.Open, "true", []string{"198.51.100.7"}
	if blocked {
		verdict, ips = "false", []string{"10.10.34.36"}
	}
	d := model.Dossier{Host: s.host, At: now - 3000,
		Addresses: []model.Address{{IP: "198.51.100.7", Name: "web7.example.net", AS: as, Owner: owner, Prefix: "198.51.100.0/24", Country: "DE", City: "Frankfurt am Main", RPKI: "valid", Seen: 100, Abuse: "abuse@example.net"}},
		Records: []model.Record{{Type: "A", Name: s.host, Value: "198.51.100.7", TTL: 300}, {Type: "NS", Name: s.host, Value: "ns1.example.net", TTL: 86400}, {Type: "NS", Name: s.host, Value: "ns2.example.net", TTL: 86400},
			{Type: "MX", Name: s.host, Value: "10 mail.example.net", TTL: 3600}, {Type: "TXT", Name: s.host, Value: "v=spf1 include:example.net -all", TTL: 3600}},
		Answers: []model.Answer{{Server: "Example Telecom", IP: "192.0.2.53", Inside: true, IPs: ips, Verdict: verdict, MS: 5.9}, {Server: "Example DNS", IP: "192.0.2.54", Inside: true, IPs: ips, Verdict: verdict, MS: 6.3},
			{Server: "Google", IP: "8.8.8.8", IPs: ips, Verdict: verdict, MS: 3.4, Injected: blocked}},
		TLS: "1.3, TLS_AES_128_GCM_SHA256",
		Certs: []model.Cert{{Name: s.host, Issuer: "Let's Encrypt", Names: []string{s.host, "www." + s.host}, From: now - 30*86400, Until: now + 60*86400, Key: "ECDSA P-256", Sig: "ECDSA-SHA384", Serial: "4a1f9c", SHA256: "9f2c5d0e"},
			{Name: "E7", Issuer: "Internet Security Research Group", From: now - 600*86400, Until: now + 900*86400, Key: "ECDSA P-384", Sig: "SHA256-RSA"}},
		Registration: &model.Registration{Domain: s.host, Registrar: "Example Registrar", Created: now - 6000*86400, Changed: now - 120*86400, Until: now + 245*86400, NS: []string{"ns1.example.net", "ns2.example.net"}, State: []string{"client transfer prohibited"}},
		Path:         hops,
		Names:        []string{"api." + s.host, "mail." + s.host, s.host, "www." + s.host},
		Providers:    []model.Elsewhere{{Key: "64500", Name: "Example Telecom", OK: 140, Blocked: 6, Count: 149}, {Key: "64501", Name: "Example Mobile", OK: 88, Blocked: 41, Count: 133}, {Key: "64503", Name: "Example Fiber", OK: 52, Blocked: 1, Count: 53}},
	}
	for i := int64(29); i >= 0; i-- {
		bad := int(i % 4)
		if blocked {
			bad = 12 + int(i%5)
		}
		d.Days = append(d.Days, model.Elsewhere{Key: dayText(now - i*86400), OK: 18 - bad, Blocked: bad, Count: 18})
	}
	if blocked {
		for i := range d.Providers {
			d.Providers[i].OK, d.Providers[i].Blocked = d.Providers[i].Blocked, d.Providers[i].OK
		}
		d.Certs, d.TLS, d.Missing = nil, "", []string{"certificate", "page"}
		return d
	}
	if s.status != model.Open {
		status = s.status
	}
	d.Page = &model.Page{Visits: []model.Visit{{URL: "https://" + s.host + "/", Code: 301, MS: 96}, {URL: "https://www." + s.host + "/", Code: 200, MS: 110}}, Status: 200,
		Title: "Example page", Description: "What this page would say about itself", Language: "en", Bytes: 84213, DNS: 4, Connect: 82, Secure: 91, First: 110, Total: 148, HTTP: "2.0", Tech: []string{"nginx", "React", "Google Fonts"},
		Headers: []model.Record{{Name: "Server", Value: "nginx"}, {Name: "Strict-Transport-Security", Value: "max-age=31536000"}},
		Safety:  []model.Step{{Name: "Sends visitors to HTTPS", OK: true}, {Name: "Insists on HTTPS (HSTS)", OK: true}, {Name: "Limits what scripts may do (CSP)"}, {Name: "DNS answers are signed (DNSSEC)"}},
		Needs:   []model.Need{{Host: "fonts.googleapis.com", Kinds: []string{"style"}, Status: status}, {Host: "platform.x.com", Kinds: []string{"script"}, Status: model.Filtered, Detail: "DNS gives a false answer"}},
		Files:   []string{"/robots.txt", "/sitemap.xml"}}
	return d
}
