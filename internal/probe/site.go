package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hamwynp/nscli/internal/model"
)

// A normal browser's name: many sites turn anything else away, which would look like a refusal.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

const (
	connectTimeout = 5 * time.Second
	tlsTimeout     = 7 * time.Second
	httpTimeout    = 12 * time.Second
)

// Connect opens a TCP connection to the first address that answers (three are tried) and says how long it took.
func Connect(ctx context.Context, ips []netip.Addr, port int) (net.Conn, float64, error) {
	err := errors.New("no address")
	for i, ip := range ips {
		if i == 3 {
			break
		}
		var c net.Conn
		t := time.Now()
		c, err = (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", netip.AddrPortFrom(ip, uint16(port)).String())
		if err == nil {
			return c, ms(t), nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, 0, err
}

func ms(since time.Time) float64 { return float64(time.Since(since).Microseconds()) / 1000 }

// Quick is the cheap check made every few minutes: is the name's answer honest, and does the server pick up?
type Quick struct {
	OK    bool
	RTT   float64
	False bool // the DNS answer was false
	IPs   []netip.Addr
}

// QuickSite uses known (the real addresses from last time) when DNS doesn't answer or lies.
func QuickSite(ctx context.Context, target string, known []netip.Addr) Quick {
	host, port := SplitHost(target)
	var q Quick
	ips, err := SystemLookup(ctx, host)
	if err == nil {
		q.IPs = real(ips)
		// a private address is only false if the name is known to have a public one
		q.False = len(q.IPs) == 0 && (len(real(known)) > 0 || blockPages.Contains(ips[0]))
		if len(q.IPs) == 0 && !q.False {
			q.IPs = ips
		}
	}
	use := q.IPs
	if len(use) == 0 {
		use = known
	}
	ports := []int{443, 80}
	if port > 0 {
		ports = []int{port}
	}
	for _, p := range ports {
		c, rtt, err := Connect(ctx, use, p)
		if err == nil {
			c.Close()
			q.OK, q.RTT = !q.False, rtt
			return q
		}
	}
	return q
}

// CheckSite opens a site the way a browser would and notes where it stops. known are addresses from
// an earlier check, for when no DNS server can be reached at all.
func CheckSite(ctx context.Context, target string, known []netip.Addr) model.Report {
	host, port := SplitHost(target)
	r := model.Report{Host: target, At: time.Now().Unix(), Status: model.Unreachable}
	step := func(name string, ok bool, took float64, detail string) {
		r.Steps = append(r.Steps, model.Step{Name: name, OK: ok, Ms: took, Detail: detail})
	}
	done := func(status, detail string) model.Report {
		r.Status, r.Detail = status, detail
		if len(r.Layers) > 0 {
			r.Status = model.Filtered
		}
		return r
	}

	// 1. the name
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		t := time.Now()
		sys, sysErr := SystemLookup(ctx, host)
		sysMs := ms(t)
		t = time.Now()
		secure, secErr := SecureLookup(ctx, host)
		secMs := ms(t)
		good := real(sys)
		falseIP := len(sys) > 0 && len(good) == 0 && (len(real(secure)) > 0 || len(real(known)) > 0 || blockPages.Contains(sys[0]))
		switch {
		case falseIP:
			r.Layers = append(r.Layers, "dns")
			step("DNS", false, sysMs, "false answer "+sys[0].String())
		case sysErr == nil:
			step("DNS", true, sysMs, strings.Join(addrStrings(sys), ", "))
		case NotFound(sysErr) && len(secure) > 0:
			// some filters deny that the name exists; ask once more, a single wrong answer proves nothing
			if _, again := SystemLookup(ctx, host); NotFound(again) {
				r.Layers = append(r.Layers, "dns")
				step("DNS", false, sysMs, "claims the name doesn't exist")
			}
		case NotFound(sysErr):
			step("DNS", false, sysMs, "no such name")
		default:
			step("DNS", false, sysMs, "no answer")
		}
		switch {
		case secErr == nil:
			step("DNS over HTTPS", true, secMs, strings.Join(addrStrings(secure), ", "))
		case errors.Is(secErr, errNoName):
			step("DNS over HTTPS", false, secMs, "no such name")
		default:
			step("DNS over HTTPS", false, secMs, "no answer")
		}
		switch {
		case len(good) > 0:
			ips = good
		case len(real(secure)) > 0:
			ips = real(secure)
		case !falseIP && len(sys) > 0:
			ips = sys // a name on the local network
		default:
			ips = known
		}
		if len(ips) == 0 {
			if falseIP {
				return done(model.Filtered, "DNS gives a false address")
			}
			if NotFound(sysErr) || errors.Is(secErr, errNoName) {
				// gov.cn and the like only exist with www in front
				if www := "www." + host; port == 0 && !strings.HasPrefix(host, "www.") {
					if found, err := SystemLookup(ctx, www); err == nil && len(found) > 0 {
						w := CheckSite(ctx, www, known)
						w.Host, w.Detail = target, w.Detail+", as "+www
						return w
					}
				}
				return done(model.Unreachable, "the name has no address")
			}
			return done(model.Unreachable, "DNS doesn't answer")
		}
	}
	r.IPs = addrStrings(ips)

	// 2. the connection
	web := port == 0 || port == 443 || port == 80
	first := port
	if first == 0 {
		first = 443
	}
	c, rtt, err := Connect(ctx, ips, first)
	step(fmt.Sprintf("Connect to port %d", first), err == nil, rtt, reason(err))
	r.RTT = rtt
	if err == nil && !web {
		c.Close()
		return done(model.Open, fmt.Sprintf("port %d answers", port))
	}

	// 3. the encrypted connection, where the site's name is visible to the network
	if err == nil && first == 443 {
		t := time.Now()
		tc, tlsErr := handshake(ctx, c, host)
		if tlsErr != nil && silent(tlsErr) {
			// once more: one lost connection on a bad line isn't filtering
			if c2, _, err := Connect(ctx, ips, 443); err == nil {
				t = time.Now()
				tc, tlsErr = handshake(ctx, c2, host)
			}
		}
		step("Secure connection", tlsErr == nil, ms(t), reason(tlsErr))
		if tlsErr != nil {
			if silent(tlsErr) && ipOnly(host) == nil {
				if othersWork(ctx, ips) {
					r.Layers = append(r.Layers, "sni")
					step("Same server, other name", true, 0, "answers, so the name is what gets cut")
				} else {
					step("Same server, other name", false, 0, "silent too")
				}
			}
			return done(model.Unreachable, blame(r.Layers, "the secure connection fails: "+reason(tlsErr)))
		}
		defer tc.Close()
		trust := certProblem(tc.ConnectionState(), host)
		signed(&r, tc.ConnectionState())
		a, err := get(tc, host)
		r.Server, r.To = a.server, a.to
		step("Page", err == nil, a.took, pageDetail(a, err))
		if r.Trust = trust; trust != "" {
			step("Certificate", false, 0, trust)
		}
		if err != nil {
			return done(model.Unreachable, blame(r.Layers, "the page doesn't come: "+reason(err)))
		}
		return verdict(&r, done, a, trust)
	}

	// 4. no HTTPS: an older site, or one that is blocked by address
	if port == 0 {
		c, rtt, err = Connect(ctx, ips, 80)
		step("Connect to port 80", err == nil, rtt, reason(err))
		if err == nil {
			r.RTT = rtt
		}
	}
	if err == nil {
		defer c.Close()
		a, err := get(c, host)
		r.Server, r.To = a.server, a.to
		step("Page", err == nil && a.note != "block page", a.took, pageDetail(a, err))
		if a.note == "block page" {
			r.Layers = append(r.Layers, "page")
		}
		if err != nil {
			return done(model.Unreachable, blame(r.Layers, "the page doesn't come: "+reason(err)))
		}
		return verdict(&r, done, a, "")
	}
	if port == 0 {
		// not a website; a plain server still counts as up if it answers pings
		if p := Ping(ctx, ips[0].String(), 3, 0.3, 0); p.OK {
			r.RTT = p.Avg
			step("Ping", true, p.Avg, "")
			return done(model.Open, blame(r.Layers, "answers pings, but has no website"))
		}
		step("Ping", false, 0, "no answer")
	}
	return done(model.Unreachable, blame(r.Layers, "the server doesn't answer: "+reason(err)))
}

// signed notes who vouches for the site.
func signed(r *model.Report, st tls.ConnectionState) {
	if len(st.PeerCertificates) > 0 {
		c := st.PeerCertificates[0]
		r.Issuer, r.CertUntil = issuer(c), c.NotAfter.Unix()
	}
}

func issuer(c *x509.Certificate) string {
	if len(c.Issuer.Organization) > 0 {
		return c.Issuer.Organization[0]
	}
	return c.Issuer.CommonName
}

func verdict(r *model.Report, done func(string, string) model.Report, a reply, trust string) model.Report {
	code, suffix := a.code, ""
	if trust != "" {
		suffix = "; " + trust
	}
	switch {
	case len(r.Layers) > 0:
		return done(model.Filtered, blame(r.Layers, ""))
	case a.note == "browser check":
		return done(model.Open, "asks for a browser check first"+suffix)
	case code == 451 || code == 403:
		return done(model.Refused, fmt.Sprintf("the site turns this address away (%d)%s", code, suffix))
	case code >= 500:
		return done(model.Unreachable, fmt.Sprintf("the site has a fault (%d)%s", code, suffix))
	}
	return done(model.Open, fmt.Sprintf("loads (%d)%s", code, suffix))
}

func blame(layers []string, otherwise string) string {
	var why []string
	for _, l := range layers {
		switch l {
		case "dns":
			why = append(why, "DNS gives a false answer")
		case "sni":
			why = append(why, "connections that name it are cut")
		case "page":
			why = append(why, "a block page is put in its place")
		}
	}
	if len(why) == 0 {
		return otherwise
	}
	return strings.Join(why, ", and ")
}

func ipOnly(host string) *netip.Addr {
	if ip, err := netip.ParseAddr(host); err == nil {
		return &ip
	}
	return nil
}

func handshake(ctx context.Context, c net.Conn, name string) (*tls.Conn, error) {
	conf := &tls.Config{ServerName: name, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}} // #nosec: certProblem checks it, and a bad certificate is a finding
	tc := tls.Client(c, conf)
	ctx, cancel := context.WithTimeout(ctx, tlsTimeout)
	defer cancel()
	if err := tc.HandshakeContext(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return tc, nil
}

// othersWork says whether the same server reacts when a harmless name is asked for.
func othersWork(ctx context.Context, ips []netip.Addr) bool {
	c, _, err := Connect(ctx, ips, 443)
	if err != nil {
		return false
	}
	tc, err := handshake(ctx, c, "www.example.org")
	if err == nil {
		tc.Close()
		return true
	}
	return !silent(err) // a TLS error is an answer too
}

// silent says a connection was dropped or reset, as opposed to the server answering with an error.
func silent(err error) bool {
	var ne net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

// certProblem returns "" for a certificate browsers accept.
func certProblem(st tls.ConnectionState, host string) string {
	if len(st.PeerCertificates) == 0 {
		return "no certificate"
	}
	pool := x509.NewCertPool()
	for _, c := range st.PeerCertificates[1:] {
		pool.AddCert(c)
	}
	_, err := st.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: host, Intermediates: pool})
	var inv x509.CertificateInvalidError
	var name x509.HostnameError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &inv) && inv.Reason == x509.Expired:
		return "its certificate has expired"
	case errors.As(err, &name):
		return "its certificate is for another name"
	}
	return "its certificate isn't from a known issuer"
}

// reply is what a web server answers to the request for its front page.
type reply struct {
	code   int
	note   string // "browser check" or "block page"
	took   float64
	server string
	to     string // the host it sends visitors to, if that is another one
}

// get asks for the front page on an open connection. It reads the head and at most 16 KB.
func get(c net.Conn, host string) (a reply, err error) {
	t := time.Now()
	_ = c.SetDeadline(t.Add(httpTimeout))
	req, err := http.NewRequest(http.MethodGet, "http://"+bracket(host)+"/", nil)
	if err != nil {
		return a, err
	}
	browser(req)
	req.Close = true
	if err := req.Write(c); err != nil {
		a.took = ms(t)
		return a, err
	}
	res, err := http.ReadResponse(bufio.NewReader(c), req)
	a.took = ms(t)
	if err != nil {
		return a, err
	}
	defer res.Body.Close()
	a.code, a.server = res.StatusCode, res.Header.Get("Server")
	if u, err := res.Location(); err == nil && u.Hostname() != host {
		a.to = u.Hostname()
	}
	if res.Header.Get("Cf-Mitigated") == "challenge" {
		a.note = "browser check"
		return a, nil
	}
	if res.StatusCode == 200 || res.StatusCode == 403 {
		head, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
		if isBlockPage(head) {
			a.note = "block page"
		}
	}
	return a, nil
}

func browser(req *http.Request) {
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")
}

func isBlockPage(head []byte) bool {
	return bytes.Contains(head, []byte("://10.10.34.3")) || bytes.Contains(head, []byte("peyvandha.ir"))
}

func bracket(host string) string {
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func pageDetail(a reply, err error) string {
	if err != nil {
		return reason(err)
	}
	s := strconv.Itoa(a.code) + " " + http.StatusText(a.code)
	if a.note != "" {
		s += ", " + a.note
	}
	return s
}

// reason says in a few words what went wrong.
func reason(err error) string {
	var ne net.Error
	var alert tls.AlertError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.EPIPE):
		return "cut off"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "no route"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "no answer in time"
	case errors.As(err, &alert), strings.Contains(err.Error(), "tls:"):
		return "the server refuses the handshake"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && !errors.Is(err, errFalse) {
		s = s[i+2:]
	}
	return s
}
