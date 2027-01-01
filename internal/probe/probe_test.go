package probe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/hamwynp/nscli/internal/model"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"https://Example.com/page?x=1": "example.com", "example.com.": "example.com", " example.com:2222 ": "example.com:2222",
		"user@example.com": "example.com", "1.2.3.4": "1.2.3.4", "[2001:db8::1]:80": "[2001:db8::1]:80", "2001:db8::1": "2001:db8::1",
		"": "", "-oProxyCommand=x": "", "a b": "", "a;rm": "", "$(id)": "", "http://": "",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePing(t *testing.T) {
	linux := parsePing("3 packets transmitted, 2 received, 33.3333% packet loss, time 602ms\nrtt min/avg/max/mdev = 17.070/17.754/19.060/0.923 ms")
	if !linux.OK || linux.Avg != 17.754 || linux.Jitter != 0.923 || linux.Loss < 33 || linux.Loss > 34 {
		t.Errorf("linux: %+v", linux)
	}
	mac := parsePing("3 packets transmitted, 3 packets received, 0.0% packet loss\nround-trip min/avg/max/stddev = 1.1/2.2/3.3/0.4 ms")
	if !mac.OK || mac.Avg != 2.2 || mac.Loss != 0 {
		t.Errorf("mac: %+v", mac)
	}
	win := parsePing("Packets: Sent = 3, Received = 3, Lost = 0 (0% loss),\r\n Minimum = 11ms, Maximum = 13ms, Average = 12ms")
	if !win.OK || win.Min != 11 || win.Avg != 12 || win.Max != 13 {
		t.Errorf("windows: %+v", win)
	}
	if p := parsePing("3 packets transmitted, 0 received, 100% packet loss"); p.OK || p.Loss != 100 {
		t.Errorf("no answer: %+v", p)
	}
	if p := parsePing(""); p.OK || p.Loss != 100 {
		t.Errorf("nothing: %+v", p)
	}
}

func TestParseWhois(t *testing.T) {
	for text, want := range map[string]string{
		"Domain Name: X\r\n   Registry Expiry Date: 2028-09-14T04:00:00Z\r\n": "2028-09-14",
		"domain:\texample.ir\nexpire-date:\t2027-08-01\n":                     "2027-08-01",
		"paid-till:     2027-03-04T21:00:00Z":                                 "2027-03-04",
		"   Expiry date:  14-Feb-2028":                                        "2028-02-14",
		"nothing here":                                                        "",
	} {
		until, _ := parseWhois(text)
		got := ""
		if until > 0 {
			got = time.Unix(until, 0).UTC().Format("2006-01-02")
		}
		if got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
	if _, r := parseWhois("Registrar: MarkMonitor Inc.\nRegistrar URL: x"); r != "MarkMonitor Inc." {
		t.Error("registrar:", r)
	}
}

func TestState(t *testing.T) {
	for _, c := range []struct {
		dom, intl int
		want      string
	}{{6, 6, model.Online}, {6, 4, model.Online}, {6, 3, model.Limited}, {6, 1, model.Limited}, {6, 0, model.National}, {3, 6, model.Limited}, {0, 6, model.Limited}, {0, 0, model.Offline}} {
		if got := State(model.Pulse{DomOK: c.dom, DomN: 6, IntlOK: c.intl, IntlN: 6}); got != c.want {
			t.Errorf("%d inside, %d abroad: %s, want %s", c.dom, c.intl, got, c.want)
		}
	}
	// a country without references of its own
	if got := State(model.Pulse{IntlOK: 6, IntlN: 6}); got != model.Online {
		t.Error("without domestic references:", got)
	}
}

func TestFalseAnswer(t *testing.T) {
	for ip, want := range map[string]bool{"10.10.34.36": true, "127.0.0.1": true, "0.0.0.0": true, "192.168.1.1": true, "1.1.1.1": false, "142.250.1.1": false} {
		if FalseAnswer(netip.MustParseAddr(ip)) != want {
			t.Error(ip)
		}
	}
}

func hostport(s *httptest.Server) string { return s.Listener.Addr().String() }

func TestCheckPort(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	if r := CheckSite(t.Context(), hostport(s), nil); r.Status != model.Open {
		t.Errorf("%+v", r)
	}
	addr := hostport(s)
	s.Close()
	if r := CheckSite(t.Context(), addr, nil); r.Status != model.Unreachable || !strings.Contains(r.Detail, "refused") {
		t.Errorf("closed port: %+v", r)
	}
}

// A connection that dies on one name but not on others is what filtering by name looks like.
func TestHandshakeCutByName(t *testing.T) {
	cert := httptest.NewUnstartedServer(nil)
	cert.StartTLS()
	pair := cert.TLS.Certificates[0]
	cert.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = tls.Server(c, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
					if h.ServerName == "blocked.example" {
						_ = c.(*net.TCPConn).SetLinger(0)
						c.Close()
						return nil, io.EOF
					}
					return &tls.Config{Certificates: []tls.Certificate{pair}}, nil
				}}).Handshake()
			}()
		}
	}()
	try := func(name string) error {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		tc, err := handshake(t.Context(), c, name)
		if err == nil {
			tc.Close()
		}
		return err
	}
	if err := try("blocked.example"); err == nil || !silent(err) {
		t.Error("the cut wasn't noticed:", err)
	}
	if err := try("www.example.org"); err != nil {
		t.Error("the other name should get through:", err)
	}
}

func webFor(s *httptest.Server) *web {
	host, port := SplitHost(hostport(s))
	return newWeb([]netip.Addr{netip.MustParseAddr(host)}, port, "http", host)
}

func TestWebSizes(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > 10<<20 {
			w.WriteHeader(413)
			return
		}
		if len(r.Header.Get("X-Nscli-Size")) > 16<<10 {
			w.WriteHeader(431)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	s.Start()
	defer s.Close()
	w := webFor(s)
	defer w.close()
	var l model.Limits
	w.look(t.Context(), &l)
	w.sizes(t.Context(), &l)
	if l.HTTPStatus != 200 || l.MaxHeader != 16<<10 || l.HeaderCap || l.MaxBody != 10<<20 || l.BodyCap {
		t.Errorf("%+v", l)
	}
}

func TestHoldConns(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	slots := make(chan struct{}, 40) // takes 40, drops the rest
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
			default:
				c.Close()
			}
		}
	}()
	_, port := SplitHost(ln.Addr().String())
	n, capped := holdConns(context.Background(), []netip.Addr{netip.MustParseAddr("127.0.0.1")}, port)
	if n != 40 || capped {
		t.Errorf("found %d (capped %v), want 40", n, capped)
	}
}

func TestRateFindsTheLimit(t *testing.T) {
	t.Parallel()
	saved := rateSteps
	rateSteps = []int{5, 20, 60}
	defer func() { rateSteps = saved }()
	tokens := make(chan struct{}, 30)
	for range 30 {
		tokens <- struct{}{}
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() { // 30 a second
		tick := time.NewTicker(time.Second / 30)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				select {
				case tokens <- struct{}{}:
				default:
				}
			case <-stop:
				return
			}
		}
	}()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-tokens:
		default:
			w.WriteHeader(429)
		}
	}))
	defer s.Close()
	w := webFor(s)
	defer w.close()
	var l model.Limits
	w.look(t.Context(), &l)
	w.rate(t.Context(), &l)
	if l.MaxRate != 20 || l.RateCap || !strings.Contains(l.RateNote, "429") {
		t.Errorf("%+v", l)
	}
}
