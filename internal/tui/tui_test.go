package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/hamwynp/nscli/internal/client"
)

// run carries out a command and everything it leads to, but not the clock.
func run(a *app, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch m := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range m {
			run(a, c)
		}
	case loaded, finished:
		_, next := a.Update(m)
		run(a, next)
	}
}

func start(t *testing.T) (*app, func(keys ...string)) {
	t.Helper()
	c, err := client.Open(client.Options{Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	a := newApp(c)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	run(a, a.load())
	special := map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "ctrl+d": tea.KeyCtrlD, "backspace": tea.KeyBackspace}
	return a, func(keys ...string) {
		for _, k := range keys {
			m := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			if typ, ok := special[k]; ok {
				m = tea.KeyMsg{Type: typ}
			}
			if k == " " {
				m = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
			}
			_, cmd := a.Update(m)
			run(a, cmd)
		}
	}
}

func want(t *testing.T, a *app, texts ...string) {
	t.Helper()
	s := ansi.Strip(a.View())
	for _, x := range texts {
		if !strings.Contains(s, x) {
			t.Fatalf("no %q in\n%s", x, s)
		}
	}
}

func TestPagesFitAnyWindow(t *testing.T) {
	t.Parallel()
	a, press := start(t)
	pages := [][]string{{"1"}, {"2"}, {"2", "j", "enter"}, {"3"}, {"4"}, {"4", "enter"}, {"5"}, {"?"}}
	for _, size := range [][2]int{{130, 40}, {80, 24}, {40, 12}, {20, 6}, {250, 70}} {
		for _, p := range pages {
			a.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			press(p...)
			press("G")
			lines := strings.Split(a.View(), "\n")
			if len(lines) != size[1] {
				t.Errorf("%v at %v: %d lines", p, size, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%v at %v: a line of %d", p, size, w)
				}
			}
			press("esc")
		}
	}
}

func TestSearchGroupSelect(t *testing.T) {
	t.Parallel()
	a, press := start(t)
	press("3", "/", "g", "i", "t", "enter")
	want(t, a, "github.com", "gitlab.com", "1 / 2")
	press("v", "j", "y", "c", "o", "d", "e", "enter")
	want(t, a, "code")
	press("esc", "tab")
	if g := a.groups()[a.group]; g != "code" || a.length() != 2 {
		t.Fatal(g, a.length())
	}
	press("x") // out of the group, not gone
	if a.length() != 1 {
		t.Error("still in the group")
	}
	press("3")
	a.group = 0
	press("/", "g", "i", "t", "h", "u", "b", "enter", "x")
	want(t, a, "Remove github.com and the history?")
	press("n")
	if a.length() != 1 {
		t.Error("n should keep it")
	}
	press("x", "y", "esc")
	if a.length() != 29 {
		t.Error("removed one of 30, left:", a.length())
	}
}

func TestDetailAndRanges(t *testing.T) {
	t.Parallel()
	a, press := start(t)
	press("4", "enter")
	want(t, a, "example-shop.ir", "Uptime", "Last 24 hours")
	press("d")
	want(t, a, "Last 7 days")
	press("G")
	want(t, a, "Registered until")
	press("m", "esc")
	if a.length() != 1 {
		t.Error("it should no longer be one of the own servers")
	}
	press("a", "x", ".", "i", "r", "enter")
	want(t, a, "x.ir")
}

func TestEvents(t *testing.T) {
	t.Parallel()
	a, press := start(t)
	press("5")
	want(t, a, "2 sites went from open to refused ▸", "Only the national network works")
	n := a.length()
	for a.eventRows()[a.cursor[events]].e.Parts == nil {
		press("j")
	}
	press("enter")
	want(t, a, "adobe.com", "docker.com", "▾")
	if a.length() != n+2 {
		t.Error("unfolded to", a.length(), "from", n)
	}
	press("j", "esc")
	if a.length() != n || a.eventRows()[a.cursor[events]].e.Parts == nil {
		t.Error("esc should fold it and stay on it")
	}
	press("g", "g")
	press("f")
	want(t, a, "net only")
	press("f", "f", "f", "f", "f", "f", "f", "f", "/", "q", "u", "i", "c", "enter")
	if a.length() != 2 {
		t.Error("search found", a.length())
	}
}

func TestNoKeyGuides(t *testing.T) {
	t.Parallel()
	a, press := start(t)
	for _, v := range []string{"1", "2", "3", "4", "5"} {
		press(v)
		if s := ansi.Strip(a.View()); strings.Contains(s, "j/k") || strings.Contains(strings.ToLower(s), "esc ") {
			t.Error("a key guide on page", v)
		}
	}
	press("?")
	want(t, a, "Half a page")
}

func TestCountry(t *testing.T) {
	a, press := start(t)
	press("2")
	want(t, a, "Seen from abroad", "Networks the world has a way to", "41,4")
	press("/", "m", "o", "b", "i", "l", "e", "enter")
	want(t, a, "Second Mobile", "Example Mobile")
	if strings.Contains(a.View(), "Cloudflare") {
		t.Error("the search lets everything through")
	}
	press("esc", "f")
	if strings.Contains(a.View(), "Example Fiber") {
		t.Error("f should hide what is as usual")
	}
	press("f", "j", "enter")
	want(t, a, "as usual", "Usually", "Measured")
	press("esc")
	want(t, a, "Providers")
}

func TestDossier(t *testing.T) {
	a, press := start(t)
	a.Update(tea.WindowSizeMsg{Width: 150, Height: 220})
	press("3", "/", "g", "i", "t", "h", "u", "b", "enter", "enter")
	want(t, a, "Where it lives", "Example Cloud", "AS64512, Frankfurt am Main, DE", "What DNS servers say", "Registration", "Loads parts from", "Also on", "What changed")
}
