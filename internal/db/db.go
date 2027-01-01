// Package db is the history: one SQLite file. Single checks are kept for a month, hourly numbers
// and every change of state forever.
package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // the driver, in pure Go so one binary runs anywhere

	"github.com/hamwynp/nscli/internal/model"
)

const schema = `
CREATE TABLE IF NOT EXISTS sites (id INTEGER PRIMARY KEY, host TEXT UNIQUE NOT NULL, mine INT NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT '', layers TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '',
  since INT NOT NULL DEFAULT 0, checked INT NOT NULL DEFAULT 0, ips TEXT NOT NULL DEFAULT '',
  ok INT NOT NULL DEFAULT 0, rtt REAL NOT NULL DEFAULT 0, report TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS groups (name TEXT, site INT, PRIMARY KEY (name, site)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS groups_site ON groups (site);
CREATE TABLE IF NOT EXISTS samples (site INT, ts INT, ok INT, rtt REAL, PRIMARY KEY (site, ts)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS hourly (site INT, hour INT, n INT, up INT, rtt REAL, max REAL, PRIMARY KEY (site, hour)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS hourly_hour ON hourly (hour);
CREATE TABLE IF NOT EXISTS periods (site INT, start INT, end INT NOT NULL DEFAULT 0, status TEXT, detail TEXT, PRIMARY KEY (site, start)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS pulses (ts INTEGER PRIMARY KEY, state TEXT, dom_ok INT, dom_n INT, intl_ok INT, intl_n INT, dom_rtt REAL, intl_rtt REAL, gw INT);
CREATE TABLE IF NOT EXISTS protos (id TEXT, ts INT, ok INT, ms REAL, detail TEXT, PRIMARY KEY (id, ts)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS speeds (ts INT, kind TEXT, mbps REAL, PRIMARY KEY (ts, kind)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS census (ts INT, scope TEXT, status TEXT, n INT, PRIMARY KEY (ts, scope, status)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS limits (site INT, ts INT, data TEXT, PRIMARY KEY (site, ts)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS events (id INTEGER PRIMARY KEY, ts INT, kind TEXT, site TEXT, was TEXT, now TEXT, text TEXT);
CREATE INDEX IF NOT EXISTS events_ts ON events (ts);
CREATE TABLE IF NOT EXISTS items (n INTEGER PRIMARY KEY, id TEXT UNIQUE NOT NULL, grp TEXT NOT NULL, data TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS points (item INT, ts INT, v REAL, PRIMARY KEY (item, ts)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS points_ts ON points (ts);
CREATE TABLE IF NOT EXISTS dossiers (site INTEGER PRIMARY KEY, ts INT, data TEXT);
CREATE TABLE IF NOT EXISTS facts (site INT, key TEXT, value TEXT, last INT, PRIMARY KEY (site, key, value)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS nets (prefix TEXT PRIMARY KEY, asn INT, owner TEXT, cc TEXT, ts INT) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS sessions (hash TEXT PRIMARY KEY, expires INT);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT);`

// NetSite is the "site" the whole connection's periods are stored under.
const NetSite = 0

type DB struct {
	w, r *sql.DB // one writer, several readers
	mu   sync.Mutex
}

func Open(path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	w, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if _, err := w.Exec(schema); err != nil {
		w.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := upgrade(w); err != nil {
		w.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	r, err := sql.Open("sqlite", dsn)
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(4)
	return &DB{w: w, r: r}, nil
}

// upgrade adds the columns that files from 1.0 don't have.
func upgrade(w *sql.DB) error {
	for _, c := range []struct{ table, column, kind, then string }{
		{"sites", "asn", "INT NOT NULL DEFAULT 0", ""},
		{"sites", "owner", "TEXT NOT NULL DEFAULT ''", ""},
		{"events", "level", "INT NOT NULL DEFAULT 1", "UPDATE events SET level=2 WHERE kind IN ('net', 'proto')"},
	} {
		var n int
		if err := w.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name=?", c.table, c.column).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := w.Exec("ALTER TABLE " + c.table + " ADD COLUMN " + c.column + " " + c.kind); err != nil {
			return err
		}
		if c.then != "" {
			if _, err := w.Exec(c.then); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *DB) Close() error { return errors.Join(d.r.Close(), d.w.Close()) }

func (d *DB) tx(f func(*sql.Tx) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.w.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback() //nolint:errcheck // a no-op after Commit
	if err := f(t); err != nil {
		return err
	}
	return t.Commit()
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// ---------- meta ----------

func (d *DB) Meta(key string) string {
	var v string
	_ = d.r.QueryRow("SELECT value FROM meta WHERE key=?", key).Scan(&v)
	return v
}

func (d *DB) SetMeta(key, value string) error {
	_, err := d.w.Exec("INSERT INTO meta VALUES (?,?) ON CONFLICT DO UPDATE SET value=excluded.value", key, value)
	return err
}

// ---------- sessions of the web panel ----------

func (d *DB) AddSession(hash string, expires, now int64) error {
	return d.tx(func(t *sql.Tx) error {
		if _, err := t.Exec("DELETE FROM sessions WHERE expires < ?", now); err != nil {
			return err
		}
		_, err := t.Exec("INSERT INTO sessions VALUES (?,?)", hash, expires)
		return err
	})
}

func (d *DB) HasSession(hash string, now int64) bool {
	var n int
	_ = d.r.QueryRow("SELECT count(*) FROM sessions WHERE hash=? AND expires>?", hash, now).Scan(&n)
	return n > 0
}

func (d *DB) DropSession(hash string) error {
	_, err := d.w.Exec("DELETE FROM sessions WHERE hash=?", hash)
	return err
}

func (d *DB) DropSessions() error {
	_, err := d.w.Exec("DELETE FROM sessions")
	return err
}

// ---------- sites ----------

// AddSites adds the ones that are missing and returns how many that was. With a group, all of
// them join it; with mine, all of them are marked as the user's own.
func (d *DB) AddSites(hosts []string, group string, mine bool) (int, error) {
	added := 0
	err := d.tx(func(t *sql.Tx) error {
		for _, h := range hosts {
			res, err := t.Exec("INSERT INTO sites (host) VALUES (?) ON CONFLICT DO NOTHING", h)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			added += int(n)
			if mine {
				if _, err := t.Exec("UPDATE sites SET mine=1 WHERE host=?", h); err != nil {
					return err
				}
			}
			if group != "" {
				if _, err := t.Exec("INSERT INTO groups SELECT ?, id FROM sites WHERE host=? ON CONFLICT DO NOTHING", group, h); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return added, err
}

// RemoveSite forgets a site and its history. Its lines in the events stay.
func (d *DB) RemoveSite(host string) (bool, error) {
	found := false
	err := d.tx(func(t *sql.Tx) error {
		var id int64
		if err := t.QueryRow("SELECT id FROM sites WHERE host=?", host).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		found = true
		for _, q := range []string{"groups", "samples", "hourly", "periods", "limits", "dossiers", "facts"} {
			if _, err := t.Exec("DELETE FROM "+q+" WHERE site=?", id); err != nil {
				return err
			}
		}
		_, err := t.Exec("DELETE FROM sites WHERE id=?", id)
		return err
	})
	return found, err
}

func (d *DB) Ungroup(hosts []string, group string) error {
	return d.tx(func(t *sql.Tx) error {
		for _, h := range hosts {
			if _, err := t.Exec("DELETE FROM groups WHERE name=? AND site=(SELECT id FROM sites WHERE host=?)", group, h); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) SetMine(host string, mine bool) error {
	_, err := d.w.Exec("UPDATE sites SET mine=? WHERE host=?", mine, host)
	return err
}

// Sites returns every site without its history, by name.
func (d *DB) Sites() ([]model.Site, error) {
	rows, err := d.r.Query(`SELECT id, host, mine, status, layers, detail, since, checked, ips, ok, rtt, asn, owner,
		coalesce((SELECT group_concat(name) FROM groups WHERE site=id), ''),
		(SELECT count(*) FROM periods WHERE site=id) FROM sites ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Site
	for rows.Next() {
		s := model.Site{Uptime: -1}
		var layers, ips, groups string
		if err := rows.Scan(&s.ID, &s.Host, &s.Mine, &s.Status, &layers, &s.Detail, &s.Since, &s.Checked, &ips, &s.OK, &s.RTT, &s.AS, &s.Owner, &groups, &s.Changes); err != nil {
			return nil, err
		}
		s.Changes = max(s.Changes-1, 0)
		s.Layers, s.IPs, s.Groups = split(layers), split(ips), split(groups)
		sort.Strings(s.Groups)
		out = append(out, s)
	}
	return out, rows.Err()
}

// SparkSlots is how many hours a site's little history bar covers.
const SparkSlots = 48

// Sparks fills in the last 48 hours and the 24-hour uptime of each site, and whether its state is news.
func (d *DB) Sparks(sites []model.Site, now int64) error {
	first := now/3600 - SparkSlots + 1
	at := make(map[int64]int, len(sites))
	type sum struct{ n, up int }
	day := make([]sum, len(sites))
	for i := range sites {
		at[sites[i].ID] = i
		sites[i].Settle(now)
		sites[i].Spark = make([]int, SparkSlots)
		for j := range sites[i].Spark {
			sites[i].Spark[j] = -1
		}
	}
	rows, err := d.r.Query("SELECT site, hour, n, up FROM hourly WHERE hour>=?", first)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, hour int64
		var n, up int
		if err := rows.Scan(&id, &hour, &n, &up); err != nil {
			return err
		}
		i, ok := at[id]
		if !ok || n == 0 || hour-first >= SparkSlots {
			continue
		}
		sites[i].Spark[hour-first] = up * 100 / n
		if hour > now/3600-24 {
			day[i].n += n
			day[i].up += up
		}
	}
	for i, s := range day {
		if s.n > 0 {
			sites[i].Uptime = float64(s.up) * 100 / float64(s.n)
		}
	}
	return rows.Err()
}

// Sample is one check of one site.
type Sample struct {
	Site int64
	At   int64
	OK   bool
	RTT  float64
}

func (d *DB) AddSamples(list []Sample, keepSince int64) error {
	return d.tx(func(t *sql.Tx) error {
		for _, s := range list {
			rtt := s.RTT
			if !s.OK {
				rtt = 0
			}
			if s.At >= keepSince {
				if _, err := t.Exec("INSERT INTO samples VALUES (?,?,?,?) ON CONFLICT DO NOTHING", s.Site, s.At, s.OK, rtt); err != nil {
					return err
				}
			}
			up := 0
			if s.OK {
				up = 1
			}
			if _, err := t.Exec(`INSERT INTO hourly VALUES (?,?,1,?,?,?) ON CONFLICT DO UPDATE SET n=n+1, up=up+excluded.up,
				rtt=rtt+excluded.rtt, max=max(max, excluded.max)`, s.Site, s.At/3600, up, rtt, rtt); err != nil {
				return err
			}
			if s.At >= keepSince {
				if _, err := t.Exec("UPDATE sites SET ok=?, rtt=?, checked=max(checked, ?) WHERE id=?", s.OK, rtt, s.At, s.Site); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// SaveReport stores the latest look at a site; changed starts a new period.
func (d *DB) SaveReport(id int64, r model.Report, changed bool) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return d.tx(func(t *sql.Tx) error {
		if _, err := t.Exec("UPDATE sites SET layers=?, detail=?, checked=?, report=? WHERE id=?",
			strings.Join(r.Layers, ","), r.Detail, r.At, string(data), id); err != nil {
			return err
		}
		if len(r.IPs) > 0 {
			if _, err := t.Exec("UPDATE sites SET ips=? WHERE id=?", strings.Join(r.IPs, ","), id); err != nil {
				return err
			}
		}
		if !changed {
			return nil
		}
		if _, err := t.Exec("UPDATE sites SET status=?, since=? WHERE id=?", r.Status, r.At, id); err != nil {
			return err
		}
		return startPeriod(t, id, r.At, r.Status, r.Detail)
	})
}

func startPeriod(t *sql.Tx, id, at int64, status, detail string) error {
	if _, err := t.Exec("UPDATE periods SET end=? WHERE site=? AND end=0", at, id); err != nil {
		return err
	}
	_, err := t.Exec("INSERT INTO periods VALUES (?,?,0,?,?) ON CONFLICT DO UPDATE SET end=0, status=excluded.status, detail=excluded.detail", id, at, status, detail)
	return err
}

func (d *DB) Report(id int64) *model.Report {
	var s string
	if d.r.QueryRow("SELECT report FROM sites WHERE id=?", id).Scan(&s) != nil || s == "" {
		return nil
	}
	var r model.Report
	if json.Unmarshal([]byte(s), &r) != nil {
		return nil
	}
	return &r
}

// Periods returns the ones that touch the time after since, newest first.
func (d *DB) Periods(id, since int64, limit int) ([]model.Period, error) {
	rows, err := d.r.Query("SELECT start, end, status, detail FROM periods WHERE site=? AND (end=0 OR end>?) ORDER BY start DESC LIMIT ?", id, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Period{}
	for rows.Next() {
		var p model.Period
		if err := rows.Scan(&p.Start, &p.End, &p.Status, &p.Detail); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// cut returns the start of the first slice and how many slices the range has. The last slice holds now.
func cut(r model.Range, now int64) (first int64, n int) {
	n = int(r.Len / r.Step)
	return (now/r.Step - int64(n) + 1) * r.Step, n
}

// SiteBuckets cuts a site's history into the slices of a range.
func (d *DB) SiteBuckets(id int64, r model.Range, now int64) ([]model.Bucket, float64, error) {
	first, n := cut(r, now)
	out := make([]model.Bucket, n)
	for i := range out {
		out[i].T = first + int64(i)*r.Step
	}
	q := "SELECT ts/?1, count(*), sum(ok), sum(rtt), max(rtt) FROM samples WHERE site=?2 AND ts>=?3 GROUP BY 1"
	if r.Step >= 3600 {
		q = "SELECT hour*3600/?1, sum(n), sum(up), sum(rtt), max(max) FROM hourly WHERE site=?2 AND hour>=?3/3600 GROUP BY 1"
	}
	rows, err := d.r.Query(q, r.Step, id, first)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	all, allUp := 0, 0
	for rows.Next() {
		var slot int64
		var cnt, up int
		var rtt, hi float64
		if err := rows.Scan(&slot, &cnt, &up, &rtt, &hi); err != nil {
			return nil, 0, err
		}
		i := int(slot - first/r.Step)
		if i < 0 || i >= n || cnt == 0 {
			continue
		}
		all, allUp = all+cnt, allUp+up
		out[i].N, out[i].Up, out[i].Max = cnt, float64(up)*100/float64(cnt), hi
		if up > 0 {
			out[i].RTT = rtt / float64(up)
		}
	}
	uptime := -1.0
	if all > 0 {
		uptime = float64(allUp) * 100 / float64(all)
	}
	return out, uptime, rows.Err()
}

// ---------- the connection ----------

func (d *DB) AddPulse(p model.Pulse) error {
	_, err := d.w.Exec("INSERT INTO pulses VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING",
		p.At, p.State, p.DomOK, p.DomN, p.IntlOK, p.IntlN, p.DomRTT, p.IntlRTT, p.Gateway)
	return err
}

func (d *DB) LastPulse() (p model.Pulse) {
	_ = d.r.QueryRow("SELECT ts, state, dom_ok, dom_n, intl_ok, intl_n, dom_rtt, intl_rtt, gw FROM pulses ORDER BY ts DESC LIMIT 1").
		Scan(&p.At, &p.State, &p.DomOK, &p.DomN, &p.IntlOK, &p.IntlN, &p.DomRTT, &p.IntlRTT, &p.Gateway)
	return p
}

func (d *DB) FirstPulse() (ts int64) {
	_ = d.r.QueryRow("SELECT coalesce(min(ts), 0) FROM pulses").Scan(&ts)
	return ts
}

// StartNet begins a new period of the whole connection.
func (d *DB) StartNet(at int64, state string) error {
	return d.tx(func(t *sql.Tx) error { return startPeriod(t, NetSite, at, state, "") })
}

// StopNet ends the current one, so time the daemon was off counts as no state at all.
func (d *DB) StopNet(at int64) error {
	_, err := d.w.Exec("UPDATE periods SET end=? WHERE site=0 AND end=0", at)
	return err
}

func (d *DB) NetBuckets(r model.Range, now int64) ([]model.NetBucket, error) {
	first, n := cut(r, now)
	out := make([]model.NetBucket, n)
	for i := range out {
		out[i].T = first + int64(i)*r.Step
	}
	rows, err := d.r.Query(`SELECT ts/?1, count(*), sum(dom_ok)*100.0/max(sum(dom_n),1), sum(intl_ok)*100.0/max(sum(intl_n),1),
		coalesce(avg(nullif(dom_rtt,0)),0), coalesce(avg(nullif(intl_rtt,0)),0),
		max(CASE state WHEN 'offline' THEN 3 WHEN 'national' THEN 2 WHEN 'limited' THEN 1 ELSE 0 END)
		FROM pulses WHERE ts>=?2 GROUP BY 1`, r.Step, first)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := []string{model.Online, model.Limited, model.National, model.Offline}
	for rows.Next() {
		var slot int64
		var b model.NetBucket
		var worst int
		if err := rows.Scan(&slot, &b.N, &b.Dom, &b.Intl, &b.DomRTT, &b.IntlRTT, &worst); err != nil {
			return nil, err
		}
		if i := int(slot - first/r.Step); i >= 0 && i < n {
			b.T, b.State = out[i].T, states[worst]
			out[i] = b
		}
	}
	return out, rows.Err()
}

// ---------- protocols, speed, counts ----------

func (d *DB) AddProto(p model.Proto) error {
	_, err := d.w.Exec("INSERT INTO protos VALUES (?,?,?,?,?) ON CONFLICT DO NOTHING", p.ID, p.At, p.OK, p.Ms, p.Detail)
	return err
}

// Proto fills in the last result, since when it has been that way, and the strip.
func (d *DB) Proto(p *model.Proto, r model.Range, now int64) error {
	err := d.r.QueryRow("SELECT ts, ok, ms, detail FROM protos WHERE id=? ORDER BY ts DESC LIMIT 1", p.ID).Scan(&p.At, &p.OK, &p.Ms, &p.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := d.r.QueryRow(`SELECT coalesce(min(ts), 0) FROM protos WHERE id=?1 AND ts >
		coalesce((SELECT max(ts) FROM protos WHERE id=?1 AND ok<>?2), 0)`, p.ID, p.OK).Scan(&p.Since); err != nil {
		return err
	}
	if !p.OK {
		var worked bool
		if err := d.r.QueryRow("SELECT EXISTS (SELECT 1 FROM protos WHERE id=? AND ok=1)", p.ID).Scan(&worked); err != nil {
			return err
		}
		p.Known = !worked || now-p.Since > model.Fresh
	}
	const slots = 48
	step := r.Len / slots
	first := now - r.Len
	p.Strip = make([]int, slots)
	for i := range p.Strip {
		p.Strip[i] = -1
	}
	rows, err := d.r.Query("SELECT (ts-?2-1)/?1, sum(ok)*100/count(*) FROM protos WHERE id=?3 AND ts>?2 GROUP BY 1", step, first, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i, v int
		if err := rows.Scan(&i, &v); err != nil {
			return err
		}
		if i >= 0 && i < slots {
			p.Strip[i] = v
		}
	}
	return rows.Err()
}

func (d *DB) AddSpeed(s model.Speed) error {
	_, err := d.w.Exec("INSERT INTO speeds VALUES (?,?,?) ON CONFLICT DO NOTHING", s.At, s.Kind, s.Mbps)
	return err
}

func (d *DB) Speeds(since int64) ([]model.Speed, error) {
	rows, err := d.r.Query("SELECT ts, kind, mbps FROM speeds WHERE ts>=? ORDER BY ts", since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Speed{}
	for rows.Next() {
		var s model.Speed
		if err := rows.Scan(&s.At, &s.Kind, &s.Mbps); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) AddCensus(at int64, scope string, counts map[string]int) error {
	return d.tx(func(t *sql.Tx) error {
		for _, st := range model.Statuses {
			if _, err := t.Exec("INSERT INTO census VALUES (?,?,?,?) ON CONFLICT DO NOTHING", at, scope, st, counts[st]); err != nil {
				return err
			}
		}
		return nil
	})
}

// CensusSince thins a long range out to about 200 points.
func (d *DB) CensusSince(scope string, since, now int64) ([]model.Census, error) {
	step := max((now-since)/200, 1)
	rows, err := d.r.Query(`SELECT ts, status, n FROM census WHERE scope=?1 AND ts IN
		(SELECT max(ts) FROM census WHERE scope=?1 AND ts>=?2 GROUP BY ts/?3) ORDER BY ts`, scope, since, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Census{}
	for rows.Next() {
		var at int64
		var st string
		var n int
		if err := rows.Scan(&at, &st, &n); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].At != at {
			out = append(out, model.Census{At: at, Counts: map[string]int{}})
		}
		out[len(out)-1].Counts[st] = n
	}
	return out, rows.Err()
}

// ---------- limits ----------

func (d *DB) AddLimits(id int64, l model.Limits) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = d.w.Exec("INSERT INTO limits VALUES (?,?,?) ON CONFLICT DO UPDATE SET data=excluded.data", id, l.At, string(data))
	return err
}

// Limits returns the newest measurements first.
func (d *DB) Limits(id int64, n int) ([]model.Limits, error) {
	rows, err := d.r.Query("SELECT data FROM limits WHERE site=? ORDER BY ts DESC LIMIT ?", id, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Limits
	for rows.Next() {
		var s string
		var l model.Limits
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(s), &l) == nil {
			out = append(out, l)
		}
	}
	return out, rows.Err()
}

// ---------- events ----------

func (d *DB) AddEvent(e model.Event) error {
	_, err := d.w.Exec("INSERT INTO events (ts, kind, site, was, now, text, level) VALUES (?,?,?,?,?,?,?)", e.At, e.Kind, e.Site, e.From, e.To, e.Text, e.Level)
	return err
}

// Filter picks events. Empty fields don't limit anything.
type Filter struct {
	Kind, Site, Q string
	Level         int   // this important or more
	Before, After int64 // ids
	Limit         int
}

// Events returns the newest first.
func (d *DB) Events(f Filter) ([]model.Event, error) {
	where, args := []string{"level>=?"}, []any{f.Level}
	add := func(cond string, v any) { where, args = append(where, cond), append(args, v) }
	if f.Kind != "" {
		add("kind=?", f.Kind)
	}
	if f.Site != "" {
		add("site=?", f.Site)
	}
	if f.Q != "" {
		where, args = append(where, "(instr(lower(text), lower(?)) OR instr(site, lower(?)))"), append(args, f.Q, f.Q)
	}
	if f.Before > 0 {
		add("id<?", f.Before)
	}
	if f.After > 0 {
		add("id>?", f.After)
	}
	rows, err := d.r.Query("SELECT id, ts, kind, site, was, now, text, level FROM events WHERE "+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Event{}
	for rows.Next() {
		var e model.Event
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Site, &e.From, &e.To, &e.Text, &e.Level); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Fold joins events that went the same way within a quarter of an hour, so a wave of filtering is
// one line and not two hundred. Newest first, as Events returns them.
func Fold(list []model.Event) []model.Event {
	out := []model.Event{}
next:
	for _, e := range list {
		if e.Kind == "site" || e.Kind == "country" && e.From != "" {
			for i := len(out) - 1; i >= 0 && out[i].At-e.At < 900; i-- {
				o := &out[i]
				if o.Kind != e.Kind || o.From != e.From || o.To != e.To || o.Site == e.Site || section(*o) != section(e) {
					continue
				}
				if o.Hosts == nil {
					o.Hosts, o.Parts = []string{subject(*o)}, []model.Part{part(*o)}
				}
				if !slices.Contains(o.Hosts, subject(e)) {
					o.Hosts, o.Parts = append(o.Hosts, subject(e)), append(o.Parts, part(e))
				}
				if e.Kind == "site" {
					o.Site = ""
					o.Text = fmt.Sprintf("%d sites went from %s to %s", len(o.Hosts), e.From, e.To)
				} else {
					o.Site = section(e) + "."
					o.Text = fmt.Sprintf("%s: %d went from %s to %s", model.GroupName(section(e)), len(o.Hosts), e.From, e.To)
				}
				if len(o.Hosts) >= 10 || e.Kind == "country" && len(o.Hosts) >= 5 {
					o.Level = model.Important
				}
				continue next
			}
		}
		out = append(out, e)
	}
	return out
}

// section is the group of a country event: "dns" for "dns.8.8.8.8".
func section(e model.Event) string {
	if e.Kind != "country" {
		return ""
	}
	s, _, _ := strings.Cut(e.Site, ".")
	return s
}

func part(e model.Event) model.Part {
	_, why, _ := strings.Cut(e.Text, ": ")
	return model.Part{Site: e.Site, Name: subject(e), At: e.At, Detail: why}
}

// subject is what an event is about, in words.
func subject(e model.Event) string {
	if e.Kind != "country" {
		return e.Site
	}
	s, _, _ := strings.Cut(e.Text, ": ")
	return s
}

// Prune drops single checks from before the given time. Pulses and protocol checks stay for a year;
// of the country's values one an hour stays forever.
func (d *DB) Prune(before, yearAgo int64) error {
	if _, err := d.w.Exec("DELETE FROM samples WHERE ts<?", before); err != nil {
		return err
	}
	if _, err := d.w.Exec(`DELETE FROM points WHERE ts<?1 AND (item, ts) NOT IN
		(SELECT item, min(ts) FROM points WHERE ts<?1 GROUP BY item, ts/3600)`, before); err != nil {
		return err
	}
	if _, err := d.w.Exec("DELETE FROM facts WHERE last<?", yearAgo); err != nil {
		return err
	}
	_, err := d.w.Exec("DELETE FROM pulses WHERE ts<?", yearAgo-30*86400)
	return err
}
