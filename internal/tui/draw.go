package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/hamwynp/nscli/internal/model"
)

// The accent is the terminal's own colour 153, a light blue unless the terminal's theme changes it.
var (
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("153"))
	sub    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#8b93a7", Light: "#5c657b"})
	faint  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#454b5c", Light: "#c3c8d4"})
	green  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#a6da95", Light: "#3d8a35"})
	yellow = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#eed49f", Light: "#b57a00"})
	orange = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#f5a97f", Light: "#b4530a"})
	red    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#ed8796", Light: "#c22f4a"})
	inside = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#5b9bea", Light: "#1a68c7"})
	abroad = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#c98a3a", Light: "#b57a00"})
	bold   = lipgloss.NewStyle().Bold(true)
	title  = accent.Bold(true)
	tab    = lipgloss.NewStyle().Background(lipgloss.Color("153")).Foreground(lipgloss.Color("#11131a")).Bold(true)
	row    = lipgloss.NewStyle().Background(lipgloss.AdaptiveColor{Dark: "#2a2f3d", Light: "#e3e7f0"})
)

func statusStyle(s string) lipgloss.Style {
	switch s {
	case model.Open, model.Online:
		return green
	case model.Refused, model.Limited:
		return yellow
	case model.Filtered, model.National:
		return orange
	case model.Unreachable, model.Offline:
		return red
	}
	return sub
}

// siteStyle leaves the colours to what changed: a site that is blocked as ever is grey.
func siteStyle(s model.Site) lipgloss.Style {
	if s.Known {
		return sub
	}
	return statusStyle(s.Status)
}

// statusMark differs in shape too, for eyes that don't tell the colours apart.
func statusMark(s string) string {
	switch s {
	case model.Open, model.Online:
		return "●"
	case model.Refused, model.Limited:
		return "▲"
	case model.Filtered, model.National:
		return "◆"
	case model.Unreachable, model.Offline:
		return "○"
	}
	return "·"
}

// fit cuts or fills s to exactly w cells, colours included.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	n := ansi.StringWidth(s)
	if n > w {
		return ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-n)
}

// sides puts one text at the left edge and one at the right.
func sides(l, r string, w int) string {
	gap := w - ansi.StringWidth(l) - ansi.StringWidth(r)
	if gap < 1 {
		return fit(l, w)
	}
	return l + strings.Repeat(" ", gap) + r
}

// columns sets blocks next to each other.
func columns(w, gap int, blocks ...[]string) []string {
	cw := (w - gap*(len(blocks)-1)) / len(blocks)
	h := 0
	for _, b := range blocks {
		h = max(h, len(b))
	}
	out := make([]string, h)
	for y := range out {
		for i, b := range blocks {
			cell := ""
			if y < len(b) {
				cell = b[y]
			}
			if i > 0 {
				out[y] += strings.Repeat(" ", gap)
			}
			out[y] += fit(cell, cw)
		}
	}
	return out
}

// spread fits n slices into w columns: f gets the slices a column covers.
func spread(n, w int, f func(col, from, to int)) {
	if n == 0 {
		return
	}
	for c := range w {
		from := c * n / w
		f(c, from, max((c+1)*n/w, from+1))
	}
}

func worse(s string) int {
	switch s {
	case model.Online:
		return 1
	case model.Limited:
		return 2
	case model.National:
		return 3
	case model.Offline:
		return 4
	}
	return 0
}

// stateStrip is one line coloured by the worst state in each slice.
func stateStrip(b []model.NetBucket, w int) string {
	var out strings.Builder
	spread(len(b), w, func(_, from, to int) {
		s := ""
		for _, x := range b[from:to] {
			if worse(x.State) > worse(s) {
				s = x.State
			}
		}
		if s == "" {
			out.WriteString(faint.Render("·"))
			return
		}
		out.WriteString(statusStyle(s).Render([]string{"", "█", "▓", "▒", "░"}[worse(s)]))
	})
	return out.String()
}

// percentStrip draws values of 0 to 100, -1 meaning no data.
func percentStrip(v []int, w int, known bool) string {
	var out strings.Builder
	spread(len(v), w, func(_, from, to int) {
		sum, n := 0, 0
		for _, x := range v[from:to] {
			if x >= 0 {
				sum, n = sum+x, n+1
			}
		}
		if n == 0 {
			out.WriteString(faint.Render("·"))
			return
		}
		p := sum / n
		switch {
		case p >= 99:
			out.WriteString(green.Render("▆"))
		case p >= 80:
			out.WriteString(yellow.Render("▅"))
		case p > 0:
			out.WriteString(orange.Render("▃"))
		case known:
			out.WriteString(faint.Render("▁"))
		default:
			out.WriteString(red.Render("▁"))
		}
	})
	return out.String()
}

const axis = 8

// area draws a filled curve of h rows with its scale on the left. NaN leaves a gap.
func area(v []float64, w, h int, top float64, unit string, paint func(float64) lipgloss.Style) []string {
	if top <= 0 {
		for _, x := range v {
			if x > top {
				top = x
			}
		}
		top = nice(top)
	}
	cols := make([]float64, max(w-axis, 1))
	spread(len(v), len(cols), func(c, from, to int) {
		sum, n := 0.0, 0
		for _, x := range v[from:to] {
			if !math.IsNaN(x) {
				sum, n = sum+x, n+1
			}
		}
		cols[c] = math.NaN()
		if n > 0 {
			cols[c] = sum / float64(n)
		}
	})
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	out := make([]string, h)
	for y := range out {
		label := ""
		switch y {
		case 0:
			label = fmt.Sprintf("%.0f%s", top, unit)
		case h - 1:
			label = "0"
		}
		var b strings.Builder
		b.WriteString(sub.Render(fmt.Sprintf("%*s ", axis-1, label)))
		for _, x := range cols {
			if math.IsNaN(x) {
				if y == h-1 {
					b.WriteString(faint.Render("·"))
				} else {
					b.WriteByte(' ')
				}
				continue
			}
			level := x/top*float64(h*8) - float64((h-1-y)*8)
			i := int(math.Round(min(max(level, 0), 8)))
			if y == h-1 && i == 0 {
				i = 1
			}
			if i == 0 {
				b.WriteByte(' ')
				continue
			}
			b.WriteString(paint(x).Render(string(blocks[i])))
		}
		out[y] = b.String()
	}
	return out
}

// nice rounds a scale up to 1, 2 or 5 times a power of ten.
func nice(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 5, 10} {
		if v <= m*p {
			return m * p
		}
	}
	return v
}

// timeAxis writes up to six times under a graph.
func timeAxis(r model.Range, now int64, w int) string {
	form := "15:04"
	switch {
	case r.Len > 100*86400:
		form = "Jan 06"
	case r.Len > 8*86400:
		form = "Jan 2"
	case r.Len > 86400:
		form = "Mon 15:04"
	}
	width := max(w-axis, 1)
	n := min(6, max(width/14, 1))
	line := []rune(strings.Repeat(" ", width+1))
	for i := range n {
		at := i * width / n
		s := []rune(time.Unix(now-r.Len+r.Len*int64(at)/int64(width), 0).Format(form))
		if at+len(s) <= len(line) {
			copy(line[at:], s)
		}
	}
	return strings.Repeat(" ", axis) + sub.Render(strings.TrimRight(string(line), " "))
}

func when(at, now int64) string {
	t, n := time.Unix(at, 0), time.Unix(now, 0)
	switch {
	case t.YearDay() == n.YearDay() && t.Year() == n.Year():
		return t.Format("15:04")
	case now-at < 300*86400:
		return t.Format("Jan 2 15:04")
	}
	return t.Format("2006-01-02")
}
