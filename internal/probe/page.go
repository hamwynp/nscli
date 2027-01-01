package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"

	"github.com/hamwynp/nscli/internal/model"
)

const maxPage = 3 << 20

// browserClient goes where DNS would send a browser, or to the real address when DNS lies.
func browserClient() *http.Client {
	return &http.Client{Timeout: 25 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				host, port := SplitHost(addr)
				if ip := ipOnly(host); ip != nil {
					return (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", addr)
				}
				if t := httptrace.ContextClientTrace(ctx); t != nil && t.DNSStart != nil {
					t.DNSStart(httptrace.DNSStartInfo{Host: host})
				}
				ips, err := addressOf(ctx, host)
				if t := httptrace.ContextClientTrace(ctx); t != nil && t.DNSDone != nil {
					t.DNSDone(httptrace.DNSDoneInfo{})
				}
				if err != nil {
					return nil, err
				}
				c, _, err := Connect(ctx, ips, port)
				return c, err
			},
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, // #nosec: the certificate is judged on its own
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: tlsTimeout,
		}}
}

// openPage follows redirects to the page and reads what it says about itself.
func openPage(ctx context.Context, host string) (*model.Page, error) {
	client := browserClient()
	defer client.CloseIdleConnections()
	p := &model.Page{}
	link := "https://" + bracket(host) + "/"
	var jar []*http.Cookie
	for hop := 0; hop < 8; hop++ {
		res, body, err := visit(ctx, client, link, jar, p)
		if err != nil && hop == 0 && strings.HasPrefix(link, "https://") {
			link = "http://" + bracket(host) + "/"
			res, body, err = visit(ctx, client, link, jar, p)
		}
		if err != nil {
			if len(p.Visits) > 0 {
				return p, nil // the redirect is a finding of its own
			}
			return nil, err
		}
		jar = append(jar, res.Cookies()...)
		if to, err := res.Location(); err == nil && res.StatusCode/100 == 3 {
			link = to.String()
			continue
		}
		readPage(ctx, client, host, res, body, p)
		break
	}
	// does the unencrypted address send visitors to the encrypted one?
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+bracket(host)+"/", nil); err == nil {
		browser(req)
		ok := false
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
			to, err := res.Location()
			ok = err == nil && to.Scheme == "https"
		}
		p.Safety = append([]model.Step{{Name: "Sends visitors to HTTPS", OK: ok}}, p.Safety...)
	}
	return p, nil
}

func visit(ctx context.Context, client *http.Client, link string, jar []*http.Cookie, p *model.Page) (*http.Response, []byte, error) {
	var dns, connect, secure time.Time
	t := time.Now()
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { dns = time.Now() },
		DNSDone:           func(httptrace.DNSDoneInfo) { p.DNS, connect = ms(dns), time.Now() },
		TLSHandshakeStart: func() { p.Connect, secure = ms(connect), time.Now() },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { p.Secure = ms(secure) },
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, link, nil)
	if err != nil {
		return nil, nil, err
	}
	if req.URL.Scheme != "https" && req.URL.Scheme != "http" || FalseHost(req.URL.Hostname()) {
		return nil, nil, errors.New("it points somewhere that isn't a website")
	}
	browser(req)
	for _, c := range jar {
		req.AddCookie(c)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	first := ms(t)
	body, _ := io.ReadAll(io.LimitReader(res.Body, maxPage))
	if isBlockPage(body[:min(len(body), 16<<10)]) {
		return nil, nil, errors.New("a block page is put in its place")
	}
	p.First, p.Total = first, ms(t)
	p.Visits = append(p.Visits, model.Visit{URL: link, Code: res.StatusCode, MS: first})
	p.Status, p.HTTP, p.Bytes = res.StatusCode, strings.TrimPrefix(res.Proto, "HTTP/"), len(body)
	return res, body, nil
}

// FalseHost says whether a link points into a private network: a site has no business sending the
// daemon there.
func FalseHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := ipOnly(host)
	return ip != nil && FalseAnswer(*ip)
}

// Headers worth showing, in this order.
var headerNames = []string{"Server", "X-Powered-By", "Via", "Alt-Svc", "Cache-Control", "Age", "X-Cache", "Cf-Cache-Status", "Content-Type", "Content-Encoding",
	"Last-Modified", "Strict-Transport-Security", "Content-Security-Policy", "X-Frame-Options", "Referrer-Policy", "Permissions-Policy"}

func readPage(ctx context.Context, client *http.Client, host string, res *http.Response, body []byte, p *model.Page) {
	for _, n := range headerNames {
		if v := res.Header.Get(n); v != "" {
			p.Headers = append(p.Headers, model.Record{Type: "header", Name: n, Value: v[:min(len(v), 300)]})
		}
	}
	p.Safety = append(p.Safety, headerSafety(res)...)
	links := readHTML(body, res.Request.URL, p)
	p.Tech = tech(res.Header, body)

	// the other hosts it needs
	own, _ := publicsuffix.EffectiveTLDPlusOne(res.Request.URL.Hostname())
	hosts := map[string][]string{}
	for _, l := range links {
		h := l.host
		if h == "" || h == res.Request.URL.Hostname() || FalseHost(h) {
			continue
		}
		if !slices.Contains(hosts[h], l.kind) {
			hosts[h] = append(hosts[h], l.kind)
		}
	}
	for h, kinds := range hosts {
		sort.Strings(kinds)
		p.Needs = append(p.Needs, model.Need{Host: h, Kinds: kinds})
	}
	// strangers first: those are the ones that can be blocked on their own
	stranger := func(h string) bool { d, _ := publicsuffix.EffectiveTLDPlusOne(h); return d != own }
	sort.Slice(p.Needs, func(i, j int) bool {
		a, b := p.Needs[i].Host, p.Needs[j].Host
		if stranger(a) != stranger(b) {
			return stranger(a)
		}
		return a < b
	})
	p.Needs = p.Needs[:min(len(p.Needs), 30)]
	each(len(p.Needs), 6, func(i int) {
		n := &p.Needs[i]
		n.Status, n.Detail, _ = Reach(ctx, n.Host)
	})

	for _, f := range []string{"/robots.txt", "/sitemap.xml", "/.well-known/security.txt"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.Request.URL.Scheme+"://"+bracket(host)+f, nil)
		if err != nil {
			continue
		}
		browser(req)
		if r, err := client.Do(req); err == nil {
			r.Body.Close()
			if r.StatusCode == 200 && !strings.Contains(r.Header.Get("Content-Type"), "text/html") {
				p.Files = append(p.Files, f)
			}
		}
	}
}

func headerSafety(res *http.Response) []model.Step {
	has := func(h string) bool { return res.Header.Get(h) != "" }
	out := []model.Step{
		{Name: "Insists on HTTPS (HSTS)", OK: has("Strict-Transport-Security")},
		{Name: "Limits what scripts may do (CSP)", OK: has("Content-Security-Policy")},
		{Name: "Can't be framed by other sites", OK: has("X-Frame-Options") || strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors")},
		{Name: "File types aren't guessed", OK: strings.EqualFold(res.Header.Get("X-Content-Type-Options"), "nosniff")},
		{Name: "Hides where visitors came from", OK: has("Referrer-Policy")},
	}
	if cookies := res.Cookies(); len(cookies) > 0 {
		bad := slices.ContainsFunc(cookies, func(c *http.Cookie) bool { return !c.Secure })
		out = append(out, model.Step{Name: "Cookies only over HTTPS", OK: !bad})
	}
	return out
}

func domainSafety(d *model.Dossier) []model.Step {
	has := func(typ, prefix string) bool {
		return slices.ContainsFunc(d.Records, func(r model.Record) bool {
			return r.Type == typ && strings.HasPrefix(strings.ToLower(r.Value), prefix)
		})
	}
	if len(d.Records) == 0 {
		return nil
	}
	return []model.Step{
		{Name: "DNS answers are signed (DNSSEC)", OK: has("DS", "")},
		{Name: "Says who may sign certificates (CAA)", OK: has("CAA", "")},
		{Name: "Says who may send its mail (SPF)", OK: has("TXT", "v=spf1")},
		{Name: "Says what to do with false mail (DMARC)", OK: has("TXT", "v=dmarc1")},
	}
}

type pageLink struct{ host, kind string }

// readHTML reads the HTML: the title, the description, and what it loads from where.
func readHTML(body []byte, base *url.URL, p *model.Page) []pageLink {
	var out []pageLink
	add := func(ref, kind string) {
		if u, err := base.Parse(strings.TrimSpace(ref)); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			out = append(out, pageLink{strings.ToLower(u.Hostname()), kind})
		}
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	inTitle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return out
		case html.TextToken:
			if inTitle && p.Title == "" {
				p.Title = clip(z.Token().Data, 200)
			}
		case html.EndTagToken:
			inTitle = false
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			at := map[string]string{}
			for _, a := range t.Attr {
				at[a.Key] = a.Val
			}
			inTitle = t.Data == "title"
			switch t.Data {
			case "html":
				p.Language = clip(at["lang"], 20)
			case "meta":
				if strings.EqualFold(at["name"], "description") || p.Description == "" && at["property"] == "og:description" {
					p.Description = clip(at["content"], 400)
				}
			case "script":
				if at["src"] != "" {
					add(at["src"], "script")
				}
			case "link":
				switch rel := strings.ToLower(at["rel"]); {
				case strings.Contains(rel, "stylesheet"):
					add(at["href"], "style")
				case strings.Contains(rel, "icon"), strings.Contains(rel, "preload"), strings.Contains(rel, "preconnect"):
					add(at["href"], "other")
				}
			case "img", "source":
				if at["src"] != "" {
					add(at["src"], "image")
				}
			case "iframe":
				if at["src"] != "" {
					add(at["src"], "frame")
				}
			case "video", "audio":
				if at["src"] != "" {
					add(at["src"], "media")
				}
			}
		}
	}
}

func clip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

var (
	generatorRe = regexp.MustCompile(`(?i)<meta[^>]+name=["']generator["'][^>]+content=["']([^"']{2,60})["']`)
	techSigns   = []struct{ name, header, value, body string }{
		{"Cloudflare", "Cf-Ray", "", ""},
		{"ArvanCloud", "Server", "arvancloud", ""},
		{"Fastly", "X-Served-By", "cache-", ""},
		{"Amazon CloudFront", "X-Amz-Cf-Id", "", ""},
		{"Akamai", "Server", "akamai", ""},
		{"Vercel", "X-Vercel-Id", "", ""},
		{"Netlify", "X-Nf-Request-Id", "", ""},
		{"Varnish", "X-Varnish", "", ""},
		{"nginx", "Server", "nginx", ""},
		{"Apache", "Server", "apache", ""},
		{"LiteSpeed", "Server", "litespeed", ""},
		{"Microsoft IIS", "Server", "iis", ""},
		{"Caddy", "Server", "caddy", ""},
		{"PHP", "X-Powered-By", "php", ""},
		{"ASP.NET", "X-Powered-By", "asp.net", ""},
		{"Express", "X-Powered-By", "express", ""},
		{"Next.js", "", "", "/_next/static"},
		{"Nuxt", "", "", "/_nuxt/"},
		{"React", "", "", "data-reactroot"},
		{"Angular", "", "", "ng-version="},
		{"Svelte", "", "", "/_app/immutable"},
		{"Vue", "", "", "data-v-app"},
		{"WordPress", "", "", "/wp-content/"},
		{"Drupal", "", "", "/sites/default/files"},
		{"Joomla", "", "", "/media/jui/"},
		{"Shopify", "", "", "cdn.shopify.com"},
		{"jQuery", "", "", "jquery"},
		{"Bootstrap", "", "", "bootstrap.min"},
		{"Google Analytics", "", "", "googletagmanager.com"},
		{"Google Fonts", "", "", "fonts.googleapis.com"},
		{"Yektanet", "", "", "yektanet"},
		{"Matomo", "", "", "matomo.js"},
		{"reCAPTCHA", "", "", "recaptcha/api"},
		{"hCaptcha", "", "", "hcaptcha.com"},
	}
)

func tech(head http.Header, body []byte) []string {
	var out []string
	if m := generatorRe.FindSubmatch(body); m != nil {
		out = append(out, string(m[1]))
	}
	for _, t := range techSigns {
		v := strings.ToLower(head.Get(t.header))
		if t.header != "" && v != "" && strings.Contains(v, t.value) || t.body != "" && bytes.Contains(body, []byte(t.body)) {
			if !slices.ContainsFunc(out, func(o string) bool { return strings.HasPrefix(o, t.name) }) {
				out = append(out, t.name)
			}
		}
	}
	return out
}
