package scanner

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PortResult struct {
	Port     int
	Protocol string
	Banner   string
}

type PingResult struct {
	Alive    bool
	AvgRTT   time.Duration
	MinRTT   time.Duration
	MaxRTT   time.Duration
	LossRate float64
}

type GeneralInfo struct {
	IP         string
	ReverseDNS string
}

var wellKnownPorts = map[int]string{
	21:    "FTP",
	22:    "SSH",
	23:    "Telnet",
	25:    "SMTP",
	53:    "DNS",
	80:    "HTTP",
	110:   "POP3",
	111:   "RPC",
	135:   "MSRPC",
	139:   "NetBIOS",
	143:   "IMAP",
	443:   "HTTPS",
	445:   "SMB",
	587:   "SMTP/TLS",
	636:   "LDAPS",
	993:   "IMAPS",
	995:   "POP3S",
	1433:  "MSSQL",
	1521:  "Oracle",
	1723:  "PPTP",
	2222:  "SSH-alt",
	3306:  "MySQL",
	3389:  "RDP",
	5432:  "PostgreSQL",
	5900:  "VNC",
	5901:  "VNC-1",
	6379:  "Redis",
	6443:  "Kubernetes",
	8080:  "HTTP-alt",
	8443:  "HTTPS-alt",
	8888:  "HTTP-dev",
	9090:  "Prometheus",
	9200:  "Elasticsearch",
	9300:  "ES-cluster",
	10250: "Kubelet",
	27017: "MongoDB",
	50000: "DB2",
}

var commonPorts = []int{
	21, 22, 23, 25, 53, 80, 110, 111, 135, 139, 143, 443, 445,
	587, 636, 993, 995, 1433, 1521, 1723, 2222, 3306, 3389,
	5432, 5900, 5901, 6379, 6443, 8080, 8443, 8888, 9090, 9200,
	9300, 10250, 27017, 50000,
}

var (
	rttRe  = regexp.MustCompile(`rtt min/avg/max/mdev = ([\d.]+)/([\d.]+)/([\d.]+)`)
	lossRe = regexp.MustCompile(`(\d+)% packet loss`)
)

// Ping sends count ICMP pings and returns statistics.
func Ping(host string, count int) PingResult {
	args := []string{"-c", strconv.Itoa(count), "-W", "2", host}
	out, err := exec.Command("ping", args...).Output()
	if err != nil {
		return PingResult{Alive: false, LossRate: 100}
	}
	return parsePingOutput(string(out))
}

// FindMaxPacketSize returns the largest ICMP payload size the host accepts.
func FindMaxPacketSize(host string) int {
	for _, size := range []int{8192, 4096, 1472, 1024, 512} {
		args := []string{"-c", "1", "-W", "2", "-s", strconv.Itoa(size), host}
		if exec.Command("ping", args...).Run() == nil {
			return size
		}
	}
	return 56
}

// FindMinPingInterval returns the smallest inter-ping interval at which the
// host responds without loss. Tests 200 ms (requires net.ipv4.ping_group_range
// or root) then falls back to 1 s.
func FindMinPingInterval(host string) time.Duration {
	// 200 ms interval — works for unprivileged users on most Linux systems
	args := []string{"-c", "5", "-W", "2", "-i", "0.2", host}
	if out, err := exec.Command("ping", args...).Output(); err == nil {
		r := parsePingOutput(string(out))
		if r.LossRate == 0 {
			return 200 * time.Millisecond
		}
	}
	// 1 s interval
	args = []string{"-c", "5", "-W", "2", "-i", "1", host}
	if out, err := exec.Command("ping", args...).Output(); err == nil {
		r := parsePingOutput(string(out))
		if r.LossRate == 0 {
			return time.Second
		}
	}
	return 0
}

// ScanPorts performs a concurrent TCP connect scan on common ports.
func ScanPorts(host string) []PortResult {
	type res struct {
		port   int
		open   bool
		banner string
	}

	ch := make(chan res, len(commonPorts))
	sem := make(chan struct{}, 100)
	var wg sync.WaitGroup

	for _, port := range commonPorts {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			addr := net.JoinHostPort(host, strconv.Itoa(p))
			conn, err := net.DialTimeout("tcp", addr, 600*time.Millisecond)
			if err != nil {
				ch <- res{port: p}
				return
			}
			defer conn.Close()
			ch <- res{port: p, open: true, banner: grabBanner(conn, host, p)}
		}(port)
	}

	go func() { wg.Wait(); close(ch) }()

	var open []PortResult
	for r := range ch {
		if !r.open {
			continue
		}
		proto := wellKnownPorts[r.port]
		if proto == "" {
			proto = "unknown"
		}
		open = append(open, PortResult{Port: r.port, Protocol: proto, Banner: r.banner})
	}

	sort.Slice(open, func(i, j int) bool { return open[i].Port < open[j].Port })
	return open
}

// GetInfo resolves DNS information for a host.
func GetInfo(host string) GeneralInfo {
	info := GeneralInfo{}

	if addrs, err := net.LookupHost(host); err == nil && len(addrs) > 0 {
		info.IP = addrs[0]
	} else if net.ParseIP(host) != nil {
		info.IP = host
	}

	ip := info.IP
	if ip == "" {
		ip = host
	}
	if names, err := net.LookupAddr(ip); err == nil && len(names) > 0 {
		info.ReverseDNS = strings.TrimSuffix(names[0], ".")
	}

	return info
}

func grabBanner(conn net.Conn, host string, port int) string {
	switch port {
	case 443, 8443, 636, 993, 995:
		return grabTLSBanner(host, port)
	case 80, 8080, 8888:
		return grabHTTPBanner(host, port)
	}

	conn.SetDeadline(time.Now().Add(400 * time.Millisecond))
	buf := make([]byte, 512)
	n, _ := conn.Read(buf)
	if n == 0 {
		return ""
	}
	s := strings.TrimSpace(string(buf[:n]))
	s = strings.Map(func(r rune) rune {
		if r >= 32 && r < 127 {
			return r
		}
		return -1
	}, s)
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func grabHTTPBanner(host string, port int) string {
	c := &http.Client{
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := c.Get("http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Server"); s != "" {
		return s
	}
	return resp.Status
}

func grabTLSBanner(host string, port int) string {
	conn, err := tls.DialWithDialer(
		&net.Dialer{Timeout: time.Second},
		"tcp",
		net.JoinHostPort(host, strconv.Itoa(port)),
		&tls.Config{InsecureSkipVerify: true, ServerName: host},
	)
	if err != nil {
		return "TLS"
	}
	defer conn.Close()
	if certs := conn.ConnectionState().PeerCertificates; len(certs) > 0 {
		return fmt.Sprintf("TLS: %s (exp %s)", certs[0].Subject.CommonName, certs[0].NotAfter.Format("2006-01-02"))
	}
	return "TLS"
}

func parsePingOutput(out string) PingResult {
	r := PingResult{LossRate: 100}

	if m := lossRe.FindStringSubmatch(out); m != nil {
		loss, _ := strconv.ParseFloat(m[1], 64)
		r.LossRate = loss
		r.Alive = loss < 100
	}

	if m := rttRe.FindStringSubmatch(out); m != nil {
		minMs, _ := strconv.ParseFloat(m[1], 64)
		avgMs, _ := strconv.ParseFloat(m[2], 64)
		maxMs, _ := strconv.ParseFloat(m[3], 64)
		r.MinRTT = time.Duration(minMs * float64(time.Millisecond))
		r.AvgRTT = time.Duration(avgMs * float64(time.Millisecond))
		r.MaxRTT = time.Duration(maxMs * float64(time.Millisecond))
	}

	return r
}
