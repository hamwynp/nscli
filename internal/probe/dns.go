// Package probe takes the measurements. Nothing in it remembers anything or writes to disk.
package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// SplitHost takes "example.com", "example.com:2222", "1.2.3.4" or "[::1]:80" apart. port is 0 if none was given.
func SplitHost(s string) (host string, port int) {
	if h, p, err := net.SplitHostPort(s); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
			return h, n
		}
	}
	return strings.Trim(s, "[]"), 0
}

// Clean turns what someone typed or pasted ("https://Example.com/page") into a host the list can hold,
// or "" if it isn't one.
func Clean(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSuffix(s, ".")
	host, port := SplitHost(s)
	if _, err := netip.ParseAddr(host); err != nil {
		if host == "" || len(host) > 253 || strings.HasPrefix(host, "-") {
			return ""
		}
		for _, r := range host {
			// letters of any script are fine, ping and ssh options or shell characters are not
			if r < 128 && !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_') {
				return ""
			}
		}
	}
	if port > 0 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return host
}

var resolver = &net.Resolver{PreferGo: true}

// SystemLookup asks the DNS server this machine uses, like any program on it would.
func SystemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ips, err := resolver.LookupNetIP(ctx, "ip4", host)
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	return ips, err
}

// NotFound says the DNS server answered that there is no such name (and didn't just fail to answer).
func NotFound(err error) bool {
	var d *net.DNSError
	return errors.As(err, &d) && d.IsNotFound
}

var blockPages = netip.MustParsePrefix("10.10.34.0/24")

// FalseAnswer says whether an address can't belong to a public website. Filtering systems answer
// with one of their own (in Iran 10.10.34.34 to .36).
func FalseAnswer(ip netip.Addr) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()
}

// HTTP/1.1 on purpose: on some filtered lines an HTTP/2 connection to 1.1.1.1 goes dead after its first answer.
var dohClient = &http.Client{
	Timeout: 4 * time.Second,
	Transport: &http.Transport{DialContext: openPlain, MaxIdleConnsPerHost: 8, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 3 * time.Second,
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}},
}

var dohServers = []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query", "https://9.9.9.9/dns-query"}

var errNoName = errors.New("no such name")

// SecureLookup asks over HTTPS, which the network can block but not falsify.
func SecureLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	rs, err := Records(ctx, host, dnsmessage.TypeA)
	var out []netip.Addr
	for _, r := range rs {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			out = append(out, netip.AddrFrom4(a.A))
		}
	}
	if err == nil && len(out) == 0 {
		err = errNoName
	}
	return out, err
}

// Records asks for one type of record over HTTPS, trying the next server when one doesn't answer.
func Records(ctx context.Context, host string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return nil, err
	}
	q := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: typ, Class: dnsmessage.ClassINET}}}
	body, err := q.Pack()
	if err != nil {
		return nil, err
	}
	var last error
	for _, server := range dohServers {
		m, err := ask(ctx, server, body)
		if err != nil {
			last = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		switch m.RCode {
		case dnsmessage.RCodeSuccess:
			return m.Answers, nil
		case dnsmessage.RCodeNameError:
			return nil, errNoName
		}
		last = errors.New("the DNS server says " + strings.TrimPrefix(m.RCode.String(), "RCode"))
	}
	return nil, last
}

func ask(ctx context.Context, server string, body []byte) (*dnsmessage.Message, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	res, err := dohClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, errors.New(res.Status)
	}
	var m dnsmessage.Message
	return &m, m.Unpack(data)
}

func addrStrings(ips []netip.Addr) []string {
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}

// real drops false answers.
func real(ips []netip.Addr) []netip.Addr {
	return slices.DeleteFunc(slices.Clone(ips), FalseAnswer)
}
