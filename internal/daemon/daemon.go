package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hamwynp/nscli/internal/history"
	"github.com/hamwynp/nscli/internal/scanner"
	"github.com/hamwynp/nscli/internal/store"
)

const (
	checkInterval   = 10 * time.Second
	hostRefreshEvery = 60 * time.Second
)

func pidPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".nscli", "daemon.pid"), nil
}

// IsRunning returns the PID and whether the daemon is currently running.
func IsRunning() (pid int, running bool) {
	path, err := pidPath()
	if err != nil {
		return 0, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return 0, false
	}
	return pid, proc.Signal(syscall.Signal(0)) == nil
}

// Run starts the monitoring daemon in the foreground. It exits when the
// process receives SIGTERM or SIGINT.
func Run() error {
	if pid, running := IsRunning(); running {
		return fmt.Errorf("daemon already running (PID %d)", pid)
	}

	ppath, err := pidPath()
	if err != nil {
		return err
	}
	if err := os.WriteFile(ppath, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer os.Remove(ppath)

	fmt.Printf("nscli daemon started  PID=%d\n", os.Getpid())
	fmt.Println("history → ~/.nscli/history/   hosts → ~/.nscli/data.json")

	// Compact old records on startup (sequential, before pings begin).
	if s, err := store.Load(); err == nil {
		for _, host := range s.Hosts {
			history.Compact(host)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigs
		fmt.Println("\nnscli daemon stopping…")
		cancel()
	}()

	s, _ := store.Load()

	hostTick := time.NewTicker(hostRefreshEvery)
	checkTick := time.NewTicker(checkInterval)
	defer hostTick.Stop()
	defer checkTick.Stop()

	// First check immediately.
	pingAll(ctx, s.Hosts)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-hostTick.C:
			s, _ = store.Load()
		case <-checkTick.C:
			pingAll(ctx, s.Hosts)
		}
	}
}

func pingAll(ctx context.Context, hosts []string) {
	var wg sync.WaitGroup
	for _, host := range hosts {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		host := host
		go func() {
			defer wg.Done()
			res := scanner.Ping(host, 3)
			r := history.Record{
				Ts:  time.Now().Unix(),
				Up:  res.Alive,
				RTT: float64(res.AvgRTT) / float64(time.Millisecond),
			}
			if err := history.Append(host, r); err != nil {
				fmt.Fprintf(os.Stderr, "history write %s: %v\n", host, err)
			}
			status := "UP"
			if !res.Alive {
				status = "DOWN"
			}
			fmt.Printf("[%s] %-30s %s  %.1fms\n",
				time.Now().Format("15:04:05"), host, status,
				float64(res.AvgRTT)/float64(time.Millisecond))
		}()
	}
	wg.Wait()
}

// InstallService writes a systemd user unit that runs the daemon and prints
// the commands needed to enable it.
func InstallService() error {
	exe, err := exec.LookPath("nstui")
	if err != nil {
		// Fall back to nscli
		exe, err = exec.LookPath("nscli")
		if err != nil {
			return fmt.Errorf("could not find nstui or nscli in PATH")
		}
		exe += " monitor daemon"
	} else {
		exe += " daemon"
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	unit := fmt.Sprintf(`[Unit]
Description=nscli network monitoring daemon
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=10

[Install]
WantedBy=default.target
`, exe)

	dest := filepath.Join(dir, "nscli-monitor.service")
	if err := os.WriteFile(dest, []byte(unit), 0o644); err != nil {
		return err
	}
	fmt.Printf("service written → %s\n\n", dest)
	fmt.Println("enable with:")
	fmt.Println("  systemctl --user daemon-reload")
	fmt.Println("  systemctl --user enable --now nscli-monitor")
	return nil
}
