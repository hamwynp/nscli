package main

import (
	"fmt"
	"os"

	"github.com/hamwynp/nscli/internal/daemon"
	"github.com/hamwynp/nscli/internal/store"
	"github.com/hamwynp/nscli/internal/tui"
)

const usage = `nstui — network status TUI

Usage:
  nstui                   open live monitoring dashboard
  nstui daemon            start background monitoring daemon (foreground)
  nstui daemon status     show daemon status
  nstui --install-service install systemd user service for the daemon
`

func main() {
	if len(os.Args) < 2 {
		openTUI()
		return
	}

	switch os.Args[1] {
	case "daemon":
		if len(os.Args) >= 3 && os.Args[2] == "status" {
			pid, running := daemon.IsRunning()
			if running {
				fmt.Printf("daemon running  PID=%d\n", pid)
			} else {
				fmt.Println("daemon not running")
			}
			return
		}
		if err := daemon.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}

	case "--install-service":
		if err := daemon.InstallService(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}

	case "--help", "-h":
		fmt.Print(usage)

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n%s", os.Args[1], usage)
		os.Exit(1)
	}
}

func openTUI() {
	s, err := store.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error loading host list:", err)
		os.Exit(1)
	}
	if err := tui.Run(s.Hosts, s.Groups); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
