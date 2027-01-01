package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/probe"
)

// What goes on across the country, as opposed to on this one line.

const enough = 20 // values before anything can be called unusual

// section fills one group of the country view.
func (e *Engine) section(ctx context.Context, g probe.Group) {
	country := e.Country()
	if country == "" || !g.Here && !e.cfg.PublicRecords {
		return
	}
	e.mu.Lock()
	state := e.net
	e.mu.Unlock()
	// without a way abroad all of it fails for that one reason, which is reported already
	if state == model.Offline || state == model.National || e.offline() {
		return
	}
	var since int64
	_, _ = fmt.Sscan(e.DB.Meta("section:"+g.ID), &since)
	looks, err := g.Run(probe.WithWho(ctx, e.who), country, since)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Println(g.ID+":", err)
		return
	}
	e.takeLooks(g.ID, looks)
	save(g.ID, e.DB.SetMeta("section:"+g.ID, fmt.Sprint(e.now())))
}

// takeLooks stores a group's results and reports what changed. Like everything here a change has to
// be seen twice.
func (e *Engine) takeLooks(group string, looks []probe.Look) {
	known := map[string]model.Item{}
	if list, err := e.DB.Items(e.now()); err == nil {
		for _, it := range list {
			if it.Group == group {
				known[it.ID] = it
			}
		}
	}
	for _, l := range looks {
		prev, old := known[l.ID]
		delete(known, l.ID)
		if old && l.At <= prev.At {
			continue // the source has nothing newer yet
		}
		e.takeLook(l, prev, old, len(known) > 0 || old)
	}
	for id, it := range known {
		if group == "carriers" && (it.Value > 0 || it.State != model.Bad) {
			it.At, it.Value, it.Detail = e.now(), 0, ""
			e.takeLook(probe.Look{Item: it, Limits: probe.Limits{LowOdd: 0.4, LowBad: 0.1}}, known[id], true, true)
		} else if e.now()-it.At > 30*86400 {
			save(id, e.DB.RemoveItem(id)) // a name server that was replaced long ago, say
		}
	}
}

func (e *Engine) takeLook(l probe.Look, prev model.Item, old, groupKnown bool) {
	it := l.Item
	points := l.Past
	if len(points) == 0 && (it.State != model.Bad || it.Value > 0) {
		points = []model.Point{{T: it.At, V: it.Value}}
	}
	save(it.ID, e.DB.AddPoints(it.ID, it.Group, points))
	for side, list := range l.Sides {
		if len(list) > 0 {
			save(it.ID, e.DB.AddPoints(it.ID+"/"+side, "", list))
		}
	}
	usual, n, err := e.DB.Usual(it.ID, it.At)
	save(it.ID, err)
	if n >= enough {
		it.Usual = usual
	}
	if it.State == "" || it.State == model.Good && l.Limits != (probe.Limits{}) {
		it.State = l.Limits.State(it.Value, it.Usual)
		if it.Group == "carriers" && it.Usual < 3 && it.Unit == "%" {
			it.State = model.Good // the small ones come and go
		}
	}

	if !old {
		save(it.ID, e.DB.SaveItem(it))
		if it.Group == "carriers" && groupKnown && it.Value >= 3 {
			e.event(model.Event{At: it.At, Kind: "country", Site: it.ID, Level: model.Important,
				Text: fmt.Sprintf("%s: carries %.0f%% of the country's traffic abroad now", it.Name, it.Value)})
		}
		e.exit(it)
		return
	}
	state := it.State
	it.Since = prev.Since
	if state != prev.State {
		e.mu.Lock()
		sure := e.unsure[it.ID] == state
		if sure {
			delete(e.unsure, it.ID)
		} else {
			e.unsure[it.ID] = state
		}
		e.mu.Unlock()
		if sure {
			it.Since = it.At
			e.event(model.Event{At: it.At, Kind: "country", Site: it.ID, From: prev.State, To: state, Level: weight(it, prev.State), Text: it.Name + ": " + itemText(it)})
		} else {
			it.State = prev.State
		}
	} else {
		e.mu.Lock()
		delete(e.unsure, it.ID)
		e.mu.Unlock()
	}
	save(it.ID, e.DB.SaveItem(it))
	e.exit(it)
}

// weight says how much a change matters. What the whole country notices is important; one cloud
// that is out of reach is not.
func weight(it model.Item, from string) int {
	if (it.Group == "world" || it.Group == "providers" || it.Group == "carriers" || it.Group == "apps") && (it.State == model.Bad || from == model.Bad) {
		return model.Important
	}
	return model.Normal
}

// itemText puts a state into words.
func itemText(it model.Item) string {
	now := Amount(it.Value, it.Unit)
	switch it.Group {
	case "world", "providers", "carriers":
		if it.State == model.Good {
			return "back to the usual " + now
		}
		return now + ", usually " + Amount(it.Usual, it.Unit)
	case "regions":
		switch {
		case it.State == model.Good:
			return "back to the usual " + now
		case it.Value > 0:
			return now + ", usually " + Amount(it.Usual, it.Unit)
		}
		return it.Detail
	case "apps":
		return now
	}
	if it.State == model.Good {
		if it.Group == "dns" {
			return "answers honestly again"
		}
		return "works again"
	}
	return it.Detail
}

// Amount writes a value with its unit: "82 ms", "35.7 %", "41,425 networks".
func Amount(v float64, unit string) string {
	s := ""
	switch {
	case v >= 1000:
		s = fmt.Sprintf("%.0f", v)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
	case v < 10 && v != math.Trunc(v):
		s = fmt.Sprintf("%.1f", v)
	default:
		s = fmt.Sprintf("%.0f", v)
	}
	if strings.HasPrefix(unit, "%") {
		return s + unit
	}
	return strings.TrimSpace(s + " " + unit)
}

// exit notices when traffic leaves the country over another carrier. Lines are often balanced over
// several, so only one that hasn't been used for a week is news.
func (e *Engine) exit(it model.Item) {
	if it.Group != "paths" {
		return
	}
	now := probe.Exit(it.Hops, e.Country())
	if now == "" {
		return
	}
	key := "exits:" + it.ID
	seen := map[string]int64{}
	_ = json.Unmarshal([]byte(e.DB.Meta(key)), &seen)
	known := e.now()-seen[now] < 7*86400
	before, last := "", int64(0)
	for name, at := range seen {
		if name != now && at > last {
			before, last = name, at
		}
	}
	e.mu.Lock()
	sure := e.unsure[key] == now
	if known || sure {
		delete(e.unsure, key)
	} else {
		e.unsure[key] = now
	}
	e.mu.Unlock()
	if !known && !sure && len(seen) > 0 {
		return
	}
	seen[now] = e.now()
	if data, err := json.Marshal(seen); err == nil {
		save(key, e.DB.SetMeta(key, string(data)))
	}
	if !known && before != "" {
		e.event(model.Event{At: it.At, Kind: "country", Site: it.ID, Level: model.Normal,
			Text: fmt.Sprintf("%s: the way there leaves the country through %s now, before through %s", it.Name, now, before)})
	}
}

// CountryView puts everything together for the Country view.
func (e *Engine) CountryView() (*model.Country, error) {
	now := e.now()
	list, err := e.DB.Items(now)
	if err != nil {
		return nil, err
	}
	c := &model.Country{Now: now, Code: e.Country(), Groups: []model.ItemGroup{}, Unusual: []model.Item{}}
	for _, g := range model.CountryGroups {
		sec := model.ItemGroup{ID: g.ID, Name: g.Name}
		for _, it := range list {
			if it.Group != g.ID {
				continue
			}
			it.Settle(now)
			sec.Items = append(sec.Items, it)
			if it.State != model.Good && it.Since > 0 && now-it.Since < model.Fresh {
				c.Unusual = append(c.Unusual, it)
			}
		}
		if len(sec.Items) == 0 {
			continue
		}
		if g.ID == "carriers" {
			slices.SortStableFunc(sec.Items, func(a, b model.Item) int {
				if (a.Unit == "%") != (b.Unit == "%") {
					return map[bool]int{true: 1, false: -1}[a.Unit == "%"]
				}
				return int(math.Copysign(1, b.Value-a.Value))
			})
		}
		c.Groups = append(c.Groups, sec)
	}
	slices.SortFunc(c.Unusual, func(a, b model.Item) int { return int(b.Since - a.Since) })
	return c, nil
}

// ---------- who owns an address ----------

type owners struct {
	mu   sync.Mutex
	nets []ownedNet
}

type ownedNet struct {
	p netip.Prefix
	n db.Net
}

// who remembers the answers for 30 days, by block of addresses.
func (e *Engine) who(ctx context.Context, ip netip.Addr) probe.Network {
	e.owners.mu.Lock()
	if e.owners.nets == nil {
		e.owners.nets = []ownedNet{}
		list, err := e.DB.Nets()
		save("networks", err)
		for _, n := range list {
			if p, err := netip.ParsePrefix(n.Prefix); err == nil {
				e.owners.nets = append(e.owners.nets, ownedNet{p, n})
			}
		}
	}
	var best *ownedNet
	for i := range e.owners.nets {
		o := &e.owners.nets[i]
		if o.p.Contains(ip) && (best == nil || o.p.Bits() > best.p.Bits()) {
			best = o
		}
	}
	if best != nil && e.now()-best.n.At < 30*86400 {
		n := best.n
		e.owners.mu.Unlock()
		return probe.Network{AS: n.AS, Prefix: best.p, CC: n.CC, Name: n.Owner}
	}
	e.owners.mu.Unlock()
	if !e.cfg.PublicRecords {
		return probe.Network{}
	}
	// routes are never smaller than this, so the exact address is nobody's business
	bits := 24
	if !ip.Unmap().Is4() {
		bits = 48
	}
	if block, err := ip.Unmap().Prefix(bits); err == nil {
		ip = block.Addr()
	}
	n, err := e.lookup(ctx, ip)
	if err != nil || !n.Prefix.IsValid() {
		return n
	}
	row := db.Net{Prefix: n.Prefix.String(), AS: n.AS, Owner: n.Name, CC: n.CC, At: e.now()}
	e.owners.mu.Lock()
	e.owners.nets = slices.DeleteFunc(e.owners.nets, func(o ownedNet) bool { return o.p == n.Prefix })
	e.owners.nets = append(e.owners.nets, ownedNet{n.Prefix, row})
	e.owners.mu.Unlock()
	save("network", e.DB.SaveNet(row))
	return n
}

// ---------- what a site is made of ----------

// notice compares a full check with what is known about the site, and says what is new.
func (e *Engine) notice(ctx context.Context, s model.Site, r model.Report) {
	owner := ""
	if ips := parseIPs(r.IPs); len(ips) > 0 && !probe.FalseAnswer(ips[0]) {
		if n := e.who(ctx, ips[0]); n.AS > 0 {
			owner = n.Name
			if n.AS != s.AS || owner != s.Owner {
				save(s.Host, e.DB.SetOwner(s.ID, n.AS, owner))
			}
		}
	}
	e.fact(s, r.At, "owner", owner, "is on the network of %s now, before %s")
	e.fact(s, r.At, "to", r.To, "sends its visitors to %s now, before to %s")
	e.fact(s, r.At, "server", software(r.Server), "runs on %s now, before on %s")
	before := e.fact(s, r.At, "issuer", r.Issuer, "has its certificate from %s now, before from %s")
	if before != "" && strings.Contains(r.Trust, "known issuer") {
		e.event(model.Event{At: r.At, Kind: "about", Site: s.Host, Level: model.Important,
			Text: s.Host + ": its certificate comes from " + r.Issuer + ", whom nobody knows. Someone may be listening in between"})
	}
}

// one of many copies behind the same address, as "mw-web.main-66bb8f76c9-kr4fr": another one answers each time
var copyOf = regexp.MustCompile(`-[0-9a-f]{8,10}-[a-z0-9]{5}$`)

func software(s string) string {
	if copyOf.MatchString(s) {
		return ""
	}
	return s
}

// fact writes an event when a value is new, and returns the one before.
func (e *Engine) fact(s model.Site, at int64, key, value, text string) string {
	before, err := e.DB.Fact(s.ID, key, value, at)
	save(s.Host, err)
	if before != "" {
		level := model.Minor
		if s.Mine {
			level = model.Normal
		}
		e.event(model.Event{At: at, Kind: "about", Site: s.Host, From: before, To: value, Level: level, Text: s.Host + " " + fmt.Sprintf(text, value, before)})
	}
	return before
}

// fresh is how long a dossier is good for.
const fresh = 24 * 3600

// Looking says whether a site's dossier is being put together.
func (e *Engine) Looking(host string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.looking[host]
}

// Wake starts putting a dossier together in the background unless there is a recent one.
func (e *Engine) Wake(host string, d *model.Dossier) {
	if d != nil && e.now()-d.At < fresh || e.offline() || e.Looking(host) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := e.Look(ctx, host); err != nil && err != ErrBusy {
			log.Println("dossier,", host+":", err)
		}
	}()
}

// keepKnown takes over what a public service said last time and wouldn't say now.
func keepKnown(d, old *model.Dossier) {
	if old == nil {
		return
	}
	d.Missing = slices.DeleteFunc(d.Missing, func(m string) bool {
		switch {
		case m == "volunteers" && len(old.Days) > 0:
			d.Days, d.Providers = old.Days, old.Providers
		case m == "registration" && old.Registration != nil:
			d.Registration = old.Registration
		case m == "certificate logs" && len(old.Names) > 0:
			d.Names = old.Names
		default:
			return false
		}
		return true
	})
}

// Look finds out everything about a site. One that isn't on the list isn't recorded.
func (e *Engine) Look(ctx context.Context, host string) (model.Dossier, error) {
	s, err := e.site(host)
	listed := err == nil
	if err != nil && err != ErrUnknown {
		return model.Dossier{}, err
	}
	e.mu.Lock()
	if e.looking[host] {
		e.mu.Unlock()
		return model.Dossier{}, ErrBusy
	}
	e.looking[host] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.looking, host)
		e.mu.Unlock()
	}()
	d := e.investigate(probe.WithWho(ctx, e.who), host, e.Country(), parseIPs(s.IPs), e.cfg.PublicRecords)
	if ctx.Err() != nil || !listed {
		return d, ctx.Err()
	}
	keepKnown(&d, e.DB.Dossier(s.ID))
	if err := e.DB.SaveDossier(s.ID, d); err != nil {
		return d, err
	}
	all := func(typ string) string {
		var l []string
		for _, r := range d.Records {
			if r.Type == typ {
				l = append(l, strings.ToLower(r.Value))
			}
		}
		return strings.Join(l, ", ")
	}
	e.fact(s, d.At, "ns", all("NS"), "has its DNS at %s now, before at %s")
	e.fact(s, d.At, "mx", all("MX"), "gets its mail at %s now, before at %s")
	if d.Registration != nil {
		e.fact(s, d.At, "registrar", d.Registration.Registrar, "is registered with %s now, before with %s")
	}
	return d, nil
}
