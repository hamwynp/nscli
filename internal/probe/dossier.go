package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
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

// Investigate finds out everything about a site that can be seen from here or read in public
// records. Parts that fail are named in Missing; the rest is still worth having. Without public,
// nobody but the site itself and DNS is asked about it.
func Investigate(ctx context.Context, target, country string, known []netip.Addr, public bool) model.Dossier {
	host, port := SplitHost(target)
	d := model.Dossier{Host: target, At: time.Now().Unix()}
	var mu sync.Mutex
	var wg sync.WaitGroup
	part := func(name string, f func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 75*time.Second)
			defer cancel()
			if err := f(c); err != nil {
				mu.Lock()
				d.Missing = append(d.Missing, name)
				mu.Unlock()
			}
		}()
	}

	ips := []netip.Addr{}
	isName := ipOnly(host) == nil
	if isName {
		found, err := addressOf(ctx, host)
		if err != nil {
			found = known
		}
		ips = append(ips, found...)
	} else {
		ips = append(ips, *ipOnly(host))
	}
	domain, _ := publicsuffix.EffectiveTLDPlusOne(host)
	if !isName {
		domain = ""
	}

	part("addresses", func(ctx context.Context) error {
		all := slices.Clone(ips)
		if isName {
			rs, _ := Records(ctx, host, dnsmessage.TypeAAAA)
			for _, r := range rs {
				if a, ok := r.Body.(*dnsmessage.AAAAResource); ok {
					all = append(all, netip.AddrFrom16(a.AAAA))
				}
			}
		}
		if len(all) == 0 {
			return errNoName
		}
		out := addresses(ctx, all[:min(len(all), 8)], public)
		mu.Lock()
		d.Addresses = out
		mu.Unlock()
		return nil
	})
	if len(ips) > 0 {
		part("path", func(ctx context.Context) error {
			if !ips[0].Is4() {
				return nil
			}
			d.Path = PathTo(ctx, ips[0])
			return nil
		})
		if port == 0 || port == 443 {
			part("certificate", func(ctx context.Context) error { return certificates(ctx, host, ips, &d) })
		}
		if port == 0 || port == 443 || port == 80 {
			part("page", func(ctx context.Context) error {
				p, err := openPage(ctx, host)
				if err != nil {
					return err
				}
				d.Page = p
				return nil
			})
		}
	}
	if isName {
		part("DNS records", func(ctx context.Context) error {
			d.Records = allRecords(ctx, host, domain)
			if len(d.Records) == 0 {
				return errNoName
			}
			return nil
		})
		part("DNS servers", func(ctx context.Context) error {
			d.Answers = answers(ctx, host, country)
			return nil
		})
		if public {
			part("volunteers", func(ctx context.Context) error { return elsewhere(ctx, host, country, &d) })
		}
	}
	if domain != "" && public {
		part("registration", func(ctx context.Context) error {
			r, err := Registered(ctx, domain)
			if err != nil {
				return err
			}
			d.Registration = r
			return nil
		})
		part("certificate logs", func(ctx context.Context) error {
			names, err := loggedNames(ctx, domain)
			d.Names = names
			return err
		})
	}
	wg.Wait()
	if d.Page != nil {
		d.Page.Safety = append(d.Page.Safety, domainSafety(&d)...)
	}
	sort.Strings(d.Missing)
	return d
}

func addresses(ctx context.Context, ips []netip.Addr, public bool) []model.Address {
	out := make([]model.Address, len(ips))
	each(len(ips), 3, func(i int) {
		ip := ips[i]
		a := model.Address{IP: ip.String()}
		if names, err := resolver.LookupAddr(ctx, a.IP); err == nil && len(names) > 0 {
			a.Name = strings.TrimSuffix(names[0], ".")
		}
		if FalseAnswer(ip) {
			a.Owner = "a private address"
			out[i] = a
			return
		}
		n := Who(ctx, ip)
		a.AS, a.Owner, a.Country = n.AS, n.Name, n.CC
		if n.Prefix.IsValid() {
			a.Prefix = n.Prefix.String()
		}
		if !public {
			out[i] = a
			return
		}
		if a.Prefix != "" {
			if r, err := RoutingOf(ctx, a.Prefix); err == nil {
				a.Seen = int(r.Seen + 0.5)
			}
			var v struct {
				Status string `json:"status"`
			}
			if getJSON(ctx, fmt.Sprintf("%srpki-validation/data.json?resource=AS%d&prefix=%s", ripeURL, a.AS, url.QueryEscape(a.Prefix)),
				&struct {
					Data any `json:"data"`
				}{&v}) == nil {
				a.RPKI = v.Status
			}
		}
		var geo struct {
			Located []struct {
				Locations []struct {
					Country string `json:"country"`
					City    string `json:"city"`
				} `json:"locations"`
			} `json:"located_resources"`
		}
		if ripe(ctx, "maxmind-geo-lite", a.IP, &geo) == nil && len(geo.Located) > 0 && len(geo.Located[0].Locations) > 0 {
			l := geo.Located[0].Locations[0]
			a.City = l.City
			if l.Country != "" && l.Country != "?" {
				a.Country = l.Country
			}
		}
		var abuse struct {
			Contacts []string `json:"abuse_contacts"`
		}
		if ripe(ctx, "abuse-contact-finder", a.IP, &abuse) == nil && len(abuse.Contacts) > 0 {
			a.Abuse = abuse.Contacts[0]
		}
		out[i] = a
	})
	return out
}

// ---------- DNS ----------

const (
	typeDS  = dnsmessage.Type(43)
	typeCAA = dnsmessage.Type(257)
)

func allRecords(ctx context.Context, host, domain string) []model.Record {
	type q struct {
		name, label string
		typ         dnsmessage.Type
	}
	list := []q{{host, "A", dnsmessage.TypeA}, {host, "AAAA", dnsmessage.TypeAAAA}, {host, "HTTPS", dnsmessage.TypeHTTPS}}
	if domain != "" {
		list = append(list, q{domain, "NS", dnsmessage.TypeNS}, q{domain, "MX", dnsmessage.TypeMX}, q{domain, "TXT", dnsmessage.TypeTXT},
			q{"_dmarc." + domain, "TXT", dnsmessage.TypeTXT}, q{domain, "CAA", typeCAA}, q{domain, "DS", typeDS}, q{domain, "SOA", dnsmessage.TypeSOA})
	}
	parts := make([][]model.Record, len(list))
	each(len(list), 5, func(i int) {
		rs, _ := Records(ctx, list[i].name, list[i].typ)
		for _, r := range rs {
			rec := model.Record{Type: list[i].label, Name: strings.TrimSuffix(r.Header.Name.String(), "."), TTL: int(r.Header.TTL)}
			if rec.Value = recordText(r.Body); rec.Value == "" {
				continue
			}
			if _, ok := r.Body.(*dnsmessage.CNAMEResource); ok {
				rec.Type = "CNAME"
			}
			parts[i] = append(parts[i], rec)
		}
	})
	var out []model.Record
	for _, p := range parts {
		sort.SliceStable(p, func(i, j int) bool { return p[i].Type != "CNAME" && p[j].Type != "CNAME" && p[i].Value < p[j].Value })
		for _, r := range p {
			if !slices.ContainsFunc(out, func(o model.Record) bool { return o.Type == r.Type && o.Name == r.Name && o.Value == r.Value }) {
				out = append(out, r)
			}
		}
	}
	return out
}

func recordText(b dnsmessage.ResourceBody) string {
	dot := func(n dnsmessage.Name) string { return strings.TrimSuffix(n.String(), ".") }
	switch r := b.(type) {
	case *dnsmessage.AResource:
		return netip.AddrFrom4(r.A).String()
	case *dnsmessage.AAAAResource:
		return netip.AddrFrom16(r.AAAA).String()
	case *dnsmessage.CNAMEResource:
		return dot(r.CNAME)
	case *dnsmessage.NSResource:
		return dot(r.NS)
	case *dnsmessage.MXResource:
		return strconv.Itoa(int(r.Pref)) + " " + r.MX.String()
	case *dnsmessage.TXTResource:
		return strings.Join(r.TXT, "")
	case *dnsmessage.SOAResource:
		return dot(r.NS) + ", " + dot(r.MBox) + ", version " + strconv.FormatUint(uint64(r.Serial), 10)
	case *dnsmessage.UnknownResource:
		return rawText(r.Type, r.Data)
	}
	return ""
}

func rawText(t dnsmessage.Type, data []byte) string {
	switch {
	case t == typeCAA && len(data) > 2 && len(data) >= 2+int(data[1]):
		n := 2 + int(data[1])
		return string(data[2:n]) + " " + string(data[n:])
	case t == typeDS && len(data) > 4:
		return fmt.Sprintf("key %d", int(data[0])<<8|int(data[1]))
	case t == dnsmessage.TypeHTTPS && len(data) > 2:
		return httpsText(data)
	}
	return ""
}

// httpsText picks the useful parts out of an HTTPS record: HTTP versions, and whether the site's name can be hidden.
func httpsText(data []byte) string {
	i := 2
	for i < len(data) && data[i] != 0 { // the target name
		i += int(data[i]) + 1
	}
	i++
	var out []string
	for i+4 <= len(data) {
		key, n := int(data[i])<<8|int(data[i+1]), int(data[i+2])<<8|int(data[i+3])
		i += 4
		if i+n > len(data) {
			break
		}
		v := data[i : i+n]
		i += n
		switch key {
		case 1: // alpn
			for len(v) > 0 && int(v[0]) < len(v) {
				out = append(out, string(v[1:1+int(v[0])]))
				v = v[1+int(v[0]):]
			}
		case 5:
			out = append(out, "encrypted name (ECH)")
		}
	}
	if len(out) == 0 {
		return "present"
	}
	return strings.Join(out, ", ")
}

func answers(ctx context.Context, host, country string) []model.Answer {
	list := ResolversFor(country)
	out := make([]model.Answer, len(list))
	each(len(list), 6, func(i int) {
		r := list[i]
		a := model.Answer{Server: r.Name, IP: r.IP, Inside: r.Inside}
		ips, took, err := AskResolver(ctx, r.IP, host)
		a.IPs, a.MS = addrStrings(ips), took
		a.Verdict, _ = judge(ips, err)
		if a.Verdict == "false" {
			_, usual, _ := AskResolver(ctx, r.IP, plainName)
			a.Injected = Injected(took, usual)
		}
		out[i] = a
	})
	return out
}

// ---------- certificate ----------

func certificates(ctx context.Context, host string, ips []netip.Addr, d *model.Dossier) error {
	c, _, err := Connect(ctx, ips, 443)
	if err != nil {
		return err
	}
	tc, err := handshake(ctx, c, host)
	if err != nil {
		return err
	}
	defer tc.Close()
	st := tc.ConnectionState()
	d.TLS = strings.TrimPrefix(tls.VersionName(st.Version), "TLS ") + ", " + tls.CipherSuiteName(st.CipherSuite)
	for i, x := range st.PeerCertificates {
		if i > 0 && x.Equal(st.PeerCertificates[0]) {
			continue // some servers send their own twice
		}
		sum := sha256.Sum256(x.Raw)
		cert := model.Cert{Name: x.Subject.CommonName, Issuer: issuer(x), From: x.NotBefore.Unix(), Until: x.NotAfter.Unix(),
			Key: keyText(x), Sig: x.SignatureAlgorithm.String(), Serial: x.SerialNumber.Text(16), SHA256: hex.EncodeToString(sum[:])}
		if i == 0 {
			cert.Names, cert.Problem = x.DNSNames, certProblem(st, host)
		}
		if cert.Name == "" && len(x.DNSNames) > 0 {
			cert.Name = x.DNSNames[0]
		}
		d.Certs = append(d.Certs, cert)
	}
	return nil
}

func keyText(c *x509.Certificate) string {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return fmt.Sprint("RSA ", k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	}
	return c.PublicKeyAlgorithm.String()
}

// loggedNames reads the public logs every certificate authority has to write to.
func loggedNames(ctx context.Context, domain string) ([]string, error) {
	seen := map[string]bool{}
	var found []struct {
		Names []string `json:"dns_names"`
	}
	first, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := getJSON(first, certURL+url.QueryEscape(domain), &found)
	cancel()
	for _, f := range found {
		for _, n := range f.Names {
			seen[n] = true
		}
	}
	if err != nil {
		var l []struct {
			Names string `json:"name_value"`
		}
		if err = getJSON(ctx, logsURL+url.QueryEscape(domain), &l); err != nil {
			return nil, err
		}
		for _, x := range l {
			for _, n := range strings.Split(x.Names, "\n") {
				seen[n] = true
			}
		}
	}
	var out []string
	for n := range seen {
		if n = strings.ToLower(n); n == domain || strings.HasSuffix(n, "."+domain) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	out = slices.Compact(out)
	return out[:min(len(out), 400)], nil
}

// ---------- registration ----------

// Registered asks the domain's registry, by the new way (RDAP) and then the old one (whois).
func Registered(ctx context.Context, domain string) (*model.Registration, error) {
	r := &model.Registration{Domain: domain}
	var d rdap
	if err := getJSON(ctx, rdapURL+"domain/"+url.PathEscape(domain), &d); err == nil && len(d.Events)+len(d.Entities) > 0 {
		d.fill(r)
		return r, nil
	}
	tld := domain[strings.LastIndex(domain, ".")+1:]
	m := referRe.FindStringSubmatch(whoisAsk(ctx, "whois.iana.org", tld))
	if m == nil {
		return nil, errors.New("no registry to ask")
	}
	text := whoisAsk(ctx, m[1], domain)
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("the registry doesn't answer")
	}
	fillWhois(text, r)
	return r, nil
}

type rdap struct {
	Status []string `json:"status"`
	Events []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
	Nameservers []struct {
		Name string `json:"ldhName"`
	} `json:"nameservers"`
	DNS struct {
		Signed bool `json:"delegationSigned"`
	} `json:"secureDNS"`
	Entities []struct {
		Roles []string `json:"roles"`
		Card  []any    `json:"vcardArray"`
	} `json:"entities"`
}

func (d rdap) fill(r *model.Registration) {
	r.State, r.DNSSEC = d.Status, d.DNS.Signed
	for _, e := range d.Events {
		t, err := time.Parse(time.RFC3339, e.Date)
		if err != nil {
			continue
		}
		switch e.Action {
		case "registration":
			r.Created = t.Unix()
		case "expiration":
			r.Until = t.Unix()
		case "last changed":
			r.Changed = t.Unix()
		}
	}
	for _, n := range d.Nameservers {
		r.NS = append(r.NS, strings.ToLower(n.Name))
	}
	sort.Strings(r.NS)
	for _, e := range d.Entities {
		name := cardName(e.Card)
		if slices.Contains(e.Roles, "registrar") {
			r.Registrar = name
		}
		if slices.Contains(e.Roles, "registrant") {
			r.Holder = name
		}
	}
}

// cardName finds the organisation, or else the name, in a jCard: ["vcard", [["fn", {}, "text", "MarkMonitor Inc."], ...]].
func cardName(card []any) string {
	if len(card) < 2 {
		return ""
	}
	rows, _ := card[1].([]any)
	found := map[string]string{}
	for _, row := range rows {
		f, _ := row.([]any)
		if len(f) < 4 {
			continue
		}
		key, _ := f[0].(string)
		if v, ok := f[3].(string); ok {
			found[key] = v
		}
	}
	if found["org"] != "" {
		return found["org"]
	}
	return found["fn"]
}

var (
	nsRe      = regexp.MustCompile(`(?im)^[ \t]*(?:nserver|name server|nameserver)[ \t.]*:[ \t]*(\S+)`)
	createdRe = regexp.MustCompile(`(?im)^[ \t]*(?:creation date|created|created on|registered on|registered|registration time|domain registration date)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
	changedRe = regexp.MustCompile(`(?im)^[ \t]*(?:updated date|last-updated|last updated|changed|last-update|modified)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
	holderRe  = regexp.MustCompile(`(?im)^[ \t]*(?:registrant organization|registrant name|registrant|holder|org|remarks)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
	stateRe   = regexp.MustCompile(`(?im)^[ \t]*(?:domain status|status|state)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)
)

func fillWhois(text string, r *model.Registration) {
	r.Until, r.Registrar = parseWhois(text)
	when := func(re *regexp.Regexp) int64 {
		if m := re.FindStringSubmatch(text); m != nil {
			return parseDate(m[1])
		}
		return 0
	}
	r.Created, r.Changed = when(createdRe), when(changedRe)
	if m := holderRe.FindStringSubmatch(text); m != nil {
		r.Holder = m[1]
	}
	for _, m := range nsRe.FindAllStringSubmatch(text, 13) {
		r.NS = append(r.NS, strings.ToLower(strings.TrimSuffix(m[1], ".")))
	}
	sort.Strings(r.NS)
	r.NS = slices.Compact(r.NS)
	for _, m := range stateRe.FindAllStringSubmatch(text, 12) {
		state, _, _ := strings.Cut(m[1], " http")
		if !slices.Contains(r.State, state) {
			r.State = append(r.State, state)
		}
	}
	r.DNSSEC = regexp.MustCompile(`(?im)^[ \t]*(?:dnssec[ \t.]*:[ \t]*signed|ds-rdata[ \t.]*:)`).MatchString(text)
}

// ---------- what others see ----------

func elsewhere(ctx context.Context, host, country string, d *model.Dossier) error {
	if country == "" {
		return errors.New("no country")
	}
	// volunteers test one exact name, usually the one with www
	names := []string{"www." + host, host}
	if strings.HasPrefix(host, "www.") {
		names = []string{host, strings.TrimPrefix(host, "www.")}
	}
	for _, n := range names {
		rows, err := askOONI(ctx, country, "web_connectivity", n, "probe_asn", "measurement_start_day", 30)
		if err != nil {
			return err
		}
		by, days := sumBy(rows, "probe_asn"), sumBy(rows, "measurement_start_day")
		total := 0
		for _, e := range by {
			total += e.Count
		}
		if total < 5 && n == names[0] {
			continue
		}
		sort.Slice(days, func(i, j int) bool { return days[i].Key < days[j].Key })
		d.Providers, d.Days = by[:min(len(by), 30)], days
		break
	}
	each(len(d.Providers), 6, func(i int) {
		p := &d.Providers[i]
		as, err := strconv.Atoi(p.Key)
		if err != nil {
			return
		}
		for _, k := range Countries[country].Providers {
			if k.AS == as {
				p.Name = k.Name
				return
			}
		}
		p.Name, _ = ASName(ctx, as)
	})
	return nil
}
