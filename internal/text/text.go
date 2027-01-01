// Package text is the wording the CLI and the TUI share.
package text

import (
	"fmt"
	"strings"
	"time"

	"github.com/hamwynp/nscli/internal/engine"
	"github.com/hamwynp/nscli/internal/model"
)

func Span(s int64) string { return engine.Span(s) }

func State(s string) string {
	switch s {
	case model.Online:
		return "Online"
	case model.Limited:
		return "Limited"
	case model.National:
		return "National network only"
	case model.Offline:
		return "Offline"
	}
	return "No data"
}

func Ms(v float64) string {
	switch {
	case v <= 0:
		return "–"
	case v < 10:
		return fmt.Sprintf("%.1f ms", v)
	case v < 10000:
		return fmt.Sprintf("%.0f ms", v)
	}
	return fmt.Sprintf("%.0f s", v/1000)
}

// Percent leaves the decimals off where they say nothing, and never rounds up to 100.
func Percent(v float64) string {
	switch {
	case v < 0:
		return "–"
	case v == 0 || v >= 100:
		return fmt.Sprintf("%.0f%%", v)
	case v > 99.9:
		return "99.9%"
	}
	return fmt.Sprintf("%.1f%%", v)
}

func Mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}

func SpeedName(kind string) string {
	switch kind {
	case "domestic":
		return "Download, inside"
	case "international":
		return "Download, abroad"
	}
	return "Upload"
}

func LastSpeed(l []model.Speed, kind string) (model.Speed, bool) {
	for i := len(l) - 1; i >= 0; i-- {
		if l[i].Kind == kind {
			return l[i], true
		}
	}
	return model.Speed{}, false
}

func Bytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%d GB", n>>30)
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", n>>10)
}

// Group is a titled list of name and value.
type Group struct {
	Title string
	Rows  [][2]string
}

// Limits puts a measurement into words, leaving out what wasn't measured.
func Limits(l model.Limits, now int64) []Group {
	var groups []Group
	var rows [][2]string
	add := func(name, value string) {
		if value != "" {
			rows = append(rows, [2]string{name, value})
		}
	}
	end := func(title string) {
		if len(rows) > 0 {
			groups = append(groups, Group{title, rows})
		}
		rows = nil
	}
	num := func(n int, unit string, capped bool) string {
		if n == 0 {
			return ""
		}
		if capped {
			return fmt.Sprintf("%d%s or more", n, unit)
		}
		return fmt.Sprintf("%d%s", n, unit)
	}
	size := func(n int64, capped bool) string {
		if n == 0 {
			return ""
		}
		if capped {
			return Bytes(n) + " or more"
		}
		return Bytes(n)
	}
	until := func(t int64) string {
		if t == 0 {
			return ""
		}
		days := (t - now) / 86400
		if t < now {
			return time.Unix(t, 0).Format("2006-01-02") + ", over"
		}
		return fmt.Sprintf("%s, %d days", time.Unix(t, 0).Format("2006-01-02"), days)
	}
	list := func(l []string) string {
		if len(l) > 6 {
			return strings.Join(l[:6], ", ") + fmt.Sprintf(" and %d more", len(l)-6)
		}
		return strings.Join(l, ", ")
	}

	if l.Full {
		rate := num(l.MaxRate, " per second", l.RateCap)
		if l.RateNote != "" {
			if rate == "" {
				rate = "below 2 per second"
			}
			rate += " (" + l.RateNote + ")"
		}
		add("Requests", rate)
		add("Connections at once", num(l.MaxConns, "", l.ConnsCap))
		add("Request header", size(int64(l.MaxHeader), l.HeaderCap))
		add("Upload", size(l.MaxBody, l.BodyCap))
		end("Load")
	}
	if l.PingOK {
		add("Ping", fmt.Sprintf("%s (%s to %s), jitter %s", Ms(l.RTTAvg), Ms(l.RTTMin), Ms(l.RTTMax), Ms(l.Jitter)))
		add("Loss", fmt.Sprintf("%.0f%%", l.Loss))
		add("Largest packet", num(l.MTU, " bytes", false))
		if l.MinPingMs > 0 {
			add("Fastest ping", fmt.Sprintf("every %.0f ms", l.MinPingMs))
		}
	} else {
		add("Ping", "no answer")
	}
	var ports []string
	for _, p := range l.Ports {
		s := fmt.Sprintf("%d %s", p.Port, p.Name)
		if p.Banner != "" {
			s += " (" + p.Banner + ")"
		}
		ports = append(ports, s)
	}
	if len(ports) == 0 {
		ports = []string{"none found"}
	}
	add("Open ports", strings.Join(ports, ", "))
	addr := l.IP
	if l.RDNS != "" {
		addr += " (" + l.RDNS + ")"
	}
	add("Address", addr)
	end("Server")

	if l.HTTPStatus > 0 {
		add("Answer", fmt.Sprintf("%d in %s", l.HTTPStatus, Ms(l.TTFB)))
		add("Software", l.Server)
		v := "HTTP/1.1"
		if l.HTTP2 {
			v += ", HTTP/2"
		}
		if l.HTTP3 {
			v += ", HTTP/3"
		}
		add("Versions", v)
		if l.Gzip == "" {
			add("Compression", "none")
		}
		add("Compression", l.Gzip)
		if len(l.TLSVersions) > 0 {
			yes := map[bool]string{true: "yes", false: "no"}
			add("Sends HTTP to HTTPS", yes[l.ToHTTPS])
			add("HSTS", yes[l.HSTS])
		}
		end("Web")
	}
	add("Ends", until(l.CertExpires))
	add("Problem", l.CertProblem)
	add("From", l.CertIssuer)
	add("For", list(l.CertNames))
	add("TLS", list(l.TLSVersions))
	end("Certificate")
	if l.Domain != "" {
		add("Name", l.Domain)
		add("Registered until", until(l.DomainUntil))
		add("Registrar", l.Registrar)
		add("Name servers", list(l.NS))
		add("Addresses", list(append(append([]string{}, l.A...), l.AAAA...)))
		if l.TTL > 0 {
			add("Kept by DNS for", Span(int64(l.TTL)))
		}
		if len(l.MX) > 0 {
			add("Mail", list(l.MX))
			var have []string
			if l.SPF {
				have = append(have, "SPF")
			}
			if l.DMARC {
				have = append(have, "DMARC")
			}
			if len(have) == 0 {
				have = []string{"none"}
			}
			add("Mail protection", strings.Join(have, ", "))
		}
		end("Domain")
	}
	return groups
}
