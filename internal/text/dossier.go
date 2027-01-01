package text

import (
	"fmt"
	"strings"
	"time"

	"github.com/hamwynp/nscli/internal/engine"
	"github.com/hamwynp/nscli/internal/model"
)

// StateWord says how a watched thing is doing.
func StateWord(s string) string {
	switch s {
	case model.Good:
		return "as usual"
	case model.Odd:
		return "odd"
	case model.Bad:
		return "bad"
	case model.Known:
		return "limited, as usual"
	}
	return "not judged yet"
}

func Amount(v float64, unit string) string { return engine.Amount(v, unit) }

// Meaning explains the words the app uses for a site, for the help card.
var Meaning = [][2]string{
	{model.Open, "It loads"},
	{model.Filtered, "The network in between blocks it: a false DNS answer, a cut connection or a block page"},
	{model.Refused, "It answers, but turns Iranian addresses away"},
	{model.Unreachable, "No answer, and nothing that proves it is blocked"},
}

func dayOf(t int64) string {
	if t == 0 {
		return ""
	}
	return time.Unix(t, 0).UTC().Format("2006-01-02")
}

func until(t, now int64) string {
	switch {
	case t == 0:
		return ""
	case t < now:
		return dayOf(t) + ", over"
	}
	return fmt.Sprintf("%s, %d days", dayOf(t), (t-now)/86400)
}

// Dossier puts everything known about a site into words.
func Dossier(d model.Dossier, now int64) []model.Sheet {
	var out []model.Sheet
	var rows []model.Row
	add := func(name, value, note, state string) {
		if value != "" {
			rows = append(rows, model.Row{Name: name, Value: value, Note: note, State: state})
		}
	}
	end := func(id, title string) {
		if len(rows) > 0 {
			out = append(out, model.Sheet{ID: id, Title: title, Rows: rows})
		}
		rows = nil
	}
	join := func(l ...string) string {
		var have []string
		for _, s := range l {
			if s != "" {
				have = append(have, s)
			}
		}
		return strings.Join(have, ", ")
	}
	yes := func(ok bool) string {
		if ok {
			return model.Good
		}
		return model.Odd
	}

	for _, a := range d.Addresses {
		route, state := "", ""
		switch a.RPKI {
		case "valid":
			route = "route is signed"
		case "":
		case "unknown":
			route = "route isn't signed"
		default:
			route, state = "route contradicts its signature", model.Bad
		}
		seen := ""
		if a.Seen > 0 {
			seen = fmt.Sprintf("%d%% of the world's big routers know it", a.Seen)
			if a.Seen < 80 {
				state = model.Odd
			}
		}
		as := ""
		if a.AS > 0 {
			as = fmt.Sprintf("AS%d", a.AS)
		}
		abuse := ""
		if a.Abuse != "" {
			abuse = "complaints to " + a.Abuse
		}
		owner := a.Owner
		if owner == "" {
			owner = "Owner unknown"
		}
		note := join(as, a.City, a.Country, a.Name, a.Prefix, route, seen, abuse)
		if last := len(rows) - 1; last >= 0 && rows[last].Name == owner && rows[last].Note == note && rows[last].State == state {
			rows[last].Value += ", " + a.IP // eight addresses of one network are one line
			continue
		}
		add(owner, a.IP, note, state)
	}
	end("addresses", "Where it lives")

	if r := d.Registration; r != nil {
		add("Domain", r.Domain, "", "")
		add("Registrar", r.Registrar, "", "")
		add("Holder", r.Holder, "", "")
		add("Registered", dayOf(r.Created), "", "")
		add("Last changed", dayOf(r.Changed), "", "")
		state := ""
		if r.Until > 0 && r.Until-now < 30*86400 {
			state = model.Odd
		}
		add("Ends", until(r.Until, now), "", state)
		add("Name servers", strings.Join(r.NS, ", "), "", "")
		add("State", strings.Join(r.State, ", "), "", "")
		end("registration", "Registration")
	}

	for i, c := range d.Certs {
		name := "Signed by"
		if i == 0 {
			name = "Certificate"
		}
		state := ""
		if c.Problem != "" {
			state = model.Bad
		} else if c.Until-now < 14*86400 {
			state = model.Odd
		}
		who := ""
		if c.Issuer != "" {
			who = "from " + c.Issuer
		}
		add(name, join(c.Name, who), join(dayOf(c.From)+" to "+until(c.Until, now), c.Key, c.Sig, c.Problem), state)
		if i == 0 {
			add("Valid for", list(c.Names, 12), "", "")
			add("Serial", c.Serial, "", "")
			add("SHA-256", c.SHA256, "", "")
		}
	}
	add("Encryption", d.TLS, "", "")
	end("certificate", "Certificate")

	if p := d.Page; p != nil {
		add("Title", p.Title, "", "")
		add("Description", p.Description, "", "")
		for i, v := range p.Visits {
			name := "Then"
			if i == 0 {
				name = "Opens"
			}
			add(name, v.URL, fmt.Sprintf("%d in %s", v.Code, Ms(v.MS)), "")
		}
		add("Size", size(p.Bytes), "without images and scripts", "")
		var took []string
		for _, t := range []struct {
			name string
			v    float64
		}{{"DNS", p.DNS}, {"connection", p.Connect}, {"encryption", p.Secure}, {"first byte", p.First}, {"all of it", p.Total}} {
			if t.v > 0 {
				took = append(took, t.name+" "+Ms(t.v))
			}
		}
		add("Took", strings.Join(took, ", "), "", "")
		add("HTTP version", p.HTTP, "", "")
		add("Language", p.Language, "", "")
		add("Made with", strings.Join(p.Tech, ", "), "", "")
		add("Files for robots", strings.Join(p.Files, ", "), "", "")
		end("page", "Page")
		for _, n := range p.Needs {
			state := model.Good
			if n.Status != model.Open {
				state = model.Bad
			}
			add(n.Host, n.Status, join(strings.Join(n.Kinds, ", "), n.Detail), state)
		}
		end("needs", "Loads parts from")
		for _, s := range p.Safety {
			word := "yes"
			if !s.OK {
				word = "no"
			}
			add(s.Name, word, "", yes(s.OK))
		}
		end("safety", "Protection")
		for _, h := range p.Headers {
			add(h.Name, h.Value, "", "")
		}
		end("headers", "Headers")
	}

	for _, a := range d.Answers {
		where := "abroad"
		if a.Inside {
			where = "inside"
		}
		value, state, note := strings.Join(a.IPs, ", "), model.Good, ""
		switch a.Verdict {
		case "false":
			state, note = model.Bad, "false"
			if a.Injected {
				note = "false, put in on the way"
			}
		case "restricted":
			state, note = model.Odd, "the restricted version"
		case "none":
			value, state = "no address", model.Odd
		case "silent":
			value, state = "no answer", model.Odd
		}
		ms := ""
		if a.MS > 0 {
			ms = Ms(a.MS)
		}
		add(a.Server, value, join(note, ms, where), state)
	}
	end("answers", "What DNS servers say")
	for _, r := range d.Records {
		name := r.Type
		if r.Name != "" && r.Name != d.Host {
			name += " " + r.Name
		}
		kept := "kept for " + Span(int64(r.TTL))
		if last := len(rows) - 1; last >= 0 && rows[last].Name == name && rows[last].Note == kept && (r.Type == "A" || r.Type == "AAAA" || r.Type == "NS") {
			rows[last].Value += ", " + strings.TrimSuffix(r.Value, ".")
			continue
		}
		add(name, strings.TrimSuffix(r.Value, "."), kept, "")
	}
	end("records", "DNS records")

	for _, h := range d.Path {
		value := h.IP
		if value == "" {
			value = "silent"
		}
		ms, as := "", ""
		if h.MS > 0 {
			ms = Ms(h.MS)
		}
		if h.AS > 0 {
			as = fmt.Sprintf("AS%d", h.AS)
		}
		add(fmt.Sprint(h.N), value, join(h.Name, as, h.CC, ms), "")
	}
	end("path", "The way there")

	for _, p := range d.Providers {
		name := p.Name
		if name == "" {
			name = "AS" + p.Key
		}
		tried := p.OK + p.Blocked
		if tried == 0 {
			continue
		}
		state := model.Good
		switch {
		case p.Blocked*100 >= tried*60:
			state = model.Bad
		case p.Blocked*100 >= tried*20:
			state = model.Odd
		}
		add(name, fmt.Sprintf("signs of blocking in %d of %d tests", p.Blocked, tried), "", state)
	}
	end("providers", "On other providers, last 30 days")

	if len(d.Names) > 0 {
		add(fmt.Sprintf("%d names", len(d.Names)), strings.Join(d.Names, ", "), "", "")
		end("names", "Other names of the domain")
	}
	if len(d.Missing) > 0 {
		add("Not found out", strings.Join(d.Missing, ", "), "", model.Odd)
		end("missing", "Gaps")
	}
	return out
}

func list(l []string, most int) string {
	if len(l) > most {
		return strings.Join(l[:most], ", ") + fmt.Sprintf(" and %d more", len(l)-most)
	}
	return strings.Join(l, ", ")
}

func size(n int) string {
	switch {
	case n == 0:
		return ""
	case n < 1<<10:
		return fmt.Sprint(n, " bytes")
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
