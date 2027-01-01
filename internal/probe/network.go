package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/hamwynp/nscli/internal/model"
)

// InternationalRefs are servers far apart and run by different people: when none of them answers,
// the way out of the country is closed.
var InternationalRefs = []string{"1.1.1.1:443", "8.8.8.8:443", "9.9.9.9:443", "github.com:443", "www.wikipedia.org:443", "www.debian.org:443"}

// Country is what differs from one country to the next.
type Country struct {
	Refs     []string // reference points inside
	Groups   []string // the group names people use for it
	SpeedURL string

	Gates     []int // the networks all traffic abroad has to go through
	Providers []Provider
	Resolvers []Resolver
}

var Countries = map[string]Country{
	"IR": {
		Refs:     []string{"www.digikala.com:443", "www.aparat.com:443", "snapp.ir:443", "divar.ir:443", "www.irna.ir:443", "torob.com:443"},
		Groups:   []string{"iran", "ir"},
		SpeedURL: "http://mirror.iranserver.com/ubuntu/ls-lR.gz",
		Gates:    []int{49666, 48159, 12880, 58224},
		Providers: []Provider{
			{49666, "TIC", "the state's gateway to abroad"},
			{48159, "TIC, second network", "the state's gateway to abroad"},
			{12880, "ITC", "the state's data network"},
			{58224, "TCI (Mokhaberat)", "home lines"},
			{197207, "MCI (Hamrah-e Aval)", "mobile"},
			{44244, "Irancell", "mobile"},
			{57218, "Rightel", "mobile"},
			{31549, "Shatel", "home lines"},
			{43754, "AsiaTech", "home lines, data centre"},
			{39501, "Neda Gostar Saba", "home lines"},
			{50810, "Mobinnet", "wireless"},
			{49100, "Pishgaman", "home lines"},
			{16322, "ParsOnline", "home lines"},
			{42337, "Respina", "companies, data centre"},
			{25184, "Afranet", "companies, data centre"},
			{24631, "Fanap Telecom", "companies, data centre"},
			{206065, "Pasargad Arian (Fanap)", "mobile, companies"},
			{41881, "Fanava", "companies"},
			{25124, "Datak", "home lines"},
			{39074, "Sepanta", "companies"},
			{51074, "Mabna", "companies"},
			{6736, "IPM", "universities"},
			{34918, "Pishgaman data centre", "data centre"},
			{202468, "ArvanCloud", "cloud, CDN"},
		},
		Resolvers: []Resolver{
			{"217.218.127.127", "TCI", true},
			{"217.218.155.155", "TCI, second", true},
			{"178.22.122.100", "Shecan", true},
			{"78.157.42.100", "Electro", true},
			{"185.55.226.26", "Begzar", true},
			{"5.200.200.200", "5.200.200.200", true},
			{"2.189.44.44", "2.189.44.44", true},
			{"194.225.62.80", "IPM", true},
		},
	},
}

// AddrBook remembers the reference points' addresses, for when DNS is what's broken.
type AddrBook struct {
	mu sync.Mutex
	m  map[string][]netip.Addr
}

func (b *AddrBook) Lookup(ctx context.Context, host string) []netip.Addr {
	ips, err := SystemLookup(ctx, host)
	ips = real(ips)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string][]netip.Addr{}
	}
	if err == nil && len(ips) > 0 {
		b.m[host] = ips
	}
	return b.m[host]
}

// Dump and Restore carry the addresses over a restart.
func (b *AddrBook) Dump() map[string][]netip.Addr {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string][]netip.Addr, len(b.m))
	for k, v := range b.m {
		out[k] = v
	}
	return out
}

func (b *AddrBook) Restore(m map[string][]netip.Addr) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m = m
}

// Pulse looks at all reference points at once. turn picks the international one that also has to
// prove who it is: during a shutdown something in between may pick up in its place.
func Pulse(ctx context.Context, book *AddrBook, dom, intl []string, turn int) model.Pulse {
	type res struct {
		dom bool
		rtt float64
		ok  bool
	}
	all := make([]res, len(dom)+len(intl))
	var wg sync.WaitGroup
	for i := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ref, isDom := "", i < len(dom)
			if isDom {
				ref = dom[i]
			} else {
				ref = intl[i-len(dom)]
			}
			all[i].dom = isDom
			host, port := SplitHost(ref)
			ips := book.Lookup(ctx, host)
			c, rtt, err := Connect(ctx, ips, port)
			if err != nil {
				return
			}
			defer c.Close()
			if !isDom && len(intl) > 0 && i-len(dom) == turn%len(intl) {
				tc := tls.Client(c, &tls.Config{ServerName: host})
				tctx, cancel := context.WithTimeout(ctx, tlsTimeout)
				defer cancel()
				if tc.HandshakeContext(tctx) != nil {
					return
				}
			}
			all[i].ok, all[i].rtt = true, rtt
		}()
	}
	gw := make(chan bool, 1)
	go func() { gw <- gatewayUp(ctx) }()
	wg.Wait()
	p := model.Pulse{At: time.Now().Unix(), DomN: len(dom), IntlN: len(intl), Gateway: <-gw}
	var dr, ir []float64
	for _, r := range all {
		switch {
		case r.ok && r.dom:
			p.DomOK++
			dr = append(dr, r.rtt)
		case r.ok:
			p.IntlOK++
			ir = append(ir, r.rtt)
		}
	}
	p.DomRTT, p.IntlRTT = median(dr), median(ir)
	p.State = State(p)
	return p
}

// State names what a pulse means.
func State(p model.Pulse) string {
	switch {
	case p.DomOK == 0 && p.IntlOK == 0:
		return model.Offline
	case p.IntlOK == 0 && p.DomOK > 0 && p.IntlN > 0:
		return model.National
	case p.IntlOK*2 <= p.IntlN && p.IntlN > 0, p.DomOK*2 <= p.DomN && p.DomN > 0:
		return model.Limited
	}
	return model.Online
}

func median(l []float64) float64 {
	if len(l) == 0 {
		return 0
	}
	sort.Float64s(l)
	return l[len(l)/2]
}

// gatewayUp tells a dead router from a dead provider. Without a known gateway it says true.
func gatewayUp(ctx context.Context) bool {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return true
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) > 2 && p[1] == "00000000" && p[2] != "00000000" {
			var n uint32
			if _, err := fmt.Sscanf(p[2], "%x", &n); err != nil {
				return true
			}
			var b [4]byte
			binary.NativeEndian.PutUint32(b[:], n)
			return Ping(ctx, netip.AddrFrom4(b).String(), 2, 0.2, 0).OK
		}
	}
	return false // no way out at all
}

// Where asks Cloudflare which country and address this connection appears to be in.
func Where(ctx context.Context) (country, address string, err error) {
	body, err := fetch(ctx, "https://1.1.1.1/cdn-cgi/trace", 4096)
	if err != nil {
		return "", "", err
	}
	for _, l := range strings.Split(string(body), "\n") {
		if v, ok := strings.CutPrefix(l, "loc="); ok {
			country = v
		}
		if v, ok := strings.CutPrefix(l, "ip="); ok {
			address = v
		}
	}
	if country == "" {
		err = errors.New("no country in the answer")
	}
	return country, address, err
}

// Operator finds who runs an IPv4 address (Team Cymru's DNS service).
func Operator(ctx context.Context, address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return ""
	}
	b := ip.As4()
	txt := firstTXT(ctx, fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com", b[3], b[2], b[1], b[0]))
	asn := strings.Fields(strings.Split(txt+"|", "|")[0])
	if len(asn) == 0 {
		return ""
	}
	parts := strings.Split(firstTXT(ctx, "AS"+asn[0]+".asn.cymru.com"), "|")
	name := strings.TrimSpace(parts[len(parts)-1])
	if i := strings.LastIndex(name, ","); i > 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name + " (AS" + asn[0] + ")")
}

func firstTXT(ctx context.Context, name string) string {
	rs, _ := Records(ctx, name, dnsmessage.TypeTXT)
	for _, r := range rs {
		if t, ok := r.Body.(*dnsmessage.TXTResource); ok {
			return strings.Join(t.TXT, "")
		}
	}
	return ""
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

// ---------- kinds of traffic ----------

// Protocol is one kind of traffic that may or may not get out.
type Protocol struct {
	ID, Name, Use string
	run           func(ctx context.Context) (detail string, err error)
}

var Protocols = []Protocol{
	{"dns-honest", "Honest DNS", "Public DNS answers arrive unchanged", dnsHonest},
	{"dns-udp", "DNS to abroad", "Using a DNS server like 8.8.8.8", func(ctx context.Context) (string, error) {
		return "", dnsUDP(ctx, "8.8.8.8:53", "example.com")
	}},
	{"doh", "DNS over HTTPS", "Encrypted DNS, browsers", any3(doh("https://1.1.1.1/dns-query"), doh("https://8.8.8.8/dns-query"))},
	{"dot", "DNS over TLS", "Encrypted DNS, Android's private DNS", any3(tlsTo("1.1.1.1:853"), tlsTo("8.8.8.8:853"))},
	{"http", "Plain web", "Unencrypted HTTP, unchanged", plainHTTP},
	{"https", "Secure web", "HTTPS to abroad", any3(tlsTo("www.google.com:443"), tlsTo("www.wikipedia.org:443"))},
	{"quic", "HTTP/3 (QUIC)", "Fast web and video over UDP 443", any3(quic("www.google.com:443"), quic("cloudflare-quic.com:443"))},
	{"stun", "Calls (STUN)", "Voice and video calls, games", any3(stun("stun.l.google.com:19302"), stun("stun.cloudflare.com:3478"))},
	{"ssh", "SSH", "Port 22 to abroad", any3(banner("github.com:22", "SSH-"), banner("gitlab.com:22", "SSH-"))},
	{"smtp", "Sending mail", "Mail apps, port 587", any3(banner("smtp.gmail.com:587", "220"), banner("smtp.office365.com:587", "220"))},
	{"smtp25", "Mail servers", "Port 25, for running one's own", any3(banner("gmail-smtp-in.l.google.com:25", "220"), banner("mx.zoho.com:25", "220"))},
	{"ntp", "Time (NTP)", "Setting the clock", any3(ntp("time.google.com:123"), ntp("time.cloudflare.com:123"))},
	{"push", "Notifications", "Google's and Apple's servers for phones", any3(tcpTo("mtalk.google.com:5228"), tcpTo("1-courier.push.apple.com:5223"))},
	{"telegram", "Telegram", "Straight to Telegram's servers", any3(tcpTo("149.154.167.50:443"), tcpTo("149.154.175.50:443"), tcpTo("91.108.56.130:443"))},
	{"whatsapp", "WhatsApp", "Straight to WhatsApp's servers", any3(tcpTo("g.whatsapp.net:443"), tcpTo("g.whatsapp.net:5222"))},
	{"signal", "Signal", "Straight to Signal's servers", anyTLS("chat.signal.org:443")},
	{"tor", "Tor", "Straight to the Tor network", any3(anyTLS("199.58.81.140:443"), anyTLS("204.13.164.118:443"), anyTLS("193.23.244.244:443"))},
	{"ping", "Ping", "ICMP to abroad", func(ctx context.Context) (string, error) {
		for _, ip := range []string{"1.1.1.1", "8.8.8.8"} {
			if Ping(ctx, ip, 3, 0.3, 0).OK {
				return "", nil
			}
		}
		return "", errors.New("no answer")
	}},
	{"ipv6", "IPv6", "The newer internet addresses", any3(tcpTo("[2606:4700:4700::1111]:443"), tcpTo("[2001:4860:4860::8888]:443"))},
}

// Run tries the protocol, and again if it fails.
func (p Protocol) Run(ctx context.Context) model.Proto {
	out := model.Proto{ID: p.ID, Name: p.Name, Use: p.Use}
	for range 2 {
		t := time.Now()
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		detail, err := p.run(c)
		cancel()
		out.OK, out.Ms, out.Detail = err == nil, ms(t), detail
		if err == nil {
			break
		}
		out.Ms, out.Detail = 0, reason(err)
		if errors.Is(err, errFalse) {
			break // a later honest answer doesn't undo a false one
		}
	}
	out.At = time.Now().Unix()
	return out
}

type tryFunc = func(context.Context) (string, error)

// any3 is satisfied when one of them works, so one server's bad day isn't blamed on the network.
func any3(fs ...tryFunc) tryFunc {
	return func(ctx context.Context) (string, error) {
		var err error
		for _, f := range fs {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			var d string
			d, err = f(c)
			cancel()
			if err == nil {
				return d, nil
			}
		}
		return "", err
	}
}

// dial finds the address over HTTPS first: these tests are about the protocol, not about DNS.
func dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port := SplitHost(addr)
	if _, err := netip.ParseAddr(host); err != nil {
		if ips, err := SecureLookup(ctx, host); err == nil {
			addr = netip.AddrPortFrom(ips[0], uint16(port)).String()
		}
	}
	c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	return c, nil
}

func tcpTo(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		c, err := dial(ctx, "tcp", addr)
		if err != nil {
			return "", err
		}
		return "", c.Close()
	}
}

func tlsTo(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		c, err := dial(ctx, "tcp", addr)
		if err != nil {
			return "", err
		}
		defer c.Close()
		host, _ := SplitHost(addr)
		return "", tls.Client(c, &tls.Config{ServerName: host}).HandshakeContext(ctx)
	}
}

// anyTLS is content with a certificate nobody vouches for: Signal and Tor sign their own.
func anyTLS(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		c, err := dial(ctx, "tcp", addr)
		if err != nil {
			return "", err
		}
		defer c.Close()
		host, _ := SplitHost(addr)
		return "", tls.Client(c, &tls.Config{ServerName: host, InsecureSkipVerify: true}).HandshakeContext(ctx) // #nosec: nothing is sent over it
	}
}

func banner(addr, want string) tryFunc {
	return func(ctx context.Context) (string, error) {
		c, err := dial(ctx, "tcp", addr)
		if err != nil {
			return "", err
		}
		defer c.Close()
		buf := make([]byte, len(want))
		if _, err := io.ReadFull(c, buf); err != nil {
			return "", err
		}
		if string(buf) != want {
			return "", errors.New("something else answers")
		}
		return "", nil
	}
}

func doh(server string) tryFunc {
	return func(ctx context.Context) (string, error) {
		q := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true},
			Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		body, err := q.Pack()
		if err != nil {
			return "", err
		}
		_, err = ask(ctx, server, body)
		return "", err
	}
}

// udpAsk sends one packet (twice, UDP gets lost) and waits for the answer.
func udpAsk(ctx context.Context, addr string, packet []byte) ([]byte, error) {
	c, err := dial(ctx, "udp", addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	buf := make([]byte, 2048)
	for range 2 {
		if _, err = c.Write(packet); err != nil {
			return nil, err
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		var n int
		if n, err = c.Read(buf); err == nil {
			return buf[:n], nil
		}
	}
	return nil, err
}

func dnsQuestion(name string) []byte {
	var id [2]byte
	_, _ = rand.Read(id[:])
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(id[:]), RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := m.Pack()
	return b
}

func dnsUDP(ctx context.Context, server, name string) error {
	_, err := udpAsk(ctx, server, dnsQuestion(name))
	return err
}

var errFalse = errors.New("false answer")

// dnsHonest asks a foreign DNS server for a name that filters often lie about.
func dnsHonest(ctx context.Context) (string, error) {
	out, err := udpAsk(ctx, "8.8.8.8:53", dnsQuestion("youtube.com"))
	if err != nil {
		return "", err
	}
	var m dnsmessage.Message
	if err := m.Unpack(out); err != nil {
		return "", errors.New("the answer is garbled")
	}
	for _, a := range m.Answers {
		if r, ok := a.Body.(*dnsmessage.AResource); ok {
			if ip := netip.AddrFrom4(r.A); FalseAnswer(ip) {
				return "", fmt.Errorf("%w %s for youtube.com", errFalse, ip)
			}
			return "", nil
		}
	}
	return "", errors.New("empty answer")
}

func plainHTTP(ctx context.Context) (string, error) {
	c, err := dial(ctx, "tcp", "example.com:80")
	if err != nil {
		return "", err
	}
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n"); err != nil {
		return "", err
	}
	body, err := io.ReadAll(io.LimitReader(c, 16<<10))
	if err != nil && len(body) == 0 {
		return "", err
	}
	if !bytes.Contains(body, []byte("Example Domain")) {
		return "", errors.New("the page was changed on the way")
	}
	return "", nil
}

// quic sends a packet in a version that doesn't exist; a QUIC server answers with the ones it knows.
func quic(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		p := make([]byte, 1200)
		_, _ = rand.Read(p[5:22])
		p[0] = 0xC0
		copy(p[1:5], []byte{0x1a, 0x2a, 0x3a, 0x4a})
		p[5], p[14] = 8, 8 // lengths of the two connection IDs
		out, err := udpAsk(ctx, addr, p)
		if err != nil {
			return "", err
		}
		if len(out) < 7 || out[0]&0x80 == 0 || binary.BigEndian.Uint32(out[1:5]) != 0 {
			return "", errors.New("something else answers")
		}
		return "", nil
	}
}

func stun(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		p := make([]byte, 20)
		_, _ = rand.Read(p[8:])
		copy(p, []byte{0, 1, 0, 0, 0x21, 0x12, 0xA4, 0x42})
		out, err := udpAsk(ctx, addr, p)
		if err != nil {
			return "", err
		}
		if len(out) < 20 || out[0] != 1 || out[1] != 1 || !bytes.Equal(out[8:20], p[8:20]) {
			return "", errors.New("something else answers")
		}
		return "", nil
	}
}

func ntp(addr string) tryFunc {
	return func(ctx context.Context) (string, error) {
		p := make([]byte, 48)
		p[0] = 0x23
		out, err := udpAsk(ctx, addr, p)
		if err != nil {
			return "", err
		}
		if len(out) < 48 {
			return "", errors.New("something else answers")
		}
		return "", nil
	}
}

// ---------- speed ----------

const (
	SpeedDownURL = "https://speed.cloudflare.com/__down?bytes=4000000"
	speedUpURL   = "https://speed.cloudflare.com/__up"
	speedBytes   = 4_000_000
)

var speedClient = &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

// Download measures with at most 4 MB and 15 seconds, and leaves out the time until the first byte.
func Download(ctx context.Context, url string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", speedBytes-1))
	res, err := speedClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 206 {
		return 0, errors.New(res.Status)
	}
	t := time.Now()
	var n int64
	buf := make([]byte, 64<<10)
	for n < speedBytes && time.Since(t) < 15*time.Second {
		k, err := res.Body.Read(buf)
		n += int64(k)
		if err != nil {
			break
		}
	}
	took := time.Since(t).Seconds()
	if n < 200_000 || took <= 0 {
		return 0, errors.New("too little arrived")
	}
	return float64(n) * 8 / took / 1e6, nil
}

// Upload sends 1 MB.
func Upload(ctx context.Context) (float64, error) {
	data := make([]byte, 1_000_000)
	t := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, speedUpURL, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	res, err := speedClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, errors.New(res.Status)
	}
	return float64(len(data)) * 8 / time.Since(t).Seconds() / 1e6, nil
}
