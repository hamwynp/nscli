package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/model"
)

// What others publish about the country's networks: RIPEstat (routing), IODA (outages), OONI
// (blocking seen by volunteers), Team Cymru (who owns an address). None of them needs an account.

var publicClient = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{DialContext: openPlain, ForceAttemptHTTP2: true,
	IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second}}

// Where the public records are. Tests put a server of their own here.
var (
	ripeURL = "https://stat.ripe.net/data/"
	iodaURL = "https://api.ioda.inetintel.cc.gatech.edu/v2/"
	ooniURL = "https://api.ooni.io/api/v1/"
	rdapURL = "https://rdap.org/"
	certURL = "https://api.certspotter.com/v1/issuances?include_subdomains=true&expand=dns_names&domain="
	logsURL = "https://crt.sh/?output=json&exclude=expired&q="
)

var errTooMany = errors.New("too many questions")

func getJSON(ctx context.Context, link string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := publicClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return errTooMany
	}
	if res.StatusCode != http.StatusOK {
		return errors.New(req.URL.Host + " answers " + res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(v)
}

// ---------- who owns an address ----------

// Network is who announces an address to the internet.
type Network struct {
	AS     int
	Prefix netip.Prefix
	CC     string
	Name   string
}

// NetworkOf asks Team Cymru's DNS service.
func NetworkOf(ctx context.Context, ip netip.Addr) (Network, error) {
	var name string
	if ip.Is4() {
		b := ip.As4()
		name = fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com", b[3], b[2], b[1], b[0])
	} else {
		const hex = "0123456789abcdef"
		var s strings.Builder
		b := ip.As16()
		for i := 15; i >= 0; i-- {
			s.WriteByte(hex[b[i]&15])
			s.WriteByte('.')
			s.WriteByte(hex[b[i]>>4])
			s.WriteByte('.')
		}
		name = s.String() + "origin6.asn.cymru.com"
	}
	n, err := parseOrigin(firstTXT(ctx, name))
	if err != nil {
		return n, err
	}
	name, cc := ASName(ctx, n.AS)
	n.Name = name
	if cc != "" {
		n.CC = cc // where the owner is, which says more than where the address was registered
	}
	return n, nil
}

// parseOrigin reads "36459 | 140.82.121.0/24 | US | arin | 2018-04-25".
func parseOrigin(txt string) (Network, error) {
	f := strings.Split(txt, "|")
	if len(f) < 3 {
		return Network{}, errors.New("nobody announces it")
	}
	first, _, _ := strings.Cut(strings.TrimSpace(f[0]), " ") // several when more than one announces it
	as, err := strconv.Atoi(first)
	if err != nil {
		return Network{}, err
	}
	p, _ := netip.ParsePrefix(strings.TrimSpace(f[1]))
	return Network{AS: as, Prefix: p, CC: strings.TrimSpace(f[2])}, nil
}

// ASName is a network's owner and the owner's country: "GITHUB - GitHub, Inc., US" becomes "GitHub, Inc." and "US".
func ASName(ctx context.Context, as int) (name, cc string) {
	parts := strings.Split(firstTXT(ctx, fmt.Sprintf("AS%d.asn.cymru.com", as)), "|")
	return shortOwner(parts[len(parts)-1])
}

func shortOwner(s string) (name, cc string) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ", "); i > 0 && len(s)-i == 4 {
		s, cc = s[:i], s[i+2:]
	}
	if handle, long, ok := strings.Cut(s, " - "); ok && long != "" {
		s = long
	} else if handle, long, ok = strings.Cut(s, " "); ok && handle == strings.ToUpper(handle) && len(long) > 3 && strings.ContainsAny(handle, "-_0123456789") {
		s = long // "TIC-GW-AS Telecommunication Infrastructure Company"
	}
	s = strings.Trim(strings.TrimSpace(s), `"`)
	for {
		cut := strings.TrimRight(legalRe.ReplaceAllString(s, ""), " ,")
		if cut == s || cut == "" {
			return s, cc
		}
		s = cut
	}
}

// What companies have to write behind their name.
var legalRe = regexp.MustCompile(`(?i)[ ,]+(?:inc|llc|ltd|limited|gmbh|ag|s\.?a|s\.?p\.?a|b\.?v|ojsc|pjsc|pjs|jsc|plc|p\.?j\.?s|co|corp|corporation|company|\( ?private joint stock\))\.?$|^(?:ojsc|pjsc|jsc) `)

// ---------- RIPEstat ----------

func ripe(ctx context.Context, call, resource string, v any) error {
	out := struct {
		Data any `json:"data"`
	}{v}
	return getJSON(ctx, ripeURL+call+"/data.json?resource="+url.QueryEscape(resource), &out)
}

// Upstream is a foreign carrier, and how much of what the world sees goes through it.
type Upstream struct {
	AS    int
	Share float64 // percent
}

// Upstreams adds up who carries the given networks' traffic abroad. inside says which networks are the country's own.
func Upstreams(ctx context.Context, gates []int, inside map[int]bool) ([]Upstream, error) {
	sum := map[int]float64{}
	total := 0.0
	for _, g := range gates {
		var d struct {
			Neighbours []struct {
				AS    int     `json:"asn"`
				Type  string  `json:"type"`
				Power float64 `json:"power"`
			} `json:"neighbours"`
		}
		if err := ripe(ctx, "asn-neighbours", fmt.Sprint("AS", g), &d); err != nil {
			return nil, err
		}
		for _, n := range d.Neighbours {
			if n.Type == "left" && !inside[n.AS] {
				sum[n.AS] += n.Power
				total += n.Power
			}
		}
	}
	if total == 0 {
		return nil, errors.New("no carriers in the answer")
	}
	var out []Upstream
	for as, p := range sum {
		out = append(out, Upstream{as, p / total * 100})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Share > out[j].Share })
	return out, nil
}

// CountryNetworks lists the country's registered networks that the world can see, and those it can't.
func CountryNetworks(ctx context.Context, cc string) (routed, silent []int, err error) {
	var d struct {
		Countries []struct {
			Routed string `json:"routed"`
			Silent string `json:"non_routed"`
		} `json:"countries"`
	}
	link := ripeURL + "country-asns/data.json?lod=1&resource=" + strings.ToLower(cc)
	out := struct {
		Data any `json:"data"`
	}{&d}
	if err := getJSON(ctx, link, &out); err != nil {
		return nil, nil, err
	}
	if len(d.Countries) == 0 {
		return nil, nil, errors.New("no networks in the answer")
	}
	return asList(d.Countries[0].Routed), asList(d.Countries[0].Silent), nil
}

// asList reads "{AsnSingle(208896), AsnSingle(206854)}".
func asList(s string) []int {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// Routing tells how well the world knows the way to a network.
type Routing struct {
	Seen      float64 // percent of RIPE's big routers
	Prefixes  int
	Addresses int
}

func RoutingOf(ctx context.Context, resource string) (Routing, error) {
	var d struct {
		Visibility struct {
			V4 struct {
				Seeing int `json:"ris_peers_seeing"`
				Total  int `json:"total_ris_peers"`
			} `json:"v4"`
		} `json:"visibility"`
		Space struct {
			V4 struct {
				Prefixes int `json:"prefixes"`
				IPs      int `json:"ips"`
			} `json:"v4"`
		} `json:"announced_space"`
	}
	if err := ripe(ctx, "routing-status", resource, &d); err != nil {
		return Routing{}, err
	}
	r := Routing{Prefixes: d.Space.V4.Prefixes, Addresses: d.Space.V4.IPs}
	if t := d.Visibility.V4.Total; t > 0 {
		r.Seen = float64(d.Visibility.V4.Seeing) / float64(t) * 100
	}
	return r, nil
}

// ---------- IODA ----------

// Outages fetches IODA's signals for "country/IR" or "asn/58224".
//
//	bgp      /24 networks the world has a way to
//	up       /24 networks that answer pings
//	noise    background traffic from there
//	latency  ms from IODA's measuring points
//	loss     percent
//	google   Google searches compared with what this hour usually brings, percent
func Outages(ctx context.Context, entity string, from, until int64) (map[string][]model.Point, error) {
	var raw struct {
		Data [][]struct {
			Source string            `json:"datasource"`
			Sub    string            `json:"subtype"`
			From   int64             `json:"from"`
			Step   int64             `json:"step"`
			Values []json.RawMessage `json:"values"`
		} `json:"data"`
	}
	link := fmt.Sprintf("%ssignals/raw/%s?from=%d&until=%d", iodaURL, entity, from, until)
	if err := getJSON(ctx, link, &raw); err != nil {
		return nil, err
	}
	names := map[string]string{"bgp": "bgp", "ping-slash24": "up", "merit-nt": "noise", "ping-slash24-latency": "latency", "ping-slash24-loss": "loss", "gtr-sarima": "google"}
	out := map[string][]model.Point{}
	for _, list := range raw.Data {
		for _, s := range list {
			name := names[s.Source]
			if name == "" || name == "google" && s.Sub != "WEB_SEARCH" {
				continue
			}
			for i, v := range s.Values {
				if n, ok := iodaValue(name, v); ok {
					out[name] = append(out[name], model.Point{T: s.From + int64(i)*s.Step, V: n})
				}
			}
		}
	}
	return out, nil
}

func iodaValue(name string, raw json.RawMessage) (float64, bool) {
	var n *float64
	if json.Unmarshal(raw, &n) == nil {
		if n == nil {
			return 0, false
		}
		return *n, true
	}
	var l []struct {
		Agg map[string]*float64 `json:"agg_values"`
	}
	if json.Unmarshal(raw, &l) != nil || len(l) == 0 {
		return 0, false
	}
	get := func(k string) (float64, bool) {
		if v := l[0].Agg[k]; v != nil {
			return *v, true
		}
		return 0, false
	}
	switch name {
	case "latency":
		return get("median_latency")
	case "loss":
		return get("loss_pct")
	case "google":
		seen, a := get("observed")
		want, b := get("predicted")
		if !a || !b || want <= 0 {
			return 0, false
		}
		return seen / want * 100, true
	}
	return 0, false
}

// ---------- OONI ----------

// Volunteers adds up what OONI's volunteers in a country measured. axis is "probe_asn",
// "test_name", "domain" or "measurement_start_day".
func Volunteers(ctx context.Context, cc, test, domain, axis string, days int) ([]model.Elsewhere, error) {
	rows, err := askOONI(ctx, cc, test, domain, axis, "", days)
	if err != nil {
		return nil, err
	}
	return sumBy(rows, axis), nil
}

// The service gives every address a daily amount of work. Answers about the whole country are kept
// for a while, and when it says that was enough, nothing is asked for some hours.
var ooni struct {
	sync.Mutex
	rest time.Time
	kept map[string]keptRows
}

type keptRows struct {
	at   time.Time
	rows []map[string]any
}

var errEnough = errors.New("the service has answered enough for today")

func askOONI(ctx context.Context, cc, test, domain, x, y string, days int) ([]map[string]any, error) {
	now := time.Now().UTC()
	q := url.Values{"probe_cc": {cc}, "axis_x": {x}, "since": {now.AddDate(0, 0, -days).Format("2006-01-02")}, "until": {now.AddDate(0, 0, 1).Format("2006-01-02")}}
	for k, v := range map[string]string{"axis_y": y, "test_name": test, "domain": domain} {
		if v != "" {
			q.Set(k, v)
		}
	}
	link := ooniURL + "aggregation?" + q.Encode()
	ooni.Lock()
	kept, rest := ooni.kept[link], ooni.rest
	ooni.Unlock()
	if now.Sub(kept.at) < 6*time.Hour {
		return kept.rows, nil
	}
	if now.Before(rest) {
		return nil, errEnough
	}
	var d struct {
		Result []map[string]any `json:"result"`
	}
	err := getJSON(ctx, link, &d)
	ooni.Lock()
	defer ooni.Unlock()
	if errors.Is(err, errTooMany) {
		ooni.rest = now.Add(3 * time.Hour)
		return nil, errEnough
	}
	if err == nil && domain == "" {
		if ooni.kept == nil || len(ooni.kept) > 20 { // the dates in the address make old ones useless
			ooni.kept = map[string]keptRows{}
		}
		ooni.kept[link] = keptRows{now, d.Result}
	}
	return d.Result, err
}

// sumBy adds the rows up by one of their columns, the most tested first.
func sumBy(rows []map[string]any, axis string) []model.Elsewhere {
	n := func(r map[string]any, k string) int { f, _ := r[k].(float64); return int(f) }
	at := map[string]int{}
	var out []model.Elsewhere
	for _, r := range rows {
		key := fmt.Sprint(r[axis])
		if f, ok := r[axis].(float64); ok {
			key = strconv.Itoa(int(f))
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, model.Elsewhere{Key: key})
		}
		// OONI counts the confirmed ones apart from the other anomalies
		out[i].OK += n(r, "ok_count")
		out[i].Blocked += n(r, "anomaly_count") + n(r, "confirmed_count")
		out[i].Failed += n(r, "failure_count")
		out[i].Count += n(r, "measurement_count")
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}
