package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type answer struct{ seen *http.Request }

func (a *answer) RoundTrip(r *http.Request) (*http.Response, error) {
	a.seen = r
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("inside")), Request: r}, nil
}

func TestDoor(t *testing.T) {
	a := &answer{}
	h := door("127.0.0.1:4000", "secret", a)
	try := func(host, path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+host+path, nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "nscli-4000", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, c := range [][3]string{{"127.0.0.1:4000", "/", ""}, {"127.0.0.1:4000", "/?key=wrong", ""}, {"127.0.0.1:4000", "/", "wrong"}, {"evil.example:4000", "/", "secret"}} {
		if w := try(c[0], c[1], c[2]); w.Code != 403 {
			t.Error(c, w.Code)
		}
	}
	w := try("127.0.0.1:4000", "/?key=secret&theme=light", "")
	if w.Code != 303 || w.Header().Get("Location") != "/?theme=light" || len(w.Result().Cookies()) != 1 {
		t.Error(w.Code, w.Header())
	}
	if w := try("127.0.0.1:4000", "/api/sites", "secret"); w.Code != 200 || w.Body.String() != "inside" || a.seen.Header.Get("Cookie") != "" {
		t.Error(w.Code, a.seen.Header)
	}
}
