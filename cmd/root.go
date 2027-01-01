// Package cmd is the nscli command line.
package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/spf13/cobra"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/tui"
)

var (
	asJSON bool
	opts   client.Options
)

var rootCmd = &cobra.Command{
	Use:   "nscli",
	Short: "Keeps an eye on a country's internet, and on your own servers",
	Long: `nscli keeps an eye on a country's internet, and on your own servers.

A daemon (nscli serve) measures around the clock and keeps the history. This command,
nstui and the web panel all show what it knows, on this machine or over SSH.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	Version:       config.Version,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "nscli:", err)
		os.Exit(1)
	}
}

// with opens the daemon for the length of one command.
func with(f func(c *client.Client) error) error {
	c, err := client.Open(opts)
	if err != nil {
		return err
	}
	defer c.Close()
	return f(c)
}

// show prints v as JSON if that was asked for, else calls f.
func show(v any, f func(w io.Writer)) error {
	if asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(v)
	}
	f(os.Stdout)
	return nil
}

// OpenTUI starts the full-screen app.
func OpenTUI(o client.Options) error {
	o.Embed = true
	log.SetOutput(io.Discard) // the screen belongs to the app
	c, err := client.Open(o)
	if err != nil {
		return err
	}
	defer c.Close()
	return tui.Run(c)
}

func init() {
	rootCmd.SetVersionTemplate("nscli {{.Version}}\n")
	f := rootCmd.PersistentFlags()
	f.BoolVar(&asJSON, "json", false, "print JSON")
	f.BoolVar(&opts.Local, "local", false, "use this machine's daemon, not the connected one")
	f.BoolVar(&opts.Demo, "demo", false, "made-up data, no daemon")
	rootCmd.AddCommand(statusCmd, countryCmd, sitesCmd, siteCmd, watchCmd, addCmd, removeCmd, groupCmd, mineCmd, checkCmd, limitsCmd, eventsCmd,
		panelCmd, connectCmd, serveCmd, bridgeCmd, passwdCmd, serviceCmd)

	// how it was called before version 1
	old := &cobra.Command{Use: "monitor", Short: "The commands by their old names", Hidden: true,
		RunE: func(*cobra.Command, []string) error { return OpenTUI(opts) }}
	daemon := *serveCmd
	daemon.Use = "daemon"
	list := *sitesCmd
	list.Use = "list"
	add, remove, group := *addCmd, *removeCmd, *groupCmd
	old.AddCommand(&add, &remove, &list, &group, &daemon)
	rootCmd.AddCommand(old)
}
