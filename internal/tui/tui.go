package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hamwynp/nscli/internal/daemon"
	"github.com/hamwynp/nscli/internal/history"
	"github.com/hamwynp/nscli/internal/scanner"
)

// ─── constants ───────────────────────────────────────────────────────────────

const (
	pingInterval    = 10 * time.Second
	histLoadLimit   = 52_000 // ~6 days at 10-second intervals, fine in RAM
	listHeaderLines = 4      // title + blank + column-header + separator
)

// ─── period selector ─────────────────────────────────────────────────────────

type period int

const (
	periodDay period = iota
	periodWeek
	periodMonth
	periodYear
)

func (p period) Duration() time.Duration {
	switch p {
	case periodWeek:
		return 7 * 24 * time.Hour
	case periodMonth:
		return 30 * 24 * time.Hour
	case periodYear:
		return 365 * 24 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func (p period) Label() string {
	switch p {
	case periodWeek:
		return "Last 7 days"
	case periodMonth:
		return "Last 30 days"
	case periodYear:
		return "Last 365 days"
	default:
		return "Last 24 hours"
	}
}

func (p period) Next() period { return (p + 1) % 4 }

func (p period) TimeFmt(t time.Time) string {
	switch p {
	case periodWeek:
		return t.Format("Mon 15h")
	case periodMonth:
		return t.Format("Jan 02")
	case periodYear:
		return t.Format("Jan '06")
	default:
		return t.Format("15:04")
	}
}

// ─── messages ────────────────────────────────────────────────────────────────

type tickMsg time.Time

type pingMsg struct {
	host   string
	result scanner.PingResult
}

type scanMsg struct {
	host       string
	ports      []scanner.PortResult
	maxPktSize int
	minPingInt time.Duration
	info       scanner.GeneralInfo
}

type histLoadMsg struct {
	host    string
	records []history.Record
}

type histReloadMsg struct {
	data map[string][]history.Record
}

// ─── per-host state ───────────────────────────────────────────────────────────

type hostState struct {
	alive       bool
	avgRTT      time.Duration
	minRTT      time.Duration
	maxRTT      time.Duration
	lossRate    float64
	records     []history.Record // all loaded history + live pings
	ports       []scanner.PortResult
	maxPktSize  int
	minPingInt  time.Duration
	info        scanner.GeneralInfo
	lastPing    time.Time
	lastScan    time.Time
	pinging     bool
	scanning    bool
	initialized bool
}

// ─── view state ──────────────────────────────────────────────────────────────

type view int

const (
	viewList view = iota
	viewDetail
)

// ─── model ───────────────────────────────────────────────────────────────────

type model struct {
	hosts         []string
	states        map[string]*hostState
	cursor        int
	offset        int
	currentView   view
	detailPeriod  period
	daemonRunning bool
	width         int
	height        int
	ready         bool
}

func newModel(hosts []string) model {
	states := make(map[string]*hostState, len(hosts))
	for _, h := range hosts {
		states[h] = &hostState{}
	}
	_, dr := daemon.IsRunning()
	return model{
		hosts:         hosts,
		states:        states,
		daemonRunning: dr,
	}
}

// ─── init ────────────────────────────────────────────────────────────────────

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	for _, h := range m.hosts {
		h := h
		cmds = append(cmds, loadHistCmd(h))
		if !m.daemonRunning {
			m.states[h].pinging = true
			cmds = append(cmds, pingCmd(h))
		}
	}
	return tea.Batch(cmds...)
}

// ─── update ───────────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		m.clampOffset()
		return m, nil

	case tickMsg:
		cmds := []tea.Cmd{tick()}
		if m.daemonRunning {
			_, m.daemonRunning = daemon.IsRunning()
			cmds = append(cmds, reloadHistCmd(m.hosts))
		} else {
			for _, h := range m.hosts {
				h := h
				s := m.states[h]
				if !s.pinging {
					s.pinging = true
					cmds = append(cmds, pingCmd(h))
				}
			}
		}
		return m, tea.Batch(cmds...)

	case pingMsg:
		s := m.states[msg.host]
		s.pinging = false
		s.alive = msg.result.Alive
		s.avgRTT = msg.result.AvgRTT
		s.minRTT = msg.result.MinRTT
		s.maxRTT = msg.result.MaxRTT
		s.lossRate = msg.result.LossRate
		s.lastPing = time.Now()
		s.initialized = true

		r := history.Record{
			Ts:  time.Now().Unix(),
			Up:  msg.result.Alive,
			RTT: float64(msg.result.AvgRTT) / float64(time.Millisecond),
		}
		s.records = append(s.records, r)
		go history.Append(msg.host, r) //nolint: errcheck

		if !s.scanning {
			s.scanning = true
			return m, scanCmd(msg.host)
		}
		return m, nil

	case scanMsg:
		s := m.states[msg.host]
		s.scanning = false
		s.ports = msg.ports
		s.maxPktSize = msg.maxPktSize
		s.minPingInt = msg.minPingInt
		s.info = msg.info
		s.lastScan = time.Now()
		return m, nil

	case histLoadMsg:
		s := m.states[msg.host]
		s.records = msg.records
		if len(msg.records) > 0 {
			last := msg.records[len(msg.records)-1]
			s.alive = last.Up
			s.avgRTT = time.Duration(last.RTT * float64(time.Millisecond))
			s.initialized = true
		}
		return m, nil

	case histReloadMsg:
		for host, recs := range msg.data {
			s := m.states[host]
			if len(recs) == 0 {
				continue
			}
			s.records = recs
			last := recs[len(recs)-1]
			s.alive = last.Up
			s.avgRTT = time.Duration(last.RTT * float64(time.Millisecond))
			s.initialized = true
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.currentView {

	case viewList:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
				if m.cursor < m.offset {
					m.offset = m.cursor
				}
			}
		case "down", "j":
			if m.cursor < len(m.hosts)-1 {
				m.cursor++
				if vis := m.visibleRows(); m.cursor >= m.offset+vis {
					m.offset = m.cursor - vis + 1
				}
			}
		case "enter":
			if len(m.hosts) > 0 {
				m.currentView = viewDetail
			}
		case "r":
			if len(m.hosts) > 0 {
				h := m.hosts[m.cursor]
				s := m.states[h]
				var cmds []tea.Cmd
				if !s.pinging {
					s.pinging = true
					cmds = append(cmds, pingCmd(h))
				}
				if !s.scanning {
					s.scanning = true
					cmds = append(cmds, scanCmd(h))
				}
				return m, tea.Batch(cmds...)
			}
		case "R":
			var cmds []tea.Cmd
			for _, h := range m.hosts {
				h := h
				s := m.states[h]
				if !s.pinging {
					s.pinging = true
					cmds = append(cmds, pingCmd(h))
				}
			}
			return m, tea.Batch(cmds...)
		}

	case viewDetail:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "esc", "b":
			m.currentView = viewList
		case "d":
			m.detailPeriod = m.detailPeriod.Next()
		case "r":
			h := m.hosts[m.cursor]
			s := m.states[h]
			var cmds []tea.Cmd
			if !s.pinging {
				s.pinging = true
				cmds = append(cmds, pingCmd(h))
			}
			if !s.scanning {
				s.scanning = true
				cmds = append(cmds, scanCmd(h))
			}
			return m, tea.Batch(cmds...)
		}
	}
	return m, nil
}

func (m model) View() string {
	if !m.ready {
		return ""
	}
	if len(m.hosts) == 0 {
		return titleStyle.Render("nstui") + "\n\n" +
			dimStyle.Render("No hosts monitored.  Add one with: nscli monitor add <host>")
	}
	switch m.currentView {
	case viewList:
		return m.viewList()
	case viewDetail:
		return m.viewDetail()
	}
	return ""
}

// ─── commands ────────────────────────────────────────────────────────────────

func tick() tea.Cmd {
	return tea.Tick(pingInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func pingCmd(host string) tea.Cmd {
	return func() tea.Msg {
		return pingMsg{host: host, result: scanner.Ping(host, 3)}
	}
}

func scanCmd(host string) tea.Cmd {
	return func() tea.Msg {
		return scanMsg{
			host:       host,
			ports:      scanner.ScanPorts(host),
			maxPktSize: scanner.FindMaxPacketSize(host),
			minPingInt: scanner.FindMinPingInterval(host),
			info:       scanner.GetInfo(host),
		}
	}
}

func loadHistCmd(host string) tea.Cmd {
	return func() tea.Msg {
		recs, _ := history.Get(host, histLoadLimit)
		return histLoadMsg{host: host, records: recs}
	}
}

func reloadHistCmd(hosts []string) tea.Cmd {
	return func() tea.Msg {
		data := make(map[string][]history.Record, len(hosts))
		for _, h := range hosts {
			recs, _ := history.Get(h, histLoadLimit)
			data[h] = recs
		}
		return histReloadMsg{data: data}
	}
}

// ─── list view ────────────────────────────────────────────────────────────────

func (m model) visibleRows() int {
	v := m.height - listHeaderLines
	if v < 1 {
		return 1
	}
	return v
}

func (m model) clampOffset() {
	max := len(m.hosts) - m.visibleRows()
	if max < 0 {
		max = 0
	}
	if m.offset > max {
		m.offset = max
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m model) sparkWidth() int {
	w := m.width - 63 // fixed columns consume 63 chars
	if w < 8 {
		w = 8
	}
	if w > 80 {
		w = 80
	}
	return w
}

func (m model) viewList() string {
	var b strings.Builder

	daemonHint := ""
	if m.daemonRunning {
		daemonHint = dimStyle.Render(" [daemon]")
	}
	keys := dimStyle.Render("↑↓/jk  enter detail  r rescan  R rescan all  q quit")
	title := titleStyle.Render("nstui") + daemonHint
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	b.WriteString(title + strings.Repeat(" ", gap) + keys + "\n\n")

	sw := m.sparkWidth()
	hdr := fmt.Sprintf("   %-27s %-10s %-10s %-12s %-4s",
		"HOST", "STATUS", "1H UPTIME", "LATENCY", "STATUS HISTORY")
	b.WriteString(headerStyle.Render(hdr) + "\n")
	lineW := m.width - 3
	if lineW < 20 {
		lineW = 20
	}
	b.WriteString(dimStyle.Render("   "+strings.Repeat("─", lineW)) + "\n")

	end := m.offset + m.visibleRows()
	if end > len(m.hosts) {
		end = len(m.hosts)
	}
	for i := m.offset; i < end; i++ {
		host := m.hosts[i]
		s := m.states[host]
		csr := "  "
		if i == m.cursor {
			csr = cursorStyle.Render("▶ ")
		}
		b.WriteString(csr + m.renderRow(host, s, sw) + "\n")
	}

	// Scroll indicator
	total := len(m.hosts)
	vis := m.visibleRows()
	if total > vis {
		shown := fmt.Sprintf("  %d–%d of %d", m.offset+1, end, total)
		b.WriteString(dimStyle.Render(shown))
	}

	return b.String()
}

func (m model) renderRow(host string, s *hostState, sw int) string {
	hostCell := vPad(truncate(host, 25), 27)

	var statusStr string
	switch {
	case !s.initialized:
		statusStr = scanStyle.Render("…")
	case s.alive:
		statusStr = upStyle.Render("● UP")
	default:
		statusStr = downStyle.Render("○ DOWN")
	}

	var uptimeStr, latencyStr string
	if s.initialized {
		uptimeStr = fmt.Sprintf("%.1f%%", history.UptimePercent(s.records, time.Hour))
		if s.alive {
			latencyStr = fmtDuration(s.avgRTT)
		} else {
			latencyStr = "-"
		}
	} else {
		uptimeStr, latencyStr = "-", "-"
	}

	spark := buildSparkline(s.records, sw)

	return hostCell +
		vPad(statusStr, 10) +
		vPad(uptimeStr, 10) +
		vPad(latencyStr, 12) +
		spark
}

// ─── detail view ─────────────────────────────────────────────────────────────

func (m model) viewDetail() string {
	host := m.hosts[m.cursor]
	s := m.states[host]

	var b strings.Builder

	keys := dimStyle.Render("esc/b back  d period  r rescan  q quit")
	title := titleStyle.Render("← " + host)
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	b.WriteString(title + strings.Repeat(" ", gap) + keys + "\n\n")

	// Top panels
	panelW := (m.width - 6) / 2
	if panelW < 24 {
		panelW = 24
	}
	leftBox := boxStyle.Width(panelW).Render(buildSection("Overview", m.buildOverview(host, s)))
	rightBox := boxStyle.Width(panelW).Render(buildSection("Ping Limits", m.buildPingStats(s)))
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, leftBox, "  ", rightBox) + "\n\n")

	// Uptime graph
	innerW := m.width - 8
	if innerW < 20 {
		innerW = 20
	}
	graphContent := m.buildUptimeGraph(s, innerW)
	b.WriteString(boxStyle.Width(m.width-4).Render(graphContent) + "\n\n")

	// Ports table
	b.WriteString(boxStyle.Width(m.width-4).Render(m.buildPortsTable(s)) + "\n")

	return b.String()
}

func (m model) buildOverview(host string, s *hostState) []string {
	var status string
	switch {
	case !s.initialized:
		status = scanStyle.Render("scanning…")
	case s.alive:
		status = upStyle.Render("● UP")
	default:
		status = downStyle.Render("○ DOWN")
	}

	rdns := s.info.ReverseDNS
	if rdns == "" {
		rdns = dimStyle.Render("—")
	}
	ip := s.info.IP
	if ip == "" {
		ip = dimStyle.Render("—")
	}

	var lastScan string
	switch {
	case !s.lastScan.IsZero():
		lastScan = s.lastScan.Format("2006-01-02 15:04:05")
	case s.scanning:
		lastScan = scanStyle.Render("scanning…")
	default:
		lastScan = dimStyle.Render("not yet")
	}

	uptime1h := history.UptimePercent(s.records, time.Hour)
	uptime24h := history.UptimePercent(s.records, 24*time.Hour)

	return []string{
		kv("Status", status),
		kv("1h Uptime", fmt.Sprintf("%.2f%%", uptime1h)),
		kv("24h Uptime", fmt.Sprintf("%.2f%%", uptime24h)),
		kv("Hostname", rdns),
		kv("IP", ip),
		kv("Last Scan", lastScan),
	}
}

func (m model) buildPingStats(s *hostState) []string {
	if !s.initialized {
		return []string{dimStyle.Render("waiting for first ping…")}
	}

	pktSize := "-"
	if s.maxPktSize > 0 {
		pktSize = fmt.Sprintf("%d bytes", s.maxPktSize)
	}

	minInt := "-"
	if s.minPingInt > 0 {
		minInt = s.minPingInt.String()
	}

	return []string{
		kv("Avg Latency", fmtDuration(s.avgRTT)),
		kv("Min RTT", fmtDuration(s.minRTT)),
		kv("Max RTT", fmtDuration(s.maxRTT)),
		kv("Packet Loss", fmt.Sprintf("%.1f%%", s.lossRate)),
		kv("Max Pkt Size", pktSize),
		kv("Min Interval", minInt),
	}
}

func (m model) buildUptimeGraph(s *hostState, width int) string {
	p := m.detailPeriod
	dur := p.Duration()
	pct := history.UptimePercent(s.records, dur)

	title := headerStyle.Render(
		fmt.Sprintf("Uptime — %s  (%.2f%%)  [d: %s]",
			p.Label(), pct, p.Next().Label()),
	)

	if len(s.records) == 0 && !s.initialized {
		return title + "\n" + dimStyle.Render("no history yet")
	}

	graph := buildTimedGraph(s.records, width, dur)
	labels := buildTimeLabels(width, p)

	return title + "\n" + graph + "\n" + dimStyle.Render(labels)
}

func (m model) buildPortsTable(s *hostState) string {
	title := headerStyle.Render("Open Ports & Protocols")

	if !s.initialized {
		return title + "\n" + dimStyle.Render("waiting for initial scan…")
	}
	if s.scanning {
		return title + "\n" + scanStyle.Render("scanning…")
	}
	if len(s.ports) == 0 {
		return title + "\n" + dimStyle.Render("no open ports found")
	}

	hdr := vPad(headerStyle.Render("PORT"), 8) +
		vPad(headerStyle.Render("PROTOCOL"), 16) +
		headerStyle.Render("BANNER")
	sep := dimStyle.Render(strings.Repeat("─", 60))

	rows := []string{hdr, sep}
	for _, p := range s.ports {
		banner := p.Banner
		if banner == "" {
			banner = dimStyle.Render("—")
		}
		row := vPad(valueStyle.Render(strconv.Itoa(p.Port)), 8) +
			vPad(dimStyle.Render(p.Protocol), 16) +
			dimStyle.Render(banner)
		rows = append(rows, row)
	}
	return title + "\n" + strings.Join(rows, "\n")
}

// ─── graph helpers ────────────────────────────────────────────────────────────

// buildSparkline renders the last sw records as coloured block chars,
// newest on the right, using run-length encoding for fewer ANSI codes.
func buildSparkline(records []history.Record, sw int) string {
	type cell struct{ up, hasData bool }
	cells := make([]cell, sw)

	if n := len(records); n > 0 {
		start := n - sw
		if start < 0 {
			start = 0
		}
		sub := records[start:]
		off := sw - len(sub)
		for i, r := range sub {
			cells[off+i] = cell{up: r.Up, hasData: true}
		}
	}

	var sb strings.Builder
	i := 0
	for i < sw {
		c := cells[i]
		j := i + 1
		for j < sw && cells[j] == c {
			j++
		}
		block := strings.Repeat("█", j-i)
		switch {
		case !c.hasData:
			sb.WriteString(dimStyle.Render(strings.Repeat("░", j-i)))
		case c.up:
			sb.WriteString(upStyle.Render(block))
		default:
			sb.WriteString(downStyle.Render(block))
		}
		i = j
	}
	return sb.String()
}

// buildTimedGraph maps records into time-bucketed bars over `dur`.
func buildTimedGraph(records []history.Record, width int, dur time.Duration) string {
	now := time.Now()
	start := now.Add(-dur)
	bucketDur := dur / time.Duration(width)

	type bucket struct{ up, total int }
	buckets := make([]bucket, width)

	for _, r := range records {
		if r.Ts < start.Unix() {
			continue
		}
		idx := int(time.Duration(r.Ts-start.Unix()) * time.Second / bucketDur)
		if idx < 0 {
			idx = 0
		}
		if idx >= width {
			idx = width - 1
		}
		buckets[idx].total++
		if r.Up {
			buckets[idx].up++
		}
	}

	var sb strings.Builder
	i := 0
	for i < width {
		b := buckets[i]
		// Find consecutive buckets with the same visual state
		state := bucketState(b)
		j := i + 1
		for j < width && bucketState(buckets[j]) == state {
			j++
		}
		block := strings.Repeat("█", j-i)
		switch state {
		case 0:
			sb.WriteString(dimStyle.Render(strings.Repeat("░", j-i)))
		case 1:
			sb.WriteString(upStyle.Render(block))
		case 2:
			sb.WriteString(downStyle.Render(block))
		case 3:
			sb.WriteString(scanStyle.Render(block)) // partial (mixed)
		}
		i = j
	}
	return sb.String()
}

func bucketState(b struct{ up, total int }) int {
	if b.total == 0 {
		return 0
	}
	if b.up == b.total {
		return 1
	}
	if b.up == 0 {
		return 2
	}
	return 3 // mixed
}

// buildTimeLabels produces a width-char line with evenly spaced time labels.
func buildTimeLabels(width int, p period) string {
	now := time.Now()
	dur := p.Duration()

	line := []rune(strings.Repeat(" ", width))

	placeLabel := func(pos int, label string) {
		for i, c := range []rune(label) {
			if p := pos + i; p < width {
				line[p] = c
			}
		}
	}

	// 5 labels: 0%, 25%, 50%, 75%, and "now" at end
	fracs := []float64{0, 0.25, 0.5, 0.75}
	for _, f := range fracs {
		t := now.Add(-dur + time.Duration(float64(dur)*f))
		label := p.TimeFmt(t)
		pos := int(float64(width) * f)
		placeLabel(pos, label)
	}
	nowLabel := "now"
	placeLabel(width-len(nowLabel), nowLabel)

	return string(line)
}

// ─── styles ──────────────────────────────────────────────────────────────────

var (
	cyan   = lipgloss.Color("86")
	green  = lipgloss.Color("82")
	red    = lipgloss.Color("196")
	yellow = lipgloss.Color("226")
	gray   = lipgloss.Color("240")
	white  = lipgloss.Color("255")

	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(cyan)
	headerStyle = lipgloss.NewStyle().Foreground(gray).Bold(true)
	dimStyle    = lipgloss.NewStyle().Foreground(gray)
	upStyle     = lipgloss.NewStyle().Foreground(green)
	downStyle   = lipgloss.NewStyle().Foreground(red)
	scanStyle   = lipgloss.NewStyle().Foreground(yellow)
	labelStyle  = lipgloss.NewStyle().Foreground(gray)
	valueStyle  = lipgloss.NewStyle().Foreground(white)
	cursorStyle = lipgloss.NewStyle().Foreground(cyan).Bold(true)

	boxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(gray).
			Padding(0, 1)
)

// ─── misc helpers ─────────────────────────────────────────────────────────────

func buildSection(title string, lines []string) string {
	hdr := headerStyle.Render(title) + "\n" + dimStyle.Render(strings.Repeat("─", 26))
	return hdr + "\n" + strings.Join(lines, "\n")
}

func kv(label, val string) string {
	return labelStyle.Render(fmt.Sprintf("%-13s", label+":")) + " " + val
}

func fmtDuration(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	if d < time.Millisecond {
		return fmt.Sprintf("%.0fµs", float64(d)/float64(time.Microsecond))
	}
	return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func vPad(s string, w int) string {
	vw := lipgloss.Width(s)
	if vw >= w {
		return s
	}
	return s + strings.Repeat(" ", w-vw)
}

// Run starts the full-screen TUI.
func Run(hosts []string) error {
	p := tea.NewProgram(newModel(hosts), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
