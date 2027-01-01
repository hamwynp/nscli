// Package tui is nstui, the full-screen view.
package tui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/server"
)

type view int

const (
	network view = iota
	country
	sites
	servers
	events
)

var viewNames = []string{"Network", "Country", "Sites", "Servers", "Events"}

type input int

const (
	none input = iota
	search
	yank
	add
	confirm
)

var eventKinds = []string{"", "net", "country", "site", "about", "proto", "address", "limits", "monitor"}

type app struct {
	c    *client.Client
	w, h int
	now  func() time.Time

	view   view
	detail string // the open site, or ""
	item   string // the open thing of the country, or ""
	help   bool
	rng    int // index into model.Ranges
	scroll int // of the network, detail and help pages

	over  *model.Overview
	list  []model.Site
	site  *model.SiteDetail
	land  *model.Country
	sig   *model.Signal
	page  server.EventPage
	shown map[string]bool // joined events that are unfolded, by eventKey
	err   string
	note  string
	busy  map[string]string // host -> what is being done to it
	loads int               // requests on their way

	cursor, offset [5]int // per view
	group          int    // 0 = all
	sort           int
	status         int // 0 = all, else model.Statuses[status-1]
	kind           int
	odd            bool // only what isn't as usual
	query          [5]string
	picked         map[string]bool
	visual         bool
	anchor         int
	in             input
	buf            string
	victims        []string // what confirm is about
	lastKey        string
}

// Run shows the app until the user leaves it.
func Run(c *client.Client) error {
	_, err := tea.NewProgram(newApp(c), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func newApp(c *client.Client) *app {
	return &app{c: c, rng: 1, now: time.Now, picked: map[string]bool{}, busy: map[string]string{}}
}

// ---------- messages ----------

type tick struct{}

type loaded struct {
	over *model.Overview
	list []model.Site
	site *model.SiteDetail
	land *model.Country
	sig  *model.Signal
	page *server.EventPage
	more bool // page goes on where the last one ended
	err  error
}

type finished struct {
	host, note string
	err        error
}

func (a *app) Init() tea.Cmd { return tea.Batch(a.load(), ticker()) }

func ticker() tea.Cmd {
	return tea.Tick(10*time.Second, func(time.Time) tea.Msg { return tick{} })
}

func (a *app) rangeID() string { return model.Ranges[a.rng].ID }

// load asks for what the current page shows.
func (a *app) load() tea.Cmd {
	a.loads++
	c, rng, host, item, v := a.c, a.rangeID(), a.detail, a.item, a.view
	kind, q := eventKinds[a.kind], a.query[events]
	return func() tea.Msg {
		var m loaded
		switch {
		case host != "":
			d, err := c.Site(host, rng)
			m.site, m.err = &d, err
		case item != "":
			g, err := c.Item(item, rng)
			m.sig, m.err = &g, err
		case v == country:
			l, err := c.Country()
			m.land, m.err = &l, err
		case v == network:
			o, err := c.Overview(rng)
			m.over, m.err = &o, err
		case v == events:
			p, err := c.Events(eventQuery(kind, q, 0))
			m.page, m.err = &p, err
		default:
			m.list, m.err = c.Sites()
		}
		return m
	}
}

// eventQuery asks for everything but the small changes, unless those are what is wanted.
func eventQuery(kind, q string, before int64) client.EventQuery {
	level := model.Normal
	if kind == "about" || q != "" {
		level = model.Minor
	}
	return client.EventQuery{Kind: kind, Q: q, Before: before, Level: level}
}

func (a *app) do(host, what string, f func() (string, error)) tea.Cmd {
	if a.busy[host] != "" {
		return nil
	}
	a.busy[host] = what
	return func() tea.Msg {
		note, err := f()
		return finished{host, note, err}
	}
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
	case tick:
		if a.loads > 0 { // a slow line: don't pile up
			return a, ticker()
		}
		return a, tea.Batch(a.load(), ticker())
	case loaded:
		a.loads = max(a.loads-1, 0)
		a.err = ""
		if m.err != nil {
			a.err = m.err.Error()
			return a, nil
		}
		if m.over != nil {
			a.over = m.over
		}
		if m.list != nil {
			a.list = m.list
		}
		if m.site != nil && m.site.Site.Host == a.detail {
			a.site = m.site
		}
		if m.land != nil {
			a.land = m.land
			a.clamp()
			a.skipHeading(false)
		}
		if m.sig != nil && m.sig.Item.ID == a.item {
			a.sig = m.sig
		}
		if m.page != nil {
			if m.more {
				a.page.Events, a.page.Next = append(a.page.Events, m.page.Events...), m.page.Next
			} else if len(a.page.Events) <= len(m.page.Events) || a.cursor[events] == 0 {
				a.page = *m.page // not while older pages are being read
			}
		}
		a.clamp()
	case finished:
		delete(a.busy, m.host)
		a.note = m.note
		if m.err != nil {
			a.note, a.err = "", m.err.Error()
			return a, nil
		}
		return a, a.load()
	case tea.MouseMsg:
		switch m.Button {
		case tea.MouseButtonWheelUp:
			return a.press("k")
		case tea.MouseButtonWheelDown:
			return a.press("j")
		}
	case tea.KeyMsg:
		a.note = ""
		if a.in != none {
			return a.typing(m)
		}
		return a.press(m.String())
	}
	return a, nil
}

// ---------- keys ----------

func (a *app) open(v view) (tea.Model, tea.Cmd) {
	a.view, a.detail, a.item, a.site, a.sig, a.scroll, a.visual = v, "", "", nil, nil, 0, false
	clear(a.picked)
	return a, a.load()
}

func (a *app) press(key string) (tea.Model, tea.Cmd) {
	prev := a.lastKey
	a.lastKey = key
	if a.help {
		switch key {
		case "j", "down":
			a.scroll++
		case "k", "up":
			a.scroll = max(a.scroll-1, 0)
		case "ctrl+c":
			return a, tea.Quit
		default:
			a.help, a.scroll = false, 0
		}
		return a, nil
	}
	switch key {
	case "ctrl+c", "q":
		return a, tea.Quit
	case "ctrl+_", "?":
		a.help, a.scroll = true, 0
		return a, nil
	case "1", "2", "3", "4", "5":
		return a.open(view(key[0] - '1'))
	case "r":
		if host := a.current(); host != "" && (a.view == sites || a.view == servers || a.detail != "") {
			c := a.c
			return a, a.do(host, "checking", func() (string, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				r, err := c.Check(ctx, host)
				return host + ": " + r.Status + ", " + r.Detail, err
			})
		}
		return a, a.load()
	case "d", "D":
		if a.detail != "" || a.item != "" || a.view == network {
			step := 1
			if key == "D" {
				step = len(model.Ranges) - 1
			}
			a.rng = (a.rng + step) % len(model.Ranges)
			return a, a.load()
		}
	}
	if a.detail != "" || a.item != "" {
		return a.detailKey(key)
	}
	if a.view == network {
		a.scrollKey(key, prev)
		return a, nil
	}
	return a.listKey(key, prev)
}

func (a *app) scrollKey(key, prev string) {
	half := max(a.h/2, 1)
	switch key {
	case "j", "down":
		a.scroll++
	case "k", "up":
		a.scroll--
	case "ctrl+d", "pgdown":
		a.scroll += half
	case "ctrl+u", "pgup":
		a.scroll -= half
	case "G", "end":
		a.scroll = 1 << 20
	case "g", "home":
		if prev == "g" || key == "home" {
			a.scroll = 0
		}
	}
	a.scroll = max(a.scroll, 0)
}

func (a *app) detailKey(key string) (tea.Model, tea.Cmd) {
	host, c := a.detail, a.c
	switch key {
	case "esc", "b", "h", "left", "backspace":
		a.detail, a.item, a.site, a.sig, a.scroll = "", "", nil, nil, 0
		return a, a.load()
	}
	if a.item != "" {
		a.scrollKey(key, a.lastKey)
		return a, nil
	}
	switch key {
	case "I":
		return a, a.do(host, "looking at", func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			_, err := c.Look(ctx, host)
			return "everything about " + host + " is up to date", err
		})
	case "L":
		return a, a.do(host, "measuring", func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()
			_, err := c.Limits(ctx, host)
			return "limits of " + host + " measured", err
		})
	case "m":
		if a.site == nil {
			return a, nil
		}
		mine := !a.site.Site.Mine
		return a, a.do(host, "saving", func() (string, error) { return "", c.SetMine(host, mine) })
	}
	a.scrollKey(key, a.lastKey)
	return a, nil
}

func (a *app) listKey(key, prev string) (tea.Model, tea.Cmd) {
	cur, n := &a.cursor[a.view], a.length()
	half := max(a.rows()/2, 1)
	isSites := a.view == sites || a.view == servers
	was := *cur
	switch key {
	case "j", "down":
		*cur++
	case "k", "up":
		*cur--
	case "ctrl+d", "pgdown":
		*cur += half
	case "ctrl+u", "pgup":
		*cur -= half
	case "G", "end":
		*cur = n - 1
	case "g", "home":
		if prev == "g" || key == "home" {
			*cur = 0
		}
	case "/":
		a.in, a.buf = search, a.query[a.view]
	case "esc":
		switch {
		case a.visual:
			a.visual = false
		case len(a.picked) > 0:
			clear(a.picked)
		case a.query[a.view] != "":
			a.query[a.view] = ""
			return a, a.load()
		case a.view == events:
			if rows := a.eventRows(); *cur < len(rows) && a.shown[eventKey(rows[*cur].e)] {
				a.unfold(rows[*cur].e)
			}
		}
		return a, nil
	case "f":
		*cur = 0
		switch {
		case isSites:
			a.status = (a.status + 1) % (len(model.Statuses) + 1)
		case a.view == country:
			a.odd = !a.odd
		default:
			a.kind = (a.kind + 1) % len(eventKinds)
			a.page = server.EventPage{}
			return a, a.load()
		}
	case "tab", "shift+tab":
		if a.view != sites {
			break
		}
		step := 1
		if key == "shift+tab" {
			step = -1
		}
		g := len(a.groups())
		a.group, *cur, a.visual = (a.group+step+g)%g, 0, false
		clear(a.picked)
	case "enter", "l", "right", "o":
		if rows := a.eventRows(); a.view == events && *cur < len(rows) && rows[*cur].part == nil && len(rows[*cur].e.Parts) > 0 {
			a.unfold(rows[*cur].e)
			return a, nil
		}
		if id := a.currentItem(); id != "" {
			a.item, a.sig, a.scroll = id, nil, 0
			return a, a.load()
		}
		if host := a.current(); host != "" {
			a.detail, a.site, a.scroll = host, nil, 0
			return a, a.load()
		}
	case "s":
		if isSites {
			a.sort = (a.sort + 1) % len(sorts)
			*cur = 0
		}
	case "v":
		if isSites && n > 0 {
			a.visual = !a.visual
			a.anchor = *cur
		}
	case " ":
		if host := a.current(); isSites && host != "" {
			if a.picked[host] {
				delete(a.picked, host)
			} else {
				a.picked[host] = true
			}
			*cur++
		}
	case "y":
		if isSites && n > 0 {
			a.in, a.buf = yank, ""
			if g := a.groups()[a.group]; a.group > 0 {
				a.buf = g
			}
		}
	case "a":
		if isSites {
			a.in, a.buf = add, ""
		}
	case "x", "delete":
		hosts := a.chosen()
		if !isSites || len(hosts) == 0 {
			break
		}
		if a.view == sites && a.group > 0 {
			c, g := a.c, a.groups()[a.group]
			clear(a.picked)
			a.visual = false
			return a, a.do(hosts[0], "saving", func() (string, error) {
				return fmt.Sprintf("%s out of %s", count(len(hosts)), g), c.Ungroup(hosts, g)
			})
		}
		a.in, a.victims = confirm, hosts
	}
	a.clamp()
	a.skipHeading(*cur < was)
	if a.visual {
		clear(a.picked)
		rows := a.visible()
		lo, hi := min(a.anchor, *cur), max(a.anchor, *cur)
		for i := lo; i <= hi && i < len(rows); i++ {
			a.picked[rows[i].Host] = true
		}
	}
	if a.view == events && *cur >= n-5 && a.page.Next > 0 && a.loads == 0 {
		a.loads++
		c, kind, q, next := a.c, eventKinds[a.kind], a.query[events], a.page.Next
		return a, func() tea.Msg {
			p, err := c.Events(eventQuery(kind, q, next))
			return loaded{page: &p, more: true, err: err}
		}
	}
	return a, nil
}

func (a *app) typing(m tea.KeyMsg) (tea.Model, tea.Cmd) {
	mode := a.in
	if mode == confirm {
		a.in = none
		if k := m.String(); k != "y" && k != "enter" {
			return a, nil
		}
		hosts, c := a.victims, a.c
		clear(a.picked)
		a.visual = false
		return a, a.do(hosts[0], "removing", func() (string, error) {
			n, err := c.Remove(hosts...)
			return count(n) + " removed", err
		})
	}
	switch m.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		a.in = none
		if mode == search {
			a.query[a.view] = ""
			a.clamp()
			if a.view == events {
				return a, a.load()
			}
		}
		return a, nil
	case tea.KeyEnter:
		a.in = none
		text, c := strings.TrimSpace(a.buf), a.c
		switch {
		case mode == search && a.view == events:
			a.page = server.EventPage{}
			return a, a.load()
		case mode == search || text == "":
			a.skipHeading(false)
			return a, nil
		case mode == yank:
			hosts := a.chosen()
			clear(a.picked)
			a.visual = false
			return a, a.do(hosts[0], "saving", func() (string, error) {
				_, err := c.Add(hosts, text, false)
				return count(len(hosts)) + " in " + text, err
			})
		case mode == add:
			hosts := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' })
			mine, group := a.view == servers, ""
			if a.view == sites && a.group > 0 {
				group = a.groups()[a.group]
			}
			return a, a.do(hosts[0], "adding", func() (string, error) {
				n, err := c.Add(hosts, group, mine)
				return count(n) + " added", err
			})
		}
	case tea.KeyBackspace:
		if r := []rune(a.buf); len(r) > 0 {
			a.buf = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		a.buf = ""
	case tea.KeySpace:
		a.buf += " "
	case tea.KeyRunes:
		a.buf += string(m.Runes)
	}
	if mode == search {
		a.query[a.view] = a.buf
		a.cursor[a.view], a.offset[a.view] = 0, 0
	}
	return a, nil
}

func count(n int) string {
	if n == 1 {
		return "1 site"
	}
	return fmt.Sprint(n, " sites")
}

// ---------- what the lists hold ----------

var sorts = []string{"name", "uptime", "latency", "last change"}

func (a *app) groups() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range a.list {
		for _, g := range s.Groups {
			if !seen[g] {
				seen[g] = true
				out = append(out, g)
			}
		}
	}
	sort.Strings(out)
	return append([]string{"All"}, out...)
}

func (a *app) visible() []model.Site {
	groups := a.groups()
	if a.group >= len(groups) {
		a.group = 0
	}
	q := strings.ToLower(a.query[a.view])
	var out []model.Site
	for _, s := range a.list {
		switch {
		case a.view == servers && !s.Mine,
			a.view == sites && a.group > 0 && !slices.Contains(s.Groups, groups[a.group]),
			a.status > 0 && s.Status != model.Statuses[a.status-1],
			q != "" && !strings.Contains(s.Host, q) && !strings.Contains(strings.ToLower(s.Owner), q):
			continue
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(x, y model.Site) int {
		switch a.sort {
		case 1: // the worst first, without data last
			return cmp(x.Uptime, y.Uptime, x.Uptime < 0, y.Uptime < 0)
		case 2:
			return cmp(x.RTT, y.RTT, x.RTT <= 0, y.RTT <= 0)
		case 3:
			return int(y.Since - x.Since)
		}
		return strings.Compare(x.Host, y.Host)
	})
	return out
}

func cmp(a, b float64, aNone, bNone bool) int {
	switch {
	case aNone && bNone, a == b && !aNone && !bNone:
		return 0
	case aNone:
		return 1
	case bNone, a < b:
		return -1
	}
	return 1
}

// landRow is a line of the country view: a heading, or a thing under it.
type landRow struct {
	head string
	it   model.Item
}

func (a *app) landRows() []landRow {
	if a.land == nil {
		return nil
	}
	q := strings.ToLower(a.query[country])
	var out []landRow
	for _, g := range a.land.Groups {
		first := true
		for _, it := range g.Items {
			if a.odd && it.State != model.Odd && it.State != model.Bad || q != "" && !strings.Contains(strings.ToLower(g.Name+" "+it.Name+" "+it.Note+" "+it.Detail), q) {
				continue
			}
			if first {
				out, first = append(out, landRow{head: g.Name}), false
			}
			out = append(out, landRow{it: it})
		}
	}
	return out
}

// eventRow is a line of the events: an event, or with part one of the changes joined in it.
type eventRow struct {
	e    *model.Event
	part *model.Part
}

func (r eventRow) site() string {
	if r.part != nil {
		return r.part.Site
	}
	return r.e.Site
}

// eventKey stays the same while newer changes join the event.
func eventKey(e *model.Event) string {
	if len(e.Parts) == 0 {
		return ""
	}
	return fmt.Sprint(e.Kind, e.From, e.To, e.Parts[len(e.Parts)-1].At)
}

func (a *app) eventRows() []eventRow {
	var out []eventRow
	for i := range a.page.Events {
		e := &a.page.Events[i]
		out = append(out, eventRow{e: e})
		if len(e.Parts) > 0 && a.shown[eventKey(e)] {
			for j := range e.Parts {
				out = append(out, eventRow{e, &e.Parts[j]})
			}
		}
	}
	return out
}

// unfold shows the parts of an event or hides them again, and leaves the cursor on the event.
func (a *app) unfold(e *model.Event) {
	if a.shown == nil {
		a.shown = map[string]bool{}
	}
	k := eventKey(e)
	a.shown[k] = !a.shown[k]
	for i, r := range a.eventRows() {
		if r.e == e {
			a.cursor[events] = i
			break
		}
	}
	a.clamp()
}

// currentItem is the thing of the country under the cursor, here or in the events.
func (a *app) currentItem() string {
	i := a.cursor[a.view]
	switch a.view {
	case country:
		if l := a.landRows(); i < len(l) {
			return l[i].it.ID
		}
	case events:
		if l := a.eventRows(); i < len(l) && l[i].e.Kind == "country" && !strings.HasSuffix(l[i].site(), ".") {
			return l[i].site()
		}
	}
	return ""
}

func (a *app) length() int {
	if a.view == country {
		return len(a.landRows())
	}
	if a.view == events {
		return len(a.eventRows())
	}
	return len(a.visible())
}

// current is the site under the cursor, or the open one.
func (a *app) current() string {
	if a.detail != "" {
		return a.detail
	}
	i := a.cursor[a.view]
	switch a.view {
	case events:
		if l := a.eventRows(); i < len(l) && l[i].e.Kind != "country" {
			return l[i].site()
		}
	case sites, servers:
		if l := a.visible(); i < len(l) {
			return l[i].Host
		}
	}
	return ""
}

// chosen are the picked sites that are in view, or the one under the cursor.
func (a *app) chosen() []string {
	var out []string
	for _, s := range a.visible() {
		if a.picked[s.Host] {
			out = append(out, s.Host)
		}
	}
	if h := a.current(); len(out) == 0 && h != "" {
		out = []string{h}
	}
	return out
}

// skipHeading moves the cursor off a heading, the way it was going.
func (a *app) skipHeading(up bool) {
	if a.view != country {
		return
	}
	list, c := a.landRows(), &a.cursor[country]
	if *c >= len(list) || list[*c].head == "" {
		return
	}
	if up && *c > 0 {
		*c--
	} else {
		*c++
	}
	a.clamp()
	if *c == 1 { // the first heading stays in sight
		a.offset[country] = 0
	}
}

func (a *app) clamp() {
	if a.view == network {
		return
	}
	n, rows := a.length(), a.rows()
	c, o := &a.cursor[a.view], &a.offset[a.view]
	*c = max(min(*c, n-1), 0)
	if *c < *o {
		*o = *c
	}
	if *c >= *o+rows {
		*o = *c - rows + 1
	}
	*o = max(min(*o, n-rows), 0)
}
