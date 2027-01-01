// Package engine decides what is measured when, and turns measurements into history and events.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/defaults"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/probe"
)

const (
	workers   = 24
	mineQuick = 60  // seconds between quick checks of one's own servers
	mineFull  = 600 // and between full ones
	confirmIn = 120 // a change has to show up again after this long to count
)

// Engine runs next to the database. The zero schedule means "due now".
type Engine struct {
	DB  *db.DB
	cfg config.Config

	book    probe.AddrBook
	check   func(ctx context.Context, host string, known []netip.Addr) model.Report
	quick   func(ctx context.Context, host string, known []netip.Addr) probe.Quick
	measure func(ctx context.Context, host string, load bool, say func(string)) (model.Limits, error)
	now     func() int64

	lookup      func(ctx context.Context, ip netip.Addr) (probe.Network, error)
	investigate func(ctx context.Context, host, country string, known []netip.Addr, public bool) model.Dossier
	owners      owners

	mu      sync.Mutex
	plan    map[string]*plan
	net     string // the current state of the connection
	maybe   string // a different one, seen once
	country string
	busy    map[string]bool   // limits being measured
	looking map[string]bool   // dossiers being put together
	unsure  map[string]string // new states of country items, seen once
}

// plan is what the engine remembers about one site between checks.
type plan struct {
	nextQuick, nextFull int64
	running             bool
	pending             string // a new status waiting for confirmation
	lastOK              *bool
}

func New(d *db.DB, cfg config.Config) *Engine {
	return &Engine{DB: d, cfg: cfg, check: probe.CheckSite, quick: probe.QuickSite, measure: probe.MeasureLimits,
		now: func() int64 { return time.Now().Unix() }, plan: map[string]*plan{}, busy: map[string]bool{},
		country: d.Meta("country"), lookup: probe.NetworkOf, investigate: probe.Investigate, looking: map[string]bool{}, unsure: map[string]string{}}
}

// Country is the configured one, or what Cloudflare said.
func (e *Engine) Country() string {
	if e.cfg.Country != "" {
		return strings.ToUpper(e.cfg.Country)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.country
}

// Domestic says whether a site belongs to the country: by its name, or by the group it is in.
func (e *Engine) Domestic(s model.Site) bool { return IsDomestic(s, e.Country(), e.cfg.DomesticGroups) }

func IsDomestic(s model.Site, country string, groups []string) bool {
	if country == "" {
		return false
	}
	host, _ := probe.SplitHost(s.Host)
	if strings.HasSuffix(host, "."+strings.ToLower(country)) {
		return true
	}
	return slices.ContainsFunc(s.Groups, func(g string) bool {
		same := func(x string) bool { return strings.EqualFold(x, g) }
		return same(country) || slices.ContainsFunc(groups, same) || slices.ContainsFunc(probe.Countries[country].Groups, same)
	})
}

// Run measures until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	var saved map[string][]netip.Addr
	if json.Unmarshal([]byte(e.DB.Meta("addresses")), &saved) == nil {
		e.book.Restore(saved)
	}
	if last := e.DB.LastPulse(); last.At > 0 {
		e.net = last.State
		if gap := e.now() - last.At; gap > max(300, int64(e.cfg.PulseSeconds)*5) {
			_ = e.DB.StopNet(last.At)
			e.net = ""
			e.event(model.Event{At: e.now(), Kind: "monitor", Level: model.Normal, Text: "The monitor was off for " + Span(gap)})
		}
	}
	e.whereAmI(ctx)

	var wg sync.WaitGroup
	every := func(d time.Duration, now bool, f func(context.Context)) {
		if d <= 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if now {
				f(ctx)
			}
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					f(ctx)
				}
			}
		}()
	}
	turn := 0
	every(time.Duration(e.cfg.PulseSeconds)*time.Second, true, func(ctx context.Context) { turn++; e.pulse(ctx, turn) })
	every(time.Second, false, e.sites)
	every(time.Duration(e.cfg.ProtoMinutes)*time.Minute, true, e.protocols)
	every(time.Duration(e.cfg.SpeedHours)*time.Hour, e.cfg.SpeedHours > 0 && e.stale("speedAt", int64(e.cfg.SpeedHours)*3600), e.speed)
	every(15*time.Minute, false, e.census)
	every(5*time.Minute, false, e.limits)
	every(time.Hour, false, e.whereAmI)
	for _, g := range probe.Groups {
		every(g.Every, e.stale("section:"+g.ID, int64(g.Every.Seconds())), func(ctx context.Context) { e.section(ctx, g) })
	}
	every(12*time.Hour, true, func(context.Context) {
		now := e.now()
		if err := e.DB.Prune(now-int64(e.cfg.KeepDays)*86400, now-365*86400); err != nil {
			log.Println("prune:", err)
		}
	})
	wg.Wait()
	if data, err := json.Marshal(e.book.Dump()); err == nil {
		_ = e.DB.SetMeta("addresses", string(data))
	}
}

func (e *Engine) stale(key string, age int64) bool {
	var at int64
	_, _ = fmt.Sscan(e.DB.Meta(key), &at)
	return e.now()-at >= age
}

func (e *Engine) event(ev model.Event) {
	log.Println(ev.Kind+":", ev.Text)
	if err := e.DB.AddEvent(ev); err != nil {
		log.Println("event:", err)
	}
}

func save(what string, err error) {
	if err != nil {
		log.Println(what+":", err)
	}
}

// Start gives a daemon that has never had a site the default ones. Those of its own country follow
// once it knows where it is.
func (e *Engine) Start() error {
	if e.DB.Meta("defaults") != "" {
		return nil
	}
	list, err := e.DB.Sites()
	if err != nil {
		return err
	}
	if len(list) > 0 {
		return e.DB.SetMeta("defaults", "done")
	}
	e.addDefaults(func(g defaults.Group) bool { return g.Country == "" })
	return e.DB.SetMeta("defaults", "country")
}

func (e *Engine) addDefaults(want func(defaults.Group) bool) {
	for _, g := range defaults.Groups() {
		if want(g) {
			_, err := e.DB.AddSites(g.Hosts, g.Name, false)
			save("default sites", err)
		}
	}
}

// ---------- where this is ----------

func (e *Engine) whereAmI(ctx context.Context) {
	country, address, err := probe.Where(ctx)
	if err != nil {
		return
	}
	e.mu.Lock()
	e.country = country
	e.mu.Unlock()
	save("country", e.DB.SetMeta("country", country))
	if e.DB.Meta("defaults") == "country" {
		e.addDefaults(func(g defaults.Group) bool { return g.Country == country })
		save("defaults", e.DB.SetMeta("defaults", "done"))
	}
	before := e.DB.Meta("address")
	if before == address && e.DB.Meta("operator") != "" {
		return
	}
	op := probe.Operator(ctx, address)
	save("address", e.DB.SetMeta("address", address))
	save("operator", e.DB.SetMeta("operator", op))
	if before != "" && before != address {
		e.event(model.Event{At: e.now(), Kind: "address", Level: model.Normal, From: before, To: address, Text: "The public address changed from " + before + " to " + address + " (" + op + ")"})
	}
}

// ---------- the whole connection ----------

func (e *Engine) refs() (dom, intl []string) {
	dom, intl = e.cfg.DomesticRefs, e.cfg.InternationalRefs
	if len(dom) == 0 {
		dom = probe.Countries[e.Country()].Refs
	}
	if len(intl) == 0 {
		intl = probe.InternationalRefs
	}
	return dom, intl
}

func (e *Engine) pulse(ctx context.Context, turn int) {
	dom, intl := e.refs()
	p := probe.Pulse(ctx, &e.book, dom, intl, turn)
	if ctx.Err() != nil {
		return
	}
	if e.takePulse(p) {
		// it looks different: look again straight away instead of half a minute later
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return
		}
		if p = probe.Pulse(ctx, &e.book, dom, intl, turn); ctx.Err() == nil {
			e.takePulse(p)
		}
	}
}

// takePulse records one and returns true when a change still needs confirming.
func (e *Engine) takePulse(p model.Pulse) (unsure bool) {
	save("pulse", e.DB.AddPulse(p))
	e.mu.Lock()
	was := e.net
	switch {
	case p.State == was:
		e.maybe = ""
		e.mu.Unlock()
		return false
	case was != "" && e.maybe != p.State:
		e.maybe = p.State
		e.mu.Unlock()
		return true
	}
	e.net, e.maybe = p.State, ""
	if was != "" {
		// everything may have changed with it: look at all sites again over the next minutes
		for _, pl := range e.plan {
			pl.nextFull = min(pl.nextFull, e.now()+rand.Int64N(900))
		}
	}
	e.mu.Unlock()
	save("state", e.DB.StartNet(p.At, p.State))
	if was != "" {
		e.event(model.Event{At: p.At, Kind: "net", Level: model.Important, From: was, To: p.State, Text: netText(p)})
	}
	return false
}

func netText(p model.Pulse) string {
	switch p.State {
	case model.Offline:
		if !p.Gateway {
			return "Offline: the router doesn't answer"
		}
		return "Offline: the router answers, the provider doesn't"
	case model.National:
		return "Only the national network works: nothing abroad answers"
	case model.Limited:
		return fmt.Sprintf("The connection is limited: %d of %d references abroad and %d of %d inside answer", p.IntlOK, p.IntlN, p.DomOK, p.DomN)
	}
	return "The connection is back to normal"
}

func (e *Engine) offline() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.net == model.Offline || e.maybe == model.Offline
}

func (e *Engine) protocols(ctx context.Context) {
	if e.offline() {
		return
	}
	var wg sync.WaitGroup
	for _, p := range probe.Protocols {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := p.Run(ctx)
			if ctx.Err() != nil || e.offline() {
				return
			}
			e.takeProto(r)
		}()
	}
	wg.Wait()
}

// takeProto writes an event when a protocol has been different twice in a row.
func (e *Engine) takeProto(r model.Proto) {
	prev := model.Proto{ID: r.ID}
	save("protocol", e.DB.Proto(&prev, model.Ranges[1], e.now()))
	save("protocol", e.DB.AddProto(r))
	said := e.DB.Meta("proto:" + r.ID)
	word := "works"
	if !r.OK {
		word = "blocked"
	}
	if said == "" {
		save("protocol", e.DB.SetMeta("proto:"+r.ID, word))
		return
	}
	if said == word || prev.At == 0 || prev.OK != r.OK {
		return
	}
	save("protocol", e.DB.SetMeta("proto:"+r.ID, word))
	text := r.Name + " works again"
	if !r.OK {
		text = r.Name + " stopped working: " + r.Detail
	}
	e.event(model.Event{At: r.At, Kind: "proto", Level: model.Important, From: said, To: word, Text: text})
}

func (e *Engine) speed(ctx context.Context) {
	if e.offline() {
		return
	}
	save("speed", e.DB.SetMeta("speedAt", fmt.Sprint(e.now())))
	inside := e.cfg.DomesticSpeedURL
	if inside == "" {
		inside = probe.Countries[e.Country()].SpeedURL
	}
	at := e.now()
	add := func(kind string, mbps float64, err error) {
		if err != nil {
			log.Println("speed,", kind+":", err)
			return
		}
		save("speed", e.DB.AddSpeed(model.Speed{At: at, Kind: kind, Mbps: mbps}))
	}
	// one after the other, so they don't share the line
	if inside != "" {
		v, err := probe.Download(ctx, inside)
		add("domestic", v, err)
	}
	v, err := probe.Download(ctx, probe.SpeedDownURL)
	add("international", v, err)
	v, err = probe.Upload(ctx)
	add("upload", v, err)
}

// ---------- sites ----------

func (e *Engine) sites(ctx context.Context) {
	if e.offline() {
		return // it says nothing about the sites
	}
	list, err := e.DB.Sites()
	if err != nil {
		log.Println("sites:", err)
		return
	}
	now := e.now()
	quickEvery, fullEvery := int64(e.cfg.QuickMinutes)*60, int64(e.cfg.FullMinutes)*60
	type job struct {
		s    model.Site
		p    *plan
		full bool
	}
	var due []job
	e.mu.Lock()
	running := 0
	for _, s := range list {
		p := e.plan[s.Host]
		if p == nil {
			p = &plan{}
			if s.Status != "" {
				// known from before a restart: spread over the interval instead of all at once
				p.nextQuick = now + rand.Int64N(quickEvery)
				p.nextFull = now + rand.Int64N(fullEvery)
			}
			e.plan[s.Host] = p
		}
		if p.running {
			running++
			continue
		}
		if s.Status == "" || p.nextFull <= now {
			due = append(due, job{s, p, true})
		} else if p.nextQuick <= now {
			due = append(due, job{s, p, false})
		}
	}
	// one's own servers first, then the ones that waited longest
	slices.SortStableFunc(due, func(a, b job) int {
		if a.s.Mine != b.s.Mine {
			if a.s.Mine {
				return -1
			}
			return 1
		}
		return int(a.p.nextQuick - b.p.nextQuick)
	})
	due = due[:min(len(due), max(workers-running, 0))]
	for _, j := range due {
		j.p.running = true
		q, f := quickEvery, fullEvery
		if j.s.Mine {
			q, f = min(q, mineQuick), min(f, mineFull)
		}
		j.p.nextQuick = now + q
		if j.full {
			j.p.nextFull = now + f*9/10 + rand.Int64N(f/5+1)
		}
	}
	e.mu.Unlock()
	for _, j := range due {
		go func() {
			defer func() {
				e.mu.Lock()
				j.p.running = false
				e.mu.Unlock()
			}()
			known := parseIPs(j.s.IPs)
			if j.full {
				r := e.check(ctx, j.s.Host, known)
				if ctx.Err() == nil && !e.offline() {
					_, err := e.take(j.s, r)
					save(j.s.Host, err)
					e.notice(ctx, j.s, r)
				}
				return
			}
			q := e.quick(ctx, j.s.Host, known)
			if ctx.Err() == nil && !e.offline() {
				e.takeQuick(j.s, j.p, q)
			}
		}()
	}
}

func parseIPs(list []string) []netip.Addr {
	var out []netip.Addr
	for _, s := range list {
		if ip, err := netip.ParseAddr(s); err == nil {
			out = append(out, ip)
		}
	}
	return out
}

func (e *Engine) keepSince() int64 { return e.now() - int64(e.cfg.KeepDays)*86400 }

// takeQuick records a sample. When it disagrees with what is known, a full check follows at once.
func (e *Engine) takeQuick(s model.Site, p *plan, q probe.Quick) {
	usable := s.Status == model.Open || s.Status == model.Refused
	ok := q.OK && usable
	save("sample", e.DB.AddSamples([]db.Sample{{Site: s.ID, At: e.now(), OK: ok, RTT: q.RTT}}, e.keepSince()))
	falseBefore := slices.Contains(s.Layers, "dns")
	e.mu.Lock()
	defer e.mu.Unlock()
	flipped := p.lastOK != nil && *p.lastOK != q.OK
	p.lastOK = &q.OK
	if flipped || q.False != falseBefore || usable && !q.OK {
		p.nextFull = e.now()
	}
}

// take records a full check, and a change of status once it has been seen twice.
func (e *Engine) take(s model.Site, r model.Report) (model.Report, error) {
	ok := r.Status == model.Open || r.Status == model.Refused
	if err := e.DB.AddSamples([]db.Sample{{Site: s.ID, At: r.At, OK: ok, RTT: r.RTT}}, e.keepSince()); err != nil {
		return r, err
	}
	e.mu.Lock()
	p := e.plan[s.Host]
	if p == nil {
		p = &plan{}
		e.plan[s.Host] = p
	}
	changed := false
	switch {
	case s.Status == "":
		changed = true
	case r.Status == s.Status:
		p.pending = ""
	case p.pending == r.Status:
		changed, p.pending = true, ""
	default:
		p.pending = r.Status
		p.nextFull = e.now() + confirmIn
		e.mu.Unlock()
		return r, nil // keep showing the old status until it is certain
	}
	e.mu.Unlock()
	if err := e.DB.SaveReport(s.ID, r, changed); err != nil {
		return r, err
	}
	if changed && s.Status != "" {
		level := model.Normal
		if s.Mine {
			level = model.Important
		}
		e.event(model.Event{At: r.At, Kind: "site", Level: level, Site: s.Host, From: s.Status, To: r.Status, Text: s.Host + " went from " + s.Status + " to " + r.Status + ": " + r.Detail})
	}
	return r, nil
}

// ErrUnknown is returned for a site that isn't on the list.
var ErrUnknown = errors.New("that site isn't on the list")

func (e *Engine) site(host string) (model.Site, error) {
	list, err := e.DB.Sites()
	if err != nil {
		return model.Site{}, err
	}
	for _, s := range list {
		if s.Host == host {
			return s, nil
		}
	}
	return model.Site{}, ErrUnknown
}

// Check opens a site now. One that isn't on the list is checked without being recorded.
func (e *Engine) Check(ctx context.Context, host string) (model.Report, error) {
	s, err := e.site(host)
	if errors.Is(err, ErrUnknown) {
		return e.check(ctx, host, nil), nil
	}
	if err != nil {
		return model.Report{}, err
	}
	r := e.check(ctx, host, parseIPs(s.IPs))
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	e.notice(ctx, s, r)
	return e.take(s, r)
}

func (e *Engine) census(context.Context) {
	if e.offline() {
		return
	}
	list, err := e.DB.Sites()
	if err != nil {
		return
	}
	for scope, counts := range Count(list, e.Domestic) {
		save("census", e.DB.AddCensus(e.now(), scope, counts))
	}
}

// Count sorts sites by scope and status.
func Count(list []model.Site, domestic func(model.Site) bool) map[string]map[string]int {
	out := map[string]map[string]int{"domestic": {}, "international": {}}
	for _, s := range list {
		if s.Status == "" {
			continue
		}
		scope := "international"
		if domestic(s) {
			scope = "domestic"
		}
		out[scope][s.Status]++
	}
	return out
}

// ---------- limits ----------

// Busy says whether a host's limits are being measured.
func (e *Engine) Busy(host string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.busy[host]
}

// limits measures one of the user's own servers that is due.
func (e *Engine) limits(ctx context.Context) {
	list, err := e.DB.Sites()
	if err != nil || e.offline() {
		return
	}
	for _, s := range list {
		if !s.Mine || ctx.Err() != nil {
			continue
		}
		e.Wake(s.Host, e.DB.Dossier(s.ID))
		last, err := e.DB.Limits(s.ID, 1)
		if err != nil || len(last) > 0 && e.now()-last[0].At < int64(e.cfg.LimitsHours)*3600 {
			continue
		}
		if _, err := e.Measure(ctx, s.Host); err != nil {
			log.Println("limits,", s.Host+":", err)
		}
	}
}

// ErrBusy means the host's limits are already being measured.
var ErrBusy = errors.New("already measuring that one")

// Measure finds a host's limits. The load tests only run on sites marked as the user's own; for a
// site that isn't on the list nothing is recorded.
func (e *Engine) Measure(ctx context.Context, host string) (model.Limits, error) {
	s, err := e.site(host)
	known := err == nil
	if err != nil && !errors.Is(err, ErrUnknown) {
		return model.Limits{}, err
	}
	e.mu.Lock()
	if e.busy[host] {
		e.mu.Unlock()
		return model.Limits{}, ErrBusy
	}
	e.busy[host] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.busy, host)
		e.mu.Unlock()
	}()
	l, err := e.measure(ctx, host, s.Mine, func(string) {})
	if err != nil || !known {
		return l, err
	}
	before, err := e.DB.Limits(s.ID, 1)
	if err != nil {
		return l, err
	}
	if err := e.DB.AddLimits(s.ID, l); err != nil {
		return l, err
	}
	if len(before) > 0 && s.Mine {
		for _, text := range Changes(before[0], l) {
			e.event(model.Event{At: l.At, Kind: "limits", Level: model.Normal, Site: host, Text: host + ": " + text})
		}
	}
	return l, nil
}

// Changes puts into words what is different between two measurements. What wobbles by itself
// (round-trip times, request rates) is left out unless it changed a lot.
func Changes(a, b model.Limits) []string {
	var out []string
	was := map[int]model.Port{}
	for _, p := range a.Ports {
		was[p.Port] = p
	}
	for _, p := range b.Ports {
		if _, ok := was[p.Port]; !ok {
			out = append(out, fmt.Sprintf("port %d (%s) is open now", p.Port, p.Name))
		}
		delete(was, p.Port)
	}
	for _, p := range a.Ports {
		if _, gone := was[p.Port]; gone {
			out = append(out, fmt.Sprintf("port %d (%s) is closed now", p.Port, p.Name))
		}
	}
	text := func(what, x, y string) {
		if x != y && x != "" && y != "" {
			out = append(out, what+" changed from "+x+" to "+y)
		}
	}
	text("the address", strings.Join(a.A, ", "), strings.Join(b.A, ", "))
	text("the name servers", strings.Join(a.NS, ", "), strings.Join(b.NS, ", "))
	text("the mail servers", strings.Join(a.MX, ", "), strings.Join(b.MX, ", "))
	text("the TLS versions", strings.Join(a.TLSVersions, ", "), strings.Join(b.TLSVersions, ", "))
	text("the certificate's issuer", a.CertIssuer, b.CertIssuer)
	if a.MTU > 0 && b.MTU > 0 {
		text("the largest packet", fmt.Sprint(a.MTU), fmt.Sprint(b.MTU))
	}
	if a.CertExpires > 0 && b.CertExpires > a.CertExpires {
		out = append(out, "the certificate was renewed until "+day(b.CertExpires))
	}
	if a.DomainUntil > 0 && b.DomainUntil > a.DomainUntil {
		out = append(out, "the domain was renewed until "+day(b.DomainUntil))
	}
	for _, x := range []struct {
		what  string
		until int64
	}{{"the certificate", b.CertExpires}, {"the domain", b.DomainUntil}} {
		if x.until == 0 {
			continue
		}
		left, before := (x.until-b.At)/86400, (x.until-a.At)/86400
		for _, mark := range []int64{1, 7, 14, 30} {
			if left < mark && before >= mark {
				out = append(out, fmt.Sprintf("%s ends in %d days", x.what, max(left, 0)))
				break
			}
		}
	}
	if a.CertProblem != b.CertProblem && b.CertProblem != "" {
		out = append(out, b.CertProblem)
	}
	half := func(what string, x, y int) {
		if x > 0 && y > 0 && (y*2 < x || x*2 < y) {
			out = append(out, fmt.Sprintf("%s went from %d to %d", what, x, y))
		}
	}
	half("requests per second", a.MaxRate, b.MaxRate)
	half("connections at once", a.MaxConns, b.MaxConns)
	return out
}

func day(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02") }

// Span writes a length of time the short way: "45s", "12m", "3h 20m", "5d 4h".
func Span(s int64) string {
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", max(s, 0))
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	case s < 86400:
		if m := s % 3600 / 60; m > 0 {
			return fmt.Sprintf("%dh %dm", s/3600, m)
		}
		return fmt.Sprintf("%dh", s/3600)
	}
	if h := s % 86400 / 3600; h > 0 {
		return fmt.Sprintf("%dd %dh", s/86400, h)
	}
	return fmt.Sprintf("%dd", s/86400)
}
