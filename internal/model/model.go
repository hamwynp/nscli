// Package model holds the types the daemon, the CLI, the TUI and the web panel share.
// Times are Unix seconds everywhere.
package model

import "slices"

// What a site looks like from where the daemon runs.
const (
	Open        = "open"        // it loads
	Filtered    = "filtered"    // the network interferes: false DNS answers, or the connection dies on the name
	Refused     = "refused"     // the site itself turns this address away (403, 451)
	Unreachable = "unreachable" // no answer, and nothing that proves filtering
	Unknown     = ""            // not checked yet
)

// Statuses in the order they are always shown.
var Statuses = []string{Open, Filtered, Refused, Unreachable}

// What the whole connection looks like.
const (
	Online   = "online"
	Limited  = "limited"  // half or more of the international (or domestic) references don't answer
	National = "national" // only the country's own network works
	Offline  = "offline"
)

// Step is one stage of opening a site.
type Step struct {
	Name   string  `json:"name"`
	OK     bool    `json:"ok"`
	Ms     float64 `json:"ms,omitempty"`
	Detail string  `json:"detail,omitempty"`
}

// Report is the result of opening one site, stage by stage.
type Report struct {
	Host   string   `json:"host"`
	At     int64    `json:"at"`
	Status string   `json:"status"`
	Layers []string `json:"layers,omitempty"` // how it is filtered: "dns", "sni", "page"
	Detail string   `json:"detail"`
	RTT    float64  `json:"rtt,omitempty"` // TCP connect, ms
	IPs    []string `json:"ips,omitempty"`
	Steps  []Step   `json:"steps"`

	Server    string `json:"server,omitempty"` // the software it says it runs
	To        string `json:"to,omitempty"`     // where it sends visitors
	Issuer    string `json:"issuer,omitempty"` // who signed its certificate
	CertUntil int64  `json:"certUntil,omitempty"`
	Trust     string `json:"trust,omitempty"` // what is wrong with the certificate
}

// Site is one row of the sites list.
type Site struct {
	ID       int64    `json:"-"`
	Host     string   `json:"host"`
	Mine     bool     `json:"mine,omitempty"`
	Domestic bool     `json:"domestic,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Status   string   `json:"status"`
	Layers   []string `json:"layers,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Since    int64    `json:"since,omitempty"`
	Checked  int64    `json:"checked,omitempty"`
	IPs      []string `json:"-"`
	AS       int      `json:"as,omitempty"`
	Owner    string   `json:"owner,omitempty"` // whose network it is on
	OK       bool     `json:"ok"`
	RTT      float64  `json:"rtt,omitempty"`
	Uptime   float64  `json:"uptime"` // last 24 h, percent; -1 without data
	Spark    []int    `json:"spark,omitempty"`
	Changes  int      `json:"-"`               // how often the status was another one before
	Known    bool     `json:"known,omitempty"` // it doesn't load, and that is no news
}

// Settle fills in Known: a site that was like this from the first look on, or for more than a week.
func (s *Site) Settle(now int64) {
	s.Known = s.Status != "" && s.Status != Open && (s.Changes == 0 || now-s.Since > Fresh)
}

// Bucket is one slice of a time range. N is how many checks fell in it.
type Bucket struct {
	T   int64   `json:"t"`
	N   int     `json:"n"`
	Up  float64 `json:"up"` // percent
	RTT float64 `json:"rtt,omitempty"`
	Max float64 `json:"max,omitempty"`
}

// NetBucket is the same for the whole connection.
type NetBucket struct {
	T       int64   `json:"t"`
	N       int     `json:"n"`
	State   string  `json:"state,omitempty"` // the worst in the slice
	Dom     float64 `json:"dom"`
	Intl    float64 `json:"intl"`
	DomRTT  float64 `json:"domRtt,omitempty"`
	IntlRTT float64 `json:"intlRtt,omitempty"`
}

// Period is a stretch of time in one state. End is 0 while it lasts.
type Period struct {
	Start  int64  `json:"start"`
	End    int64  `json:"end,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Pulse is one look at the reference points.
type Pulse struct {
	At      int64   `json:"at"`
	State   string  `json:"state"`
	DomOK   int     `json:"domOk"`
	DomN    int     `json:"domN"`
	IntlOK  int     `json:"intlOk"`
	IntlN   int     `json:"intlN"`
	DomRTT  float64 `json:"domRtt"`
	IntlRTT float64 `json:"intlRtt"`
	Gateway bool    `json:"gateway"`
}

// Proto is whether one kind of traffic gets out of the country.
type Proto struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Use    string  `json:"use"`
	OK     bool    `json:"ok"`
	Ms     float64 `json:"ms,omitempty"`
	Detail string  `json:"detail,omitempty"`
	Since  int64   `json:"since,omitempty"`
	At     int64   `json:"at,omitempty"`
	Strip  []int   `json:"strip,omitempty"` // percent per slice of the range, -1 = no data
	Known  bool    `json:"known,omitempty"` // blocked, and that is no news
}

// Speed is one download or upload measurement.
type Speed struct {
	At   int64   `json:"at"`
	Kind string  `json:"kind"` // "domestic", "international", "upload"
	Mbps float64 `json:"mbps"`
}

// Census counts sites by status at one moment.
type Census struct {
	At     int64          `json:"at"`
	Counts map[string]int `json:"counts"`
}

// Event is something that changed.
type Event struct {
	ID   int64  `json:"id"`
	At   int64  `json:"at"`
	Kind string `json:"kind"` // net, country, site, about, proto, address, limits, monitor
	// Level is Minor, Normal or Important.
	Level int    `json:"level"`
	Site  string `json:"site,omitempty"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Text  string `json:"text"`
	// Hosts is set when many sites changed the same way at once.
	Hosts []string `json:"hosts,omitempty"`
	// Parts are those changes one by one, the newest first.
	Parts []Part `json:"parts,omitempty"`
	// Networks and Reasons count what the parts have in common, the most frequent first.
	Networks []Count `json:"networks,omitempty"`
	Reasons  []Count `json:"reasons,omitempty"`
}

// Part is one of many changes that were joined into an event.
type Part struct {
	Site   string `json:"site"` // or the id of a thing in the Country view
	Name   string `json:"name"`
	At     int64  `json:"at"`
	Detail string `json:"detail,omitempty"`
	Owner  string `json:"owner,omitempty"` // whose network it is on
	Now    string `json:"now,omitempty"`   // its status by now
}

// Count is how often something occurs.
type Count struct {
	Name string `json:"name"`
	N    int    `json:"n"`
}

// Tally counts what name returns for each part, the most frequent first. Empty names are left out.
func Tally(parts []Part, name func(Part) string) []Count {
	var out []Count
	for _, p := range parts {
		n := name(p)
		if n == "" {
			continue
		}
		if i := slices.IndexFunc(out, func(c Count) bool { return c.Name == n }); i >= 0 {
			out[i].N++
		} else {
			out = append(out, Count{n, 1})
		}
	}
	slices.SortStableFunc(out, func(a, b Count) int { return b.N - a.N })
	return out
}

// Port is an open TCP port.
type Port struct {
	Port   int    `json:"port"`
	Name   string `json:"name"`
	Banner string `json:"banner,omitempty"`
}

// Limits is what a server and its domain can do. Zero values mean "not measured".
type Limits struct {
	Host string `json:"host"`
	At   int64  `json:"at"`
	Full bool   `json:"full"` // the load tests ran too (own servers only)

	// server
	IP         string  `json:"ip,omitempty"`
	RDNS       string  `json:"rdns,omitempty"`
	Loss       float64 `json:"loss"`
	PingOK     bool    `json:"pingOk"`
	RTTMin     float64 `json:"rttMin,omitempty"`
	RTTAvg     float64 `json:"rttAvg,omitempty"`
	RTTMax     float64 `json:"rttMax,omitempty"`
	Jitter     float64 `json:"jitter,omitempty"`
	MTU        int     `json:"mtu,omitempty"`          // largest packet that gets through whole
	MinPingMs  float64 `json:"minPingMs,omitempty"`    // fastest ping pace without loss
	Ports      []Port  `json:"ports"`                  //
	MaxConns   int     `json:"maxConns,omitempty"`     // connections held open at once
	ConnsCap   bool    `json:"connsCapped,omitempty"`  // stopped at our own ceiling, not theirs
	MaxRate    int     `json:"maxRate,omitempty"`      // requests per second answered well
	RateCap    bool    `json:"rateCapped,omitempty"`   //
	RateNote   string  `json:"rateNote,omitempty"`     //
	MaxHeader  int     `json:"maxHeader,omitempty"`    // request header bytes accepted
	HeaderCap  bool    `json:"headerCapped,omitempty"` //
	MaxBody    int64   `json:"maxBody,omitempty"`      // upload size not refused, bytes
	BodyCap    bool    `json:"bodyCapped,omitempty"`   //
	HTTPStatus int     `json:"httpStatus,omitempty"`
	TTFB       float64 `json:"ttfb,omitempty"`
	Server     string  `json:"server,omitempty"`
	HTTP2      bool    `json:"http2,omitempty"`
	HTTP3      bool    `json:"http3,omitempty"`
	Gzip       string  `json:"gzip,omitempty"`
	ToHTTPS    bool    `json:"toHttps,omitempty"`
	HSTS       bool    `json:"hsts,omitempty"`

	// domain
	TLSVersions []string `json:"tlsVersions,omitempty"`
	CertIssuer  string   `json:"certIssuer,omitempty"`
	CertNames   []string `json:"certNames,omitempty"`
	CertExpires int64    `json:"certExpires,omitempty"`
	CertProblem string   `json:"certProblem,omitempty"`
	Domain      string   `json:"domain,omitempty"`
	DomainUntil int64    `json:"domainUntil,omitempty"`
	Registrar   string   `json:"registrar,omitempty"`
	NS          []string `json:"ns,omitempty"`
	MX          []string `json:"mx,omitempty"`
	A           []string `json:"a,omitempty"`
	AAAA        []string `json:"aaaa,omitempty"`
	TTL         int      `json:"ttl,omitempty"`
	SPF         bool     `json:"spf,omitempty"`
	DMARC       bool     `json:"dmarc,omitempty"`
}

// Overview is the Network view.
type Overview struct {
	Now       int64                     `json:"now"`
	Version   string                    `json:"version"`
	Country   string                    `json:"country"`
	Operator  string                    `json:"operator,omitempty"`
	Address   string                    `json:"address,omitempty"`
	Range     string                    `json:"range"`
	Step      int64                     `json:"step"`
	Pulse     Pulse                     `json:"pulse"`
	Since     int64                     `json:"since"`
	Buckets   []NetBucket               `json:"buckets"`
	Outages   []Period                  `json:"outages"` // everything but "online", newest first
	TimeIn    map[string]int64          `json:"timeIn"`  // seconds per state in the range
	Protos    []Proto                   `json:"protos"`
	Speeds    []Speed                   `json:"speeds"`
	Counts    map[string]map[string]int `json:"counts"` // "domestic" / "international" -> status -> sites
	Census    []Census                  `json:"census"` // international sites over time
	Mine      []Site                    `json:"mine"`
	FirstSeen int64                     `json:"firstSeen"` // when the history begins
	Demo      bool                      `json:"demo,omitempty"`
	Used      int64                     `json:"used"`    // bytes all the measuring took since the daemon started
	Started   int64                     `json:"started"` // when that was
}

// SiteDetail is one site over a range.
type SiteDetail struct {
	Site    Site     `json:"site"`
	Range   string   `json:"range"`
	Step    int64    `json:"step"`
	Buckets []Bucket `json:"buckets"`
	Uptime  float64  `json:"uptime"`
	Periods []Period `json:"periods"`
	Report  *Report  `json:"report,omitempty"`
	Limits  *Limits  `json:"limits,omitempty"`
	Past    []Limits `json:"past,omitempty"`        // earlier limits, newest first
	Load    []Sheet  `json:"limitSheets,omitempty"` // the limits in words
	Busy    bool     `json:"busy,omitempty"`        // limits are being measured
	Dossier *Dossier `json:"dossier,omitempty"`
	Sheets  []Sheet  `json:"sheets,omitempty"`  // the dossier in words
	Looking bool     `json:"looking,omitempty"` // it is being put together
	Near    []Site   `json:"near,omitempty"`    // other watched sites on the same network
	Events  []Event  `json:"events"`
}

// Range is a time window and how finely it is cut.
type Range struct {
	ID    string
	Label string
	Len   int64
	Step  int64
}

var Ranges = []Range{
	{"hour", "Last hour", 3600, 120},
	{"day", "Last 24 hours", 86400, 900},
	{"week", "Last 7 days", 7 * 86400, 2 * 3600},
	{"month", "Last 30 days", 30 * 86400, 8 * 3600},
	{"quarter", "Last 90 days", 90 * 86400, 86400},
	{"year", "Last 365 days", 365 * 86400, 5 * 86400},
}

// RangeByID falls back to the last 24 hours.
func RangeByID(id string) Range {
	for _, r := range Ranges {
		if r.ID == id {
			return r
		}
	}
	return Ranges[1]
}
