package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/text"
)

// rows is how many list lines fit.
func (a *app) rows() int {
	used := 4 // tabs, a gap, and the bottom line with a gap
	if a.view == sites || a.view == servers {
		used++ // column names
	}
	if a.view == sites {
		used++ // groups
	}
	return max(a.h-used, 1)
}

func (a *app) View() string {
	if a.w == 0 || a.h < 6 {
		return ""
	}
	w := a.w
	var body []string
	switch {
	case a.help:
		body = a.window(a.helpPage(w))
	case a.detail != "":
		body = a.window(a.detailPage(w))
	case a.item != "":
		body = a.window(a.itemPage(w))
	case a.view == country:
		body = a.countryPage(w)
	case a.view == network:
		body = a.window(a.networkPage(w))
	case a.view == events:
		body = a.eventsPage(w)
	default:
		body = a.sitesPage(w)
	}
	lines := append([]string{a.header(w), ""}, body...)
	for len(lines) < a.h-1 {
		lines = append(lines, "")
	}
	lines = append(lines[:a.h-1], a.footer(w))
	for i, l := range lines {
		lines[i] = fit(l, w)
	}
	return strings.Join(lines, "\n")
}

// window cuts a long page to the screen and keeps the scroll position inside it.
func (a *app) window(lines []string) []string {
	h := a.h - 3
	a.scroll = max(min(a.scroll, len(lines)-h), 0)
	return lines[a.scroll:min(a.scroll+h, len(lines))]
}

func (a *app) header(w int) string {
	l := " "
	for i, n := range viewNames {
		if view(i) == a.view && !a.help {
			l += tab.Render(" " + n + " ")
		} else {
			l += sub.Render(" " + n + " ")
		}
		l += " "
	}
	r := sub.Render(a.c.Where) + " "
	if a.over != nil && a.over.Pulse.State != "" {
		s := a.over.Pulse.State
		r = statusStyle(s).Render(statusMark(s)+" "+text.State(s)) + "  " + r
	}
	return sides(l, r, w)
}

func (a *app) footer(w int) string {
	cursor := accent.Render("█")
	l, r := "", ""
	switch a.in {
	case search:
		l = accent.Render(" / ") + a.buf + cursor
	case yank:
		l = accent.Render(" Group for "+count(len(a.chosen()))+": ") + a.buf + cursor
	case add:
		l = accent.Render(" Add: ") + a.buf + cursor
	case confirm:
		what := a.victims[0]
		if len(a.victims) > 1 {
			what = count(len(a.victims))
		}
		l = red.Render(" Remove " + what + " and the history? y/n")
	default:
		switch {
		case a.err != "":
			l = red.Render(" " + a.err)
		case len(a.busy) > 0:
			for h, what := range a.busy {
				l = yellow.Render(" " + what + " " + h + "…")
				break
			}
		case a.note != "":
			l = accent.Render(" " + a.note)
		case a.visual || len(a.picked) > 0:
			l = accent.Render(" " + count(len(a.picked)))
		case a.detail == "" && a.item == "" && a.query[a.view] != "":
			l = accent.Render(" / " + a.query[a.view])
		}
	}
	if a.detail == "" && a.item == "" && !a.help && a.view != network {
		if n := a.length(); n > 0 {
			r = sub.Render(fmt.Sprintf("%d / %d ", a.cursor[a.view]+1, n))
		}
	}
	return sides(l, r, w)
}

func head(s string) string { return " " + title.Render(s) }

func kv(k, v string) string { return " " + sub.Render(fit(k, 20)) + " " + v }

// ---------- network ----------

func (a *app) networkPage(w int) []string {
	o := a.over
	if o == nil {
		return []string{sub.Render(" …")}
	}
	if o.Pulse.At == 0 {
		return []string{sub.Render(" Nothing measured yet")}
	}
	rng := model.RangeByID(o.Range)
	st := statusStyle(o.Pulse.State)
	out := []string{
		sides(" "+st.Bold(true).Render(statusMark(o.Pulse.State)+" "+text.State(o.Pulse.State))+sub.Render("  for "+text.Span(o.Now-o.Since)), sub.Render(rng.Label)+" ", w),
		sub.Render(" " + strings.TrimSpace(o.Country+"  "+o.Operator)),
		"",
		strings.Repeat(" ", axis) + stateStrip(o.Buckets, w-axis-1),
	}
	dom, intl := make([]float64, len(o.Buckets)), make([]float64, len(o.Buckets))
	for i, b := range o.Buckets {
		dom[i], intl[i] = nan(b.DomRTT), nan(b.IntlRTT)
	}
	graph := func(name string, ok, n int, rtt float64, v []float64, s lipgloss.Style) {
		out = append(out, "", " "+s.Render("■ ")+bold.Render(name)+"  "+text.Ms(rtt)+sub.Render(fmt.Sprintf("  %d of %d", ok, n)))
		out = append(out, area(v, w-1, 4, 0, " ms", func(float64) lipgloss.Style { return s })...)
	}
	graph("Abroad", o.Pulse.IntlOK, o.Pulse.IntlN, o.Pulse.IntlRTT, intl, abroad)
	graph("Inside", o.Pulse.DomOK, o.Pulse.DomN, o.Pulse.DomRTT, dom, inside)
	out = append(out, timeAxis(rng, o.Now, w-1), "")

	left := []string{head("Protocols")}
	stripW := min(24, max((w-3)/2-26, 0))
	for _, p := range o.Protos {
		mark := green.Render("●")
		if !p.OK {
			mark = red.Render("○")
		}
		if p.Known {
			mark = sub.Render("○")
		}
		left = append(left, " "+mark+" "+fit(p.Name, 18)+" "+percentStrip(p.Strip, stripW, p.Known))
	}
	right := []string{head("Sites")}
	for _, scope := range []string{"domestic", "international"} {
		total := 0
		for _, n := range o.Counts[scope] {
			total += n
		}
		if total == 0 {
			continue
		}
		right = append(right, kv(strings.ToUpper(scope[:1])+scope[1:], fmt.Sprint(total)))
		for _, s := range model.Statuses {
			if n := o.Counts[scope][s]; n > 0 {
				right = append(right, "   "+statusStyle(s).Render(statusMark(s))+" "+fit(s, 16)+fmt.Sprintf("%5d", n)+sub.Render(fmt.Sprintf("%6.1f%%", float64(n)*100/float64(total))))
			}
		}
	}
	right = append(right, "", head("Speed"))
	for _, k := range []string{"domestic", "international", "upload"} {
		if s, ok := text.LastSpeed(o.Speeds, k); ok {
			right = append(right, kv(text.SpeedName(k), fmt.Sprintf("%.1f Mbit/s", s.Mbps)))
		}
	}
	if w >= 90 {
		out = append(out, columns(w-1, 2, left, right)...)
	} else {
		out = append(append(append(out, left...), ""), right...)
	}
	out = append(out, "", head("Interruptions"))
	if len(o.Outages) == 0 {
		out = append(out, sub.Render(" none"))
	}
	for i, p := range o.Outages {
		if i == 20 {
			break
		}
		end := p.End
		if end == 0 {
			end = o.Now
		}
		out = append(out, " "+statusStyle(p.Status).Render(statusMark(p.Status)+" "+fit(text.State(p.Status), 24))+fit(when(p.Start, o.Now), 14)+text.Span(end-p.Start))
	}
	return out
}

func nan(v float64) float64 {
	if v <= 0 {
		return math.NaN()
	}
	return v
}

// ---------- sites and servers ----------

func (a *app) sitesPage(w int) []string {
	var out []string
	if a.view == sites {
		l := " "
		for i, g := range a.groups() {
			if i == a.group {
				l += accent.Bold(true).Render(g) + "  "
			} else {
				l += sub.Render(g) + "  "
			}
		}
		out = append(out, l)
	}
	hostW := min(max(w/4, 20), 34)
	wide := w >= 100
	hdr := "    " + fit("Site", hostW) + fit("Status", 14) + fit("24 h", 8) + fit("Latency", 10) + "48 hours"
	right := "by " + sorts[a.sort]
	if a.status > 0 {
		right = model.Statuses[a.status-1] + " only, " + right
	}
	out = append(out, sides(sub.Render(hdr), sub.Render(right)+" ", w))
	list := a.visible()
	if len(list) == 0 {
		switch {
		case a.list == nil:
			return append(out, sub.Render("    …"))
		case a.view == servers:
			return append(out, sub.Render("    No servers of your own yet"))
		}
		return append(out, sub.Render("    Nothing here"))
	}
	stripW := min(48, w-hostW-4-32-1)
	if wide {
		stripW = min(48, w*3/14) // leaves room for the reason
	}
	for i := a.offset[a.view]; i < min(a.offset[a.view]+a.rows(), len(list)); i++ {
		s := list[i]
		mark := "  "
		if a.picked[s.Host] {
			mark = accent.Render("● ")
		}
		st := s.Status
		if st == "" {
			st = "waiting"
		}
		if what := a.busy[s.Host]; what != "" {
			st = what
		}
		name := s.Host
		if s.Mine && a.view == sites {
			name = accent.Render(name)
		}
		line := "  " + mark + fit(name, hostW-1) + " " + siteStyle(s).Render(fit(statusMark(s.Status)+" "+st, 14)) +
			fit(text.Percent(s.Uptime), 8) + fit(text.Ms(s.RTT), 10) + percentStrip(s.Spark, max(stripW, 0), s.Known)
		if extra := w - hostW - 4 - 32 - stripW - 3; wide && extra > 12 {
			line += "  " + sub.Render(fit(s.Detail, extra))
		}
		if i == a.cursor[a.view] {
			line = highlight(line, w)
		}
		out = append(out, line)
	}
	return out
}

// highlight lays a background under a line that already has colours in it.
func highlight(line string, w int) string {
	open, _, _ := strings.Cut(row.Render("x"), "x")
	if open == "" {
		return "▌" + strings.TrimPrefix(line, " ")
	}
	return open + accent.Render("▌") + open + strings.ReplaceAll(fit(strings.TrimPrefix(line, " "), w-1), "\x1b[0m", "\x1b[0m"+open) + "\x1b[0m"
}

// ---------- events ----------

func (a *app) eventsPage(w int) []string {
	var out []string
	now := a.now().Unix()
	if len(a.page.Events) == 0 {
		return []string{sub.Render(" Nothing has changed yet")}
	}
	rows := a.eventRows()
	for i := a.offset[events]; i < min(a.offset[events]+a.rows(), len(rows)); i++ {
		e := *rows[i].e
		if p := rows[i].part; p != nil {
			line := "  " + sub.Render(fit("    "+when(p.At, now), 18)) + fit(p.Name, 30) + " " + fit(p.Detail, max(w-88, 20)) + " " + sub.Render(fit(p.Owner, 24)+" "+p.Now)
			if i == a.cursor[events] {
				line = highlight(line, w)
			}
			out = append(out, line)
			continue
		}
		txt := e.Text
		if len(e.Parts) > 0 {
			mark := " ▸ "
			if a.shown[eventKey(rows[i].e)] {
				mark = " ▾ "
			}
			txt += sub.Render(mark + text.Counts(e.Networks, 3))
			if len(e.Networks) == 0 {
				txt += sub.Render(strings.Join(e.Hosts, ", "))
			}
		}
		to := e.To
		switch e.To {
		case "works", model.Good:
			to = model.Open
		case "blocked":
			to = model.Filtered
		case model.Bad:
			to = model.Unreachable
		case model.Odd:
			to = model.Refused
		}
		line := "  " + sub.Render(fit(when(e.At, now), 14)) + statusStyle(to).Render(statusMark(to)) + " " + txt
		if i == a.cursor[events] {
			line = highlight(line, w)
		}
		out = append(out, line)
	}
	if k := eventKinds[a.kind]; k != "" {
		out[0] = sides(out[0], sub.Render(k+" only")+" ", w)
	}
	return out
}

// ---------- one site ----------

func (a *app) detailPage(w int) []string {
	name := " " + title.Render(a.detail)
	d := a.site
	if d == nil {
		return []string{name, sub.Render(" …")}
	}
	s, now := d.Site, a.now().Unix()
	rng := model.RangeByID(d.Range)
	if s.Mine {
		name += "  " + sub.Render("your own")
	}
	out := []string{sides(name+"  "+sub.Render(strings.Join(s.Groups, ", ")), sub.Render(rng.Label)+" ", w)}
	line := " " + siteStyle(s).Bold(true).Render(statusMark(s.Status)+" "+orWaiting(s.Status))
	if s.Since > 0 {
		line += sub.Render("  for " + text.Span(now-s.Since))
	}
	out = append(out, line+"  "+s.Detail, "")

	up, rtt := make([]float64, len(d.Buckets)), make([]float64, len(d.Buckets))
	for i, b := range d.Buckets {
		up[i], rtt[i] = math.NaN(), nan(b.RTT)
		if b.N > 0 {
			up[i] = b.Up
		}
	}
	out = append(out, " "+bold.Render("Uptime")+"  "+text.Percent(d.Uptime))
	out = append(out, area(up, w-1, 5, 100, "%", func(p float64) lipgloss.Style {
		switch {
		case p >= 99:
			return green
		case p >= 80:
			return yellow
		}
		return red
	})...)
	out = append(out, "", " "+bold.Render("Latency")+"  "+text.Ms(s.RTT))
	out = append(out, area(rtt, w-1, 4, 0, " ms", func(float64) lipgloss.Style { return accent })...)
	out = append(out, timeAxis(rng, now, w-1), "")

	left := []string{head("Last look") + sub.Render("  "+when(s.Checked, now))}
	if d.Report != nil {
		for _, x := range d.Report.Steps {
			mark := green.Render("✓")
			if !x.OK {
				mark = red.Render("✗")
			}
			ms := ""
			if x.Ms > 0 {
				ms = text.Ms(x.Ms)
			}
			left = append(left, " "+mark+" "+fit(x.Name, 24)+fit(ms, 9)+sub.Render(x.Detail))
		}
	}
	right := []string{head("History")}
	for i, p := range d.Periods {
		if i == 12 {
			break
		}
		end := p.End
		if end == 0 {
			end = now
		}
		right = append(right, " "+statusStyle(p.Status).Render(statusMark(p.Status)+" "+fit(p.Status, 13))+fit(when(p.Start, now), 14)+text.Span(end-p.Start))
	}
	if w >= 110 {
		out = append(out, columns(w-1, 2, left, right)...)
	} else {
		out = append(append(append(out, left...), ""), right...)
	}
	out = append(out, "")
	out = append(out, a.dossier(d, w)...)
	if d.Limits == nil {
		if d.Busy || a.busy[a.detail] == "measuring" {
			out = append(out, head("Limits"), sub.Render(" measuring…"))
		}
		return out
	}
	out = append(out, head("Limits")+sub.Render("  "+when(d.Limits.At, now)))
	for _, g := range text.Limits(*d.Limits, now) {
		out = append(out, "", " "+bold.Render(g.Title))
		for _, r := range g.Rows {
			for i, l := range wrap(r[1], w-23) {
				k := r[0]
				if i > 0 {
					k = ""
				}
				out = append(out, kv(k, l))
			}
		}
	}
	return out
}

// dossier shows the sheets, two next to each other where there is room.
func (a *app) dossier(d *model.SiteDetail, w int) []string {
	if d.Dossier == nil {
		if d.Looking || a.busy[a.detail] != "" {
			return []string{head("Everything else"), sub.Render(" looking…"), ""}
		}
		return nil
	}
	sheet := func(s model.Sheet, w int) []string {
		out := []string{head(s.Title)}
		nameW := 20
		for _, r := range s.Rows {
			nameW = min(max(nameW, lipgloss.Width(r.Name)+1), w/3, 34)
		}
		for _, r := range s.Rows {
			mark, value := " ", r.Value
			if r.State != "" {
				mark = itemStyle(r.State).Render(itemMark(r.State))
			}
			room := w - nameW - 5
			lines := wrap(value, room)
			if len(lines) == 1 && r.Note != "" && lipgloss.Width(value)+2+lipgloss.Width(r.Note) <= room {
				lines[0] += "  " + sub.Render(r.Note)
			} else if r.Note != "" {
				lines = lines[:min(len(lines), 8)]
				for _, l := range wrap(r.Note, room) {
					lines = append(lines, sub.Render(l))
				}
			}
			for i, l := range lines {
				if i == 0 {
					out = append(out, " "+mark+" "+fit(r.Name, nameW)+" "+l)
				} else if i < 12 {
					out = append(out, strings.Repeat(" ", nameW+4)+l)
				}
			}
		}
		return append(out, "")
	}
	var out []string
	if w < 130 {
		for _, s := range d.Sheets {
			out = append(out, sheet(s, w)...)
		}
	} else {
		var l, r []string // the shorter side gets the next one
		cw := (w - 3) / 2
		for _, s := range d.Sheets {
			if len(l) <= len(r) {
				l = append(l, sheet(s, cw)...)
			} else {
				r = append(r, sheet(s, cw)...)
			}
		}
		out = columns(w-1, 2, l, r)
	}
	if len(d.Near) > 0 {
		var hosts []string
		for _, s := range d.Near {
			hosts = append(hosts, s.Host)
		}
		out = append(out, head(fmt.Sprintf("Also on %s's network", d.Site.Owner)))
		for _, l := range wrap(strings.Join(hosts, "  "), w-3) {
			out = append(out, " "+l)
		}
		out = append(out, "")
	}
	if len(d.Events) > 0 {
		out = append(out, head("What changed"))
		for i, e := range d.Events {
			if i == 15 {
				break
			}
			out = append(out, " "+sub.Render(fit(when(e.At, a.now().Unix()), 14))+e.Text)
		}
		out = append(out, "")
	}
	return out
}

// ---------- the country ----------

func itemStyle(state string) lipgloss.Style {
	switch state {
	case model.Good:
		return green
	case model.Odd:
		return yellow
	case model.Bad:
		return red
	}
	return sub
}

func itemMark(state string) string {
	switch state {
	case model.Good:
		return "●"
	case model.Odd:
		return "▲"
	case model.Bad:
		return "○"
	case model.Known:
		return "◌"
	}
	return "·"
}

func amount(it model.Item) string {
	if it.Value <= 0 {
		return "–"
	}
	return text.Amount(it.Value, it.Unit)
}

func (a *app) countryPage(w int) []string {
	list := a.landRows()
	switch {
	case a.land == nil:
		return []string{sub.Render("    …")}
	case len(list) == 0 && len(a.land.Groups) > 0:
		return []string{sub.Render("    Nothing here")}
	case len(list) == 0:
		return []string{sub.Render("    Nothing measured yet")}
	}
	nameW := min(max(w/4, 24), 36)
	stripW := min(48, max(w-nameW-26, 0))
	if w >= 110 {
		stripW = min(48, w/5)
	}
	var out []string
	for i := a.offset[country]; i < min(a.offset[country]+a.rows(), len(list)); i++ {
		r := list[i]
		line := "  " + title.Render(r.head)
		if r.head == "" {
			it := r.it
			line = "    " + itemStyle(it.State).Render(itemMark(it.State)) + " " + fit(it.Name, nameW-1) + " " + fit(amount(it), 18) + valueStrip(it.Line, stripW)
			if extra := w - nameW - 26 - stripW - 2; extra > 14 {
				note := it.Detail
				if note == "" {
					note = it.Note
				}
				line += "  " + sub.Render(fit(note, extra))
			}
		}
		if i == a.cursor[country] {
			line = highlight(line, w)
		}
		out = append(out, line)
	}
	return out
}

// valueStrip draws values between their own lowest and highest.
func valueStrip(v []float64, w int) string {
	lo, hi := math.Inf(1), 0.0
	for _, x := range v {
		if x >= 0 {
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	// a wobble of a few percent isn't a mountain range
	if mid, half := (lo+hi)/2, hi*0.2; hi-lo < 2*half {
		lo, hi = mid-half, mid+half
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	var out strings.Builder
	spread(len(v), w, func(_, from, to int) {
		sum, n := 0.0, 0
		for _, x := range v[from:to] {
			if x >= 0 {
				sum, n = sum+x, n+1
			}
		}
		if n == 0 {
			out.WriteString(faint.Render("·"))
			return
		}
		i := len(blocks) - 1
		if hi > lo {
			i = int((sum/float64(n) - lo) / (hi - lo) * float64(len(blocks)-1))
		}
		out.WriteString(accent.Render(string(blocks[max(i, 0)])))
	})
	return out.String()
}

func (a *app) itemPage(w int) []string {
	g := a.sig
	if g == nil {
		return []string{sub.Render(" …")}
	}
	it, now, rng := g.Item, a.now().Unix(), model.RangeByID(g.Range)
	line := " " + itemStyle(it.State).Bold(true).Render(itemMark(it.State)+" "+text.StateWord(it.State))
	if it.Since > 0 {
		line += sub.Render("  for " + text.Span(now-it.Since))
	}
	out := []string{sides(" "+title.Render(it.Name)+"  "+sub.Render(model.GroupName(it.Group)), sub.Render(rng.Label)+" ", w), line + "  " + it.Detail, ""}
	if it.Value > 0 {
		out = append(out, kv("Now", text.Amount(it.Value, it.Unit)))
	}
	if it.Usual > 0 {
		out = append(out, kv("Usually", text.Amount(it.Usual, it.Unit)))
	}
	if it.Note != "" {
		out = append(out, kv("About", it.Note))
	}
	out = append(out, kv("Measured", when(it.At, now)))
	n := int(rng.Len / rng.Step)
	first := (now/rng.Step - int64(n) + 1) * rng.Step
	for _, x := range g.Series {
		var gaps []int64
		for k := 1; k < len(x.Points); k++ {
			gaps = append(gaps, x.Points[k].T-x.Points[k-1].T)
		}
		slices.Sort(gaps)
		every := rng.Step
		if len(gaps) > 0 {
			every = gaps[len(gaps)/2]
		}
		v := make([]float64, n)
		for i := range v {
			v[i] = math.NaN()
		}
		for k, p := range x.Points {
			i := int((p.T - first) / rng.Step)
			if i >= 0 && i < n {
				v[i] = p.V
			}
			// some are measured less often than the graph has places: the value holds until the next one
			if k > 0 && p.T-x.Points[k-1].T <= 4*every {
				for j := max(int((x.Points[k-1].T-first)/rng.Step)+1, 0); j < min(i, n); j++ {
					v[j] = x.Points[k-1].V
				}
			}
		}
		out = append(out, "", " "+bold.Render(x.Name)+"  "+sub.Render(x.Unit))
		out = append(out, area(v, w-1, 6, 0, "", func(float64) lipgloss.Style { return accent })...)
	}
	if len(g.Series) > 0 {
		out = append(out, timeAxis(rng, now, w-1))
	}
	if len(it.Hops) > 0 {
		out = append(out, "", head("Router by router"))
		for _, h := range it.Hops {
			ip, ms := h.IP, ""
			if ip == "" {
				ip = sub.Render("silent")
			}
			if h.MS > 0 {
				ms = text.Ms(h.MS)
			}
			out = append(out, " "+sub.Render(fit(fmt.Sprint(h.N), 4))+fit(ip, 18)+fit(ms, 10)+h.Name+"  "+sub.Render(h.CC))
		}
	}
	return out
}

func orWaiting(s string) string {
	if s == "" {
		return "waiting"
	}
	return s
}

// wrap breaks a text at spaces.
func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		for r := []rune(word); len(r) > max(w, 10); r = []rune(word) { // a fingerprint or a long address
			if line != "" {
				out, line = append(out, line), ""
			}
			out, word = append(out, string(r[:max(w, 10)])), string(r[max(w, 10):])
		}
		if line != "" && lipgloss.Width(line)+1+lipgloss.Width(word) > max(w, 10) {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return append(out, line)
}

// ---------- keys, on request only ----------

var helpSections = []struct {
	title string
	rows  [][2]string
}{
	{"Everywhere", [][2]string{{"1 2 3 4 5", "Network, country, sites, servers, events"}, {"j k", "Down, up"}, {"Ctrl+D Ctrl+U", "Half a page"}, {"gg G", "Top, bottom"},
		{"d D", "Longer, shorter time range"}, {"r", "Refresh, or check the site now"}, {"Ctrl+/ ?", "This card"}, {"q", "Quit"}}},
	{"Sites and servers", [][2]string{{"Enter l", "Open"}, {"/", "Search"}, {"Tab Shift+Tab", "Next, previous group"}, {"f", "Only one status"}, {"s", "Sort"},
		{"v Space", "Select a range, select one"}, {"y", "Put in a group"}, {"x", "Take out of the group, or remove"}, {"a", "Add"}}},
	{"One site", [][2]string{{"Esc h", "Back"}, {"I", "Find out everything again"}, {"L", "Measure the limits"}, {"m", "Mark as your own server"}}},
	{"Country and events", [][2]string{{"f", "Only what is odd, only one kind"}, {"/", "Search"}, {"Enter", "Open"}}},
	{"What the words mean", text.Meaning[:]},
}

func (a *app) helpPage(w int) []string {
	blocks := make([][]string, 0, len(helpSections))
	for _, s := range helpSections {
		b := []string{head(s.title)}
		for _, r := range s.rows {
			b = append(b, " "+accent.Render(fit(r[0], 15))+" "+r[1])
		}
		blocks = append(blocks, append(b, ""))
	}
	if w >= 100 {
		return append(append(columns(w-1, 3, blocks[0], blocks[1]), columns(w-1, 3, blocks[2], blocks[3])...), blocks[4]...)
	}
	var out []string
	for _, b := range blocks {
		out = append(out, b...)
	}
	return out
}
