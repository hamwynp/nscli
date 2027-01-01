package probe

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/hamwynp/nscli/internal/model"
)

// Look is one result about the country's network. With an empty state the engine finds it by
// comparing the value with what is usual.
type Look struct {
	model.Item
	Limits Limits
	Past   []model.Point            // values from before, where the source has them
	Sides  map[string][]model.Point // other numbers about the same thing
}

// Limits are the shares of the usual value at which something is odd or bad. 0 means no limit on
// that side.
type Limits struct{ LowOdd, LowBad, HighOdd, HighBad float64 }

// State judges a value.
func (l Limits) State(v, usual float64) string {
	if usual <= 0 {
		return model.Good
	}
	r := v / usual
	switch {
	case l.LowBad > 0 && r < l.LowBad, l.HighBad > 0 && r > l.HighBad:
		return model.Bad
	case l.LowOdd > 0 && r < l.LowOdd, l.HighOdd > 0 && r > l.HighOdd:
		return model.Odd
	}
	return model.Good
}

// Group is one section of the country view and how to fill it.
type Group struct {
	ID    string
	Every time.Duration
	Here  bool // measured over this line, as opposed to read from public records
	Run   func(ctx context.Context, country string, since int64) ([]Look, error)
}

// Groups in the order of model.CountryGroups. since is the time of the last result, 0 if there is none.
var Groups = []Group{
	{"world", 10 * time.Minute, false, worldView},
	{"providers", 30 * time.Minute, false, providers},
	{"carriers", 6 * time.Hour, false, carriers},
	{"paths", 20 * time.Minute, true, pathsOut},
	{"regions", 10 * time.Minute, true, distances},
	{"hosting", 30 * time.Minute, true, clouds},
	{"apps", 3 * time.Hour, false, appTests},
	{"dns", 30 * time.Minute, true, dnsServers},
	{"names", time.Hour, true, nameServers},
	{"ports", time.Hour, true, openPorts},
}

// each runs f for n things, at most wide at once.
func each(n, wide int, f func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, wide)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			f(i)
			<-sem
		}()
	}
	wg.Wait()
}

func look(group, id, name, note string) Look {
	return Look{Item: model.Item{ID: group + "." + id, Group: group, Name: name, Note: note, At: time.Now().Unix()}}
}

// ---------- public records ----------

const backfill = 7 * 86400

// window is from where to ask: a week the first time, then what is new, with some overlap because
// the newest values are often corrected.
func window(since int64) (from, until int64) {
	until = time.Now().Unix()
	if from = since - 2*3600; from < until-backfill {
		from = until - backfill
	}
	return from, until
}

// fromPoints makes the newest value the look's own.
func (l *Look) fromPoints(ps []model.Point) bool {
	if len(ps) == 0 {
		return false
	}
	last := ps[len(ps)-1]
	l.Value, l.At, l.Past = last.V, last.T, ps
	return true
}

func worldView(ctx context.Context, country string, since int64) ([]Look, error) {
	from, until := window(since)
	m, err := Outages(ctx, "country/"+country, from, until)
	if err != nil {
		return nil, err
	}
	var out []Look
	for _, x := range []struct {
		id, name, note, unit string
		limits               Limits
	}{
		{"bgp", "Networks the world has a way to", "blocks of 256 addresses", "networks", Limits{0.95, 0.8, 0, 0}},
		{"up", "Networks that answer pings", "blocks of 256 addresses", "networks", Limits{0.85, 0.6, 0, 0}},
		{"latency", "Delay from abroad", "to addresses inside", "ms", Limits{0, 0, 1.35, 2}},
		{"loss", "Packets lost from abroad", "pings to addresses inside", "%", Limits{0, 0, 1.4, 2}},
		{"google", "Google searches", "compared with what this hour usually brings", "%", Limits{0.6, 0.3, 0, 0}},
		{"noise", "Background traffic", "stray packets that reach abroad", "sources", Limits{0.3, 0.05, 0, 0}},
	} {
		l := look("world", x.id, x.name, x.note)
		l.Unit, l.Limits = x.unit, x.limits
		if l.fromPoints(m[x.id]) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("IODA has no signals for " + country)
	}
	return out, nil
}

func providers(ctx context.Context, country string, since int64) ([]Look, error) {
	list := Countries[country].Providers
	from, until := window(since)
	blocked := map[string]model.Elsewhere{}
	if l, err := Volunteers(ctx, country, "web_connectivity", "", "probe_asn", 7); err == nil {
		for _, e := range l {
			blocked[e.Key] = e
		}
	}
	all := make([]Look, len(list))
	each(len(list), 4, func(i int) {
		p := list[i]
		m, err := Outages(ctx, fmt.Sprint("asn/", p.AS), from, until)
		if err != nil {
			return
		}
		l := look("providers", strconv.Itoa(p.AS), p.Name, p.Note)
		l.Unit, l.Limits = "networks", Limits{0.9, 0.6, 0, 0}
		if !l.fromPoints(m["bgp"]) {
			return
		}
		l.Detail = "AS" + strconv.Itoa(p.AS)
		if b := blocked[strconv.Itoa(p.AS)]; b.Count >= 50 {
			l.Detail += fmt.Sprintf(", signs of blocking on %d%% of the pages volunteers tried", b.Blocked*100/b.Count)
		}
		l.Sides = map[string][]model.Point{"up": m["up"]}
		all[i] = l
	})
	out := slices.DeleteFunc(all, func(l Look) bool { return l.ID == "" })
	if len(out) == 0 && len(list) > 0 {
		return nil, errors.New("IODA has nothing on the providers")
	}
	return out, nil
}

func carriers(ctx context.Context, country string, _ int64) ([]Look, error) {
	gates := Countries[country].Gates
	routed, silent, err := CountryNetworks(ctx, country)
	if err != nil {
		return nil, err
	}
	n := look("carriers", "networks", "Networks on the internet", fmt.Sprintf("of %d registered in the country", len(routed)+len(silent)))
	n.Value, n.Unit, n.Limits = float64(len(routed)), "networks", Limits{0.97, 0.85, 0, 0}
	out := []Look{n}
	if len(gates) == 0 {
		return out, nil
	}
	inside := map[int]bool{}
	for _, as := range append(routed, silent...) {
		inside[as] = true
	}
	ups, err := Upstreams(ctx, gates, inside)
	if err != nil {
		return nil, err
	}
	for i, u := range ups {
		if u.Share < 0.3 || i == 20 {
			break
		}
		name, cc := ASName(ctx, u.AS)
		if name == "" {
			name = fmt.Sprint("AS", u.AS)
		}
		l := look("carriers", strconv.Itoa(u.AS), name, cc)
		l.Value, l.Unit, l.Detail, l.Limits = u.Share, "%", fmt.Sprint("AS", u.AS), Limits{0.4, 0.1, 0, 0}
		out = append(out, l)
	}
	return out, nil
}

func appTests(ctx context.Context, country string, _ int64) ([]Look, error) {
	list, err := Volunteers(ctx, country, "", "", "test_name", 3)
	if err != nil {
		return nil, err
	}
	var out []Look
	for _, a := range apps {
		i := slices.IndexFunc(list, func(e model.Elsewhere) bool { return e.Key == a.test })
		if i < 0 || list[i].OK+list[i].Blocked < 20 {
			continue
		}
		e := list[i]
		l := look("apps", a.test, a.name, a.note)
		l.Value, l.Unit = float64(e.Blocked)*100/float64(e.OK+e.Blocked), "% blocked"
		l.Detail = fmt.Sprintf("%d of %d tests in 3 days", e.Blocked, e.OK+e.Blocked)
		switch {
		case l.Value >= 60:
			l.State = model.Bad
		case l.Value >= 25:
			l.State = model.Odd
		default:
			l.State = model.Good
		}
		out = append(out, l)
	}
	return out, nil
}

// ---------- measured here ----------

// addressOf prefers this line's own DNS server and asks over HTTPS when that one lies or is silent.
func addressOf(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := SystemLookup(ctx, host)
	if ips = real(ips); len(ips) > 0 {
		return ips, nil
	}
	secure, err2 := SecureLookup(ctx, host)
	if secure = real(secure); len(secure) > 0 {
		return secure, nil
	}
	return nil, errors.Join(err, err2, errNoName)
}

func distances(ctx context.Context, country string, _ int64) ([]Look, error) {
	out := make([]Look, len(regions))
	each(len(regions), 6, func(i int) {
		r := regions[i]
		l := look("regions", r.id, r.name, r.note)
		l.Unit, l.Limits = "ms", Limits{0, 0, 1.5, 2.5}
		if ips, err := addressOf(ctx, r.target); err != nil {
			l.State, l.Detail = model.Bad, "no address"
		} else if p := Ping(ctx, ips[0].String(), 5, 0.3, 0); !p.OK {
			l.State, l.Detail = model.Bad, "no answer"
		} else {
			l.Value = p.Avg
			l.Detail = fmt.Sprintf("varies by %.0f ms", p.Jitter)
			if p.Loss > 0 {
				l.Detail += fmt.Sprintf(", %.0f%% lost", p.Loss)
			}
			if p.Loss >= 40 {
				l.State = model.Odd
			}
		}
		out[i] = l
	})
	return out, ctx.Err()
}

func clouds(ctx context.Context, _ string, _ int64) ([]Look, error) {
	out := make([]Look, len(hosting))
	each(len(hosting), 6, func(i int) {
		h := hosting[i]
		l := look("hosting", h.id, h.name, h.note)
		l.Unit = "ms"
		for range 2 {
			status, detail, rtt := Reach(ctx, h.target)
			l.State, l.Detail, l.Value = model.Good, detail, rtt
			if status == model.Open {
				break
			}
			l.State, l.Value = model.Bad, 0
		}
		out[i] = l
	})
	return out, ctx.Err()
}

// Reach says whether a name can be used from here: its address, a connection and the encryption.
func Reach(ctx context.Context, host string) (status, detail string, rtt float64) {
	ips, err := SystemLookup(ctx, host)
	good := real(ips)
	if err == nil && len(good) == 0 && len(ips) > 0 {
		return model.Filtered, "DNS gives a false answer", 0
	}
	if len(good) == 0 {
		if good, err = SecureLookup(ctx, host); err != nil {
			return model.Unreachable, "the name has no address", 0
		}
	}
	c, rtt, err := Connect(ctx, good, 443)
	if err != nil {
		return model.Unreachable, reason(err), 0
	}
	tc, err := handshake(ctx, c, host)
	if err == nil {
		tc.Close()
		return model.Open, "", rtt
	}
	if silent(err) && othersWork(ctx, good) {
		return model.Filtered, "connections that name it are cut", rtt
	}
	return model.Unreachable, reason(err), rtt
}

// askServer asks one DNS server over UDP, the way every device does.
func askServer(ctx context.Context, server string, q dnsmessage.Question, recursive bool) (m dnsmessage.Message, took float64, err error) {
	question := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(time.Now().UnixNano()), RecursionDesired: recursive}, Questions: []dnsmessage.Question{q}}
	b, err := question.Pack()
	if err != nil {
		return m, 0, err
	}
	t := time.Now()
	out, err := udpAsk(ctx, netip.AddrPortFrom(netip.MustParseAddr(server), 53).String(), b)
	if err != nil {
		return m, 0, err
	}
	took = min(ms(t), 2000)
	if took > 1990 {
		took = 0 // the second try answered
	}
	return m, took, m.Unpack(out)
}

// AskResolver returns what a server says a name's addresses are.
func AskResolver(ctx context.Context, server, host string) ([]netip.Addr, float64, error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return nil, 0, err
	}
	m, took, err := askServer(ctx, server, dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}, true)
	if err != nil {
		return nil, 0, err
	}
	var ips []netip.Addr
	for _, r := range m.Answers {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			ips = append(ips, netip.AddrFrom4(a.A))
		}
	}
	return ips, took, nil
}

// Names that show what a DNS server does: one that nobody blocks, and ones that often are.
var (
	plainName    = "example.com"
	blockedNames = []string{"www.youtube.com", "x.com"}
)

func dnsServers(ctx context.Context, country string, _ int64) ([]Look, error) {
	list := ResolversFor(country)
	out := make([]Look, len(list))
	each(len(list), 6, func(i int) {
		r := list[i]
		where := "abroad"
		if r.Inside {
			where = "inside"
		}
		l := look("dns", r.IP, r.Name, where)
		l.Unit = "ms"
		_, took, err := AskResolver(ctx, r.IP, plainName)
		if err != nil {
			l.State, l.Detail = model.Bad, "no answer"
			out[i] = l
			return
		}
		l.State, l.Value, l.Detail = model.Good, took, "honest about the names that were tried"
		for _, n := range blockedNames {
			ips, quick, err := AskResolver(ctx, r.IP, n)
			if verdict, why := judge(ips, err); verdict != "true" {
				l.State, l.Detail = model.Odd, why+" for "+n
				if Injected(quick, took) {
					l.Detail += ", put in on the way"
				}
				break
			}
		}
		out[i] = l
	})
	return out, ctx.Err()
}

// YouTube's and Google's own addresses for networks that want the restricted version only.
var restricted = []netip.Addr{netip.MustParseAddr("216.239.38.119"), netip.MustParseAddr("216.239.38.120")}

// judge says what an answer is worth.
func judge(ips []netip.Addr, err error) (verdict, why string) {
	switch {
	case err != nil:
		return "silent", "no answer"
	case len(ips) == 0:
		return "none", "no address"
	case FalseAnswer(ips[0]):
		if blockPages.Contains(ips[0]) {
			return "false", "false answer 10.10.34.x"
		}
		return "false", "false answer " + ips[0].String()
	case slices.Contains(restricted, ips[0]):
		return "restricted", "the restricted version"
	}
	return "true", ""
}

// Injected says whether an answer came back much sooner than the server can answer: then something
// nearer picked up in its place.
func Injected(took, usual float64) bool { return took > 0 && usual > 15 && took < usual/2 }

func nameServers(ctx context.Context, country string, _ int64) ([]Look, error) {
	zone := strings.ToLower(country) + "."
	type server struct{ id, name, ip string }
	var list []server
	if ns, err := Records(ctx, zone, dnsmessage.TypeNS); err == nil {
		for _, r := range ns {
			if b, ok := r.Body.(*dnsmessage.NSResource); ok {
				host := strings.TrimSuffix(b.NS.String(), ".")
				if ips, err := addressOf(ctx, host); err == nil {
					list = append(list, server{host, host, ips[0].String()})
				}
			}
		}
	}
	slices.SortFunc(list, func(a, b server) int { return strings.Compare(a.id, b.id) })
	for _, r := range roots {
		list = append(list, server{"root-" + r.letter, "Root " + strings.ToUpper(r.letter), r.ip})
	}
	out := make([]Look, len(list))
	each(len(list), 6, func(i int) {
		s := list[i]
		note := "knows every domain under ." + strings.TrimSuffix(zone, ".")
		if strings.HasPrefix(s.id, "root-") {
			note = "root server"
		}
		l := look("names", s.id, s.name, note)
		l.Unit, l.State = "ms", model.Good
		m, took, err := askServer(ctx, s.ip, dnsmessage.Question{Name: dnsmessage.MustNewName(zone), Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET}, false)
		if err != nil {
			l.State, l.Detail = model.Bad, "no answer"
		} else if l.Value = took; len(m.Answers)+len(m.Authorities) == 0 {
			l.State, l.Detail = model.Odd, "an empty answer"
		} else {
			l.Detail = copyName(ctx, s.ip)
		}
		out[i] = l
	})
	return out, ctx.Err()
}

// copyName asks which of a name server's many copies around the world picked up.
func copyName(ctx context.Context, server string) string {
	m, _, err := askServer(ctx, server, dnsmessage.Question{Name: dnsmessage.MustNewName("hostname.bind."), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassCHAOS}, false)
	if err != nil {
		return ""
	}
	for _, r := range m.Answers {
		if t, ok := r.Body.(*dnsmessage.TXTResource); ok {
			return "the copy " + strings.Join(t.TXT, "")
		}
	}
	return ""
}

func openPorts(ctx context.Context, _ string, _ int64) ([]Look, error) {
	ips, err := addressOf(ctx, portHost)
	if err != nil {
		return nil, err
	}
	out := make([]Look, len(ports))
	var took []float64
	for i, p := range ports {
		l := look("ports", strconv.Itoa(p.port), p.name, "port "+strconv.Itoa(p.port))
		l.Unit, l.State = "ms", model.Bad
		for range 2 {
			// one at a time: the server ignores those who knock on many doors at once
			select {
			case <-time.After(400 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			c, rtt, err := Connect(ctx, ips[:1], p.port)
			if l.Detail = reason(err); err == nil {
				c.Close()
				l.State, l.Value = model.Good, rtt
				took = append(took, rtt)
				break
			}
		}
		out[i] = l
	}
	if len(took) == 0 {
		return nil, errors.New(portHost + " doesn't answer at all")
	}
	usual := median(took)
	for i := range out {
		if Injected(out[i].Value, usual) {
			out[i].State = model.Odd
			out[i].Detail = fmt.Sprintf("something nearer answers in its place: the server itself takes %.0f ms", usual)
		}
	}
	return out, nil
}

// PathTo follows the way to an address and names the networks it crosses.
func PathTo(ctx context.Context, ip netip.Addr) []model.Hop {
	hops := hopsTo(ctx, ip, 24)
	each(len(hops), 6, func(i int) {
		h := &hops[i]
		a, err := netip.ParseAddr(h.IP)
		if err != nil || FalseAnswer(a) {
			return
		}
		n := Who(ctx, a)
		h.AS, h.Name, h.CC = n.AS, n.Name, n.CC
	})
	return hops
}

// Crossed lists the networks on a path, each once, in order.
func Crossed(hops []model.Hop) []string {
	var out []string
	last := 0
	for _, h := range hops {
		if h.AS != 0 && h.AS != last {
			out, last = append(out, h.Name), h.AS
		}
	}
	return out
}

// Exit is the first network outside the country on a path.
func Exit(hops []model.Hop, country string) string {
	for _, h := range hops {
		if h.AS != 0 && h.CC != "" && h.CC != country {
			return h.Name
		}
	}
	return ""
}

type whoKey struct{}

// WithWho makes everything measured under ctx find the owners of addresses with f, which can
// remember them.
func WithWho(ctx context.Context, f func(context.Context, netip.Addr) Network) context.Context {
	return context.WithValue(ctx, whoKey{}, f)
}

// Who finds the owner of an address.
func Who(ctx context.Context, ip netip.Addr) Network {
	if f, ok := ctx.Value(whoKey{}).(func(context.Context, netip.Addr) Network); ok {
		return f(ctx, ip)
	}
	n, _ := NetworkOf(ctx, ip)
	return n
}

func pathsOut(ctx context.Context, country string, _ int64) ([]Look, error) {
	out := make([]Look, len(paths))
	each(len(paths), 3, func(i int) {
		p := paths[i]
		l := look("paths", p.id, p.name, p.note)
		l.Unit, l.State = "ms", model.Good
		ips, err := addressOf(ctx, p.target)
		if err != nil {
			l.State, l.Detail = model.Bad, "no address"
			out[i] = l
			return
		}
		l.Hops = PathTo(ctx, ips[0])
		l.Detail = strings.Join(Crossed(l.Hops), " › ")
		if ping := Ping(ctx, ips[0].String(), 3, 0.3, 0); ping.OK {
			l.Value = ping.Avg
		} else {
			l.State = model.Bad
			if l.Detail == "" {
				l.Detail = "no answer"
			} else {
				l.Detail = "no answer, got as far as " + l.Detail
			}
		}
		out[i] = l
	})
	return out, ctx.Err()
}
