// Package server is the daemon's JSON API and the web panel. The same handler serves the owner's
// unix socket (no password, the file's permissions decide) and the network (HTTPS and a password).
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/engine"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/probe"
	"github.com/hamwynp/nscli/internal/text"
)

//go:embed web
var webFiles embed.FS

type Server struct {
	db      *db.DB
	eng     *engine.Engine
	cfg     config.Config
	demo    bool
	now     func() int64
	started int64

	mu    sync.Mutex
	cache map[string]cached // finished overviews and the sites list, for a few seconds
}

type cached struct {
	at   time.Time
	data []byte
}

func New(d *db.DB, eng *engine.Engine, cfg config.Config, demo bool) *Server {
	return &Server{db: d, eng: eng, cfg: cfg, demo: demo, now: func() int64 { return time.Now().Unix() }, cache: map[string]cached{}, started: time.Now().Unix()}
}

// failure is an error whose text is meant for the user.
type failure struct {
	code int
	text string
}

func (f failure) Error() string { return f.text }

func (s *Server) json(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		code := http.StatusInternalServerError
		var f failure
		switch {
		case errors.As(err, &f):
			code = f.code
		case errors.Is(err, engine.ErrUnknown):
			code = http.StatusNotFound
		case errors.Is(err, engine.ErrBusy):
			code = http.StatusConflict
		}
		w.WriteHeader(code)
		v = map[string]string{"error": err.Error()}
	}
	_ = json.NewEncoder(w).Encode(v)
}

// cachedJSON keeps what is expensive to add up for a moment; the numbers behind it move slowly.
func (s *Server) cachedJSON(w http.ResponseWriter, key string, f func() (any, error)) {
	s.mu.Lock()
	c, ok := s.cache[key]
	s.mu.Unlock()
	if !ok || time.Since(c.at) > 5*time.Second {
		v, err := f()
		if err != nil {
			s.json(w, nil, err)
			return
		}
		data, err := json.Marshal(v)
		if err != nil {
			s.json(w, nil, err)
			return
		}
		c = cached{time.Now(), data}
		s.mu.Lock()
		s.cache[key] = c
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(c.data)
}

func (s *Server) changed() {
	s.mu.Lock()
	clear(s.cache)
	s.mu.Unlock()
}

// Request is the body of everything that changes something.
type Request struct {
	Hosts []string `json:"hosts"`
	Group string   `json:"group,omitempty"`
	Mine  bool     `json:"mine,omitempty"`
}

// Handler is the API and the page, without any question about who is asking.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	page, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // the files are part of the program
	}
	files := http.FileServerFS(page)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		secure(w)
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /api/overview", func(w http.ResponseWriter, r *http.Request) {
		rg := model.RangeByID(r.FormValue("range"))
		s.cachedJSON(w, "overview "+rg.ID, func() (any, error) { return s.overview(rg) })
	})
	mux.HandleFunc("GET /api/sites", func(w http.ResponseWriter, _ *http.Request) {
		s.cachedJSON(w, "sites", func() (any, error) { return s.sites() })
	})
	mux.HandleFunc("GET /api/site", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.site(r.FormValue("host"), model.RangeByID(r.FormValue("range")))
		s.json(w, v, err)
	})
	mux.HandleFunc("GET /api/country", func(w http.ResponseWriter, _ *http.Request) {
		s.cachedJSON(w, "country", func() (any, error) { return s.eng.CountryView() })
	})
	mux.HandleFunc("GET /api/item", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.item(r.FormValue("id"), model.RangeByID(r.FormValue("range")))
		s.json(w, v, err)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.events(r)
		s.json(w, v, err)
	})
	change := func(path string, f func(ctx context.Context, q Request) (any, error)) {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			// a plain HTML form on another site can't send this type
			if r.Header.Get("Content-Type") != "application/json" {
				s.json(w, nil, failure{http.StatusUnsupportedMediaType, "send JSON"})
				return
			}
			var q Request
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q); err != nil {
				s.json(w, nil, failure{http.StatusBadRequest, "that isn't JSON"})
				return
			}
			for i, h := range q.Hosts {
				if q.Hosts[i] = probe.Clean(h); q.Hosts[i] == "" {
					s.json(w, nil, failure{http.StatusBadRequest, strconv.Quote(h) + " isn't a host name"})
					return
				}
			}
			if len(q.Hosts) == 0 {
				s.json(w, nil, failure{http.StatusBadRequest, "no host given"})
				return
			}
			v, err := f(r.Context(), q)
			s.changed()
			s.json(w, v, err)
		})
	}
	done := map[string]bool{"ok": true}
	change("add", func(_ context.Context, q Request) (any, error) {
		if len(q.Group) > 40 || slices.Contains([]rune(q.Group), ',') {
			return nil, failure{http.StatusBadRequest, "a group name is at most 40 letters, without commas"}
		}
		n, err := s.db.AddSites(q.Hosts, q.Group, q.Mine)
		return map[string]int{"added": n}, err
	})
	change("remove", func(_ context.Context, q Request) (any, error) {
		n := 0
		for _, h := range q.Hosts {
			found, err := s.db.RemoveSite(h)
			if err != nil {
				return nil, err
			}
			if found {
				n++
			}
		}
		return map[string]int{"removed": n}, nil
	})
	change("ungroup", func(_ context.Context, q Request) (any, error) { return done, s.db.Ungroup(q.Hosts, q.Group) })
	change("mine", func(_ context.Context, q Request) (any, error) {
		for _, h := range q.Hosts {
			if err := s.db.SetMine(h, q.Mine); err != nil {
				return nil, err
			}
		}
		return done, nil
	})
	change("check", func(ctx context.Context, q Request) (any, error) {
		if s.demo {
			return nil, failure{http.StatusConflict, "this is the demo, nothing is measured"}
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		return s.eng.Check(ctx, q.Hosts[0])
	})
	change("look", func(ctx context.Context, q Request) (any, error) {
		if s.demo {
			return nil, failure{http.StatusConflict, "this is the demo, nothing is measured"}
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return s.eng.Look(ctx, q.Hosts[0])
	})
	change("limits", func(ctx context.Context, q Request) (any, error) {
		if s.demo {
			return nil, failure{http.StatusConflict, "this is the demo, nothing is measured"}
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		return s.eng.Measure(ctx, q.Hosts[0])
	})
	return mux
}

func (s *Server) overview(rg model.Range) (any, error) {
	now := s.now()
	o := model.Overview{Now: now, Version: config.Version, Country: s.eng.Country(), Operator: s.db.Meta("operator"), Address: s.db.Meta("address"),
		Range: rg.ID, Step: rg.Step, Pulse: s.db.LastPulse(), FirstSeen: s.db.FirstPulse(), TimeIn: map[string]int64{}, Outages: []model.Period{}, Demo: s.demo, Used: probe.Used.Load(), Started: s.started}
	var err error
	if o.Buckets, err = s.db.NetBuckets(rg, now); err != nil {
		return nil, err
	}
	periods, err := s.db.Periods(db.NetSite, now-rg.Len, 2000)
	if err != nil {
		return nil, err
	}
	for i, p := range periods {
		if i == 0 && p.End == 0 {
			o.Since = p.Start
			o.Pulse.State = p.Status // the confirmed one, not a single odd look
		}
		end := p.End
		if end == 0 {
			end = now
		}
		o.TimeIn[p.Status] += end - max(p.Start, now-rg.Len)
		if p.Status != model.Online && len(o.Outages) < 100 {
			o.Outages = append(o.Outages, p)
		}
	}
	for _, p := range probe.Protocols {
		row := model.Proto{ID: p.ID, Name: p.Name, Use: p.Use}
		if err := s.db.Proto(&row, rg, now); err != nil {
			return nil, err
		}
		if row.At > 0 {
			o.Protos = append(o.Protos, row)
		}
	}
	// a speed test every few hours: an hour's range would nearly always be empty
	if o.Speeds, err = s.db.Speeds(now - max(rg.Len, 2*86400)); err != nil {
		return nil, err
	}
	if o.Census, err = s.db.CensusSince("international", now-max(rg.Len, 86400), now); err != nil {
		return nil, err
	}
	list, err := s.db.Sites()
	if err != nil {
		return nil, err
	}
	o.Counts = engine.Count(list, s.eng.Domestic)
	for _, x := range list {
		if x.Mine {
			o.Mine = append(o.Mine, x)
		}
	}
	return o, s.db.Sparks(o.Mine, now)
}

func (s *Server) sites() (any, error) {
	list, err := s.db.Sites()
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Domestic = s.eng.Domestic(list[i])
	}
	if list == nil {
		list = []model.Site{}
	}
	return list, s.db.Sparks(list, s.now())
}

func (s *Server) site(host string, rg model.Range) (*model.SiteDetail, error) {
	host = probe.Clean(host)
	list, err := s.db.Sites()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(x model.Site) bool { return x.Host == host })
	if i < 0 {
		return nil, engine.ErrUnknown
	}
	one := list[i : i+1]
	if err := s.db.Sparks(one, s.now()); err != nil {
		return nil, err
	}
	one[0].Domestic = s.eng.Domestic(one[0])
	d := &model.SiteDetail{Site: one[0], Range: rg.ID, Step: rg.Step, Report: s.db.Report(one[0].ID), Busy: s.eng.Busy(host)}
	if d.Buckets, d.Uptime, err = s.db.SiteBuckets(one[0].ID, rg, s.now()); err != nil {
		return nil, err
	}
	if d.Periods, err = s.db.Periods(one[0].ID, 0, 50); err != nil {
		return nil, err
	}
	limits, err := s.db.Limits(one[0].ID, 31)
	if err != nil {
		return nil, err
	}
	if len(limits) > 0 {
		d.Limits, d.Past = &limits[0], limits[1:]
		for _, g := range text.Limits(limits[0], s.now()) {
			x := model.Sheet{ID: strings.ToLower(g.Title), Title: g.Title}
			for _, r := range g.Rows {
				x.Rows = append(x.Rows, model.Row{Name: r[0], Value: r[1]})
			}
			d.Load = append(d.Load, x)
		}
	}
	if d.Events, err = s.db.Events(db.Filter{Site: host, Limit: 100}); err != nil {
		return nil, err
	}
	for j, x := range list {
		if j != i && x.AS != 0 && x.AS == d.Site.AS && len(d.Near) < 100 {
			x.Domestic = s.eng.Domestic(x)
			d.Near = append(d.Near, x)
		}
	}
	if d.Dossier = s.db.Dossier(one[0].ID); d.Dossier != nil {
		d.Sheets = text.Dossier(*d.Dossier, s.now())
	}
	if !s.demo {
		s.eng.Wake(host, d.Dossier)
	}
	d.Looking = s.eng.Looking(host)
	return d, nil
}

// item is the history of one thing in the Country view, with its sides.
func (s *Server) item(id string, rg model.Range) (*model.Signal, error) {
	it, err := s.db.Item(id)
	if err != nil {
		return nil, err
	}
	if it == nil {
		return nil, failure{http.StatusNotFound, "nothing like that is watched"}
	}
	it.Settle(s.now())
	g := &model.Signal{Item: *it, Range: rg.ID}
	add := func(id, name, unit string) error {
		ps, err := s.db.Points(id, rg, s.now())
		if err == nil && len(ps) > 0 {
			g.Series = append(g.Series, model.Series{Name: name, Unit: unit, Points: ps})
		}
		return err
	}
	name := it.Name
	if it.Group == "providers" {
		name = "The world has a way to"
	}
	if err := add(id, name, it.Unit); err != nil {
		return nil, err
	}
	if g.Series == nil {
		g.Series = []model.Series{}
	}
	return g, add(id+"/up", "Answer pings", "networks")
}

// EventPage is a part of the events, newest first. Next is what to pass as before for the rest, 0 at the end.
type EventPage struct {
	Events []model.Event `json:"events"`
	Next   int64         `json:"next,omitempty"`
	Last   int64         `json:"last,omitempty"` // the newest id, before anything was left out
}

func (s *Server) events(r *http.Request) (*EventPage, error) {
	num := func(k string) int64 { n, _ := strconv.ParseInt(r.FormValue(k), 10, 64); return n }
	const n = 400
	level := int(num("level"))
	f := db.Filter{Kind: r.FormValue("kind"), Site: probe.Clean(r.FormValue("site")), Q: r.FormValue("q"), Before: num("before"), After: num("after"), Limit: n}
	// many small changes at once are an important one, so the important ones are picked after folding
	f.Level = min(level, model.Normal)
	if item := r.FormValue("item"); item != "" {
		f.Kind, f.Site = "country", item
	}
	list, err := s.db.Events(f)
	if err != nil {
		return nil, err
	}
	p := &EventPage{Last: f.After}
	if len(list) == n {
		p.Next = list[n-1].ID
	}
	if len(list) > 0 {
		p.Last = list[0].ID
	}
	p.Events = slices.DeleteFunc(db.Fold(list), func(e model.Event) bool { return e.Level < level })
	return p, s.explain(p.Events)
}

// explain adds to joined events whose networks the sites are on and how they are doing by now.
func (s *Server) explain(list []model.Event) error {
	if !slices.ContainsFunc(list, func(e model.Event) bool { return len(e.Parts) > 0 }) {
		return nil
	}
	sites, err := s.db.Sites()
	if err != nil {
		return err
	}
	by := make(map[string]model.Site, len(sites))
	for _, x := range sites {
		by[x.Host] = x
	}
	for i := range list {
		e := &list[i]
		for j := range e.Parts {
			p := &e.Parts[j]
			if e.Kind == "site" {
				p.Owner, p.Now = by[p.Site].Owner, by[p.Site].Status
			} else if it, err := s.db.Item(p.Site); err == nil && it != nil {
				p.Now = it.State
			}
		}
		e.Networks = model.Tally(e.Parts, func(p model.Part) string { return p.Owner })
		e.Reasons = model.Tally(e.Parts, func(p model.Part) string { return p.Detail })
	}
	return nil
}
