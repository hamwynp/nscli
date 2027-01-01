package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/publicsuffix"

	"github.com/hamwynp/nscli/internal/model"
)

// Ceilings of the load tests. They are meant to find a limit that would bother real visitors,
// not to bring anything down, and they only run on servers marked as one's own.
const (
	capConns  = 256
	capHeader = 128 << 10
	capBody   = 1 << 30
)

var rateSteps = []int{2, 5, 10, 20, 40, 80}

var portNames = map[int]string{
	20: "FTP data", 21: "FTP", 22: "SSH", 23: "Telnet", 25: "SMTP", 53: "DNS", 80: "HTTP", 110: "POP3", 111: "RPC",
	135: "MSRPC", 139: "NetBIOS", 143: "IMAP", 389: "LDAP", 443: "HTTPS", 445: "SMB", 465: "SMTPS", 587: "SMTP",
	636: "LDAPS", 853: "DNS over TLS", 873: "rsync", 993: "IMAPS", 995: "POP3S", 1080: "SOCKS", 1194: "OpenVPN", 1433: "MSSQL",
	1521: "Oracle", 1723: "PPTP", 1883: "MQTT", 2049: "NFS", 2222: "SSH (alt)", 2375: "Docker", 2376: "Docker TLS",
	3000: "Web app", 3128: "Proxy", 3306: "MySQL", 3389: "RDP", 5000: "Web app", 5050: "Web app", 5060: "SIP", 5151: "nscli panel",
	5432: "PostgreSQL", 5672: "AMQP", 5900: "VNC", 5901: "VNC", 6379: "Redis", 6443: "Kubernetes", 8000: "Web app",
	8080: "HTTP (alt)", 8081: "Web app", 8443: "HTTPS (alt)", 8888: "Web app", 9000: "Web app", 9090: "Prometheus",
	9200: "Elasticsearch", 9443: "HTTPS (alt)", 10250: "Kubelet", 11211: "Memcached", 25565: "Minecraft", 27017: "MongoDB", 51820: "WireGuard",
}

// MeasureLimits finds out what a server and its domain can do. load adds the tests that put some
// strain on it. say is told what is going on.
func MeasureLimits(ctx context.Context, target string, load bool, say func(string)) (model.Limits, error) {
	host, port := SplitHost(target)
	l := model.Limits{Host: target, At: time.Now().Unix(), Full: load, Ports: []model.Port{}}

	say("DNS and the domain")
	var ips []netip.Addr
	if ip := ipOnly(host); ip != nil {
		ips = []netip.Addr{*ip}
	} else {
		sys, _ := SystemLookup(ctx, host)
		if ips = real(sys); len(ips) == 0 {
			if ips, _ = SecureLookup(ctx, host); len(ips) == 0 {
				ips = sys
			}
		}
		domainInfo(ctx, host, &l)
	}
	if len(ips) == 0 {
		return l, errors.New(host + " has no address")
	}
	l.IP = ips[0].String()
	if names, err := resolver.LookupAddr(ctx, l.IP); err == nil && len(names) > 0 {
		l.RDNS = strings.TrimSuffix(names[0], ".")
	}

	say("ping and packet size")
	pingLimits(ctx, l.IP, load, &l)

	say("open ports")
	l.Ports = scanPorts(ctx, ips[0], port)

	say("web server and certificate")
	scheme, webPort := "", 0
	isOpen := func(p int) bool {
		return slices.ContainsFunc(l.Ports, func(x model.Port) bool { return x.Port == p })
	}
	switch {
	case port > 0:
		webPort = port
		if c, _, err := Connect(ctx, ips, port); err == nil {
			if tc, err := handshake(ctx, c, host); err == nil {
				tc.Close()
				scheme = "https"
			} else if code, _ := tryPlain(ctx, ips, port, host); code > 0 {
				scheme = "http"
			}
		}
	case isOpen(443):
		scheme, webPort = "https", 443
	case isOpen(80):
		scheme, webPort = "http", 80
	}
	if scheme == "https" {
		tlsLimits(ctx, ips, webPort, host, &l)
	}
	if scheme != "" {
		web := newWeb(ips, webPort, scheme, host)
		defer web.close()
		web.look(ctx, &l)
		if scheme == "https" && webPort == 443 && isOpen(80) {
			plain := newWeb(ips, 80, "http", host)
			if res, err := plain.do(ctx, http.MethodGet, nil, 0); err == nil {
				res.Body.Close()
				l.ToHTTPS = res.StatusCode/100 == 3 && strings.HasPrefix(res.Header.Get("Location"), "https://")
			}
			plain.close()
		}
		if load && l.HTTPStatus > 0 {
			say("header and upload sizes")
			web.sizes(ctx, &l)
			say("requests per second")
			web.rate(ctx, &l)
		}
	}
	if load {
		p := webPort
		if scheme == "" && len(l.Ports) > 0 {
			p = l.Ports[0].Port
		}
		if p > 0 {
			say("connections at once")
			l.MaxConns, l.ConnsCap = holdConns(ctx, ips, p)
		}
	}
	return l, ctx.Err()
}

func domainInfo(ctx context.Context, host string, l *model.Limits) {
	rs, _ := Records(ctx, host, dnsmessage.TypeA)
	for _, r := range rs {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			l.A, l.TTL = append(l.A, netip.AddrFrom4(a.A).String()), int(r.Header.TTL)
		}
	}
	rs, _ = Records(ctx, host, dnsmessage.TypeAAAA)
	for _, r := range rs {
		if a, ok := r.Body.(*dnsmessage.AAAAResource); ok {
			l.AAAA = append(l.AAAA, netip.AddrFrom16(a.AAAA).String())
		}
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return
	}
	l.Domain = domain
	rs, _ = Records(ctx, domain, dnsmessage.TypeNS)
	for _, r := range rs {
		if a, ok := r.Body.(*dnsmessage.NSResource); ok {
			l.NS = append(l.NS, strings.TrimSuffix(a.NS.String(), "."))
		}
	}
	rs, _ = Records(ctx, domain, dnsmessage.TypeMX)
	for _, r := range rs {
		if a, ok := r.Body.(*dnsmessage.MXResource); ok && a.MX.String() != "." {
			l.MX = append(l.MX, strings.TrimSuffix(a.MX.String(), "."))
		}
	}
	sort.Strings(l.A)
	sort.Strings(l.AAAA)
	sort.Strings(l.NS)
	sort.Strings(l.MX)
	l.SPF = hasTXT(ctx, domain, "v=spf1")
	l.DMARC = hasTXT(ctx, "_dmarc."+domain, "v=DMARC1")
	l.DomainUntil, l.Registrar = Whois(ctx, domain)
}

func hasTXT(ctx context.Context, name, prefix string) bool {
	rs, _ := Records(ctx, name, dnsmessage.TypeTXT)
	return slices.ContainsFunc(rs, func(r dnsmessage.Resource) bool {
		t, ok := r.Body.(*dnsmessage.TXTResource)
		return ok && strings.HasPrefix(strings.ToLower(strings.Join(t.TXT, "")), strings.ToLower(prefix))
	})
}

// ---------- whois ----------

var (
	expiryRe    = regexp.MustCompile(`(?im)^[ \t]*(?:registry expiry date|registrar registration expiration date|expiry date|expire-date|expire date|expires on|expires|expiration date|expiration time|paid-till|renewal date)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
	registrarRe = regexp.MustCompile(`(?im)^[ \t]*registrar(?: name)?[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
	referRe     = regexp.MustCompile(`(?im)^(?:whois|refer):[ \t]*(\S+)`)
	dateForms   = []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02 15:04:05", "2006-01-02", "02-Jan-2006", "2006.01.02", "2006/01/02", "02.01.2006", "02/01/2006", "January 2 2006"}
)

// Whois returns when a domain's registration ends, and who it is registered with, where the registry says so.
func Whois(ctx context.Context, domain string) (until int64, registrar string) {
	tld := domain[strings.LastIndex(domain, ".")+1:]
	m := referRe.FindStringSubmatch(whoisAsk(ctx, "whois.iana.org", tld))
	if m == nil {
		return 0, ""
	}
	return parseWhois(whoisAsk(ctx, m[1], domain))
}

func parseWhois(text string) (until int64, registrar string) {
	if m := expiryRe.FindStringSubmatch(text); m != nil {
		until = parseDate(m[1])
	}
	if m := registrarRe.FindStringSubmatch(text); m != nil {
		registrar = m[1]
	}
	return until, registrar
}

// parseDate reads any of the forms registries write dates in, or returns 0.
func parseDate(s string) int64 {
	for _, f := range dateForms {
		v := s
		if len(v) > len(f) && !strings.Contains(f, "Z07") {
			v = v[:len(f)]
		}
		if t, err := time.Parse(f, v); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func whoisAsk(ctx context.Context, server, q string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := dial(ctx, "tcp", net.JoinHostPort(server, "43"))
	if err != nil {
		return ""
	}
	defer c.Close()
	if _, err := io.WriteString(c, q+"\r\n"); err != nil {
		return ""
	}
	out, _ := io.ReadAll(io.LimitReader(c, 64<<10))
	return string(out)
}

// ---------- ping ----------

func pingLimits(ctx context.Context, ip string, load bool, l *model.Limits) {
	p := Ping(ctx, ip, 10, 0.2, 0)
	l.PingOK, l.Loss = p.OK, p.Loss
	if !p.OK {
		return
	}
	l.RTTMin, l.RTTAvg, l.RTTMax, l.Jitter = p.Min, p.Avg, p.Max, p.Jitter
	if p.Loss == 0 {
		l.MinPingMs = 200
	}
	// headers add 28 bytes (48 for IPv6) to what ping is told
	head := 28
	if strings.Contains(ip, ":") {
		head = 48
	}
	fits := func(size int) bool { return Ping(ctx, ip, 3, 0.2, size).OK }
	if lo, hi := 500, 1500-head; fits(hi) {
		l.MTU = 1500
	} else if fits(lo) {
		for hi-lo > 1 && ctx.Err() == nil {
			if mid := (lo + hi) / 2; fits(mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
		l.MTU = lo + head
	}
	if !load || p.Loss > 0 {
		return
	}
	for _, step := range []float64{0.05, 0.02, 0.01, 0.005, 0.002} {
		if p := Ping(ctx, ip, 50, step, 0); !p.OK || p.Loss > 0 {
			break
		}
		l.MinPingMs = step * 1000
	}
}

// ---------- ports ----------

func scanPorts(ctx context.Context, ip netip.Addr, extra int) []model.Port {
	var ports []int
	for p := range portNames {
		ports = append(ports, p)
	}
	if extra > 0 && portNames[extra] == "" {
		ports = append(ports, extra)
	}
	out := []model.Port{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 20)
	for _, p := range ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c, err := (&net.Dialer{Timeout: 2500 * time.Millisecond}).DialContext(ctx, "tcp", netip.AddrPortFrom(ip, uint16(p)).String())
			if err != nil {
				return
			}
			defer c.Close()
			name := portNames[p]
			if name == "" {
				name = "port " + strconv.Itoa(p)
			}
			mu.Lock()
			defer mu.Unlock()
			out = append(out, model.Port{Port: p, Name: name, Banner: greeting(c)})
		}()
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// greeting is what a server says on its own within a moment (SSH and mail servers do).
func greeting(c net.Conn) string {
	_ = c.SetReadDeadline(time.Now().Add(600 * time.Millisecond))
	buf := make([]byte, 120)
	n, _ := c.Read(buf)
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	line = strings.Map(func(r rune) rune {
		if r >= 32 && r < 127 {
			return r
		}
		return -1
	}, line)
	return line[:min(len(line), 60)]
}

// ---------- TLS ----------

func tlsLimits(ctx context.Context, ips []netip.Addr, port int, host string, l *model.Limits) {
	for _, v := range []struct {
		id   uint16
		name string
	}{{tls.VersionTLS10, "1.0"}, {tls.VersionTLS11, "1.1"}, {tls.VersionTLS12, "1.2"}, {tls.VersionTLS13, "1.3"}} {
		c, _, err := Connect(ctx, ips, port)
		if err != nil {
			return
		}
		_ = c.SetDeadline(time.Now().Add(tlsTimeout))
		tc := tls.Client(c, &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: v.id, MaxVersion: v.id}) // #nosec: old versions are what is being looked for
		if tc.HandshakeContext(ctx) == nil {
			l.TLSVersions = append(l.TLSVersions, v.name)
			st := tc.ConnectionState()
			cert := st.PeerCertificates[0]
			l.CertExpires, l.CertNames = cert.NotAfter.Unix(), cert.DNSNames
			l.CertIssuer = issuer(cert)
			l.CertProblem = certProblem(st, host)
		}
		c.Close()
	}
}

// ---------- web ----------

type web struct {
	url    string
	client *http.Client
}

func newWeb(ips []netip.Addr, port int, scheme, host string) *web {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, _, err := Connect(ctx, ips, port)
			return c, err
		},
		TLSClientConfig:     &tls.Config{ServerName: host, InsecureSkipVerify: true}, // #nosec: the certificate is judged in tlsLimits
		ForceAttemptHTTP2:   true,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 64,
		TLSHandshakeTimeout: tlsTimeout,
		// enough for a server that answers 413 straight away
		ExpectContinueTimeout: 2 * time.Second,
	}
	u := scheme + "://" + bracket(host)
	if !(scheme == "https" && port == 443 || scheme == "http" && port == 80) {
		u += ":" + strconv.Itoa(port)
	}
	return &web{u + "/", &http.Client{Transport: tr, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (w *web) close() { w.client.CloseIdleConnections() }

func (w *web) do(ctx context.Context, method string, head map[string]string, body int64) (*http.Response, error) {
	var r io.Reader
	if body > 0 {
		r = refusing{}
	}
	req, err := http.NewRequestWithContext(ctx, method, w.url, r)
	if err != nil {
		return nil, err
	}
	if body > 0 {
		req.ContentLength = body
		req.Header.Set("Expect", "100-continue")
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range head {
		req.Header.Set(k, v)
	}
	return w.client.Do(req)
}

var errGoOn = errors.New("the server would take it")

// refusing is a body that is never sent: being asked for it is the answer.
type refusing struct{}

func (refusing) Read([]byte) (int, error) { return 0, errGoOn }

func (w *web) look(ctx context.Context, l *model.Limits) {
	res, err := w.do(ctx, http.MethodGet, nil, 0) // the first request pays for the connection
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	t := time.Now()
	res, err = w.do(ctx, http.MethodGet, map[string]string{"Accept-Encoding": "zstd, br, gzip"}, 0)
	if err != nil {
		return
	}
	defer res.Body.Close()
	l.TTFB, l.HTTPStatus, l.Server = ms(t), res.StatusCode, res.Header.Get("Server")
	l.HTTP2 = res.ProtoMajor == 2
	l.HTTP3 = strings.Contains(res.Header.Get("Alt-Svc"), "h3")
	l.Gzip = res.Header.Get("Content-Encoding")
	l.HSTS = res.Header.Get("Strict-Transport-Security") != ""
}

func (w *web) sizes(ctx context.Context, l *model.Limits) {
	l.HeaderCap = true
	for size := 4 << 10; size <= capHeader; size *= 2 {
		res, err := w.do(ctx, http.MethodGet, map[string]string{"X-Nscli-Size": strings.Repeat("a", size)}, 0)
		if err == nil {
			res.Body.Close()
		}
		if err != nil || res.StatusCode != l.HTTPStatus {
			l.HeaderCap = false
			break
		}
		l.MaxHeader = size
	}
	// Only the size is announced, nothing is uploaded: a server with a limit says 413 to the announcement.
	l.BodyCap = true
	for _, size := range []int64{1 << 20, 2 << 20, 5 << 20, 10 << 20, 20 << 20, 50 << 20, 100 << 20, 200 << 20, 500 << 20, capBody} {
		res, err := w.do(ctx, http.MethodPost, nil, size)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusRequestEntityTooLarge {
				l.BodyCap = false
				break
			}
			if l.MaxBody == 0 && res.StatusCode >= 400 {
				l.BodyCap = false // it refuses uploads here whatever their size, so there is nothing to learn
				return
			}
		} else if !errors.Is(err, errGoOn) {
			l.BodyCap = false
			break
		}
		l.MaxBody = size
	}
}

// rate raises the pace for three seconds at a time until answers go missing or get slow.
func (w *web) rate(ctx context.Context, l *model.Limits) {
	l.RateCap = true
	for _, rps := range rateSteps {
		n := rps * 3
		took := make([]float64, n)
		codes := make([]int, n)
		var wg sync.WaitGroup
		tick := time.NewTicker(time.Second / time.Duration(rps))
		for i := range n {
			select {
			case <-tick.C:
			case <-ctx.Done():
				tick.Stop()
				wg.Wait()
				l.RateCap = false
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				t := time.Now()
				res, err := w.do(ctx, http.MethodGet, nil, 0)
				if err == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 256<<10))
					res.Body.Close()
					codes[i] = res.StatusCode
				}
				took[i] = ms(t)
			}()
		}
		tick.Stop()
		wg.Wait()
		bad, why := 0, ""
		for _, c := range codes {
			if c == 0 || c == 429 || c == 503 || c >= 500 && l.HTTPStatus < 500 || c == 403 && l.HTTPStatus != 403 {
				bad++
				why = "answers go missing"
				if c > 0 {
					why = "answers turn into " + strconv.Itoa(c)
				}
			}
		}
		slow := median(took)
		if bad*20 > n || slow > l.TTFB*5+300 {
			if bad*20 <= n {
				why = "answers take " + strconv.Itoa(int(slow)) + " ms"
			}
			l.RateCap, l.RateNote = false, "at "+strconv.Itoa(rps)+"/s "+why
			return
		}
		l.MaxRate = rps
	}
}

// holdConns opens connections in small groups, keeps them, and counts how many stay.
func holdConns(ctx context.Context, ips []netip.Addr, port int) (n int, capped bool) {
	const group = 16
	var held []net.Conn
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	for len(held) < capConns {
		ch := make(chan net.Conn, group)
		for range group {
			go func() {
				c, _, err := Connect(ctx, ips[:1], port)
				if err != nil {
					c = nil
				} else {
					_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
					if _, err := c.Read(make([]byte, 64)); err != nil && !silentTimeout(err) {
						c.Close() // taken and dropped again
						c = nil
					}
				}
				ch <- c
			}()
		}
		got := 0
		for range group {
			if c := <-ch; c != nil {
				held = append(held, c)
				got++
			}
		}
		if got < group*3/4 || ctx.Err() != nil {
			return len(held), false
		}
	}
	return len(held), true
}

func silentTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func tryPlain(ctx context.Context, ips []netip.Addr, port int, host string) (int, error) {
	c, _, err := Connect(ctx, ips, port)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	a, err := get(c, host)
	return a.code, err
}
