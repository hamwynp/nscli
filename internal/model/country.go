package model

// How one thing about the country's network is doing. A state says what is, not whether it is new:
// something can be blocked for years.
const (
	Good = "good"
	Odd  = "odd" // partly, slower or fewer than usual
	Bad  = "bad"
	// Known is never stored: it is what a lasting Odd or Bad is shown as. See Item.Settle.
	Known = "known"
)

// Fresh is how long a change stays news.
const Fresh = 7 * 86400

// Settle turns trouble that has been there from the first look on, or for more than a week, into
// Known: where Telegram is blocked for years, that is the usual state and no news. What is judged
// against its own usual numbers stays as it is.
func (i *Item) Settle(now int64) {
	switch i.Group {
	case "apps", "dns", "hosting", "names", "ports":
		if (i.State == Odd || i.State == Bad) && (i.Since == 0 || now-i.Since > Fresh) {
			i.State = Known
		}
	}
}

// Item is one thing that is watched about the country's network: a provider, a gateway, a DNS server.
type Item struct {
	ID     string    `json:"id"`
	Group  string    `json:"group"`
	Name   string    `json:"name"`
	Note   string    `json:"note,omitempty"` // what it is
	State  string    `json:"state,omitempty"`
	Value  float64   `json:"value"`
	Unit   string    `json:"unit,omitempty"`  // "ms", "%", or what is counted; empty: no number
	Usual  float64   `json:"usual,omitempty"` // the middle of the last 30 days
	Detail string    `json:"detail,omitempty"`
	Since  int64     `json:"since,omitempty"` // 0: it was like this from the first look on
	At     int64     `json:"at"`
	Line   []float64 `json:"line,omitempty"` // the last 48 hours, -1 = no data
	Hops   []Hop     `json:"hops,omitempty"`
}

// Hop is one router on the way to somewhere.
type Hop struct {
	N    int     `json:"n"`
	IP   string  `json:"ip,omitempty"` // empty: it didn't answer
	MS   float64 `json:"ms,omitempty"`
	AS   int     `json:"as,omitempty"`
	Name string  `json:"name,omitempty"`
	CC   string  `json:"cc,omitempty"`
}

// ItemGroup is a section of the Country view.
type ItemGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

// CountryGroups are the sections of the Country view, in order.
var CountryGroups = []struct{ ID, Name string }{
	{"world", "Seen from abroad"},
	{"providers", "Providers"},
	{"carriers", "Carriers abroad"},
	{"paths", "Ways out"},
	{"regions", "Distance to the world"},
	{"hosting", "Clouds and big services"},
	{"apps", "Apps, tested by volunteers"},
	{"dns", "DNS servers"},
	{"names", "Root and country name servers"},
	{"ports", "Ports to abroad"},
}

// GroupName is the heading of a section.
func GroupName(id string) string {
	for _, g := range CountryGroups {
		if g.ID == id {
			return g.Name
		}
	}
	return id
}

// Country is everything that is watched beyond this one connection.
type Country struct {
	Now     int64       `json:"now"`
	Code    string      `json:"code"`
	Groups  []ItemGroup `json:"groups"`
	Unusual []Item      `json:"unusual"` // not good, and only since a short while
}

// Point is one value at one time.
type Point struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

// Signal is the history of one item, possibly of several sides of it.
type Signal struct {
	Item   Item     `json:"item"`
	Range  string   `json:"range"`
	Series []Series `json:"series"`
}

type Series struct {
	Name   string  `json:"name"`
	Unit   string  `json:"unit"`
	Points []Point `json:"points"`
}

// How much an event matters.
const (
	Minor     = 0 // only on the page of the site it is about
	Normal    = 1
	Important = 2 // worth a notification
)

// Dossier is everything that can be found out about a site from here and from public records.
type Dossier struct {
	Host         string        `json:"host"`
	At           int64         `json:"at"`
	Addresses    []Address     `json:"addresses,omitempty"`
	Records      []Record      `json:"records,omitempty"`
	Answers      []Answer      `json:"answers,omitempty"`
	Certs        []Cert        `json:"certs,omitempty"`
	TLS          string        `json:"tls,omitempty"`
	Page         *Page         `json:"page,omitempty"`
	Registration *Registration `json:"registration,omitempty"`
	Names        []string      `json:"names,omitempty"` // other names under the domain, from public certificate logs
	Providers    []Elsewhere   `json:"providers,omitempty"`
	Days         []Elsewhere   `json:"days,omitempty"`
	Path         []Hop         `json:"path,omitempty"`
	Missing      []string      `json:"missing,omitempty"` // parts that couldn't be found out this time
}

// Address is one IP address and who it belongs to.
type Address struct {
	IP      string `json:"ip"`
	Name    string `json:"name,omitempty"`
	AS      int    `json:"as,omitempty"`
	Owner   string `json:"owner,omitempty"`
	Prefix  string `json:"prefix,omitempty"`
	Country string `json:"country,omitempty"`
	City    string `json:"city,omitempty"`
	RPKI    string `json:"rpki,omitempty"`
	Seen    int    `json:"seen,omitempty"` // percent of the world's big routers that know the way
	Abuse   string `json:"abuse,omitempty"`
}

type Record struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
}

// Answer is what one DNS server says about the name.
type Answer struct {
	Server  string   `json:"server"`
	IP      string   `json:"ip"`
	Inside  bool     `json:"inside,omitempty"`
	IPs     []string `json:"ips,omitempty"`
	Verdict string   `json:"verdict"` // "true", "false", "restricted", "none", "silent"
	// Injected: the answer came too soon to be the server's own.
	Injected bool    `json:"injected,omitempty"`
	MS       float64 `json:"ms,omitempty"`
}

type Cert struct {
	Name    string   `json:"name"`
	Issuer  string   `json:"issuer"`
	Names   []string `json:"names,omitempty"`
	From    int64    `json:"from"`
	Until   int64    `json:"until"`
	Key     string   `json:"key"`
	Sig     string   `json:"sig"`
	Serial  string   `json:"serial"`
	SHA256  string   `json:"sha256"`
	Problem string   `json:"problem,omitempty"`
}

// Page is the front page, opened the way a browser would, without running its scripts.
type Page struct {
	Visits      []Visit  `json:"visits"` // redirects, then the page
	Status      int      `json:"status"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Language    string   `json:"language,omitempty"`
	Bytes       int      `json:"bytes"`
	DNS         float64  `json:"dns,omitempty"`
	Connect     float64  `json:"connect,omitempty"`
	Secure      float64  `json:"secure,omitempty"`
	First       float64  `json:"first,omitempty"`
	Total       float64  `json:"total,omitempty"`
	HTTP        string   `json:"http,omitempty"`
	Headers     []Record `json:"headers,omitempty"`
	Safety      []Step   `json:"safety,omitempty"`
	Tech        []string `json:"tech,omitempty"`
	Needs       []Need   `json:"needs,omitempty"`
	Files       []string `json:"files,omitempty"` // robots.txt and the like
}

type Visit struct {
	URL  string  `json:"url"`
	Code int     `json:"code"`
	MS   float64 `json:"ms"`
}

// Need is another host the page loads things from. If it is blocked, the page breaks.
type Need struct {
	Host   string   `json:"host"`
	Kinds  []string `json:"kinds"`
	Status string   `json:"status"`
	Detail string   `json:"detail,omitempty"`
}

type Registration struct {
	Domain    string   `json:"domain"`
	Registrar string   `json:"registrar,omitempty"`
	Holder    string   `json:"holder,omitempty"`
	Created   int64    `json:"created,omitempty"`
	Changed   int64    `json:"changed,omitempty"`
	Until     int64    `json:"until,omitempty"`
	State     []string `json:"state,omitempty"`
	NS        []string `json:"ns,omitempty"`
	DNSSEC    bool     `json:"dnssec"`
}

// Elsewhere is what volunteers of OONI measured about the site on one provider, or on one day.
type Elsewhere struct {
	Key     string `json:"key"`
	Name    string `json:"name,omitempty"`
	OK      int    `json:"ok"`
	Blocked int    `json:"blocked"` // signs of blocking
	Failed  int    `json:"failed"`
	Count   int    `json:"count"`
}

// Sheet is a titled list of facts, ready to be shown.
type Sheet struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Rows  []Row  `json:"rows"`
}

type Row struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
	State string `json:"state,omitempty"` // Good, Odd or Bad; empty: no judgement
}
