package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/hamwynp/nscli/internal/daemon"
	"github.com/hamwynp/nscli/internal/store"
	"github.com/hamwynp/nscli/internal/tui"
)

var monitorCmd = &cobra.Command{
	Use:   "monitor",
	Short: "Monitor network hosts (opens TUI)",
	RunE:  func(cmd *cobra.Command, args []string) error { return openTUI() },
}

var monitorAddCmd = &cobra.Command{
	Use:   "add <host>",
	Short: "Add a host to the monitoring list",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := store.Load()
		if err != nil {
			return err
		}
		host := args[0]
		if s.HasHost(host) {
			fmt.Fprintf(os.Stderr, "%q is already monitored\n", host)
			return nil
		}
		s.AddHost(host)
		if err := s.Save(); err != nil {
			return err
		}
		fmt.Printf("added %q\n", host)
		return nil
	},
}

var monitorRemoveCmd = &cobra.Command{
	Use:     "remove <host>",
	Aliases: []string{"rm"},
	Short:   "Remove a host from the monitoring list",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := store.Load()
		if err != nil {
			return err
		}
		host := args[0]
		if !s.HasHost(host) {
			fmt.Fprintf(os.Stderr, "%q is not monitored\n", host)
			return nil
		}
		s.RemoveHost(host)
		if err := s.Save(); err != nil {
			return err
		}
		fmt.Printf("removed %q\n", host)
		return nil
	},
}

var monitorListCmd = &cobra.Command{
	Use:   "list",
	Short: "List monitored hosts",
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := store.Load()
		if err != nil {
			return err
		}
		if len(s.Hosts) == 0 {
			fmt.Println("no hosts monitored")
			return nil
		}
		fmt.Printf("monitored hosts (%d):\n", len(s.Hosts))
		for _, h := range s.Hosts {
			fmt.Printf("  • %s\n", h)
		}
		return nil
	},
}

var monitorDaemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Start the background monitoring daemon",
	RunE: func(cmd *cobra.Command, args []string) error {
		return daemon.Run()
	},
}

var monitorDaemonStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show daemon status",
	Run: func(cmd *cobra.Command, args []string) {
		pid, running := daemon.IsRunning()
		if running {
			fmt.Printf("daemon running  PID=%d\n", pid)
		} else {
			fmt.Println("daemon not running")
		}
	},
}

var monitorDaemonInstallCmd = &cobra.Command{
	Use:   "install-service",
	Short: "Install systemd user service for the daemon",
	RunE: func(cmd *cobra.Command, args []string) error {
		return daemon.InstallService()
	},
}

func openTUI() error {
	s, err := store.Load()
	if err != nil {
		return err
	}
	return tui.Run(s.Hosts)
}

func init() {
	monitorDaemonCmd.AddCommand(monitorDaemonStatusCmd, monitorDaemonInstallCmd)
	monitorCmd.AddCommand(monitorAddCmd, monitorRemoveCmd, monitorListCmd, monitorDaemonCmd)
}
