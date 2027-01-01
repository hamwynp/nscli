package db

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/hamwynp/nscli/internal/model"
)

// ---------- what is watched about the country ----------

// Item returns what is known about one thing, or nil.
func (d *DB) Item(id string) (*model.Item, error) {
	var s string
	err := d.r.QueryRow("SELECT data FROM items WHERE id=?", id).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) || err == nil && s == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var it model.Item
	return &it, json.Unmarshal([]byte(s), &it)
}

// Items returns all of them in the order they were first seen, with the last 48 hours as a line.
func (d *DB) Items(now int64) ([]model.Item, error) {
	rows, err := d.r.Query("SELECT n, data FROM items WHERE grp<>'' AND data<>'' ORDER BY n")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Item
	at := map[int64]int{}
	for rows.Next() {
		var n int64
		var s string
		if err := rows.Scan(&n, &s); err != nil {
			return nil, err
		}
		var it model.Item
		if json.Unmarshal([]byte(s), &it) != nil {
			continue
		}
		it.Line = make([]float64, SparkSlots)
		for i := range it.Line {
			it.Line[i] = -1
		}
		at[n] = len(out)
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	first := now/3600 - SparkSlots + 1
	lines, err := d.r.Query("SELECT item, ts/3600, avg(v) FROM points WHERE ts>=? GROUP BY 1, 2", first*3600)
	if err != nil {
		return nil, err
	}
	defer lines.Close()
	for lines.Next() {
		var n, hour int64
		var v float64
		if err := lines.Scan(&n, &hour, &v); err != nil {
			return nil, err
		}
		if i, ok := at[n]; ok && hour-first < SparkSlots {
			out[i].Line[hour-first] = v
		}
	}
	return out, lines.Err()
}

// AddPoints stores values of an item, or of a side of one ("providers.58224/up"). Newer versions of
// known values win.
func (d *DB) AddPoints(id, group string, list []model.Point) error {
	return d.tx(func(t *sql.Tx) error {
		if _, err := t.Exec("INSERT INTO items (id, grp) VALUES (?,?) ON CONFLICT DO NOTHING", id, group); err != nil {
			return err
		}
		var n int64
		if err := t.QueryRow("SELECT n FROM items WHERE id=?", id).Scan(&n); err != nil {
			return err
		}
		for _, p := range list {
			if _, err := t.Exec("INSERT INTO points VALUES (?,?,?) ON CONFLICT DO UPDATE SET v=excluded.v", n, p.T, p.V); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) SaveItem(it model.Item) error {
	it.Line = nil
	data, err := json.Marshal(it)
	if err != nil {
		return err
	}
	_, err = d.w.Exec("INSERT INTO items (id, grp, data) VALUES (?,?,?) ON CONFLICT DO UPDATE SET data=excluded.data", it.ID, it.Group, string(data))
	return err
}

func (d *DB) RemoveItem(id string) error {
	return d.tx(func(t *sql.Tx) error {
		if _, err := t.Exec("DELETE FROM points WHERE item IN (SELECT n FROM items WHERE id=?)", id); err != nil {
			return err
		}
		_, err := t.Exec("DELETE FROM items WHERE id=?", id)
		return err
	})
}

// Usual is the middle of an item's values in the 30 days before now, and how many there are.
func (d *DB) Usual(id string, now int64) (v float64, n int, err error) {
	const from = " FROM points WHERE item=(SELECT n FROM items WHERE id=?1) AND ts>=?2 AND ts<?3"
	if err := d.r.QueryRow("SELECT count(*)"+from, id, now-30*86400, now).Scan(&n); err != nil || n == 0 {
		return 0, 0, err
	}
	err = d.r.QueryRow("SELECT v"+from+" ORDER BY v LIMIT 1 OFFSET ?4", id, now-30*86400, now, n/2).Scan(&v)
	return v, n, err
}

// Points cuts an item's values into the slices of a range. Slices without any are left out.
func (d *DB) Points(id string, r model.Range, now int64) ([]model.Point, error) {
	first, _ := cut(r, now)
	rows, err := d.r.Query("SELECT ts/?1*?1, avg(v) FROM points WHERE item=(SELECT n FROM items WHERE id=?2) AND ts>=?3 GROUP BY 1 ORDER BY 1", r.Step, id, first)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Point{}
	for rows.Next() {
		var p model.Point
		if err := rows.Scan(&p.T, &p.V); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- dossiers ----------

func (d *DB) SaveDossier(site int64, x model.Dossier) error {
	data, err := json.Marshal(x)
	if err != nil {
		return err
	}
	_, err = d.w.Exec("INSERT INTO dossiers VALUES (?,?,?) ON CONFLICT DO UPDATE SET ts=excluded.ts, data=excluded.data", site, x.At, string(data))
	return err
}

// Dossier returns nil if there is none yet.
func (d *DB) Dossier(site int64) *model.Dossier {
	var s string
	if d.r.QueryRow("SELECT data FROM dossiers WHERE site=?", site).Scan(&s) != nil {
		return nil
	}
	var x model.Dossier
	if json.Unmarshal([]byte(s), &x) != nil {
		return nil
	}
	return &x
}

// Fact notes what is true about a site now ("issuer" is "Let's Encrypt"). It returns the value from
// before when this one is new: not the first ever, and not seen for 30 days. A site that goes back
// and forth between two servers is news once.
func (d *DB) Fact(site int64, key, value string, now int64) (before string, err error) {
	if value == "" {
		return "", nil
	}
	err = d.tx(func(t *sql.Tx) error {
		var last int64
		err := t.QueryRow("SELECT last FROM facts WHERE site=? AND key=? AND value=?", site, key, value).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last < now-30*86400 {
			err := t.QueryRow("SELECT value FROM facts WHERE site=? AND key=? AND value<>? ORDER BY last DESC LIMIT 1", site, key, value).Scan(&before)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		_, err = t.Exec("INSERT INTO facts VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET last=excluded.last", site, key, value, now)
		return err
	})
	return before, err
}

// ---------- who owns which addresses ----------

// Net is a block of addresses and its owner.
type Net struct {
	Prefix string
	AS     int
	Owner  string
	CC     string
	At     int64
}

func (d *DB) Nets() ([]Net, error) {
	rows, err := d.r.Query("SELECT prefix, asn, owner, cc, ts FROM nets")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Net
	for rows.Next() {
		var n Net
		if err := rows.Scan(&n.Prefix, &n.AS, &n.Owner, &n.CC, &n.At); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) SaveNet(n Net) error {
	_, err := d.w.Exec("INSERT INTO nets VALUES (?,?,?,?,?) ON CONFLICT DO UPDATE SET asn=excluded.asn, owner=excluded.owner, cc=excluded.cc, ts=excluded.ts", n.Prefix, n.AS, n.Owner, n.CC, n.At)
	return err
}

func (d *DB) SetOwner(site int64, as int, owner string) error {
	_, err := d.w.Exec("UPDATE sites SET asn=?, owner=? WHERE id=?", as, owner, site)
	return err
}
