package probe

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/hamwynp/nscli/internal/model"
)

// records stands in for the public services. The answers are shortened real ones.
func records(t *testing.T) {
	t.Helper()
	answers := map[string]string{
		"/ripe/asn-neighbours/data.json": `{"data":{"neighbours":[{"asn":10,"type":"left","power":300},{"asn":20,"type":"left","power":100},{"asn":30,"type":"right","power":900},{"asn":99,"type":"left","power":5000}]}}`,
		"/ripe/country-asns/data.json":   `{"data":{"countries":[{"routed":"{AsnSingle(99), AsnSingle(98)}","non_routed":"{AsnSingle(97)}"}]}}`,
		"/ripe/routing-status/data.json": `{"data":{"visibility":{"v4":{"ris_peers_seeing":158,"total_ris_peers":316}},"announced_space":{"v4":{"prefixes":3,"ips":1024}}}}`,
		"/ioda/signals/raw/country/IR":   `{"data":[[{"datasource":"bgp","subtype":"","from":1000,"step":300,"values":[5,null,7]},{"datasource":"ping-slash24-loss","from":1000,"step":600,"values":[[{"agg_values":{"loss_pct":37.5}}],null]},{"datasource":"gtr-sarima","subtype":"WEB_SEARCH","from":1000,"step":1800,"values":[[{"agg_values":{"observed":50,"predicted":200}}]]},{"datasource":"gtr","subtype":"WEB_SEARCH","from":1,"step":1,"values":[1]}]]}`,
		"/ooni/aggregation":              `{"result":[{"probe_asn":44244,"anomaly_count":4,"confirmed_count":6,"failure_count":1,"ok_count":9,"measurement_count":20,"measurement_start_day":"2026-12-30"},{"probe_asn":58224,"anomaly_count":0,"confirmed_count":0,"failure_count":0,"ok_count":50,"measurement_count":50,"measurement_start_day":"2026-12-30"},{"probe_asn":44244,"ok_count":1,"measurement_count":1,"measurement_start_day":"2026-12-31"}]}`,
		"/rdap/domain/example.com":       `{"status":["client transfer prohibited"],"events":[{"eventAction":"registration","eventDate":"2007-10-09T18:20:50Z"},{"eventAction":"expiration","eventDate":"2030-10-09T18:20:50Z"}],"nameservers":[{"ldhName":"NS2.EXAMPLE.COM"},{"ldhName":"NS1.EXAMPLE.COM"}],"secureDNS":{"delegationSigned":true},"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","Good Registrar"]]]}]}`,
		"/certs":                         `[{"dns_names":["*.example.com","Api.example.com","other.net"]},{"dns_names":["api.example.com","example.com"]}]`,
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a, ok := answers[r.URL.Path]; ok {
			_, _ = w.Write([]byte(a))
			return
		}
		http.NotFound(w, r)
	}))
	old := []string{ripeURL, iodaURL, ooniURL, rdapURL, certURL, logsURL}
	ripeURL, iodaURL, ooniURL, rdapURL, certURL, logsURL = s.URL+"/ripe/", s.URL+"/ioda/", s.URL+"/ooni/", s.URL+"/rdap/", s.URL+"/certs?domain=", s.URL+"/none?q="
	t.Cleanup(func() {
		s.Close()
		ripeURL, iodaURL, ooniURL, rdapURL, certURL, logsURL = old[0], old[1], old[2], old[3], old[4], old[5]
	})
}

func TestPublicRecords(t *testing.T) {
	records(t)
	ctx := t.Context()
	routed, silent, err := CountryNetworks(ctx, "IR")
	if err != nil || len(routed) != 2 || len(silent) != 1 || silent[0] != 97 {
		t.Error("networks:", routed, silent, err)
	}
	ups, err := Upstreams(ctx, []int{1}, map[int]bool{99: true})
	if err != nil || len(ups) != 2 || ups[0].AS != 10 || ups[0].Share != 75 {
		t.Error("the country's own networks and customers aren't carriers:", ups, err)
	}
	if r, err := RoutingOf(ctx, "AS1"); err != nil || r.Seen != 50 || r.Addresses != 1024 {
		t.Error("routing:", r, err)
	}
	m, err := Outages(ctx, "country/IR", 0, 1)
	if err != nil || len(m["bgp"]) != 2 || m["bgp"][1] != (model.Point{T: 1600, V: 7}) || m["loss"][0].V != 37.5 || m["google"][0].V != 25 || len(m) != 3 {
		t.Error("outages:", m, err)
	}
	d := model.Dossier{}
	if err := elsewhere(ctx, "example.com", "IR", &d); err != nil || len(d.Days) != 2 || d.Days[0].Key != "2026-12-30" || d.Days[0].Count != 70 || len(d.Providers) != 2 || d.Providers[0].Key != "58224" {
		t.Errorf("one question gives both the days and the providers: %+v %v", d, err)
	}
	v, err := Volunteers(ctx, "IR", "web_connectivity", "example.com", "probe_asn", 7)
	if err != nil || len(v) != 2 || v[0].Key != "58224" || v[1].Blocked != 10 {
		t.Error("volunteers:", v, err)
	}
	r, err := Registered(ctx, "example.com")
	if err != nil || r.Registrar != "Good Registrar" || r.Created != 1191954050 || !r.DNSSEC || r.NS[0] != "ns1.example.com" {
		t.Errorf("registration: %+v %v", r, err)
	}
	names, err := loggedNames(ctx, "example.com")
	if err != nil || strings.Join(names, " ") != "*.example.com api.example.com example.com" {
		t.Error("names:", names, err)
	}
}

func TestOwnerNames(t *testing.T) {
	for in, want := range map[string]string{
		"GITHUB - GitHub, Inc., US":                              "GitHub|US",
		"TCI Iran Telecommunication Company PJS, IR":             "TCI Iran Telecommunication|IR",
		"TIC-GW-AS Telecommunication Infrastructure Company, IR": "Telecommunication Infrastructure|IR",
		"Delta-Telecom-AS Delta Telecom Ltd, AZ":                 "Delta-Telecom-AS Delta Telecom|AZ",
		"CLOUDFLARENET - Cloudflare, Inc., US":                   "Cloudflare|US",
		"":                                                       "|",
	} {
		name, cc := shortOwner(in)
		if name+"|"+cc != want {
			t.Errorf("%q: %q, want %q", in, name+"|"+cc, want)
		}
	}
	n, err := parseOrigin("36459 20 | 140.82.121.0/24 | US | arin | 2018-04-25")
	if err != nil || n.AS != 36459 || n.Prefix.String() != "140.82.121.0/24" || n.CC != "US" {
		t.Error(n, err)
	}
	if _, err := parseOrigin(""); err == nil {
		t.Error("nothing isn't an owner")
	}
}

func TestLimitsState(t *testing.T) {
	low, high := Limits{LowOdd: 0.9, LowBad: 0.6}, Limits{HighOdd: 1.5, HighBad: 2.5}
	for _, x := range []struct {
		l        Limits
		v, usual float64
		want     string
	}{{low, 95, 100, model.Good}, {low, 80, 100, model.Odd}, {low, 10, 100, model.Bad}, {low, 500, 100, model.Good}, {high, 160, 100, model.Odd}, {high, 260, 100, model.Bad}, {high, 1, 100, model.Good}, {low, 1, 0, model.Good}} {
		if got := x.l.State(x.v, x.usual); got != x.want {
			t.Errorf("%v %v of %v: %s, want %s", x.l, x.v, x.usual, got, x.want)
		}
	}
}

func TestJudge(t *testing.T) {
	ip := func(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }
	for _, x := range []struct {
		ips  []netip.Addr
		err  error
		want string
	}{{ip("142.250.1.1"), nil, "true"}, {ip("10.10.34.36"), nil, "false"}, {ip("192.168.1.1"), nil, "false"}, {ip("216.239.38.120"), nil, "restricted"}, {nil, nil, "none"}, {nil, errNoName, "silent"}} {
		if got, _ := judge(x.ips, x.err); got != x.want {
			t.Errorf("%v: %s, want %s", x.ips, got, x.want)
		}
	}
	if !Injected(3, 100) || Injected(90, 100) || Injected(1, 4) || Injected(0, 100) {
		t.Error("an answer is put in on the way when it is much too fast, and a near server always is fast")
	}
}

func TestReadPage(t *testing.T) {
	base, _ := url.Parse("https://www.example.com/")
	p := &model.Page{}
	links := readHTML([]byte(`<!doctype html><html lang="fa"><head><title> A
		title </title><meta name="description" content="What it is"><meta name="generator" content="WordPress 6.9">
		<script src="//cdn.other.net/x.js"></script><link rel="stylesheet" href="/own.css"><link rel="canonical" href="https://elsewhere.org/"></head>
		<body><svg><title>not this one</title></svg><img src="https://img.other.net/a.png"><img src="data:image/png;base64,xx"><a href="https://link.org">l</a></body></html>`), base, p)
	if p.Title != "A title" || p.Language != "fa" || p.Description != "What it is" {
		t.Errorf("%+v", p)
	}
	if len(links) != 3 || links[0] != (pageLink{"cdn.other.net", "script"}) || links[1].host != "www.example.com" || links[2].kind != "image" {
		t.Error(links)
	}
	h := http.Header{"Server": {"nginx/1.28"}, "X-Powered-By": {"PHP/8.4"}}
	if got := strings.Join(tech(h, []byte(`<meta name="generator" content="WordPress 6.9"><link href="/wp-content/x.css">`)), ","); got != "WordPress 6.9,nginx,PHP" {
		t.Error(got)
	}
	for _, x := range []string{"localhost", "127.0.0.1", "192.168.1.1", "10.0.0.1", "169.254.169.254", "::1"} {
		if !FalseHost(x) {
			t.Error("a site must not send the daemon to", x)
		}
	}
}

func TestPrivatePagesStayClosed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("it was asked") }))
	defer s.Close()
	p := &model.Page{}
	if _, _, err := visit(t.Context(), browserClient(), s.URL, nil, p); err == nil {
		t.Error("a redirect to this machine was followed")
	}
}

func TestRecordText(t *testing.T) {
	for _, x := range []struct {
		typ  dnsmessage.Type
		data string
		want string
	}{{typeCAA, "\x00\x05issueletsencrypt.org", "issue letsencrypt.org"}, {typeCAA, "\x00\xffx", ""}, {typeDS, "\x09\x43\x0d\x02abcd", "key 2371"},
		{dnsmessage.TypeHTTPS, "\x00\x01\x00\x00\x01\x00\x06\x02h3\x02h2\x00\x05\x00\x01x", "h3, h2, encrypted name (ECH)"}, {dnsmessage.TypeHTTPS, "\x00\x01\x00\x00\x01\x00\xff", "present"}} {
		if got := rawText(x.typ, []byte(x.data)); got != x.want {
			t.Errorf("%v: %q, want %q", x.typ, got, x.want)
		}
	}
}

func TestWhoisOfIran(t *testing.T) {
	r := &model.Registration{}
	fillWhois("domain:\t\tirna.ir\nascii:\t\tirna.ir\nremarks:\tThe information is hidden\nnserver:\tu.ns.arvancdn.ir\nnserver:\tj.ns.arvancdn.ir\nlast-updated:\t2026-02-03\nexpire-date:\t2030-04-05\nsource:\t\tIRNIC\n", r)
	if len(r.NS) != 2 || r.NS[0] != "j.ns.arvancdn.ir" || r.Until != 1901577600 || r.Changed != 1770076800 {
		t.Errorf("%+v", r)
	}
}

func TestPathWords(t *testing.T) {
	hops := []model.Hop{{N: 1}, {N: 2, AS: 1, Name: "Home", CC: "IR"}, {N: 3, AS: 1, Name: "Home", CC: "IR"}, {N: 4}, {N: 5, AS: 2, Name: "Carrier", CC: "AZ"}, {N: 6, AS: 3, Name: "Goal", CC: "US"}}
	if got := strings.Join(Crossed(hops), ">"); got != "Home>Carrier>Goal" {
		t.Error(got)
	}
	if got := Exit(hops, "IR"); got != "Carrier" {
		t.Error(got)
	}
}

func TestEnoughForToday(t *testing.T) {
	asked := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	old := ooniURL
	ooniURL = s.URL + "/"
	defer func() {
		s.Close()
		ooniURL = old
		ooni.Lock()
		ooni.rest = time.Time{}
		ooni.Unlock()
	}()
	for range 3 {
		if _, err := Volunteers(t.Context(), "IR", "", "", "test_name", 3); err != errEnough {
			t.Error(err)
		}
	}
	if asked != 1 {
		t.Error("it was asked again after it said no:", asked)
	}
}
