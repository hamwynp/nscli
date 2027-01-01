package model

import "testing"

func TestSettle(t *testing.T) {
	const now = 100 * 86400
	for _, c := range []struct {
		group, state string
		since        int64
		want         string
	}{
		{"apps", Bad, 0, Known},                 // blocked from the first look on
		{"dns", Odd, now - 8*86400, Known},      // for more than a week
		{"apps", Bad, now - 3600, Bad},          // since an hour ago
		{"apps", Good, 0, Good},                 // works
		{"providers", Bad, now - 30*86400, Bad}, // a provider that is gone is never usual
		{"ports", "", 0, ""},                    // not judged yet
	} {
		it := Item{Group: c.group, State: c.state, Since: c.since}
		if it.Settle(now); it.State != c.want {
			t.Errorf("%s %s since %d: %s, want %s", c.group, c.state, c.since, it.State, c.want)
		}
	}
	for _, c := range []struct {
		status  string
		changes int
		since   int64
		want    bool
	}{
		{Filtered, 0, now - 60, true},
		{Filtered, 1, now - 60, false},
		{Filtered, 3, now - 9*86400, true},
		{Open, 0, 0, false},
		{"", 0, 0, false},
	} {
		s := Site{Status: c.status, Changes: c.changes, Since: c.since}
		if s.Settle(now); s.Known != c.want {
			t.Errorf("%s, %d changes, since %d: %v", c.status, c.changes, c.since, s.Known)
		}
	}
}
