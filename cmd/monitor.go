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

// ─── group subcommands ────────────────────────────────────────────────────────

var monitorGroupCmd = &cobra.Command{
	Use:   "group",
	Short: "Manage host groups",
}

var monitorGroupAddCmd = &cobra.Command{
	Use:   "add <host> <group>",
	Short: "Add a host to a group (creates the group if needed)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		host, group := args[0], args[1]
		s, err := store.Load()
		if err != nil {
			return err
		}
		if !s.HasHost(host) {
			fmt.Fprintf(os.Stderr, "%q is not monitored — add it first with: nscli monitor add %s\n", host, host)
			return nil
		}
		s.AddToGroup(host, group)
		if err := s.Save(); err != nil {
			return err
		}
		fmt.Printf("added %q to group %q\n", host, group)
		return nil
	},
}

var monitorGroupRemoveCmd = &cobra.Command{
	Use:     "remove <host> <group>",
	Aliases: []string{"rm"},
	Short:   "Remove a host from a group",
	Args:    cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		host, group := args[0], args[1]
		s, err := store.Load()
		if err != nil {
			return err
		}
		s.RemoveFromGroup(host, group)
		if err := s.Save(); err != nil {
			return err
		}
		fmt.Printf("removed %q from group %q\n", host, group)
		return nil
	},
}

var monitorGroupListCmd = &cobra.Command{
	Use:   "list [<group>]",
	Short: "List all groups, or hosts in a specific group",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := store.Load()
		if err != nil {
			return err
		}
		if len(args) == 1 {
			group := args[0]
			hosts := s.HostsInGroup(group)
			if len(hosts) == 0 {
				fmt.Printf("group %q is empty or does not exist\n", group)
				return nil
			}
			fmt.Printf("group %q (%d hosts):\n", group, len(hosts))
			for _, h := range hosts {
				fmt.Printf("  • %s\n", h)
			}
			return nil
		}
		groups := s.GroupNames()
		if len(groups) == 0 {
			fmt.Println("no groups defined")
			return nil
		}
		fmt.Printf("groups (%d):\n", len(groups))
		for _, g := range groups {
			fmt.Printf("  • %s  (%d hosts)\n", g, len(s.Groups[g]))
		}
		return nil
	},
}

// ─── daemon subcommands ───────────────────────────────────────────────────────

var monitorDaemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Start the background monitoring daemon",
	RunE:  func(cmd *cobra.Command, args []string) error { return daemon.Run() },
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
	RunE:  func(cmd *cobra.Command, args []string) error { return daemon.InstallService() },
}

func openTUI() error {
	s, err := store.Load()
	if err != nil {
		return err
	}
	return tui.Run(s.Hosts, s.Groups)
}

func init() {
	monitorGroupCmd.AddCommand(monitorGroupAddCmd, monitorGroupRemoveCmd, monitorGroupListCmd)
	monitorDaemonCmd.AddCommand(monitorDaemonStatusCmd, monitorDaemonInstallCmd)
	monitorCmd.AddCommand(
		monitorAddCmd, monitorRemoveCmd, monitorListCmd,
		monitorGroupCmd, monitorDaemonCmd,
	)
}
