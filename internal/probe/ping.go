package probe

import (
	"context"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"time"
)

// PingStats is what the system's ping reports. It is used instead of raw sockets, which need root.
type PingStats struct {
	OK                    bool
	Loss                  float64
	Min, Avg, Max, Jitter float64
}

var (
	rttRe  = regexp.MustCompile(`= ([\d.]+)/([\d.]+)/([\d.]+)(?:/([\d.]+))?`)
	winRe  = regexp.MustCompile(`= (\d+)ms.*?= (\d+)ms.*?= (\d+)ms`)
	lossRe = regexp.MustCompile(`([\d.]+)%`)
)

// Ping sends count pings, one every interval seconds. With size > 0 they carry that many bytes and
// may not be split up on the way.
func Ping(ctx context.Context, host string, count int, interval float64, size int) PingStats {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(float64(count)*interval*float64(time.Second))+8*time.Second)
	defer cancel()
	var args []string
	switch runtime.GOOS {
	case "windows":
		args = []string{"-n", strconv.Itoa(count), "-w", "2000"}
		if size > 0 {
			args = append(args, "-f", "-l", strconv.Itoa(size))
		}
	case "darwin":
		args = []string{"-n", "-c", strconv.Itoa(count), "-i", strconv.FormatFloat(max(interval, 0.1), 'f', -1, 64)}
		if size > 0 {
			args = append(args, "-D", "-s", strconv.Itoa(size))
		}
	default:
		args = []string{"-n", "-c", strconv.Itoa(count), "-W", "2", "-i", strconv.FormatFloat(interval, 'f', -1, 64)}
		if size > 0 {
			args = append(args, "-M", "do", "-s", strconv.Itoa(size))
		}
	}
	out, _ := exec.CommandContext(ctx, "ping", append(args, host)...).Output() // #nosec: host went through Clean
	return parsePing(string(out))
}

func parsePing(out string) PingStats {
	p := PingStats{Loss: 100}
	if m := lossRe.FindStringSubmatch(out); m != nil {
		p.Loss, _ = strconv.ParseFloat(m[1], 64)
	}
	m := rttRe.FindStringSubmatch(out)
	if m != nil {
		p.Min, _ = strconv.ParseFloat(m[1], 64)
		p.Avg, _ = strconv.ParseFloat(m[2], 64)
		p.Max, _ = strconv.ParseFloat(m[3], 64)
		p.Jitter, _ = strconv.ParseFloat(m[4], 64)
	} else if m = winRe.FindStringSubmatch(out); m != nil {
		p.Min, _ = strconv.ParseFloat(m[1], 64)
		p.Max, _ = strconv.ParseFloat(m[2], 64)
		p.Avg, _ = strconv.ParseFloat(m[3], 64)
	}
	p.OK = p.Loss < 100 && m != nil
	return p
}
