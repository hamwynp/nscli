package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hamwynp/nscli/internal/daemon"
	"github.com/hamwynp/nscli/internal/history"
	"github.com/hamwynp/nscli/internal/scanstore"
	"github.com/hamwynp/nscli/internal/scanner"
	"github.com/hamwynp/nscli/internal/store"
)

// ─── constants ────────────────────────────────────────────────────────────────

const (
	pingInterval  = 10 * time.Second
	histLoadLimit = 52_000
	maxPortRows   = 8

	// Fixed column widths (chars) — both header and rows use these.
	colPrefix  = 3  // cursor(2) + selection mark(1)
	colHost    = 26
	colStatus  = 10
	colUptime  = 10
	colLatency = 12
	fixedCols  = colPrefix + colHost + colStatus + colUptime + colLatency
)

// ─── period selector ─────────────────────────────────────────────────────────

type period int

const (
	periodHour period = iota
	periodDay
	periodWeek
	periodMonth
	periodYear
	periodCount
)

func (p period) Duration() time.Duration {
	switch p {
	case periodHour:
		return time.Hour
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
	case periodHour:
		return "Last hour"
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

func (p period) Next() period { return (p + 1) % periodCount }

func (p period) TimeFmt(t time.Time) string {
	switch p {
	case periodHour:
		return t.Format("15:04")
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

// ─── focus section (detail view) ─────────────────────────────────────────────

type focusSection int

const (
	secNone      focusSection = iota
	secOverview
	secPingLimits
	secUptime
	secPorts
	secFocusCount
)

// ─── sort mode ────────────────────────────────────────────────────────────────

type sortMode int

const (
	sortName sortMode = iota
	sortUptime
	sortLatency
	sortModeCount
)

func (s sortMode) String() string {
	switch s {
	case sortUptime:
		return "uptime ↓"
	case sortLatency:
		return "latency ↑"
	default:
		return "name ↑"
	}
}

// ─── input mode ──────────────────────────────────────────────────────────────

type inputMode int

const (
	modeNormal inputMode = iota
	modeSearch
	modeYank
)

// ─── view ────────────────────────────────────────────────────────────────────

type view int

const (
	viewList view = iota
	viewDetail
)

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

type scanLoadMsg struct {
	host   string
	result *scanstore.ScanResult
}

type histLoadMsg struct {
	host    string
	records []history.Record
}

type histReloadMsg struct {
	data map[string][]history.Record
}

type groupSavedMsg struct {
	group string
	hosts []string
}

type groupRemovedMsg struct {
	group string
	host  string
}

// ─── per-host state ───────────────────────────────────────────────────────────

type hostState struct {
	alive       bool
	avgRTT      time.Duration
	minRTT      time.Duration
	maxRTT      time.Duration
	lossRate    float64
	records     []history.Record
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

// ─── model ───────────────────────────────────────────────────────────────────

type model struct {
	hosts  []string
	groups map[string][]string
	states map[string]*hostState

	// List view navigation
	cursor int
	offset int

	// Group tabs (0 = "All")
	activeTab int

	// Sort & search
	sort      sortMode
	inputMode inputMode
	inputBuf  string // search query or yank group name

	// Multi-select (indices into visibleHosts())
	selected     map[int]bool
	visualMode   bool
	visualAnchor int

	// gg detection
	lastKey string

	// Detail view
	currentView   view
	detailHost    string
	detailPeriod  period
	detailFocus   focusSection
	detailScroll  int
	portsOffset   int

	// Misc
	daemonRunning bool
	width         int
	height        int
	ready         bool
}

func newModel(hosts []string, groups map[string][]string) model {
	states := make(map[string]*hostState, len(hosts))
	for _, h := range hosts {
		states[h] = &hostState{}
	}
	_, dr := daemon.IsRunning()
	if groups == nil {
		groups = make(map[string][]string)
	}
	return model{
		hosts:         hosts,
		groups:        groups,
		states:        states,
		daemonRunning: dr,
		selected:      make(map[int]bool),
	}
}

// ─── helpers on model ────────────────────────────────────────────────────────

func (m model) tabNames() []string {
	tabs := []string{"All"}
	names := make([]string, 0, len(m.groups))
	for g := range m.groups {
		names = append(names, g)
	}
	sort.Strings(names)
	return append(tabs, names...)
}

// visibleHosts returns the host list filtered by active tab + search, sorted.
func (m model) visibleHosts() []string {
	tabs := m.tabNames()
	var base []string
	if m.activeTab <= 0 || m.activeTab >= len(tabs) {
		base = m.hosts
	} else {
		base = m.groups[tabs[m.activeTab]]
	}

	// Search filter (only when modeSearch)
	query := ""
	if m.inputMode == modeSearch {
		query = strings.ToLower(m.inputBuf)
	}

	var out []string
	for _, h := range base {
		if query != "" && !strings.Contains(strings.ToLower(h), query) {
			continue
		}
		out = append(out, h)
	}

	// Sort
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := m.states[out[i]], m.states[out[j]]
		if si == nil || sj == nil {
			return false
		}
		switch m.sort {
		case sortUptime:
			ui := history.UptimePercent(si.records, time.Hour)
			uj := history.UptimePercent(sj.records, time.Hour)
			return ui > uj
		case sortLatency:
			if si.avgRTT == 0 {
				return false
			}
			if sj.avgRTT == 0 {
				return true
			}
			return si.avgRTT < sj.avgRTT
		default:
			return strings.ToLower(out[i]) < strings.ToLower(out[j])
		}
	})

	return out
}

func (m model) visibleRows() int {
	// 1 title + 1 tabs + 1 colhdr + 1 sep + 1 bottom status = 5 lines
	v := m.height - 5
	if v < 1 {
		return 1
	}
	return v
}

func (m *model) clampCursor(visible []string) {
	n := len(visible)
	if n == 0 {
		m.cursor, m.offset = 0, 0
		return
	}
	if m.cursor >= n {
		m.cursor = n - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	vis := m.visibleRows()
	maxOff := n - vis
	if maxOff < 0 {
		maxOff = 0
	}
	if m.offset > maxOff {
		m.offset = maxOff
	}
	if m.offset < 0 {
		m.offset = 0
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	} else if m.cursor >= m.offset+vis {
		m.offset = m.cursor - vis + 1
	}
}

func (m model) sparkWidth() int {
	w := m.width - fixedCols
	if w < 8 {
		return 8
	}
	if w > 80 {
		return 80
	}
	return w
}

// selectedHosts returns host names for all selected indices.
func (m model) selectedHosts(visible []string) []string {
	if len(m.selected) == 0 {
		return nil
	}
	var out []string
	for idx := range m.selected {
		if m.selected[idx] && idx < len(visible) {
			out = append(out, visible[idx])
		}
	}
	sort.Strings(out)
	return out
}

func (m *model) updateVisualRange(newCursor int) {
	anchor := m.visualAnchor
	oldMin, oldMax := minmax(anchor, m.cursor)
	newMin, newMax := minmax(anchor, newCursor)
	// Remove items no longer in range
	for i := oldMin; i <= oldMax; i++ {
		if i < newMin || i > newMax {
			delete(m.selected, i)
		}
	}
	// Add items in new range
	for i := newMin; i <= newMax; i++ {
		m.selected[i] = true
	}
}

func (m *model) switchTab(delta int) {
	tabs := m.tabNames()
	n := len(tabs)
	if n == 0 {
		return
	}
	m.activeTab = ((m.activeTab + delta) % n + n) % n
	m.cursor, m.offset = 0, 0
	m.selected = make(map[int]bool)
	m.visualMode = false
	m.visualAnchor = 0
}

// ─── init ────────────────────────────────────────────────────────────────────

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	for _, h := range m.hosts {
		h := h
		cmds = append(cmds, loadHistCmd(h), loadScanCmd(h))
		if !m.daemonRunning {
			m.states[h].pinging = true
			cmds = append(cmds, pingCmd(h))
		}
	}
	return tea.Batch(cmds...)
}

// ─── update ──────────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		visible := m.visibleHosts()
		m.clampCursor(visible)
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
		if s == nil {
			return m, nil
		}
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
		go history.Append(msg.host, r) //nolint:errcheck
		return m, nil

	case scanMsg:
		s := m.states[msg.host]
		if s == nil {
			return m, nil
		}
		s.scanning = false
		s.ports = msg.ports
		s.maxPktSize = msg.maxPktSize
		s.minPingInt = msg.minPingInt
		s.info = msg.info
		s.lastScan = time.Now()
		// Persist asynchronously — does not need a response message
		go func(msg scanMsg) {
			sp := make([]scanstore.ScanPort, len(msg.ports))
			for i, p := range msg.ports {
				sp[i] = scanstore.ScanPort{Port: p.Port, Protocol: p.Protocol, Banner: p.Banner}
			}
			_ = scanstore.Save(msg.host, &scanstore.ScanResult{
				Ports:      sp,
				MaxPktSize: msg.maxPktSize,
				MinPingNs:  int64(msg.minPingInt),
				IP:         msg.info.IP,
				ReverseDNS: msg.info.ReverseDNS,
				ScannedAt:  time.Now(),
			})
		}(msg)
		return m, nil

	case scanLoadMsg:
		if msg.result != nil {
			s := m.states[msg.host]
			if s != nil {
				s.ports = scanPortsToPortResult(msg.result.Ports)
				s.maxPktSize = msg.result.MaxPktSize
				s.minPingInt = time.Duration(msg.result.MinPingNs)
				s.info = scanner.GeneralInfo{IP: msg.result.IP, ReverseDNS: msg.result.ReverseDNS}
				s.lastScan = msg.result.ScannedAt
			}
		}
		return m, nil

	case histLoadMsg:
		s := m.states[msg.host]
		if s == nil {
			return m, nil
		}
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
			if s == nil || len(recs) == 0 {
				continue
			}
			s.records = recs
			last := recs[len(recs)-1]
			s.alive = last.Up
			s.avgRTT = time.Duration(last.RTT * float64(time.Millisecond))
			s.initialized = true
		}
		return m, nil

	case groupSavedMsg:
		if m.groups == nil {
			m.groups = make(map[string][]string)
		}
		for _, h := range msg.hosts {
			if !sliceContains(m.groups[msg.group], h) {
				m.groups[msg.group] = append(m.groups[msg.group], h)
			}
		}
		m.selected = make(map[int]bool)
		m.visualMode = false
		return m, nil

	case groupRemovedMsg:
		if grp, ok := m.groups[msg.group]; ok {
			var filtered []string
			for _, h := range grp {
				if h != msg.host {
					filtered = append(filtered, h)
				}
			}
			if len(filtered) == 0 {
				delete(m.groups, msg.group)
				if m.activeTab >= len(m.tabNames()) {
					m.activeTab = 0
				}
			} else {
				m.groups[msg.group] = filtered
			}
		}
		visible := m.visibleHosts()
		m.clampCursor(visible)
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// ─── key handler ─────────────────────────────────────────────────────────────

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	prevKey := m.lastKey
	m.lastKey = ""

	switch m.currentView {
	case viewList:
		return m.handleListKey(msg, prevKey)
	case viewDetail:
		return m.handleDetailKey(msg)
	}
	return m, nil
}

func (m model) handleListKey(msg tea.KeyMsg, prevKey string) (tea.Model, tea.Cmd) {
	// Input modes intercept all keys first
	if m.inputMode != modeNormal {
		return m.handleInputKey(msg)
	}

	visible := m.visibleHosts()
	n := len(visible)

	key := msg.String()
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			oldCursor := m.cursor
			m.cursor--
			if m.visualMode {
				m.updateVisualRange(m.cursor)
			} else {
				_ = oldCursor
			}
		}
		m.clampCursor(visible)

	case "down", "j":
		if m.cursor < n-1 {
			m.cursor++
			if m.visualMode {
				m.updateVisualRange(m.cursor)
			}
		}
		m.clampCursor(visible)

	case "g":
		if prevKey == "g" {
			// gg → go to top
			m.cursor = 0
			m.offset = 0
			if m.visualMode {
				m.updateVisualRange(0)
			}
		} else {
			m.lastKey = "g"
		}

	case "G":
		if n > 0 {
			m.cursor = n - 1
			if m.visualMode {
				m.updateVisualRange(m.cursor)
			}
			m.clampCursor(visible)
		}

	case "ctrl+d":
		step := m.visibleRows() / 2
		if step < 1 {
			step = 1
		}
		m.cursor += step
		if m.cursor >= n {
			m.cursor = n - 1
		}
		if m.visualMode {
			m.updateVisualRange(m.cursor)
		}
		m.clampCursor(visible)

	case "ctrl+u":
		step := m.visibleRows() / 2
		if step < 1 {
			step = 1
		}
		m.cursor -= step
		if m.cursor < 0 {
			m.cursor = 0
		}
		if m.visualMode {
			m.updateVisualRange(m.cursor)
		}
		m.clampCursor(visible)

	case "enter":
		if n > 0 && m.cursor < n {
			m.detailHost = visible[m.cursor]
			m.currentView = viewDetail
			m.detailFocus = secNone
			m.portsOffset = 0
			m.detailScroll = 0

			s := m.states[m.detailHost]
			if s != nil && !s.scanning && s.lastScan.IsZero() {
				s.scanning = true
				return m, scanCmd(m.detailHost)
			}
		}

	case "tab":
		m.switchTab(+1)

	case "shift+tab":
		m.switchTab(-1)

	case "/":
		m.inputMode = modeSearch
		m.inputBuf = ""
		m.cursor = 0
		m.offset = 0

	case "s":
		m.sort = (m.sort + 1) % sortModeCount
		m.cursor = 0
		m.offset = 0

	case "v":
		if m.visualMode {
			// Exit visual mode, keep selection
			m.visualMode = false
		} else {
			// Enter visual mode
			m.visualMode = true
			m.visualAnchor = m.cursor
			m.selected[m.cursor] = true
		}

	case " ":
		if m.selected[m.cursor] {
			delete(m.selected, m.cursor)
		} else {
			m.selected[m.cursor] = true
		}

	case "y":
		// Yank selected or cursor host to a group
		sel := m.selectedHosts(visible)
		if len(sel) == 0 && n > 0 {
			// Nothing explicitly selected — use cursor
			m.selected[m.cursor] = true
		}
		m.inputMode = modeYank
		// Pre-fill with current group name if in a specific tab
		tabs := m.tabNames()
		if m.activeTab > 0 && m.activeTab < len(tabs) {
			m.inputBuf = tabs[m.activeTab]
		} else {
			m.inputBuf = ""
		}

	case "x":
		// Remove cursor host from current group (only in non-All tab)
		tabs := m.tabNames()
		if m.activeTab > 0 && m.activeTab < len(tabs) && n > 0 {
			host := visible[m.cursor]
			group := tabs[m.activeTab]
			return m, removeFromGroupCmd(host, group)
		}

	case "esc":
		if m.visualMode {
			m.visualMode = false
		} else if len(m.selected) > 0 {
			m.selected = make(map[int]bool)
		}

	case "r":
		if n > 0 {
			h := visible[m.cursor]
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

	return m, nil
}

func (m model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		if m.inputMode == modeSearch {
			m.inputBuf = ""
		} else if m.inputMode == modeYank {
			m.selected = make(map[int]bool)
			m.visualMode = false
		}
		m.inputMode = modeNormal
		m.cursor, m.offset = 0, 0

	case tea.KeyEnter:
		if m.inputMode == modeYank && m.inputBuf != "" {
			visible := m.visibleHosts()
			hosts := m.selectedHosts(visible)
			if len(hosts) == 0 && m.cursor < len(visible) {
				hosts = []string{visible[m.cursor]}
			}
			groupName := m.inputBuf
			m.inputMode = modeNormal
			m.inputBuf = ""
			if len(hosts) > 0 {
				return m, saveGroupCmd(hosts, groupName)
			}
		} else {
			// modeSearch: keep filter, exit mode
			m.inputMode = modeNormal
		}

	case tea.KeyTab:
		// Switch groups while keeping search active (or exit yank mode)
		if m.inputMode == modeYank {
			m.inputMode = modeNormal
			m.inputBuf = ""
			m.selected = make(map[int]bool)
			m.visualMode = false
		}
		m.switchTab(+1)

	case tea.KeyBackspace, tea.KeyDelete:
		if len(m.inputBuf) > 0 {
			m.inputBuf = m.inputBuf[:len(m.inputBuf)-1]
		}
		if m.inputMode == modeSearch {
			m.cursor, m.offset = 0, 0
		}

	case tea.KeyRunes:
		m.inputBuf += string(msg.Runes)
		if m.inputMode == modeSearch {
			m.cursor, m.offset = 0, 0
		}
	}
	return m, nil
}

func (m model) handleDetailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	s := m.states[m.detailHost]

	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit

	case "esc", "b":
		m.currentView = viewList

	case "tab":
		m.detailFocus = (m.detailFocus + 1) % secFocusCount

	case "shift+tab":
		m.detailFocus = (m.detailFocus - 1 + secFocusCount) % secFocusCount

	case "down", "j":
		if m.detailFocus == secPorts {
			if s != nil {
				max := len(s.ports) - maxPortRows
				if max < 0 {
					max = 0
				}
				if m.portsOffset < max {
					m.portsOffset++
				}
			}
		} else {
			m.detailScroll++
		}

	case "up", "k":
		if m.detailFocus == secPorts {
			if m.portsOffset > 0 {
				m.portsOffset--
			}
		} else {
			if m.detailScroll > 0 {
				m.detailScroll--
			}
		}

	case "d":
		m.detailPeriod = m.detailPeriod.Next()

	case "r":
		if s != nil {
			var cmds []tea.Cmd
			if !s.pinging {
				s.pinging = true
				cmds = append(cmds, pingCmd(m.detailHost))
			}
			if !s.scanning {
				s.scanning = true
				cmds = append(cmds, scanCmd(m.detailHost))
			}
			return m, tea.Batch(cmds...)
		}
	}
	return m, nil
}

// ─── view ────────────────────────────────────────────────────────────────────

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

// ─── list view ───────────────────────────────────────────────────────────────

func (m model) viewList() string {
	var b strings.Builder

	// ── title bar ──
	daemonHint := ""
	if m.daemonRunning {
		daemonHint = dimStyle.Render(" [daemon]")
	}
	title := titleStyle.Render("nstui") + daemonHint
	keys := dimStyle.Render("↑↓/jk  enter  Tab:group  /  s  v  y  q")
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	b.WriteString(title + strings.Repeat(" ", gap) + keys + "\n")

	// ── group tabs ──
	tabs := m.tabNames()
	var tabParts []string
	for i, t := range tabs {
		if i == m.activeTab {
			tabParts = append(tabParts, activeTabStyle.Render(" "+t+" "))
		} else {
			tabParts = append(tabParts, dimStyle.Render(" "+t+" "))
		}
	}
	tabLine := strings.Join(tabParts, dimStyle.Render("│"))
	// Sort indicator on the right
	sortStr := dimStyle.Render("sort: " + m.sort.String())
	tabGap := m.width - lipgloss.Width(tabLine) - lipgloss.Width(sortStr)
	if tabGap < 1 {
		tabGap = 1
	}
	b.WriteString(tabLine + strings.Repeat(" ", tabGap) + sortStr + "\n")

	// ── column header ──
	sw := m.sparkWidth()
	hdr := strings.Repeat(" ", colPrefix) +
		vPad(headerStyle.Render("HOST"), colHost) +
		vPad(headerStyle.Render("STATUS"), colStatus) +
		vPad(headerStyle.Render("1H UPTIME"), colUptime) +
		vPad(headerStyle.Render("LATENCY"), colLatency) +
		headerStyle.Render("STATUS HISTORY")
	b.WriteString(hdr + "\n")

	lineW := m.width - colPrefix
	if lineW < 20 {
		lineW = 20
	}
	b.WriteString(dimStyle.Render(strings.Repeat(" ", colPrefix)+strings.Repeat("─", lineW)) + "\n")

	// ── rows ──
	visible := m.visibleHosts()
	end := m.offset + m.visibleRows()
	if end > len(visible) {
		end = len(visible)
	}
	for i := m.offset; i < end; i++ {
		host := visible[i]
		s := m.states[host]

		cursor := "  "
		if i == m.cursor {
			cursor = cursorStyle.Render("▶ ")
		}
		mark := " "
		isSelected := m.selected[i]
		if isSelected {
			mark = selStyle.Render("●")
		}

		b.WriteString(cursor + mark + m.renderRow(host, s, sw, isSelected) + "\n")
	}

	// ── bottom bar ──
	total := len(visible)
	var bottomLeft string
	switch m.inputMode {
	case modeSearch:
		bottomLeft = cyanStyle.Render("/") + " " + m.inputBuf + "█"
	case modeYank:
		sel := m.selectedHosts(visible)
		count := len(sel)
		if count == 0 {
			count = 1
		}
		bottomLeft = cyanStyle.Render(fmt.Sprintf("y: Add %d host(s) to group: ", count)) + m.inputBuf + "█"
	default:
		if m.visualMode {
			bottomLeft = scanStyle.Render(fmt.Sprintf("-- VISUAL --  %d selected", len(m.selected)))
		} else if len(m.selected) > 0 {
			bottomLeft = scanStyle.Render(fmt.Sprintf("%d selected  (y: yank  esc: clear)", len(m.selected)))
		}
	}

	bottomRight := ""
	vis := m.visibleRows()
	if total > vis {
		bottomRight = dimStyle.Render(fmt.Sprintf("%d–%d / %d", m.offset+1, end, total))
	}
	bGap := m.width - lipgloss.Width(bottomLeft) - lipgloss.Width(bottomRight)
	if bGap < 1 {
		bGap = 1
	}
	b.WriteString(bottomLeft + strings.Repeat(" ", bGap) + bottomRight)

	return b.String()
}

func (m model) renderRow(host string, s *hostState, sw int, selected bool) string {
	hostText := truncate(host, colHost-2)
	if selected {
		hostText = selStyle.Render(hostText)
	}
	hostCell := vPad(hostText, colHost)

	var statusStr string
	switch {
	case s == nil || !s.initialized:
		statusStr = scanStyle.Render("…")
	case s.alive:
		statusStr = upStyle.Render("● UP")
	default:
		statusStr = downStyle.Render("○ DOWN")
	}

	var uptimeStr, latencyStr string
	if s != nil && s.initialized {
		uptimeStr = fmt.Sprintf("%.1f%%", history.UptimePercent(s.records, time.Hour))
		if s.alive {
			latencyStr = fmtDuration(s.avgRTT)
		} else {
			latencyStr = "-"
		}
	} else {
		uptimeStr, latencyStr = "-", "-"
	}

	var records []history.Record
	if s != nil {
		records = s.records
	}
	spark := buildSparkline(records, sw)

	return hostCell +
		vPad(statusStr, colStatus) +
		vPad(uptimeStr, colUptime) +
		vPad(latencyStr, colLatency) +
		spark
}

// ─── detail view ─────────────────────────────────────────────────────────────

func (m model) viewDetail() string {
	host := m.detailHost
	s := m.states[host]
	if s == nil {
		return ""
	}

	// ── always-visible title bar ──
	focusHint := ""
	switch m.detailFocus {
	case secNone:
		focusHint = ""
	case secOverview:
		focusHint = cyanStyle.Render("[Overview]") + " "
	case secPingLimits:
		focusHint = cyanStyle.Render("[Ping Limits]") + " "
	case secUptime:
		focusHint = cyanStyle.Render("[Uptime]") + " "
	case secPorts:
		focusHint = cyanStyle.Render("[Ports ↑↓/jk]") + " "
	}
	keys := dimStyle.Render("esc back  Tab focus  d period  r rescan  q quit")
	title := titleStyle.Render("← "+host) + " " + focusHint
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(keys)
	if gap < 1 {
		gap = 1
	}
	header := title + strings.Repeat(" ", gap) + keys

	// ── scrollable body ──
	body := m.renderDetailBody(host, s)
	bodyLines := strings.Split(body, "\n")

	availH := m.height - 1 // 1 for title bar
	maxScroll := len(bodyLines) - availH
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.detailScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	end := scroll + availH
	if end > len(bodyLines) {
		end = len(bodyLines)
	}

	return header + "\n" + strings.Join(bodyLines[scroll:end], "\n")
}

func (m model) renderDetailBody(host string, s *hostState) string {
	var b strings.Builder

	// ── top panels row ──
	panelW := (m.width - 6) / 2
	if panelW < 24 {
		panelW = 24
	}
	leftBox := m.boxFor(secOverview).Width(panelW).Render(buildSection("Overview", m.buildOverview(host, s)))
	rightBox := m.boxFor(secPingLimits).Width(panelW).Render(buildSection("Ping Limits", m.buildPingStats(s)))
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, leftBox, "  ", rightBox))
	b.WriteString("\n\n")

	// ── uptime graph ──
	innerW := m.width - 8
	if innerW < 20 {
		innerW = 20
	}
	graphContent := m.buildUptimeGraph(s, innerW)
	b.WriteString(m.boxFor(secUptime).Width(m.width - 4).Render(graphContent))
	b.WriteString("\n\n")

	// ── ports table ──
	portsOffset := m.portsOffset
	if len(s.ports) > 0 {
		max := len(s.ports) - maxPortRows
		if max < 0 {
			max = 0
		}
		if portsOffset > max {
			portsOffset = max
		}
	}
	b.WriteString(m.boxFor(secPorts).Width(m.width - 4).Render(m.buildPortsTable(s, portsOffset)))

	return b.String()
}

func (m model) boxFor(sec focusSection) lipgloss.Style {
	if m.detailFocus == sec {
		return focusBoxStyle
	}
	return boxStyle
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

	return []string{
		kv("Status", status),
		kv("1h Uptime", fmt.Sprintf("%.2f%%", history.UptimePercent(s.records, time.Hour))),
		kv("24h Uptime", fmt.Sprintf("%.2f%%", history.UptimePercent(s.records, 24*time.Hour))),
		kv("Hostname", rdns),
		kv("IP", ip),
		kv("Last Scan", lastScan),
	}
}

func (m model) buildPingStats(s *hostState) []string {
	if !s.initialized {
		return []string{dimStyle.Render("waiting for first ping…")}
	}

	pktSize := dimStyle.Render("—")
	if s.maxPktSize > 0 {
		pktSize = fmt.Sprintf("%d bytes", s.maxPktSize)
	}
	minInt := dimStyle.Render("—")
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

const (
	graphHeight = 6
	axisWidth   = 5
)

func (m model) buildUptimeGraph(s *hostState, width int) string {
	p := m.detailPeriod
	dur := p.Duration()
	pct := history.UptimePercent(s.records, dur)

	title := headerStyle.Render(fmt.Sprintf(
		"Uptime — %s  (%.2f%%)  [d → %s]",
		p.Label(), pct, p.Next().Label(),
	))

	if len(s.records) == 0 && !s.initialized {
		return title + "\n" + dimStyle.Render("no history yet")
	}

	barWidth := width - axisWidth
	if barWidth < 8 {
		barWidth = 8
	}

	rows := buildTimedGraph(s.records, barWidth, dur, graphHeight)
	labels := strings.Repeat(" ", axisWidth) + buildTimeLabels(barWidth, p)

	var b strings.Builder
	b.WriteString(title)
	for _, row := range rows {
		b.WriteString("\n" + row)
	}
	b.WriteString("\n" + dimStyle.Render(labels))
	return b.String()
}

func (m model) buildPortsTable(s *hostState, portsOffset int) string {
	title := headerStyle.Render("Open Ports & Protocols")

	if !s.initialized {
		return title + "\n" + dimStyle.Render("waiting for initial scan…")
	}
	if s.scanning {
		return title + "\n" + scanStyle.Render("scanning ports…")
	}
	if len(s.ports) == 0 {
		return title + "\n" + dimStyle.Render("no open ports found")
	}

	hdr := vPad(headerStyle.Render("PORT"), 8) +
		vPad(headerStyle.Render("PROTOCOL"), 16) +
		headerStyle.Render("BANNER")
	sep := dimStyle.Render(strings.Repeat("─", 60))

	rows := []string{hdr, sep}

	above := portsOffset
	if above > 0 {
		rows = append(rows, dimStyle.Render(fmt.Sprintf("  ↑ %d more above", above)))
	}

	visible := s.ports[portsOffset:]
	if len(visible) > maxPortRows {
		visible = visible[:maxPortRows]
	}
	for _, p := range visible {
		banner := p.Banner
		if banner == "" {
			banner = dimStyle.Render("—")
		}
		row := vPad(valueStyle.Render(strconv.Itoa(p.Port)), 8) +
			vPad(dimStyle.Render(p.Protocol), 16) +
			dimStyle.Render(banner)
		rows = append(rows, row)
	}

	below := len(s.ports) - portsOffset - len(visible)
	if below > 0 {
		rows = append(rows, dimStyle.Render(fmt.Sprintf("  ↓ %d more below", below)))
	}

	return title + "\n" + strings.Join(rows, "\n")
}

// ─── commands ────────────────────────────────────────────────────────────────

func tick() tea.Cmd {
	return tea.Tick(pingInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func pingCmd(host string) tea.Cmd {
	return func() tea.Msg { return pingMsg{host: host, result: scanner.Ping(host, 3)} }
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

func loadScanCmd(host string) tea.Cmd {
	return func() tea.Msg {
		r, _ := scanstore.Load(host)
		return scanLoadMsg{host: host, result: r}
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

func saveGroupCmd(hosts []string, group string) tea.Cmd {
	return func() tea.Msg {
		s, err := store.Load()
		if err != nil {
			return nil
		}
		for _, h := range hosts {
			s.AddToGroup(h, group)
		}
		if err := s.Save(); err != nil {
			return nil
		}
		return groupSavedMsg{group: group, hosts: hosts}
	}
}

func removeFromGroupCmd(host, group string) tea.Cmd {
	return func() tea.Msg {
		s, err := store.Load()
		if err != nil {
			return nil
		}
		s.RemoveFromGroup(host, group)
		if err := s.Save(); err != nil {
			return nil
		}
		return groupRemovedMsg{group: group, host: host}
	}
}

// ─── graph helpers ────────────────────────────────────────────────────────────

// buildSparkline renders records as coloured block chars.
// cells[0] (leftmost) = most recent ping; cells fill rightward as monitoring runs.
// Reading left→right: current status on left, history toward the right.
func buildSparkline(records []history.Record, sw int) string {
	type cell struct{ up, hasData bool }
	cells := make([]cell, sw)

	if n := len(records); n > 0 {
		// Place newest record at the left (cells[0]), older records to the right.
		for i := 0; i < sw && i < n; i++ {
			r := records[n-1-i]
			cells[i] = cell{up: r.Up, hasData: true}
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
		run := j - i
		switch {
		case !c.hasData:
			sb.WriteString(dimStyle.Render(strings.Repeat("░", run)))
		case c.up:
			sb.WriteString(upStyle.Render(strings.Repeat("█", run)))
		default:
			sb.WriteString(downStyle.Render(strings.Repeat("█", run)))
		}
		i = j
	}
	return sb.String()
}

// eighthBlocks gives 8 sub-row resolution steps: index 0 = empty, 8 = full block.
var eighthBlocks = []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// buildTimedGraph time-buckets records over `dur` and renders a `height`-row
// bar chart. Bar height per column encodes uptime % for that time bucket
// (tall/green = mostly up, short/red = mostly down), with eighth-block
// sub-row resolution for a smooth gradient rather than a flat on/off bar.
// A percentage axis is printed on the left of each row.
func buildTimedGraph(records []history.Record, width int, dur time.Duration, height int) []string {
	now := time.Now()
	start := now.Add(-dur)
	bucketDur := dur / time.Duration(width)
	if bucketDur < time.Second {
		bucketDur = time.Second
	}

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

	rows := make([]string, height)
	for row := 0; row < height; row++ {
		var rb strings.Builder

		pct := 100 * float64(height-row) / float64(height)
		axisLabel := fmt.Sprintf("%3.0f%%", pct)
		if row == height-1 {
			axisLabel = "  0%"
		}
		rb.WriteString(dimStyle.Render(fmt.Sprintf("%*s ", axisWidth-1, axisLabel)))

		for col := 0; col < width; col++ {
			b := buckets[col]
			if b.total == 0 {
				if row == height-1 {
					rb.WriteString(dimStyle.Render("·"))
				} else {
					rb.WriteString(" ")
				}
				continue
			}

			frac := float64(b.up) / float64(b.total)
			units := frac * float64(height) * 8
			remaining := units - float64(height-1-row)*8

			var idx int
			switch {
			case remaining >= 8:
				idx = 8
			case remaining <= 0:
				idx = 0
			default:
				idx = int(remaining) + 1
			}

			if idx == 0 {
				rb.WriteString(" ")
				continue
			}
			color := gradientColor(frac)
			rb.WriteString(lipgloss.NewStyle().Foreground(color).Render(string(eighthBlocks[idx])))
		}
		rows[row] = rb.String()
	}
	return rows
}

// gradientColor interpolates red → yellow → green based on an uptime fraction.
func gradientColor(frac float64) lipgloss.Color {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	red := [3]int{220, 50, 47}
	yellow := [3]int{230, 190, 40}
	green := [3]int{60, 200, 90}

	var c1, c2 [3]int
	var t float64
	if frac <= 0.5 {
		c1, c2, t = red, yellow, frac/0.5
	} else {
		c1, c2, t = yellow, green, (frac-0.5)/0.5
	}
	r := int(float64(c1[0]) + t*float64(c2[0]-c1[0]))
	g := int(float64(c1[1]) + t*float64(c2[1]-c1[1]))
	bl := int(float64(c1[2]) + t*float64(c2[2]-c1[2]))
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", r, g, bl))
}

// buildTimeLabels produces a width-char label line with 5 evenly spaced times.
func buildTimeLabels(width int, p period) string {
	now := time.Now()
	dur := p.Duration()
	line := []rune(strings.Repeat(" ", width))

	place := func(pos int, label string) {
		for i, c := range []rune(label) {
			if pos+i < width {
				line[pos+i] = c
			}
		}
	}

	for _, f := range []float64{0, 0.25, 0.5, 0.75} {
		t := now.Add(-dur + time.Duration(float64(dur)*f))
		label := p.TimeFmt(t)
		pos := int(float64(width) * f)
		place(pos, label)
	}
	place(width-3, "now")
	return string(line)
}

// ─── styles ──────────────────────────────────────────────────────────────────

var (
	colorCyan   = lipgloss.Color("86")
	colorGreen  = lipgloss.Color("82")
	colorRed    = lipgloss.Color("196")
	colorYellow = lipgloss.Color("226")
	colorGray   = lipgloss.Color("240")
	colorWhite  = lipgloss.Color("255")

	titleStyle     = lipgloss.NewStyle().Bold(true).Foreground(colorCyan)
	headerStyle    = lipgloss.NewStyle().Foreground(colorGray).Bold(true)
	dimStyle       = lipgloss.NewStyle().Foreground(colorGray)
	upStyle        = lipgloss.NewStyle().Foreground(colorGreen)
	downStyle      = lipgloss.NewStyle().Foreground(colorRed)
	scanStyle      = lipgloss.NewStyle().Foreground(colorYellow)
	labelStyle     = lipgloss.NewStyle().Foreground(colorGray)
	valueStyle     = lipgloss.NewStyle().Foreground(colorWhite)
	cursorStyle    = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	selStyle       = lipgloss.NewStyle().Foreground(colorYellow).Bold(true)
	cyanStyle      = lipgloss.NewStyle().Foreground(colorCyan)
	activeTabStyle = lipgloss.NewStyle().Foreground(colorCyan).Bold(true).Underline(true)

	boxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorGray).
			Padding(0, 1)

	focusBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorCyan).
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

func minmax(a, b int) (int, int) {
	if a <= b {
		return a, b
	}
	return b, a
}

func sliceContains(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}

func scanPortsToPortResult(sp []scanstore.ScanPort) []scanner.PortResult {
	out := make([]scanner.PortResult, len(sp))
	for i, p := range sp {
		out[i] = scanner.PortResult{Port: p.Port, Protocol: p.Protocol, Banner: p.Banner}
	}
	return out
}

// Run starts the full-screen TUI.
func Run(hosts []string, groups map[string][]string) error {
	p := tea.NewProgram(newModel(hosts, groups), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
