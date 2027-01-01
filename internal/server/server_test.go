package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/demo"
	"github.com/hamwynp/nscli/internal/engine"
	"github.com/hamwynp/nscli/internal/model"
)

// Filling the made-up history takes a while, so it is done once and copied.
var demoFile = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "nscli-test")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "h.db")
	d, err := db.Open(p)
	if err != nil {
		return nil, err
	}
	err = demo.Fill(d, time.Now().Unix())
	d.Close()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
})

func demoServer(t *testing.T) *Server {
	t.Helper()
	data, err := demoFile()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "h.db")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cfg := config.Default()
	return New(d, engine.New(d, cfg), cfg, true)
}

func call(h http.Handler, method, path, body, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAPI(t *testing.T) {
	t.Parallel()
	h := demoServer(t).Handler()
	get := func(path string, v any) {
		t.Helper()
		w := call(h, "GET", path, "", "")
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatal(path, err)
		}
	}
	for _, r := range model.Ranges {
		var o model.Overview
		get("/api/overview?range="+r.ID, &o)
		if o.Pulse.State != model.Online || len(o.Protos) != 19 || len(o.Mine) != 2 || o.Counts["domestic"][model.Open] == 0 || int64(len(o.Buckets)) != r.Len/r.Step {
			t.Errorf("%s: %+v", r.ID, o)
		}
		var sum int64
		for _, s := range o.TimeIn {
			sum += s
		}
		if sum > r.Len+1 {
			t.Errorf("%s: more time in states (%d) than there is", r.ID, sum)
		}
	}
	var list []model.Site
	get("/api/sites", &list)
	var d model.SiteDetail
	get("/api/site?host=example-shop.ir&range=week", &d)
	if len(list) != 30 || d.Limits == nil || d.Limits.MaxRate != 40 || len(d.Past) != 6 || d.Report == nil {
		t.Errorf("%d sites, %+v", len(list), d)
	}
	var p EventPage
	get("/api/events?kind=site", &p)
	if len(p.Events) != 2 || len(p.Events[0].Hosts) != 2 {
		t.Errorf("%+v", p.Events)
	}
	if d.Dossier == nil || len(d.Load) < 4 || len(d.Sheets) < 8 || len(d.Near) == 0 || len(d.Events) == 0 {
		t.Errorf("%d sheets, %d near, %d events", len(d.Sheets), len(d.Near), len(d.Events))
	}
	var land model.Country
	get("/api/country", &land)
	if len(land.Groups) != 10 || len(land.Unusual) != 4 {
		t.Errorf("%d groups, unusual: %+v", len(land.Groups), land.Unusual)
	}
	var sig model.Signal
	get("/api/item?id=providers.64502&range=week", &sig)
	if sig.Item.State != model.Bad || len(sig.Series) != 1 || len(sig.Series[0].Points) < 50 {
		t.Errorf("%+v", sig)
	}
	if w := call(h, "GET", "/api/item?id=nothing", "", ""); w.Code != 404 {
		t.Error(w.Code)
	}
	var top, small EventPage
	get("/api/events?level=2", &top)
	get("/api/events?level=0&kind=about", &small)
	for _, e := range top.Events {
		if e.Level != model.Important {
			t.Errorf("not important: %+v", e)
		}
	}
	if len(top.Events) == 0 || len(small.Events) != 1 {
		t.Error(len(top.Events), len(small.Events))
	}
	var none EventPage
	get(fmt.Sprintf("/api/events?after=%d", top.Last), &none)
	if top.Last == 0 || len(none.Events) != 0 || none.Last < top.Last {
		t.Error("after the last there is nothing:", top.Last, none)
	}
	if w := call(h, "GET", "/api/site?host=nobody.com", "", ""); w.Code != 404 {
		t.Error(w.Code)
	}
}

func TestChanges(t *testing.T) {
	t.Parallel()
	h := demoServer(t).Handler()
	for _, c := range []struct {
		path, body string
		code       int
		want       string
	}{
		{"add", `{"hosts":["https://New.example/x","google.com"],"group":"g"}`, 200, `"added":1`},
		{"add", `{"hosts":["-rf"]}`, 400, "isn't a host name"},
		{"add", `{"hosts":["a.com"],"group":"a,b"}`, 400, "without commas"},
		{"add", `{}`, 400, "no host"},
		{"add", `nonsense`, 400, "isn't JSON"},
		{"mine", `{"hosts":["new.example"],"mine":true}`, 200, "ok"},
		{"ungroup", `{"hosts":["new.example"],"group":"g"}`, 200, "ok"},
		{"remove", `{"hosts":["new.example","new.example"]}`, 200, `"removed":1`},
		{"check", `{"hosts":["google.com"]}`, 409, "demo"},
	} {
		w := call(h, "POST", "/api/"+c.path, c.body, "")
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Error(c.path, c.body, w.Code, w.Body)
		}
	}
	r := httptest.NewRequest("POST", "/api/remove", strings.NewReader(`{"hosts":["google.com"]}`))
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 415 {
		t.Error("a form from another site must not get through:", w.Code)
	}
}

func TestPassword(t *testing.T) {
	t.Parallel()
	s := demoServer(t)
	var err error
	if s.cfg.Password, err = HashPassword("correct horse"); err != nil {
		t.Fatal(err)
	}
	h := s.Guarded()
	for _, p := range []string{"/api/overview", "/api/sites", "/api/events", "/api/nothing", "/api//sites"} {
		if w := call(h, "GET", p, "", ""); w.Code == 200 {
			t.Error(p, "is open to everyone")
		}
	}
	if w := call(h, "GET", "/", "", ""); w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
		t.Error("the page:", w.Code)
	}
	w := call(h, "POST", "/api/login", `{"password":"correct horse"}`, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("%+v", c)
	}
	if w := call(h, "GET", "/api/overview", "", c.Value); w.Code != 200 {
		t.Error("signed in:", w.Code)
	}
	if w := call(h, "GET", "/api/overview", "", "x"+c.Value[1:]); w.Code != 401 {
		t.Error("another session:", w.Code)
	}
	call(h, "POST", "/api/logout", `{}`, c.Value)
	if w := call(h, "GET", "/api/overview", "", c.Value); w.Code != 401 {
		t.Error("signed out:", w.Code)
	}
	last := 0
	for range tries + 1 {
		last = call(h, "POST", "/api/login", `{"password":"wrong"}`, "").Code
	}
	if last != 429 {
		t.Error("guessing isn't slowed down:", last)
	}
	if w := call(h, "POST", "/api/login", `{"password":"correct horse"}`, ""); w.Code != 429 {
		t.Error("the right password must not tell a guesser anything now:", w.Code)
	}
}

func TestPasswordHash(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "pbkdf2", "pbkdf2$1$$", "x$1$YQ$YQ", "pbkdf2$0$YQ$YQ"} {
		if checkPassword(bad, "") || checkPassword(bad, "a") {
			t.Errorf("%q lets people in", bad)
		}
	}
}
