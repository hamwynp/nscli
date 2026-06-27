package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hamwynp/nscli/internal/scanner"
)

const (
	pingInterval  = 10 * time.Second
	maxUptimeRing = 50
)

type viewState int

const (
	viewList viewState = iota
	viewDetail
)

// --- Messages ---

type pingMsg struct {
	host   string
	result scanner.PingResult
}

type scanMsg struct {
	host       string
	ports      []scanner.PortResult
	maxPktSize int
	info       scanner.GeneralInfo
}

type tickMsg time.Time

// --- Per-host state ---

type hostState struct {
	alive       bool
	avgRTT      time.Duration
	minRTT      time.Duration
	maxRTT      time.Duration
	lossRate    float64
	uptimeRing  []bool
	ports       []scanner.PortResult
	maxPktSize  int
	info        scanner.GeneralInfo
	lastPing    time.Time
	lastScan    time.Time
	pinging     bool
	scanning    bool
	initialized bool
}

// --- Model ---

type model struct {
	hosts  []string
	states map[string]*hostState
	cursor int
	view   viewState
	width  int
	height int
	ready  bool
}

func newModel(hosts []string) model {
	states := make(map[string]*hostState, len(hosts))
	for _, h := range hosts {
		states[h] = &hostState{}
	}
	return model{hosts: hosts, states: states}
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	for _, h := range m.hosts {
		h := h
		m.states[h].pinging = true
		cmds = append(cmds, pingCmd(h))
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		return m, nil

	case tickMsg:
		cmds := []tea.Cmd{tick()}
		for _, h := range m.hosts {
			h := h
			s := m.states[h]
			if !s.pinging {
				s.pinging = true
				cmds = append(cmds, pingCmd(h))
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
		s.uptimeRing = append(s.uptimeRing, msg.result.Alive)
		if len(s.uptimeRing) > maxUptimeRing {
			s.uptimeRing = s.uptimeRing[1:]
		}
		if !s.initialized && !s.scanning {
			s.initialized = true
			s.scanning = true
			return m, scanCmd(msg.host)
		}
		return m, nil

	case scanMsg:
		s := m.states[msg.host]
		s.scanning = false
		s.ports = msg.ports
		s.maxPktSize = msg.maxPktSize
		s.info = msg.info
		s.lastScan = time.Now()
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.view {
	case viewList:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.hosts)-1 {
				m.cursor++
			}
		case "enter":
			if len(m.hosts) > 0 {
				m.view = viewDetail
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
			m.view = viewList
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
		return titleStyle.Render("nscli monitor") + "\n\n" +
			dimStyle.Render("No hosts are being monitored.") + "\n" +
			dimStyle.Render("Add one with: nscli monitor add <host>")
	}
	switch m.view {
	case viewList:
		return m.viewList()
	case viewDetail:
		return m.viewDetail()
	}
	return ""
}

// --- Commands ---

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
			info:       scanner.GetInfo(host),
		}
	}
}

// --- Styles ---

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

// --- List View ---

func (m model) viewList() string {
	var b strings.Builder

	keys := dimStyle.Render("↑↓/jk nav  enter detail  r rescan  R rescan all  q quit")
	title := titleStyle.Render("nscli monitor")
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	b.WriteString(title + strings.Repeat(" ", gap) + keys + "\n\n")

	hdr := fmt.Sprintf("   %-27s %-10s %-10s %-12s %s",
		"HOST", "STATUS", "UPTIME", "LATENCY", "OPEN PORTS")
	b.WriteString(headerStyle.Render(hdr) + "\n")
	w := m.width - 3
	if w < 20 {
		w = 20
	}
	b.WriteString(dimStyle.Render("   "+strings.Repeat("─", w)) + "\n")

	for i, host := range m.hosts {
		s := m.states[host]
		csr := "  "
		if i == m.cursor {
			csr = cursorStyle.Render("▶ ")
		}
		b.WriteString(csr + m.renderRow(host, s) + "\n")
	}

	return b.String()
}

func (m model) renderRow(host string, s *hostState) string {
	hostCell := vPad(truncate(host, 25), 27)

	var statusStr string
	if !s.initialized {
		statusStr = scanStyle.Render("scanning")
	} else if s.alive {
		statusStr = upStyle.Render("● UP")
	} else {
		statusStr = downStyle.Render("○ DOWN")
	}

	var uptimeStr, latencyStr, portsStr string
	if s.initialized {
		uptimeStr = fmt.Sprintf("%.1f%%", calcUptime(s.uptimeRing))
		if s.alive {
			latencyStr = fmtDuration(s.avgRTT)
		} else {
			latencyStr = "-"
		}
		if s.scanning {
			portsStr = scanStyle.Render("scanning...")
		} else {
			portsStr = fmtPorts(s.ports)
		}
	} else {
		uptimeStr, latencyStr, portsStr = "-", "-", "-"
	}

	return hostCell +
		vPad(statusStr, 10) +
		vPad(uptimeStr, 10) +
		vPad(latencyStr, 12) +
		portsStr
}

// --- Detail View ---

func (m model) viewDetail() string {
	host := m.hosts[m.cursor]
	s := m.states[host]

	var b strings.Builder

	keys := dimStyle.Render("esc/b back  r rescan  q quit")
	title := titleStyle.Render("← " + host)
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	b.WriteString(title + strings.Repeat(" ", gap) + keys + "\n\n")

	panelW := (m.width - 6) / 2
	if panelW < 20 {
		panelW = 20
	}

	leftBox := boxStyle.Width(panelW).Render(buildSection("Overview", m.buildOverview(host, s)))
	rightBox := boxStyle.Width(panelW).Render(buildSection("Ping Statistics", m.buildPingStats(s)))
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, leftBox, "  ", rightBox) + "\n\n")

	portW := m.width - 4
	if portW < 20 {
		portW = 20
	}
	b.WriteString(boxStyle.Width(portW).Render(m.buildPortsTable(s)) + "\n")

	return b.String()
}

func (m model) buildOverview(host string, s *hostState) []string {
	var status string
	if !s.initialized {
		status = scanStyle.Render("scanning...")
	} else if s.alive {
		status = upStyle.Render("● UP")
	} else {
		status = downStyle.Render("○ DOWN")
	}

	hostname := s.info.ReverseDNS
	if hostname == "" {
		hostname = dimStyle.Render("(resolving...)")
	}
	ip := s.info.IP
	if ip == "" {
		ip = dimStyle.Render("(resolving...)")
	}

	var lastScan string
	if s.lastScan.IsZero() {
		if s.scanning {
			lastScan = scanStyle.Render("in progress...")
		} else {
			lastScan = dimStyle.Render("not yet")
		}
	} else {
		lastScan = s.lastScan.Format("2006-01-02 15:04:05")
	}

	return []string{
		kv("Status", status),
		kv("Uptime", fmt.Sprintf("%.1f%%", calcUptime(s.uptimeRing))),
		kv("Hostname", hostname),
		kv("IP", ip),
		kv("Last Scan", lastScan),
	}
}

func (m model) buildPingStats(s *hostState) []string {
	if !s.initialized {
		return []string{dimStyle.Render("waiting for first ping...")}
	}

	pktSize := "-"
	if s.maxPktSize > 0 {
		pktSize = fmt.Sprintf("%d bytes", s.maxPktSize)
	}

	return []string{
		kv("Avg Latency", fmtDuration(s.avgRTT)),
		kv("Min RTT", fmtDuration(s.minRTT)),
		kv("Max RTT", fmtDuration(s.maxRTT)),
		kv("Packet Loss", fmt.Sprintf("%.1f%%", s.lossRate)),
		kv("Max Pkt Size", pktSize),
	}
}

func (m model) buildPortsTable(s *hostState) string {
	title := headerStyle.Render("Open Ports & Protocols")

	if !s.initialized || s.scanning {
		msg := "scanning ports..."
		if !s.initialized {
			msg = "waiting for initial scan..."
		}
		return title + "\n" + scanStyle.Render(msg)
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
			banner = dimStyle.Render("-")
		}
		row := vPad(valueStyle.Render(strconv.Itoa(p.Port)), 8) +
			vPad(dimStyle.Render(p.Protocol), 16) +
			dimStyle.Render(banner)
		rows = append(rows, row)
	}

	return title + "\n" + strings.Join(rows, "\n")
}

// --- Helpers ---

func buildSection(title string, lines []string) string {
	hdr := headerStyle.Render(title) + "\n" + dimStyle.Render(strings.Repeat("─", 28))
	return hdr + "\n" + strings.Join(lines, "\n")
}

func kv(label, val string) string {
	return labelStyle.Render(fmt.Sprintf("%-13s", label+":")) + " " + val
}

func calcUptime(ring []bool) float64 {
	if len(ring) == 0 {
		return 0
	}
	n := 0
	for _, v := range ring {
		if v {
			n++
		}
	}
	return float64(n) / float64(len(ring)) * 100
}

func fmtDuration(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	if d < time.Millisecond {
		return fmt.Sprintf("%.2fµs", float64(d)/float64(time.Microsecond))
	}
	return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
}

func fmtPorts(ports []scanner.PortResult) string {
	if len(ports) == 0 {
		return dimStyle.Render("none")
	}
	nums := make([]string, len(ports))
	for i, p := range ports {
		nums[i] = strconv.Itoa(p.Port)
	}
	s := strings.Join(nums, ", ")
	if len(s) > 30 {
		s = s[:27] + "..."
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

// vPad pads s to visual width w, accounting for ANSI escape codes.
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
